package httpapi_test

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/fakesystem"
	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

type api struct {
	t      *testing.T
	url    string
	svc    *service.Service
	o      service.Options
	pat    *fakepat.Server
	hamlib testkit.Hamlib
}

// newAPI serves the API of a service with a stand-in Hamlib and a pretend Pat.
// change, if not nil, alters the options first.
func newAPI(t *testing.T, mode, patConfig string, change func(*service.Options)) *api {
	t.Helper()
	h := testkit.NewHamlib(t, mode)
	pat, patAddr := testkit.NewPat(t, patConfig)
	o := testkit.Options(t, h.Dir, patAddr)
	if change != nil {
		change(&o)
	}
	svc := testkit.Start(t, o)
	server := httptest.NewServer(httpapi.New(svc, "test"))
	t.Cleanup(server.Close) // before the service closes
	return &api{t: t, url: server.URL, svc: svc, o: o, pat: pat, hamlib: h}
}

// send does one request and returns the status and the body.
func (a *api) send(method, path, body string, header ...string) (int, string) {
	a.t.Helper()
	req, err := http.NewRequest(method, a.url+path, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	return resp.StatusCode, string(data)
}

// into does a request that must answer status, and decodes the answer.
func (a *api) into(status int, method, path, body string, into any) string {
	a.t.Helper()
	got, data := a.send(method, path, body)
	if got != status {
		a.t.Fatalf("%s %s: %d %s, want %d", method, path, got, data, status)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(data), into); err != nil {
			a.t.Fatalf("%s %s: %v in %s", method, path, err, data)
		}
	}
	return data
}

// refused does a request that must be answered with this status and code.
func (a *api) refused(status int, code, method, path, body string) {
	a.t.Helper()
	var answer struct {
		Error struct{ Code, Msg string }
	}
	a.into(status, method, path, body, &answer)
	if answer.Error.Code != code || answer.Error.Msg == "" {
		a.t.Errorf("%s %s: error %+v, want code %q and a message", method, path, answer.Error, code)
	}
}

type state struct {
	Version string
	Hamlib  struct{ Dir, Version, Build, Error string }
	Pat     service.PatView
	Radios  []service.RadioView
	Open    bool   `json:"open_to_network"`
	LogErr  string `json:"log_error"`
}

func (a *api) state() state {
	a.t.Helper()
	var s state
	a.into(200, "GET", "/api/state", "", &s)
	return s
}

func dummy(name string) string {
	data, _ := json.Marshal(service.RadioInput{Name: name, Model: 1, Keying: "cat"})
	return string(data)
}

func path(name string, more ...string) string {
	return "/api/radios/" + url.PathEscape(name) + strings.Join(more, "")
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not happen in time")
		}
	}
}

func (a *api) hasRig(name string) bool {
	_, ok := patapi.Config(a.pat.Stored()).Rig(name)
	return ok
}

func keys(t *testing.T, data string) []string {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(data), &object); err != nil {
		t.Fatalf("%v in %s", err, data)
	}
	var names []string
	for k := range object {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

func TestStateShape(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	eventually(t, func() bool { return a.state().Pat.Reachable })
	data := a.into(200, "GET", "/api/state", "", nil)
	if got, want := keys(t, data), []string{"bindings", "carried_dir", "components", "hamlib", "hamlibs", "log_error",
		"open_to_network", "pat", "pat_entries", "radios", "version", "xara"}; !slices.Equal(got, want) {
		t.Errorf("keys %v, want %v", got, want)
	}
	for _, want := range []string{`"version":"test"`, `"radios":[]`, `"other_rigs":[]`, `"output":[]`, `"log_error":""`} {
		if !strings.Contains(data, want) {
			t.Errorf("no %s in %s", want, data)
		}
	}
	s := a.state()
	if s.Hamlib.Dir != a.hamlib.Dir || s.Hamlib.Version != "9.9.9" || s.Hamlib.Build != "stub" || s.Hamlib.Error != "" {
		t.Errorf("hamlib %+v", s.Hamlib)
	}
}

func TestOtherRigsHaveSmallFieldNames(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{"hamlib_rigs":{"Shack SDR":{"network":"tcp","address":"192.0.2.1:1","VFO":"A"}}}`, nil)
	eventually(t, func() bool { return a.state().Pat.Reachable })
	data := a.into(200, "GET", "/api/state", "", nil)
	want := `"other_rigs":[{"name":"Shack SDR","network":"tcp","address":"192.0.2.1:1","vfo":"A"}]`
	if !strings.Contains(data, want) {
		t.Errorf("no %s in %s", want, data)
	}
}

func TestLogErrorInState(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, func(o *service.Options) {
		// A folder where the log file should be.
		if err := os.MkdirAll(filepath.Join(o.StateDir, "patcc.log"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if s := a.state(); !strings.Contains(s.LogErr, "patcc.log") {
		t.Errorf("log_error %q", s.LogErr)
	}
}

func TestAddEditRemoveOverHTTP(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	var r service.RadioView
	a.into(201, "POST", "/api/radios", dummy("one"), &r)
	if r.Name != "one" || r.Model != 1 || !r.On || r.ModelName != "Hamlib Dummy" || len(r.Command) == 0 {
		t.Errorf("added %+v", r)
	}
	eventually(t, func() bool { return a.hasRig("one") })

	a.into(200, "PUT", path("one"), dummy("two"), &r)
	if r.Name != "two" {
		t.Errorf("renamed to %q", r.Name)
	}
	if s := a.state(); len(s.Radios) != 1 || s.Radios[0].Name != "two" {
		t.Errorf("radios %+v", s.Radios)
	}

	a.refused(409, "needs_confirm", "DELETE", path("two"), "")
	a.refused(409, "needs_confirm", "DELETE", path("two", "?confirm=0"), "")
	if status, body := a.send("DELETE", path("two", "?confirm=1"), ""); status != 204 || body != "" {
		t.Errorf("DELETE: %d %q", status, body)
	}
	if s := a.state(); len(s.Radios) != 0 {
		t.Errorf("radios %+v", s.Radios)
	}
}

func TestRadioActions(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	a.into(201, "POST", "/api/radios", dummy("one"), nil)
	eventually(t, func() bool { s := a.state(); return s.Radios[0].State == "ready" && a.hasRig("one") })

	var r service.RadioView
	a.into(200, "POST", path("one", "/off?confirm=1"), "", &r)
	if r.On || r.State != "off" {
		t.Errorf("off: %+v", r)
	}
	a.refused(400, "invalid", "POST", path("one", "/restart"), "")
	data := a.into(200, "GET", path("one", "/output"), "", nil)
	if strings.TrimSpace(data) != "[]" {
		t.Errorf("output of a radio without rigctld: %s", data)
	}
	a.into(200, "POST", path("one", "/on"), "", &r)
	if !r.On {
		t.Errorf("on: %+v", r)
	}
	eventually(t, func() bool { return a.state().Radios[0].State == "ready" })

	runs := len(a.hamlib.Runs(t))
	a.into(200, "POST", path("one", "/restart?confirm=1"), "", &r)
	eventually(t, func() bool { return len(a.hamlib.Runs(t)) == runs+1 })

	before := r.TCPPort
	port := testkit.FreePort(t)
	a.into(200, "POST", path("one", "/move?confirm=1"), `{"port":`+strconv.Itoa(port)+`}`, &r)
	if r.TCPPort != port || port == before {
		t.Errorf("moved from %d to %d, asked for %d", before, r.TCPPort, port)
	}
	a.refused(400, "invalid", "POST", path("one", "/move"), `{"port":1}`)

	eventually(t, func() bool {
		var lines []string
		a.into(200, "GET", path("one", "/output"), "", &lines)
		return slices.Contains(lines, "stub: serving")
	})

	// Taken out of Pat by hand, the rig comes back when it is asked for.
	pat := patapi.Client{Base: a.o.Env("PATCC_PAT_ADDR")}
	config, err := pat.Config(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	config.RemoveRig("one")
	if err := pat.PutConfig(t.Context(), config); err != nil || a.hasRig("one") {
		t.Fatalf("the rig is still in Pat (%v)", err)
	}
	a.into(200, "POST", path("one", "/pat"), "", &r)
	if r.Name != "one" {
		t.Errorf("pat: %+v", r)
	}
	if rig, ok := patapi.Config(a.pat.Stored()).Rig("one"); !ok || rig.Address != r.Address {
		t.Errorf("the rig in Pat is %+v, %v, and the radio is at %s", rig, ok, r.Address)
	}
}

func TestOddNamesRoundTrip(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	for _, name := range []string{"QMX+", "TX-500 (shack)", "Радио", "a b", "50%", "a%2Fb", "?#&", "..."} {
		a.into(201, "POST", "/api/radios", dummy(name), nil)
		a.into(200, "GET", path(name, "/output"), "", nil)
		if s := a.state(); len(s.Radios) != 1 || s.Radios[0].Name != name {
			t.Fatalf("%q: radios %+v", name, s.Radios)
		}
		eventually(t, func() bool { return a.hasRig(name) })
		if status, body := a.send("DELETE", path(name, "?confirm=1"), ""); status != 204 {
			t.Fatalf("%q: DELETE %d %s", name, status, body)
		}
		if a.hasRig(name) {
			t.Errorf("%q: the rig is still in Pat", name)
		}
	}
}

func TestErrorMapping(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{"hamlib_rigs":{"taken":{"network":"tcp","address":"192.0.2.1:1"}}}`, nil)
	a.into(201, "POST", "/api/radios", dummy("one"), nil)
	eventually(t, func() bool { return a.hasRig("one") })

	for _, r := range []struct{ method, path string }{
		{"PUT", path("nobody")}, {"DELETE", path("nobody", "?confirm=1")},
		{"POST", path("nobody", "/on")}, {"POST", path("nobody", "/off")},
		{"POST", path("nobody", "/restart")}, {"POST", path("nobody", "/pat")},
		{"GET", path("nobody", "/output")},
	} {
		body := ""
		if r.method == "PUT" {
			body = dummy("x")
		}
		a.refused(404, "not_found", r.method, r.path, body)
	}
	a.refused(404, "not_found", "POST", path("nobody", "/move"), `{"port":0}`)
	a.refused(400, "invalid", "POST", "/api/radios", `{"name":"x","model":1,"keying":"morse"}`)
	a.refused(400, "invalid", "POST", "/api/radios", dummy(".."))
	a.refused(409, "name_taken", "POST", "/api/radios", dummy("ONE"))
	a.refused(409, "name_taken", "POST", "/api/radios", dummy("Taken"))

	a.pat.SetSession(false, true)
	a.refused(409, "pat_session", "POST", "/api/pat/apply", "")
	a.refused(409, "needs_confirm", "POST", path("one", "/off"), "")

	// An error of patcc itself has no code of the service.
	a.pat.SetSession(false, false)
	a.svc.Close()
	a.refused(500, "internal", "POST", path("one", "/on"), "")
}

func TestPatRoutes(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	var v service.PatView
	a.into(200, "POST", "/api/pat/apply", "", &v)
	if v.Addr != a.o.Env("PATCC_PAT_ADDR") || v.OtherRigs == nil || v.Output == nil {
		t.Errorf("apply: %+v", v)
	}
	a.into(200, "POST", "/api/pat/start", "", &v) // one answers already
	if v.Started {
		t.Errorf("start: %+v", v)
	}
	a.refused(400, "invalid", "POST", "/api/pat/stop", "")
	a.refused(400, "invalid", "POST", "/api/pat/stop?confirm=1", "")
}

func TestPatUnreachable(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, func(o *service.Options) {
		*o = testkit.Options(t, o.Env("PATCC_HAMLIB_DIR"), testkit.NoPat)
	})
	a.refused(502, "pat_unreachable", "POST", "/api/pat/apply", "")
	a.refused(400, "invalid", "POST", "/api/pat/start", "") // no program pat is found
}

func TestLists(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	data := a.into(200, "GET", "/api/models", "", nil)
	if want := `[{"id":2057,"mfg":"QRPLabs","name":"QMX","status":"Stable"}]`; strings.TrimSpace(data) != want {
		t.Errorf("models %s, want %s", data, want)
	}
	data = a.into(200, "GET", "/api/models?test=1", "", nil)
	if !strings.Contains(data, `{"id":1,"mfg":"Hamlib","name":"Dummy","status":"Stable"}`) {
		t.Errorf("models with test models: %s", data)
	}
	var ports []string
	a.into(200, "GET", "/api/ports", "", &ports)
	if ports == nil {
		t.Error("ports is null")
	}
}

func TestModelsAndLogAreListsWithoutHamlib(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, func(o *service.Options) {
		*o = testkit.Options(t, t.TempDir(), o.Env("PATCC_PAT_ADDR"))
	})
	for _, path := range []string{"/api/models?test=1", "/api/log?radio=nobody"} {
		if data := a.into(200, "GET", path, "", nil); strings.TrimSpace(data) != "[]" {
			t.Errorf("%s: %s", path, data)
		}
	}
	a.refused(503, "no_hamlib", "POST", "/api/hamlib/rescan", "")
	a.refused(503, "no_hamlib", "POST", "/api/radios", dummy("x"))
	if s := a.state(); s.Hamlib.Error == "" || s.Hamlib.Dir != "" {
		t.Errorf("hamlib %+v", s.Hamlib)
	}
}

func TestRescan(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	data := a.into(200, "POST", "/api/hamlib/rescan", "", nil)
	if got := keys(t, data); !slices.Equal(got, []string{"build", "dir", "error", "version"}) {
		t.Errorf("keys %v", got)
	}
}

func TestLog(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	a.into(201, "POST", "/api/radios", dummy("a b"), nil)
	var events []struct{ Time, Radio, Text string }
	a.into(200, "GET", "/api/log?radio=a+b", "", &events)
	if len(events) == 0 || events[0].Radio != "a b" || !strings.HasPrefix(events[0].Text, "radio added") || events[0].Time == "" {
		t.Errorf("events of the radio: %+v", events)
	}
	a.into(200, "GET", "/api/log?n=1", "", &events)
	if len(events) != 1 {
		t.Errorf("n=1 gave %d events", len(events))
	}
	a.into(200, "GET", "/api/log?n=1000", "", nil)
	for i := range 120 { // two lines each
		a.into(200, "PUT", "/api/settings", `{"first_port":`+strconv.Itoa(2000+i%2)+`}`, nil)
	}
	a.into(200, "GET", "/api/log", "", &events)
	if len(events) != 100 {
		t.Errorf("without n: %d events, want 100", len(events))
	}
	for _, n := range []string{"0", "-1", "1001", "x", "", "1.5"} {
		a.refused(400, "invalid", "GET", "/api/log?n="+n, "")
	}
}

// The page and the commands do not know the settings of modems: what they send
// leaves those as they are, and a blank one that is sent goes back to the default.
func TestSettingsKeepsThoseOfModems(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	var got store.Settings
	a.into(200, "PUT", "/api/settings",
		`{"xara_bin":"/opt/xara","xara_hf_addr":"127.0.0.1:9000","xara_fm_addr":"127.0.0.1:9100","first_modem_port":9200}`, &got)
	want := store.Settings{XaraBin: "/opt/xara", XaraHFAddr: "127.0.0.1:9000", XaraFMAddr: "127.0.0.1:9100", FirstModemPort: 9200}
	if got != want {
		t.Fatalf("stored %+v, want %+v", got, want)
	}

	got = store.Settings{}
	a.into(200, "PUT", "/api/settings", `{"pat_addr":"","pat_bin":"","hamlib_dir":"","with_pat":true,"first_port":5000}`, &got)
	want.WithPat, want.FirstPort = true, 5000
	if got != want {
		t.Errorf("stored %+v, want %+v", got, want)
	}

	got = store.Settings{}
	a.into(200, "PUT", "/api/settings",
		`{"xara_bin":"","xara_hf_addr":"","xara_fm_addr":"","first_modem_port":0,"with_pat":true,"first_port":5000}`, &got)
	if want = (store.Settings{WithPat: true, FirstPort: 5000}); got != want {
		t.Errorf("stored %+v, want %+v", got, want)
	}
}

func TestSettings(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	var shown struct {
		store.Settings
		Env map[string]string
	}
	data := a.into(200, "GET", "/api/settings", "", &shown)
	want := []string{"env", "first_modem_port", "first_port", "hamlib_dir", "pat_addr", "pat_bin", "with_pat",
		"with_pat_option", "xara_bin", "xara_fm_addr", "xara_hf_addr"}
	if got := keys(t, data); !slices.Equal(got, want) {
		t.Errorf("keys %v, want %v", got, want)
	}
	// The variables that the service runs with and that go before a setting.
	wantEnv := map[string]string{}
	for _, name := range []string{"PATCC_PAT_ADDR", "PATCC_HAMLIB_DIR", "PATCC_FIRST_PORT",
		"PATCC_XARA_HF_ADDR", "PATCC_XARA_FM_ADDR", "PATCC_FIRST_MODEM_PORT"} {
		wantEnv[name] = a.o.Env(name)
	}
	if !maps.Equal(shown.Env, wantEnv) || shown.Settings != (store.Settings{}) {
		t.Errorf("shown %+v, want no settings and the variables %v", shown, wantEnv)
	}
	// What GET gave can be sent back: env is not a setting, and changes nothing.
	a.into(200, "PUT", "/api/settings", data, nil)
	a.into(200, "PUT", "/api/settings", `{"env":{"PATCC_PAT_BIN":"/nowhere/pat"},"with_pat_option":true}`, &shown)
	if !maps.Equal(shown.Env, wantEnv) || shown.Settings != (store.Settings{}) {
		t.Errorf("after sending it back: %+v", shown)
	}
	var s store.Settings
	a.into(200, "PUT", "/api/settings", `{"first_port":5000,"pat_bin":" /nowhere/pat ","with_pat":true}`, &s)
	if want := (store.Settings{FirstPort: 5000, PatBin: "/nowhere/pat", WithPat: true}); s != want {
		t.Errorf("stored %+v, want %+v", s, want)
	}
	a.refused(400, "invalid", "PUT", "/api/settings", `{"first_port":1}`)
	// None of these may blank what is stored.
	for _, body := range []string{"", "null", "[]", `{"nope":1}`, `{} {}`, `{"first_port":"x"}`} {
		a.refused(400, "invalid", "PUT", "/api/settings", body)
	}
	a.into(200, "GET", "/api/settings", "", &s)
	if s.FirstPort != 5000 {
		t.Errorf("stored %+v", s)
	}
}

func TestUnknownFieldRefused(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	a.refused(400, "invalid", "POST", "/api/radios", `{"name":"x","model":1,"keying":"cat","nope":1}`)
	big := `{"name":"x","model":1,"keying":"cat","extra":"` + strings.Repeat(" ", 64<<10) + `"}`
	a.refused(400, "invalid", "POST", "/api/radios", big)
	a.refused(400, "invalid", "POST", "/api/radios", `{"name":`)
	if s := a.state(); len(s.Radios) != 0 {
		t.Errorf("radios %+v", s.Radios)
	}
}

func TestCrossOriginRefused(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	status, body := a.send("POST", "/api/radios", dummy("x"),
		"Origin", "http://evil.example", "Sec-Fetch-Site", "cross-site")
	if status != 403 || !strings.Contains(body, `"code":"forbidden"`) {
		t.Errorf("cross-origin: %d %s", status, body)
	}
	if s := a.state(); len(s.Radios) != 0 {
		t.Errorf("radios %+v", s.Radios)
	}
	a.into(201, "POST", "/api/radios", dummy("x"), nil)
}

func TestOpenToNetworkFlag(t *testing.T) {
	for addr, want := range map[string]bool{
		"0.0.0.0:1": true, ":1": true, "192.0.2.1:1": true,
		"127.0.0.1:1": false, "localhost:1": false, "[::1]:1": false,
	} {
		t.Run(addr, func(t *testing.T) {
			a := newAPI(t, testkit.RigOK, `{}`, func(o *service.Options) { o.ListenAddr = addr })
			if got := a.state().Open; got != want {
				t.Errorf("open_to_network %v, want %v", got, want)
			}
		})
	}
}

func TestStateIsQuickWithHungRigctld(t *testing.T) {
	a := newAPI(t, testkit.RigSilent, `{}`, func(o *service.Options) {
		o.Timings.RigTimeout = 5 * time.Second // longer than a state may take
	})
	a.into(201, "POST", "/api/radios", dummy("one"), nil)
	quick := func(when string) {
		t.Helper()
		began := time.Now()
		a.state()
		if took := time.Since(began); took >= 3*time.Second {
			t.Errorf("%s: the state took %v", when, took)
		}
	}
	asked := func(command string) func() bool {
		return func() bool { return slices.Contains(a.hamlib.Commands(t), command) }
	}
	eventually(t, asked("f"))
	quick("while the frequency is asked")

	off := make(chan int, 1)
	go func() {
		resp, err := http.Post(a.url+path("one", "/off?confirm=1"), "", nil)
		if err != nil {
			off <- 0
			return
		}
		resp.Body.Close()
		off <- resp.StatusCode
	}()
	eventually(t, asked("t"))
	quick("while the rigctld is being stopped")
	if status := <-off; status != 200 {
		t.Errorf("off: %d", status)
	}
}

func TestStaticIndexServed(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	resp, err := http.Get(a.url + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Errorf("GET /: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if status, _ := a.send("GET", "/no-such-file", ""); status != 404 {
		t.Errorf("GET /no-such-file: %d", status)
	}
	if status, _ := a.send("POST", "/", ""); status != 405 {
		t.Errorf("POST /: %d", status)
	}
	a.refused(404, "not_found", "GET", "/api/nothing", "")
}

// The page's "Stop patcc": asked first, then the answer says how to start
// patcc again, and the service is asked to stop.
func TestStop(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, func(o *service.Options) { o.StartCommand = "/opt/patcc http" })
	a.refused(409, "needs_confirm", "POST", "/api/stop", "")
	select {
	case <-a.svc.StopRequested():
		t.Fatal("asked to stop before the confirmation")
	default:
	}
	var answer struct{ Start string }
	data := a.into(200, "POST", "/api/stop?confirm=1", "", &answer)
	if got := keys(t, data); !slices.Equal(got, []string{"start"}) {
		t.Errorf("keys %v", got)
	}
	if answer.Start != "/opt/patcc http" {
		t.Errorf("start %q", answer.Start)
	}
	select {
	case <-a.svc.StopRequested():
	default:
		t.Fatal("not asked to stop")
	}
	a.refused(404, "not_found", "GET", "/api/stop", "")
}

func TestStateNamesHamlibsAndComponents(t *testing.T) {
	type full struct {
		Hamlibs    []service.HamlibView
		Components []carried.Component
		CarriedDir string `json:"carried_dir"`
		Radios     []service.RadioView
	}

	// A source build: one Hamlib, and nothing carried.
	a := newAPI(t, testkit.RigOK, "{}", nil)
	var s full
	data := a.into(200, "GET", "/api/state", "", &s)
	if len(s.Hamlibs) != 1 || s.Hamlibs[0].Origin != "folder" || s.Hamlibs[0].Dir != a.hamlib.Dir ||
		!strings.Contains(data, `"components":[]`) || !strings.Contains(data, `"carried_dir":""`) {
		t.Errorf("state = %s", data)
	}

	main := testkit.NewHamlib(t, testkit.RigOK)
	set := testkit.Carried(t, []carried.Component{
		{ID: "hamlib", Name: "Hamlib", Version: "9.9.9"},
		{ID: "lib", Name: "libusb", Inside: "hamlib"},
	}, main.Dir)
	a = newAPI(t, testkit.RigOK, "{}", func(o *service.Options) {
		env := o.Env
		o.Env = func(name string) string {
			if name == "PATCC_HAMLIB_DIR" {
				return ""
			}
			return env(name)
		}
		o.Carried = set
	})
	a.into(201, "POST", "/api/radios", dummy("D"), nil)
	a.into(200, "GET", "/api/state", "", &s)
	dir := filepath.Join(a.o.StateDir, "carried", set.ID())
	if len(s.Hamlibs) != 1 || s.Hamlibs[0].Origin != "carried" || s.Hamlibs[0].Dir != filepath.Join(dir, "hamlib") {
		t.Errorf("hamlibs = %+v", s.Hamlibs)
	}
	if len(s.Components) != 2 || s.Components[0].Version != "9.9.9" || s.Components[1].Inside != "hamlib" {
		t.Errorf("components = %+v", s.Components)
	}
	if s.CarriedDir != dir {
		t.Errorf("carried_dir = %q, want %q", s.CarriedDir, dir)
	}
	if len(s.Radios) != 1 || s.Radios[0].Hamlib != "Hamlib" {
		t.Errorf("radios = %+v", s.Radios)
	}
}

// withStartup is newAPI for a patcc that a pretend Linux can start.
func withStartup(t *testing.T) (*api, *fakesystem.System) {
	t.Helper()
	system := fakesystem.New("linux")
	run := install.Running{
		Machine: install.Machine{GOOS: "linux", Home: t.TempDir(), User: install.User{Name: "ham", ID: "1000"}, Runner: system},
		Params:  install.Params{Exe: "/opt/ham/patcc"},
	}
	a := newAPI(t, testkit.RigOK, `{}`, func(o *service.Options) {
		o.Startup = func() install.Running { return run }
	})
	return a, system
}

func TestStartupRoutes(t *testing.T) {
	a, system := withStartup(t)
	data := a.into(200, "GET", "/api/startup", "", nil)
	want := []string{"boot_refusal", "differs", "error", "level", "note", "refusal", "runs", "set_up", "steps"}
	if got := keys(t, data); !slices.Equal(got, want) {
		t.Errorf("fields %q, want %q", got, want)
	}
	for _, want := range []string{`"level":"off"`, `"differs":[]`, `"login":{"command":"","why":""}`} {
		if !strings.Contains(data, want) {
			t.Errorf("%s lacks %s", data, want)
		}
	}

	var v service.StartupView
	a.into(200, "POST", "/api/startup", `{"level":"login"}`, &v)
	if v.Level != install.Login || v.SetUp != "page 127.0.0.1:8090" {
		t.Errorf("on: %+v", v)
	}
	a.into(200, "POST", "/api/startup", `{"level":"boot"}`, &v)
	if v.Level != install.Boot || v.Steps[install.Login].Command == "" {
		t.Errorf("at boot: %+v", v)
	}
	a.refused(409, "needs_command", "POST", "/api/startup", `{"level":"login"}`)
	a.into(200, "POST", "/api/startup", `{"level":"off"}`, &v)
	if v.Level != install.Off {
		t.Errorf("off: %+v", v)
	}

	// That the level cannot be read is an answer too, for the page to show.
	system.Fail("systemctl --user is-enabled", "Failed to connect to bus")
	a.into(200, "GET", "/api/startup", "", &v)
	if v.Level != install.Off || !strings.Contains(v.Error, "Failed to connect to bus") {
		t.Errorf("unreadable: %+v", v)
	}
}

func TestStartupWithoutASystem(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	var v service.StartupView
	a.into(200, "GET", "/api/startup", "", &v)
	if v.Refusal == "" {
		t.Errorf("view %+v", v)
	}
	a.refused(400, "invalid", "POST", "/api/startup", `{"level":"login"}`)
}

func TestStartupRefusesOtherOrigin(t *testing.T) {
	a, system := withStartup(t)
	status, body := a.send("POST", "/api/startup", `{"level":"login"}`,
		"Origin", "http://evil.example", "Sec-Fetch-Site", "cross-site")
	if status != 403 || !strings.Contains(body, `"code":"forbidden"`) {
		t.Errorf("cross-origin: %d %s", status, body)
	}
	if calls := system.Calls(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
}

// A question runs programs of the system too, and a page of another site must
// not make patcc do that.
func TestStartupNotReadForOtherSites(t *testing.T) {
	a, system := withStartup(t)
	for _, method := range []string{"GET", "HEAD"} {
		for _, site := range []string{"cross-site", "same-site"} { // the second is another port of this computer
			status, body := a.send(method, "/api/startup", "", "Sec-Fetch-Site", site)
			if status != 403 || method == "GET" && !strings.Contains(body, `"code":"forbidden"`) {
				t.Errorf("%s %s: %d %s", method, site, status, body)
			}
		}
	}
	if calls := system.Calls(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
	// The page itself, and an address typed into the browser. A program sends no
	// such header, as in TestStartupRoutes.
	for _, site := range []string{"same-origin", "none"} {
		if status, body := a.send("GET", "/api/startup", "", "Sec-Fetch-Site", site); status != 200 {
			t.Errorf("%s: %d %s", site, status, body)
		}
	}
}

func TestStartupUnknownLevel(t *testing.T) {
	a, system := withStartup(t)
	for _, body := range []string{`{"level":"never"}`, `{"level":""}`, `{}`, `{"level":1}`, `{"level":"off","now":true}`, ``} {
		a.refused(400, "invalid", "POST", "/api/startup", body)
	}
	if calls := system.Calls(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
}

// The page asks for the state every few seconds. That must run no program of
// the system.
func TestStateRunsNothing(t *testing.T) {
	a, system := withStartup(t)
	for range 10 {
		a.state()
	}
	if calls := system.Calls(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
}
