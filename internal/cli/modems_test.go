package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
	"github.com/AC8L/patcc/internal/xara"
)

// Devices of the list that the stand-in xara prints.
const (
	captureID  = "AppleUSBAudioEngine:QRP Labs:QMX Transceiver:2110000:3"
	playbackID = "AppleUSBAudioEngine:C-Media Electronics Inc.:USB PnP Sound Device:2112000:2,1"
)

// bound is a radio name that a path must escape and a shell must quote.
const bound = "QMX+ (my shack)"

// station is a service with a stand-in xara, a pretend Pat and one radio that
// is a rig in Pat.
type station struct {
	testService
	pat *fakepat.Server
	hf  string // where patcc listens for VARA HF
}

func newStation(t *testing.T) station {
	t.Helper()
	if _, has := xara.AudioSystem(runtime.GOOS); !has {
		t.Skip("XARA has no sound system here")
	}
	x := testkit.NewXara(t, testkit.XaraOptions{})
	h := testkit.NewHamlib(t, testkit.RigOK)
	pat, patURL := testkit.NewPat(t, `{"mycall":"N0CALL"}`)
	o := testkit.Options(t, h.Dir, patURL)
	o.LookPath = func(string) (string, error) { return x.Path, nil }
	svc := testkit.Start(t, o)
	server := httptest.NewServer(httpapi.New(svc, "test"))
	t.Cleanup(server.Close) // before the service closes
	s := station{
		testService: testService{t: t, addr: strings.TrimPrefix(server.URL, "http://"), hamlib: h},
		pat:         pat,
		hf:          o.Env("PATCC_XARA_HF_ADDR"),
	}
	s.ok("add", bound, "--model", "1")
	eventually(t, func() bool {
		r := s.radio(bound)
		return r.State == "ready" && r.Pat == "in_pat"
	})
	return s
}

// bind binds XARA to the radio for a mode.
func (s station) bind(mode string, more ...string) string {
	s.t.Helper()
	return s.ok(append([]string{"bind", bound, "--mode", mode, "--capture", captureID, "--playback", playbackID}, more...)...)
}

// bindings are those of the radio, as "patcc modem" reads them.
func (s station) bindings() (views []service.BindingView) {
	s.t.Helper()
	if err := json.Unmarshal([]byte(s.ok("modem", bound, "--json")), &views); err != nil {
		s.t.Fatal(err)
	}
	return views
}

// inSession connects as Pat does and calls W1AW.
func (s station) inSession() *fakepat.VaraClient {
	s.t.Helper()
	s.ok("use", "hf", bound)
	var pat *fakepat.VaraClient
	eventually(s.t, func() bool { // patcc listens a moment after the binding is there
		var err error
		pat, err = fakepat.DialVara(s.hf, "varahf", "N0CALL", 10*time.Second)
		return err == nil
	})
	s.t.Cleanup(pat.Close)
	if err := pat.Connect("W1AW"); err != nil {
		s.t.Fatal(err)
	}
	return pat
}

func TestAudioLists(t *testing.T) {
	s := newStation(t)
	out := s.ok("audio")
	// The ids are quoted, so that they can be copied into a command.
	contains(t, out, "--capture", "--playback", quoted(captureID), "QMX Transceiver",
		quoted(playbackID), "USB PnP Sound Device")
	if strings.Index(out, quoted(captureID)) > strings.Index(out, quoted(playbackID)) {
		t.Errorf("the capture devices do not come first: %q", out)
	}
	contains(t, s.ok("audio", "--json"), `"capture":[{"id":"`+captureID+`"`)
}

func TestBindAndStatus(t *testing.T) {
	s := newStation(t)
	before := s.ok("status")
	if strings.Contains(before, "VARA") || strings.Contains(s.ok("pat"), "VARA") {
		t.Errorf("without a binding: %q", before)
	}

	// A new binding needs both devices.
	for _, args := range [][]string{{}, {"--capture", captureID}, {"--playback", playbackID}} {
		code, out, errOut := s.run(append([]string{"bind", bound, "--mode", "hf"}, args...)...)
		if code != 2 || out != "" {
			t.Errorf("%v: code %d, out %q", args, code, out)
		}
		contains(t, errOut, "--capture and --playback", `"patcc audio"`)
	}
	if code, _, errOut := s.run("bind", "nobody", "--mode", "hf"); code != 1 || !strings.Contains(errOut, `no radio "nobody"`) {
		t.Errorf("no such radio: code %d, err %q", code, errOut)
	}
	if got := s.bindings(); len(got) != 0 {
		t.Fatalf("bindings %+v", got)
	}

	contains(t, s.bind("hf"), "added XARA for VARA HF on "+bound, "patcc use hf "+word(bound))
	out := s.ok("status")
	contains(t, out, "Pat's VARA HF:", "MODEM", "XARA", "VARA HF", bound, "QMX Transceiver",
		"USB PnP Sound Device", "idle")
	if strings.Contains(out, "Pat's VARA FM") {
		t.Errorf("an entry without a binding: %q", out)
	}
	if strings.Index(out, "Pat's VARA HF:") < strings.Index(out, "FREQUENCY") {
		t.Errorf("the lines of the modems do not come after the radios: %q", out)
	}
	contains(t, s.ok("pat"), "Pat's VARA HF:")

	// What is not given stays, and "" clears.
	contains(t, s.ok("bind", bound, "--mode", "hf", "--drive", "-7", "--registered", "--extra", "--low-cpu"), "saved")
	s.bind("fm", "--fm-width", "narrow")
	got := s.bindings()
	if len(got) != 2 || got[0].Drive != "-7" || !got[0].Registered || got[0].Extra != "--low-cpu" ||
		got[0].Capture != captureID || got[1].FMWidth != "narrow" {
		t.Fatalf("bindings %+v", got)
	}
	contains(t, s.ok("status"), "-7", "VARA FM", "Pat's VARA FM:")
	s.ok("bind", bound, "--mode", "hf", "--extra", "")
	if got := s.bindings(); got[0].Extra != "" || got[0].Drive != "-7" || !got[0].Registered {
		t.Errorf("bindings %+v", got)
	}
	s.ok("bind", bound, "--mode", "hf", "--drive", "", "--registered=false")
	if got := s.bindings(); got[0].Drive != "" || got[0].Registered {
		t.Errorf("bindings %+v", got)
	}
	if code, _, errOut := s.run("bind", bound, "--mode", "hf", "--fm-width", "wide"); code != 1 || errOut == "" {
		t.Errorf("a width for HF: code %d, err %q", code, errOut)
	}
}

// A binding that is added or removed while bind runs is said plainly, and
// nothing is sent a second time.
func TestBindChangedMeanwhile(t *testing.T) {
	for _, c := range []struct {
		bindings, method, code, want string
	}{
		{`[]`, "POST", "name_taken", "was added while"},
		{`[{"modem":"xara","mode":"varahf","radio":"A"}]`, "PUT", "not_found", "was removed while"},
	} {
		sent := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.Write([]byte(`{"radios":[{"name":"A"}],"bindings":` + c.bindings + `}`))
				return
			}
			sent++
			if r.Method != c.method {
				t.Errorf("sent with %s, want %s", r.Method, c.method)
			}
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":{"code":"` + c.code + `","msg":"refused"}}`))
		}))
		code, _, errOut := run("bind", "A", "--mode", "hf", "--capture", "c", "--playback", "p",
			"--addr", strings.TrimPrefix(server.URL, "http://"))
		server.Close()
		if code != 1 || sent != 1 {
			t.Errorf("%s: code %d, sent %d times", c.method, code, sent)
		}
		contains(t, errOut, "refused", c.want, "nothing was changed")
	}
}

func TestBindNeedsMode(t *testing.T) {
	for _, args := range [][]string{
		{"bind", "A"},
		{"bind", "A", "--mode", "varahf"},
		{"bind", "--mode", "hf"},
		{"unbind", "A"},
		{"unbind", "A", "--mode", "am"},
		{"use", "hf"},
		{"use", "am", "A"},
		{"use", "hf", ""},
		{"modem"},
		{"modem", "A", "start"},
		{"audio", "extra"},
	} {
		code, out, errOut := run(append(args, "--addr", nowhere)...)
		if code != 2 || out != "" || !strings.Contains(errOut, "usage: patcc "+args[0]) {
			t.Errorf("%v: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
}

func TestUnbindAsks(t *testing.T) {
	s := newStation(t)
	s.bind("hf")
	args := []string{"unbind", bound, "--mode", "hf"}
	code, out, errOut := s.run(args...)
	if code != 1 || out != "" {
		t.Errorf("code %d, out %q", code, out)
	}
	contains(t, errOut, "confirm to remove the binding of XARA for VARA HF", "--yes")
	if got := s.bindings(); len(got) != 1 {
		t.Fatalf("bindings %+v", got)
	}

	onTerminal(t)
	code, out, errOut = s.answering("y\n", args...)
	if code != 0 {
		t.Fatalf("code %d, err %q", code, errOut)
	}
	contains(t, errOut, "[y/N]")
	contains(t, out, "removed the binding of XARA for VARA HF of "+bound)
	if got := s.bindings(); len(got) != 0 {
		t.Errorf("bindings %+v", got)
	}
	contains(t, s.ok("modem", bound), "has no binding")
	if code, _, errOut := s.run(append(args, "--yes")...); code != 1 || !strings.Contains(errOut, "no binding") {
		t.Errorf("again: code %d, err %q", code, errOut)
	}
}

func TestModemShowsOutput(t *testing.T) {
	s := newStation(t)
	s.bind("hf")
	s.bind("fm")
	contains(t, s.ok("modem", bound), "XARA for VARA HF on "+bound+": idle", "XARA for VARA FM on "+bound+": idle")
	s.inSession()

	var out string
	eventually(t, func() bool {
		out = s.ok("modem", bound)
		return strings.Contains(out, "stub: serving")
	})
	contains(t, out, "XARA for VARA HF on "+bound+": running", "in a session with W1AW",
		"XARA's page: http://127.0.0.1:", "Command: ", "--call N0CALL", quoted(captureID), "Output:\n    stub: serving")
	contains(t, s.ok("status"), "running", "XARA on "+bound)
	if code, _, errOut := s.run("modem", "nobody"); code != 1 || !strings.Contains(errOut, `no radio "nobody"`) {
		t.Errorf("no such radio: code %d, err %q", code, errOut)
	}
}

func TestModemStop(t *testing.T) {
	s := newStation(t)
	// One binding that cannot be used is no modem that runs.
	s.bind("hf")
	contains(t, s.ok("modem", bound, "stop"), "no modem runs on "+bound)
	pat := s.inSession()

	code, _, errOut := s.run("modem", bound, "stop")
	if code != 1 {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, "in a session with W1AW", "--yes")
	select {
	case <-pat.Closed():
		t.Fatal("Pat's connection was closed without confirmation")
	default:
	}
	contains(t, s.ok("modem", bound, "stop", "--yes"), "stopped XARA for VARA HF on "+bound)
	select {
	case <-pat.Closed():
	case <-time.After(10 * time.Second):
		t.Fatal("Pat's connection was not closed")
	}
	contains(t, s.ok("modem", bound, "stop"), "no modem runs on "+bound)
}

func TestUseAndNone(t *testing.T) {
	s := newStation(t)
	s.bind("hf")
	contains(t, s.ok("use", "hf", bound), "Pat's VARA HF is set to XARA on "+bound)
	entry := func() map[string]any {
		section, _ := s.pat.Stored()["varahf"].(map[string]any)
		return section
	}
	if got := entry(); got["rig"] != bound || got["addr"] != s.hf {
		t.Errorf("Pat holds %v", got)
	}
	eventually(t, func() bool { return strings.Contains(s.ok("status"), "Pat's VARA HF: XARA on "+bound) })

	contains(t, s.ok("use", "hf", "none", "--modem", "xara"), "Pat's VARA HF is set to no radio")
	if got := entry(); got["rig"] != "" || got["addr"] != s.hf {
		t.Errorf("Pat holds %v", got)
	}
	eventually(t, func() bool {
		return strings.Contains(s.ok("status"), "Pat's VARA HF: address "+s.hf+", no rig")
	})
	for _, args := range [][]string{{"use", "fm", bound}, {"use", "hf", bound, "--modem", "ardop"}} {
		if code, _, errOut := s.run(args...); code != 1 || errOut == "" {
			t.Errorf("%v: code %d, err %q", args, code, errOut)
		}
	}
}

func TestEntryText(t *testing.T) {
	for _, c := range []struct {
		entry     service.PatEntryView
		reachable bool
		want      string
	}{
		{service.PatEntryView{Modem: "xara", Radio: "A", Addr: "x:1", Rig: "A"}, true, "XARA on A"},
		{service.PatEntryView{}, false, "unknown, as Pat is not reachable"},
		{service.PatEntryView{}, true, "no address and no rig"},
		{service.PatEntryView{Addr: "localhost:8300", Rig: "B", Owed: true}, true,
			`address localhost:8300, rig "B"; Pat not reloaded yet`},
		// Conflict holds the other sections that point at patcc's listener.
		{service.PatEntryView{Mode: "varahf", Modem: "xara", Radio: "A", Conflict: []string{"Pactor PTB"}}, true,
			"XARA on A; Pactor PTB of Pat also points at XARA's VARA HF address, so connections there are refused"},
		{service.PatEntryView{Mode: "varahf", Addr: "x:1", Modem: "xara", Conflict: []string{"Pactor PTB", "VARA FM"}}, true,
			"address x:1, no rig; Pactor PTB and VARA FM of Pat also point at XARA's VARA HF address, so connections there are refused"},
		// This entry points elsewhere.
		{service.PatEntryView{Mode: "varafm", Addr: "localhost:8300", Conflict: []string{"VARA HF"}}, true,
			"address localhost:8300, no rig; VARA HF of Pat points at XARA's VARA FM address, so connections there are refused"},
	} {
		if got := entryText(c.entry, c.reachable); got != c.want {
			t.Errorf("%+v: %q, want %q", c.entry, got, c.want)
		}
	}
}

func TestSettingsModemOptions(t *testing.T) {
	// testkit.Start wants the addresses of the listeners set, so they go after it.
	var started atomic.Bool
	s, svc := serveWith(t, func(o *service.Options) {
		with, without := o.Env, *o
		withoutEnv("PATCC_XARA_BIN", "PATCC_XARA_HF_ADDR", "PATCC_XARA_FM_ADDR", "PATCC_FIRST_MODEM_PORT")(&without)
		o.Env = func(name string) string {
			if started.Load() {
				return without.Env(name)
			}
			return with(name)
		}
	})
	started.Store(true)
	contains(t, s.ok("settings"), "The xara program", "XARA's VARA HF address", "not set (127.0.0.1:8400)",
		"XARA's VARA FM address", "not set (127.0.0.1:8500)", "First modem port", "not set (8320)")

	// No binding is there, so patcc listens at none of these.
	port := testkit.FreePort(t)
	hf, fm := "127.0.0.1:"+strconv.Itoa(port), "127.0.0.1:"+strconv.Itoa(port+2)
	out := s.ok("settings", "--xara-bin", "/opt/xara", "--xara-hf-addr", hf, "--xara-fm-addr", fm,
		"--first-modem-port", "9000")
	contains(t, out, "/opt/xara", hf, fm, "9000")
	want := store.Settings{XaraBin: "/opt/xara", XaraHFAddr: hf, XaraFMAddr: fm, FirstModemPort: 9000}
	if got := svc.Settings(); got != want {
		t.Errorf("settings %+v, want %+v", got, want)
	}
	s.ok("settings", "--first-port", "5000")
	want.FirstPort = 5000
	if got := svc.Settings(); got != want {
		t.Errorf("settings %+v, want %+v", got, want)
	}
	s.ok("settings", "--xara-bin", "", "--xara-hf-addr", "", "--xara-fm-addr", "", "--first-modem-port", "0")
	if got := svc.Settings(); got != (store.Settings{FirstPort: 5000}) {
		t.Errorf("cleared: %+v", got)
	}

	_, help, _ := run("settings", "--help")
	contains(t, help, "--xara-bin", "--xara-hf-addr", "--xara-fm-addr", "--first-modem-port")
}

func TestSettingsShowModemVariables(t *testing.T) {
	s, _ := serveWith(t, nil) // its variables hold the addresses of the listeners
	contains(t, s.ok("settings"), "from PATCC_XARA_HF_ADDR", "from PATCC_XARA_FM_ADDR", "from PATCC_FIRST_MODEM_PORT")
}

func TestHelpSaysPatHasNoXaraEntry(t *testing.T) {
	_, out, _ := run("help", "use")
	contains(t, out, "no entry named XARA", "VARA HF", "VARA FM")
}
