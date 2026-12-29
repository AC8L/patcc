package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
)

// nowhere is an address where no patcc answers.
const nowhere = "127.0.0.1:1"

func TestMain(m *testing.M) {
	// Whatever a test forgets, no command reaches a real patcc or a real Pat,
	// or reads the operator's files.
	os.Setenv("PATCC_ADDR", nowhere)
	os.Setenv("PATCC_PAT_ADDR", testkit.NoPat)
	os.Setenv("PATCC_CONFIG_DIR", filepath.Join(os.TempDir(), "patcc-test-no-config"))
	os.Setenv("PATCC_STATE_DIR", filepath.Join(os.TempDir(), "patcc-test-no-state"))
	for _, name := range []string{"PATCC_PAT_BIN", "PATCC_WITH_PAT", "PATCC_HAMLIB_DIR", "PATCC_FIRST_PORT",
		"PATCC_XARA_BIN", "PATCC_XARA_HF_ADDR", "PATCC_XARA_FM_ADDR", "PATCC_FIRST_MODEM_PORT"} {
		os.Unsetenv(name)
	}
	testkit.Main(m)
}

type testService struct {
	t      *testing.T
	addr   string
	hamlib testkit.Hamlib
}

// startService serves the API of a service with a stand-in Hamlib and a pretend
// Pat with this config.
func startService(t *testing.T, patConfig string) testService {
	t.Helper()
	testkit.MoreModels(t,
		"  3070  Icom                   IC-7100                 20240101.0      Stable      RIG_MODEL_IC7100",
		"  3073  Icom                   IC-7300                 20240101.0      Stable      RIG_MODEL_IC7300",
		"  1035  Yaesu                  FT-100                  20240101.0      Stable      RIG_MODEL_FT100",
		"  1024  Yaesu                  FT-1000                 20240101.0      Stable      RIG_MODEL_FT1000")
	h := testkit.NewHamlib(t, testkit.RigOK)
	_, patAddr := testkit.NewPat(t, patConfig)
	svc := testkit.Start(t, testkit.Options(t, h.Dir, patAddr))
	server := httptest.NewServer(httpapi.New(svc, "test"))
	t.Cleanup(server.Close) // before the service closes
	return testService{t: t, addr: strings.TrimPrefix(server.URL, "http://"), hamlib: h}
}

// run runs a command against the service.
func (s testService) run(args ...string) (code int, out, errOut string) {
	return run(append(args, "--addr", s.addr)...)
}

// ok runs a command that must succeed and returns what it printed.
func (s testService) ok(args ...string) string {
	s.t.Helper()
	code, out, errOut := s.run(args...)
	if code != 0 {
		s.t.Fatalf("%v: code %d, out %q, err %q", args, code, out, errOut)
	}
	return out
}

func (s testService) radios() []service.RadioView {
	s.t.Helper()
	var state struct{ Radios []service.RadioView }
	if err := json.Unmarshal([]byte(s.ok("status", "--json")), &state); err != nil {
		s.t.Fatal(err)
	}
	return state.Radios
}

func (s testService) radio(name string) service.RadioView {
	s.t.Helper()
	radios := s.radios()
	i := slices.IndexFunc(radios, func(r service.RadioView) bool { return r.Name == name })
	if i < 0 {
		s.t.Fatalf("no radio %q in %+v", name, radios)
	}
	return radios[i]
}

func (s testService) names() (names []string) {
	s.t.Helper()
	for _, r := range s.radios() {
		names = append(names, r.Name)
	}
	return names
}

// device is a plain file that stands in for a serial port.
func device(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "port")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not happen in time")
		}
	}
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q does not contain %q", text, part)
		}
	}
}

// onTerminal makes the commands take their input for a terminal.
func onTerminal(t *testing.T) {
	old := isTerminal
	isTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { isTerminal = old })
}

// answering runs a command with something typed at it.
func (s testService) answering(typed string, args ...string) (code int, out, errOut string) {
	var o, e bytes.Buffer
	code = Main(append(args, "--addr", s.addr), strings.NewReader(typed), &o, &e)
	return code, o.String(), e.String()
}

func TestServiceNotRunning(t *testing.T) {
	for _, args := range [][]string{
		{"status"},
		{"add", "A", "--model", "2057", "--port", "x"},
		{"edit", "A", "--speed", "9600"},
		{"remove", "A", "--yes"},
		{"on", "A"},
		{"off", "A"},
		{"restart", "A"},
		{"move", "A"},
		{"output", "A"},
		{"log"},
		{"pat"},
		{"pat", "start"},
		{"pat", "stop"},
		{"pat", "add", "A"},
		{"pat", "apply"},
		{"audio"},
		{"bind", "A", "--mode", "hf"},
		{"unbind", "A", "--mode", "hf", "--yes"},
		{"modem", "A"},
		{"modem", "A", "stop"},
		{"use", "hf", "A"},
	} {
		code, out, errOut := run(append(args, "--addr", nowhere)...)
		want := "patcc is not running at " + nowhere + ". Start it with: patcc http\n"
		if code != 1 || out != "" || errOut != want {
			t.Errorf("%v: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
}

func TestAddress(t *testing.T) {
	env := func(value string) func(string) string {
		return func(name string) string {
			if name == "PATCC_ADDR" {
				return value
			}
			return ""
		}
	}
	for _, c := range []struct{ flag, env, want string }{
		{"", "", "127.0.0.1:8090"},
		{"", "10.0.0.1:1", "10.0.0.1:1"},
		{"127.0.0.1:2", "10.0.0.1:1", "127.0.0.1:2"},
	} {
		if got := address(c.flag, env(c.env)); got != c.want {
			t.Errorf("address(%q, %q) = %q, want %q", c.flag, c.env, got, c.want)
		}
	}
	for addr, want := range map[string]string{
		"127.0.0.1:2": "http://127.0.0.1:2",
		":2":          "http://127.0.0.1:2",
		"[::1]:2":     "http://[::1]:2",
	} {
		if got, err := baseURL(addr); err != nil || got != want {
			t.Errorf("baseURL(%q) = %q, %v, want %q", addr, got, err, want)
		}
	}
}

func TestEnvironmentAddress(t *testing.T) {
	s := startService(t, "{}")
	t.Setenv("PATCC_ADDR", s.addr)
	if code, _, errOut := run("status"); code != 0 {
		t.Errorf("status: code %d, err %q", code, errOut)
	}
}

func TestAddStatusRemove(t *testing.T) {
	s := startService(t, `{"hamlib_rigs":{"Elsewhere":{"network":"tcp","address":"192.0.2.1:4532"}}}`)
	port := device(t)
	contains(t, s.ok("add", "QMX+", "--port", port, "--model", "2057"), "QMX+", "127.0.0.1:")

	var out string
	eventually(t, func() bool {
		out = s.ok("status")
		return strings.Contains(out, "7.074 000 MHz") && strings.Contains(out, " in Pat ")
	})
	contains(t, out, "Hamlib 9.9.9 stub in "+s.hamlib.Dir, "Pat ", "QMX+", "QRPLabs QMX", port,
		"127.0.0.1:", "ready", "Other rigs in Pat", "Elsewhere", "192.0.2.1:4532")

	code, _, errOut := s.run("remove", "QMX+")
	if code != 1 {
		t.Errorf("remove without a terminal: code %d, err %q", code, errOut)
	}
	contains(t, errOut, "confirm to remove QMX+", "not a terminal", "--yes")
	if got := s.names(); !slices.Equal(got, []string{"QMX+"}) {
		t.Errorf("radios after a refused remove: %v", got)
	}
	contains(t, s.ok("remove", "QMX+", "--yes"), "QMX+")
	if got := s.names(); len(got) != 0 {
		t.Errorf("radios after remove: %v", got)
	}
}

func TestAskingOnATerminal(t *testing.T) {
	s := startService(t, "{}")
	s.ok("add", "A", "--port", device(t), "--model", "2057")
	onTerminal(t)

	for _, typed := range []string{"", "\n", "n\n", "no thanks\n"} {
		code, _, errOut := s.answering(typed, "remove", "A")
		if code != 1 {
			t.Errorf("answer %q: code %d", typed, code)
		}
		contains(t, errOut, "Remove A? [y/N]")
		// Nothing typed at all, as with /dev/null, may be nobody to ask.
		if typed == "" {
			contains(t, errOut, "got no answer", "Give --yes to answer in advance. Nothing was changed.")
			if strings.Contains(errOut, "not a terminal") {
				t.Errorf("answer %q: %q", typed, errOut)
			}
		} else {
			contains(t, errOut, "nothing was changed")
			if strings.Contains(errOut, "--yes") {
				t.Errorf("answer %q: %q", typed, errOut)
			}
		}
	}
	if got := s.names(); !slices.Equal(got, []string{"A"}) {
		t.Fatalf("radios after refusals: %v", got)
	}
	if code, _, errOut := s.answering("y\n", "remove", "A"); code != 0 {
		t.Errorf("remove: code %d, err %q", code, errOut)
	}
	if got := s.names(); len(got) != 0 {
		t.Errorf("radios after remove: %v", got)
	}
}

// A session in Pat makes the service ask before it takes a radio away from Pat.
func TestSessionAsksFirst(t *testing.T) {
	testkitPat, patAddr := testkit.NewPat(t, "{}")
	h := testkit.NewHamlib(t, testkit.RigOK)
	svc := testkit.Start(t, testkit.Options(t, h.Dir, patAddr))
	server := httptest.NewServer(httpapi.New(svc, "test"))
	t.Cleanup(server.Close)
	s := testService{t: t, addr: strings.TrimPrefix(server.URL, "http://"), hamlib: h}
	s.ok("add", "A", "--port", device(t), "--model", "2057")
	testkitPat.SetSession(true, false)

	for _, args := range [][]string{
		{"off", "A"},
		{"restart", "A"},
		{"edit", "A", "--speed", "9600"},
		{"move", "A"},
	} {
		code, _, errOut := s.run(args...)
		if code != 1 {
			t.Errorf("%v: code %d", args, code)
		}
		contains(t, errOut, "Winlink session", "not a terminal")
	}
	if r := s.radio("A"); !r.On || r.Speed != 0 {
		t.Errorf("changed without a yes: %+v", r)
	}
	code, _, errOut := s.run("pat", "apply")
	if code != 1 {
		t.Errorf("pat apply: code %d", code)
	}
	contains(t, errOut, "Winlink session")

	onTerminal(t)
	code, _, errOut = s.answering("yes\n", "off", "A")
	if code != 0 {
		t.Errorf("off: code %d, err %q", code, errOut)
	}
	contains(t, errOut, "Winlink session", "Switch off A? [y/N]")
	if s.radio("A").On {
		t.Error("still on")
	}
	s.ok("on", "A")
	s.ok("restart", "A", "--yes")
}

func TestEdit(t *testing.T) {
	s := startService(t, "{}")
	port := device(t)
	s.ok("add", "A", "--port", port, "--model", "2057", "--speed", "19200", "--extra", "--set-conf=timeout=500", "--keying", "none")
	s.ok("edit", "A", "--speed", "9600")
	r := s.radio("A")
	if r.Speed != 9600 || r.Keying != "none" || r.Extra != "--set-conf=timeout=500" || r.Port != port || r.Model != 2057 {
		t.Errorf("an edit of the speed gave %+v", r)
	}
	// The VFO stays through an edit of something else, and "" takes it away.
	s.ok("edit", "A", "--vfo", "b")
	s.ok("edit", "A", "--speed", "9600")
	if r = s.radio("A"); r.VFO != "B" || !slices.Contains(r.Command, "--vfo") {
		t.Errorf("after --vfo b: %+v", r)
	}
	s.ok("edit", "A", "--vfo", "")
	if r = s.radio("A"); r.VFO != "" || slices.Contains(r.Command, "--vfo") {
		t.Errorf("after --vfo \"\": %+v", r)
	}
	if code, _, errOut := s.run("edit", "A", "--vfo", "C"); code != 1 || !strings.Contains(errOut, "VFO") {
		t.Errorf("--vfo C: code %d, %q", code, errOut)
	}
	tcp := testkit.FreePort(t)
	s.ok("edit", "A", "--rename", "B", "--model", "icom ic-7300", "--extra", "", "--leave-lines",
		"--keying", "rts", "--tcp-port", strconv.Itoa(tcp))
	r = s.radio("B")
	if r.Speed != 9600 || r.Keying != "rts" || r.Extra != "" || !r.LeaveLines || r.Model != 3073 || r.TCPPort != tcp {
		t.Errorf("after the second edit: %+v", r)
	}
	code, _, errOut := s.run("edit", "nope", "--speed", "1")
	if code != 1 {
		t.Errorf("edit of no radio: code %d", code)
	}
	contains(t, errOut, `there is no radio "nope"`)
}

func TestModelByText(t *testing.T) {
	s := startService(t, "{}")
	s.ok("add", "A", "--port", device(t), "--model", "qrplabs qmx")
	if got := s.radio("A").Model; got != 2057 {
		t.Errorf("model %d", got)
	}

	code, out, errOut := s.run("add", "B", "--port", device(t), "--model", "ic-7")
	if code != 1 {
		t.Errorf("ic-7: code %d, err %q", code, errOut)
	}
	contains(t, out, "3070", "IC-7100", "3073", "IC-7300", "Icom")
	contains(t, errOut, "ic-7")

	code, out, errOut = s.run("add", "B", "--port", device(t), "--model", "nosuch")
	if code != 1 || out != "" {
		t.Errorf("nosuch: code %d, out %q", code, out)
	}
	contains(t, errOut, "nosuch", "patcc models")

	// The whole name of a model is that model, though others begin with it.
	s.ok("add", "C", "--port", device(t), "--model", "Yaesu FT-100")
	if got := s.radio("C").Model; got != 1035 {
		t.Errorf("model %d", got)
	}
	if got := s.names(); !slices.Equal(got, []string{"A", "C"}) {
		t.Errorf("radios: %v", got)
	}
}

func TestTestModelNeedsNoPort(t *testing.T) {
	s := startService(t, "{}")
	s.ok("add", "D", "--model", "1")
	s.ok("add", "E", "--model", "dummy")
	code, _, errOut := s.run("add", "F", "--model", "2057")
	if code != 2 {
		t.Errorf("no port: code %d", code)
	}
	contains(t, errOut, "--port", "usage: patcc add")
}

func TestJSONOutput(t *testing.T) {
	s := startService(t, "{}")
	s.ok("add", "A", "--port", device(t), "--model", "2057")
	get := func(path string) string {
		resp, err := http.Get("http://" + s.addr + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// What changes by itself must have settled.
	eventually(t, func() bool {
		state := get("/api/state")
		return strings.Contains(state, `"state":"ready"`) && strings.Contains(state, `"pat":"in_pat"`)
	})
	out := s.ok("status", "--json")
	if want := get("/api/state"); out != want || !json.Valid([]byte(out)) {
		t.Errorf("status --json\n%s\nGET /api/state\n%s", out, want)
	}
	if out, want := s.ok("models", "--json"), get("/api/models?test=1"); out != want {
		t.Errorf("models --json %q, want %q", out, want)
	}
	var models []struct{ ID int }
	if err := json.Unmarshal([]byte(s.ok("models", "qmx", "--json")), &models); err != nil || len(models) != 1 || models[0].ID != 2057 {
		t.Errorf("models qmx --json: %v %+v", err, models)
	}
	for _, args := range [][]string{
		{"pat", "--json"}, {"ports", "--json"}, {"output", "A", "--json"}, {"log", "--json"},
		{"off", "A", "--json"}, {"on", "A", "--json"}, {"move", "A", "--json"},
	} {
		if out := s.ok(args...); !json.Valid([]byte(out)) || !strings.HasSuffix(out, "\n") {
			t.Errorf("%v: %q", args, out)
		}
	}
}

func TestOddNamesOnCommandLine(t *testing.T) {
	s := startService(t, "{}")
	for _, name := range []string{"QMX+", "TX-500 (shack)", "Радио", "100% ?#"} {
		s.ok("add", name, "--port", device(t), "--model", "2057")
		s.ok("output", name)
		s.ok("restart", name, "--yes")
		if got := s.radio(name).Name; got != name {
			t.Errorf("name %q became %q", name, got)
		}
		s.ok("pat", "add", name)
		contains(t, s.ok("log", name), name)
		s.ok("remove", name, "--yes")
	}
	// The service takes no such name, and a path cannot hold it.
	for _, name := range []string{".", ".."} {
		for _, args := range [][]string{{"remove", name, "--yes"}, {"output", name}, {"pat", "add", name}} {
			code, _, errOut := s.run(args...)
			if code != 1 {
				t.Errorf("%v: code %d", args, code)
			}
			contains(t, errOut, "there is no radio")
		}
		if code, _, errOut := s.run("add", name, "--model", "1"); code != 1 {
			t.Errorf("add %q: code %d, err %q", name, code, errOut)
		}
	}
}

func TestMoveTo(t *testing.T) {
	s := startService(t, "{}")
	s.ok("add", "QMX+", "--port", device(t), "--model", "2057")
	port := testkit.FreePort(t)
	contains(t, s.ok("move", "QMX+", "--to", strconv.Itoa(port)), "127.0.0.1:"+strconv.Itoa(port), "modem")
	contains(t, s.ok("status"), "127.0.0.1:"+strconv.Itoa(port))

	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	busy := strconv.Itoa(held.Addr().(*net.TCPAddr).Port)
	code, _, errOut := s.run("move", "QMX+", "--to", busy)
	if code != 1 {
		t.Errorf("move to a held port: code %d", code)
	}
	contains(t, errOut, "port "+busy+" is in use")
}

func TestStateWithoutFrequency(t *testing.T) {
	s := startService(t, "{}")
	s.ok("add", "A", "--port", device(t), "--model", "2057")
	s.ok("off", "A")
	out := s.ok("status")
	contains(t, out, " off ")
	if strings.Contains(out, "MHz") {
		t.Errorf("a frequency for a radio that is off: %q", out)
	}
	for hz, want := range map[int64]string{7074000: "7.074 000 MHz", 144174005: "144.174 005 MHz", 472000: "0.472 000 MHz"} {
		if got := megahertz(hz); got != want {
			t.Errorf("megahertz(%d) = %q, want %q", hz, got, want)
		}
	}
}

func TestPatCommands(t *testing.T) {
	s := startService(t, `{"hamlib_rigs":{"Elsewhere":{"network":"tcp","address":"192.0.2.1:4532"}}}`)
	s.ok("add", "A", "--port", device(t), "--model", "2057")
	eventually(t, func() bool { return s.radio("A").Pat == "in_pat" })
	out := s.ok("pat")
	contains(t, out, "Pat ", "running", "A", "in Pat", "Elsewhere", "192.0.2.1:4532")
	s.ok("pat", "add", "A")
	s.ok("pat", "apply")

	// Pat answers, so there is nothing to start, and patcc stops only its own.
	contains(t, s.ok("pat", "start"), "not started by patcc")
	code, _, errOut := s.run("pat", "stop", "--yes")
	if code != 1 {
		t.Errorf("pat stop: code %d", code)
	}
	contains(t, errOut, "patcc did not start Pat")
}

func TestUsageErrors(t *testing.T) {
	s := startService(t, "{}")
	for _, args := range [][]string{
		{"add"},
		{"add", "X", "--port", "f"},
		{"add", "X", "--model", "2057", "--speed", "fast"},
		{"add", "X", "Y", "--model", "1"},
		{"add", "", "--model", "1"},
		{"status", "--nope"},
		{"status", "extra"},
		{"edit"},
		{"remove"},
		{"on"},
		{"off"},
		{"restart"},
		{"move"},
		{"move", "X", "--to", "0"},
		{"output"},
		{"log", "X", "Y"},
		{"log", "-n", "0"},
		{"models", "a", "b"},
		{"ports", "a"},
		{"pat", "nope"},
		{"pat", "add"},
		{"pat", "start", "extra"},
		{"http", "extra"},
		{"http", "--nope"},
		{"http", "-a", "127.0.0.1"},
	} {
		code, out, errOut := s.run(args...)
		if args[0] == "http" { // it has -a of its own and takes no --addr
			code, out, errOut = run(args...)
		}
		if code != 2 || out != "" || !strings.Contains(errOut, "usage: patcc "+args[0]) {
			t.Errorf("%v: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
	code, _, errOut := run("status", "--addr", "nonsense")
	if code != 2 {
		t.Errorf("a bad address: code %d, err %q", code, errOut)
	}
}

func TestHelpFlag(t *testing.T) {
	code, out, errOut := run("add", "--help")
	if code != 0 || errOut != "" {
		t.Errorf("add --help: code %d, err %q", code, errOut)
	}
	contains(t, out, "usage: patcc add", "--leave-lines")
}

func TestServiceRefusals(t *testing.T) {
	// What is not patcc's error form is still an answer, not "not running".
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	addr := strings.TrimPrefix(other.URL, "http://")
	code, _, errOut := run("status", "--addr", addr)
	if code != 1 || strings.Contains(errOut, "not running") {
		t.Errorf("status of another program: code %d, err %q", code, errOut)
	}
	contains(t, errOut, "404", addr)

	forbidding := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"error":{"code":"forbidden","msg":"patcc does not answer to this name"}}`)
	}))
	defer forbidding.Close()
	for _, command := range []string{"status", "models"} {
		code, _, errOut = run(command, "--addr", strings.TrimPrefix(forbidding.URL, "http://"))
		if code != 1 || errOut != "patcc does not answer to this name\n" {
			t.Errorf("%s forbidden: code %d, err %q", command, code, errOut)
		}
	}
}

// An answer that is cut must not pass for a short one: what comes after the
// bound here is only space, so the rest is good JSON.
func TestOverlongAnswer(t *testing.T) {
	length, status := 0, http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		const answer = `{"pat_entries":[],"error":{"code":"x","msg":"a refusal"}}`
		io.WriteString(w, answer)
		w.Write(bytes.Repeat([]byte(" "), length-len(answer))) // fails when the reader has gone
	}))
	defer server.Close()
	addr := strings.TrimPrefix(server.URL, "http://")
	cl := newClient(addr, server.URL, answerTimeout)
	var state struct{}

	length = maxAnswer
	if data, err := cl.get("/api/state", &state); err != nil || len(data) != maxAnswer {
		t.Errorf("an answer as long as may be: %d bytes, %v", len(data), err)
	}
	length = maxAnswer + 1
	for _, status = range []int{http.StatusOK, http.StatusForbidden} {
		data, err := cl.get("/api/state", &state)
		if err == nil || data != nil {
			t.Fatalf("status %d, a byte more: %d bytes, %v", status, len(data), err)
		}
		contains(t, err.Error(), addr, "longer than any of patcc's", "is that patcc?")
	}
	if isPatcc(addr, server.URL+"/") {
		t.Error("what gives an overlong answer counts as patcc")
	}
}

func TestLogCommand(t *testing.T) {
	s := startService(t, "{}")
	s.ok("add", "A", "--port", device(t), "--model", "2057")
	s.ok("add", "B", "--port", device(t), "--model", "2057")
	s.ok("off", "A")
	s.ok("on", "A")

	lines := func(out string) []string { return strings.Split(strings.TrimSuffix(out, "\n"), "\n") }
	form := func(line string) eventlog.Event {
		t.Helper()
		if len(line) < 30 {
			t.Fatalf("not a log line: %q", line)
		}
		at, err := time.ParseInLocation("2006-01-02 15:04:05", line[:19], time.Local)
		if err != nil {
			t.Fatal(err)
		}
		radio, text, _ := strings.Cut(line[21:], " ")
		e := eventlog.Event{Time: at, Radio: radio, Text: strings.TrimLeft(text, " ")}
		if line[19:21] != "  " {
			t.Errorf("not a log line: %q", line)
		}
		return e
	}

	newest := lines(s.ok("log", "-n", "5"))
	if len(newest) != 5 {
		t.Errorf("log -n 5 printed %d lines: %q", len(newest), newest)
	}
	for _, line := range newest {
		form(line)
	}
	of := lines(s.ok("log", "A"))
	if len(of) < 3 {
		t.Errorf("log A: %q", of)
	}
	for _, line := range of {
		if e := form(line); e.Radio != "A" || eventlog.Line(e) != line {
			t.Errorf("log A printed %q", line)
		}
	}
}

func TestModelsAndPorts(t *testing.T) {
	s := startService(t, "{}")
	out := s.ok("models")
	contains(t, out, "2057", "QRPLabs", "QMX", "IC-7300")
	out = s.ok("models", "IC-73")
	if strings.Count(out, "\n") != 1 {
		t.Errorf("models IC-73: %q", out)
	}
	s.ok("ports")
}

func TestModelsWithoutService(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	t.Setenv("PATCC_HAMLIB_DIR", h.Dir)
	t.Setenv("PATCC_CONFIG_DIR", t.TempDir())
	code, out, errOut := run("models", "qmx", "--addr", nowhere)
	if code != 0 || errOut != "" {
		t.Errorf("models: code %d, err %q", code, errOut)
	}
	contains(t, out, "2057", "QRPLabs", "QMX")
	if code, out, errOut = run("models", "--json", "--addr", nowhere); code != 0 || !json.Valid([]byte(out)) {
		t.Errorf("models --json: code %d, out %q, err %q", code, out, errOut)
	}
	if code, out, errOut = run("ports", "--json", "--addr", nowhere); code != 0 || !json.Valid([]byte(out)) {
		t.Errorf("ports --json: code %d, out %q, err %q", code, out, errOut)
	}

	// The folder stored in patcc's file counts here as it does in the service.
	t.Setenv("PATCC_HAMLIB_DIR", "")
	config := t.TempDir()
	t.Setenv("PATCC_CONFIG_DIR", config)
	if err := store.Save(config, store.File{Settings: store.Settings{HamlibDir: h.Dir}}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run("models", "qmx", "--addr", nowhere)
	if code != 0 {
		t.Errorf("models with a stored folder: code %d, err %q", code, errOut)
	}
	contains(t, out, "2057")

	t.Setenv("PATCC_HAMLIB_DIR", t.TempDir())
	code, _, errOut = run("models", "--addr", nowhere)
	if code != 1 {
		t.Errorf("models without Hamlib: code %d", code)
	}
	contains(t, errOut, "Hamlib")
}

// serveToExit runs "patcc http" in this process for a case in which it must end by
// itself.
func serveToExit(t *testing.T, args ...string) (code int, errOut string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		code, _, errOut = run(append([]string{"http"}, args...)...)
	}()
	select {
	case <-done:
		return code, errOut
	case <-time.After(20 * time.Second):
		t.Fatal("patcc http did not end")
		return 0, ""
	}
}

func TestHTTPSecondInstanceFails(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	config, state := t.TempDir(), t.TempDir()
	t.Setenv("PATCC_CONFIG_DIR", config)
	t.Setenv("PATCC_STATE_DIR", state)
	t.Setenv("PATCC_HAMLIB_DIR", h.Dir)
	radio := store.Radio{Name: "D", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testkit.FreePort(t)}
	if err := store.Save(config, store.File{Radios: []store.Radio{radio}}); err != nil {
		t.Fatal(err)
	}
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	code, errOut := serveToExit(t, "-a", held.Addr().String())
	if code != 1 {
		t.Errorf("code %d, err %q", code, errOut)
	}
	contains(t, errOut, "patcc is already running at "+held.Addr().String()+", or another program uses that address")
	if runs := h.Runs(t); len(runs) != 0 {
		t.Errorf("rigctld was run: %q", runs)
	}
	if data, err := os.ReadFile(filepath.Join(state, eventlog.FileName)); err != nil || len(data) != 0 {
		t.Errorf("the log of a patcc that never started: %v %q", err, data)
	}
}

func TestHTTPDamagedFile(t *testing.T) {
	config := t.TempDir()
	t.Setenv("PATCC_CONFIG_DIR", config)
	t.Setenv("PATCC_STATE_DIR", t.TempDir())
	path := filepath.Join(config, store.FileName)
	if err := os.WriteFile(path, []byte("{half"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, errOut := serveToExit(t, "-a", "127.0.0.1:0")
	if code != 1 {
		t.Errorf("code %d", code)
	}
	contains(t, errOut, path, "damaged")
}

// program is "patcc http" running as a child of the test.
type program struct {
	t      *testing.T
	cmd    *exec.Cmd
	addr   string
	state  string
	pipes  []io.Closer
	stderr chan string // its lines
	served chan string // the address of its page, once it says so

	reap func()        // begins to wait for the program's end
	done chan struct{} // closed when it has ended
	err  error         // how it ended; read it after done
}

// startProgram is launchProgram and waits until the page is served.
func startProgram(t *testing.T, args []string, env ...string) *program {
	t.Helper()
	p := launchProgram(t, args, env...)
	select {
	case p.addr = <-p.served:
	case <-time.After(30 * time.Second):
		t.Fatal("patcc http did not say where its page is")
	}
	return p
}

// launchProgram builds patcc and starts "patcc http" with a clean environment.
// The end of the test leaves neither it nor a rigctld of its behind.
func launchProgram(t *testing.T, args []string, env ...string) *program {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "patcc")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/AC8L/patcc").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}

	firstPort := testkit.FreePort(t)
	home := t.TempDir()
	p := &program{t: t, state: t.TempDir(), stderr: make(chan string, 1000), done: make(chan struct{})}
	p.cmd = exec.Command(bin, append([]string{"http", "-a", "127.0.0.1:0"}, args...)...)
	p.cmd.Env = append([]string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + home,
		"XDG_STATE_HOME=" + home,
		"PATH=" + os.Getenv("PATH"),
		"PATCC_CONFIG_DIR=" + t.TempDir(),
		"PATCC_STATE_DIR=" + p.state,
		"PATCC_PAT_ADDR=" + testkit.NoPat,
		"PATCC_FIRST_PORT=" + strconv.Itoa(firstPort),
	}, env...)
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := p.cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.pipes = []io.Closer{stdout, stderr}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}

	served := make(chan string, 1)
	p.served = served
	go func() {
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			if _, rest, ok := strings.Cut(lines.Text(), "page at http://"); ok {
				served <- strings.TrimSuffix(rest, "/")
			}
		}
	}()
	go func() {
		lines := bufio.NewScanner(stderr)
		for lines.Scan() {
			p.stderr <- lines.Text()
		}
	}()
	p.reap = sync.OnceFunc(func() {
		go func() {
			p.err = p.cmd.Wait()
			close(p.done)
		}()
	})
	t.Cleanup(p.cleanUp)
	return p
}

// pids are the process ids that patcc has recorded as running.
func (p *program) pids() (pids []int) {
	data, err := os.ReadFile(filepath.Join(p.state, "run.json"))
	if err != nil {
		return nil
	}
	var entries []struct{ PID int }
	if err := json.Unmarshal(data, &entries); err != nil {
		p.t.Error(err)
	}
	for _, e := range entries {
		pids = append(pids, e.PID)
	}
	return pids
}

func (p *program) cleanUp() {
	p.cmd.Process.Signal(syscall.SIGTERM) // an error if it has ended
	p.reap()
	select {
	case <-p.done:
	case <-time.After(40 * time.Second):
		p.cmd.Process.Kill()
		<-p.done
	}
	for _, pid := range p.pids() {
		if strings.Contains(proc.CommandLine(pid), "rigctld") {
			p.t.Errorf("rigctld (process %d) was left behind", pid)
			if process, err := os.FindProcess(pid); err == nil {
				process.Kill()
			}
		}
	}
}

// signal sends the program a signal.
func (p *program) signal(s os.Signal) {
	p.t.Helper()
	if err := p.cmd.Process.Signal(s); err != nil {
		p.t.Fatal(err)
	}
}

// ends checks that the program exits with status 0 and its rigctld is gone.
func (p *program) ends(rigctld []int) {
	p.t.Helper()
	p.reap()
	select {
	case <-p.done:
		if p.err != nil {
			p.t.Errorf("patcc http ended with %v", p.err)
		}
	case <-time.After(40 * time.Second):
		p.t.Fatal("patcc http did not end")
	}
	for _, pid := range rigctld {
		if proc.Alive(pid) {
			p.t.Errorf("rigctld (process %d) still runs", pid)
		}
	}
}

// ready adds a Dummy radio and returns the process id of its rigctld.
func (p *program) ready() []int {
	p.t.Helper()
	s := testService{t: p.t, addr: p.addr}
	s.ok("add", "D", "--model", "1")
	eventually(p.t, func() bool { return s.radio("D").State == "ready" })
	pids := p.pids()
	if len(pids) != 1 || !proc.Alive(pids[0]) {
		p.t.Fatalf("recorded as running: %v", pids)
	}
	return pids
}

// line waits for a line of the program's error output that contains part.
func (p *program) line(part string) {
	p.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case line := <-p.stderr:
			if strings.Contains(line, part) {
				return
			}
		case <-deadline:
			p.t.Fatalf("no line with %q", part)
		}
	}
}

func TestHTTPStopsChildrenOnInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a signal cannot be sent to a child on Windows")
	}
	if _, err := exec.LookPath("rigctld"); err != nil {
		t.Skip("Hamlib is not installed")
	}
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(s.String(), func(t *testing.T) {
			p := startProgram(t, nil)
			pids := p.ready()
			p.signal(s)
			p.line("stopping")
			p.ends(pids)
		})
	}
}

// standInEnv is what a child needs to use a stand-in Hamlib.
func standInEnv(h testkit.Hamlib) []string {
	env := []string{"PATCC_HAMLIB_DIR=" + h.Dir}
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "PATCC_TESTKIT_") || strings.HasPrefix(v, "GORACE=") {
			env = append(env, v)
		}
	}
	return env
}

// A rigctld that does not answer takes seconds to stop. Further signals in that
// time change nothing.
func TestHTTPIgnoresFurtherSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a signal cannot be sent to a child on Windows")
	}
	h := testkit.NewHamlib(t, testkit.RigSilent)
	p := startProgram(t, nil, standInEnv(h)...)
	testService{t: t, addr: p.addr}.ok("add", "D", "--model", "1")
	// Once it has been asked something it is up.
	eventually(t, func() bool { return len(p.pids()) == 1 && len(h.Commands(t)) > 0 })
	pids := p.pids()

	p.signal(os.Interrupt)
	p.line("stopping")
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt} {
		p.signal(s)
		time.Sleep(50 * time.Millisecond)
	}
	p.ends(pids)
}

// Ctrl-C in a shell also ends what patcc's output is piped to. Writing to the
// broken pipe must not end patcc before it has stopped its programs.
func TestHTTPStopsChildrenWhenItsOutputIsGone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a signal cannot be sent to a child on Windows")
	}
	h := testkit.NewHamlib(t, testkit.RigOK)
	p := startProgram(t, nil, standInEnv(h)...)
	pids := p.ready()
	for _, pipe := range p.pipes {
		pipe.Close()
	}
	p.signal(os.Interrupt)
	p.ends(pids)
}

// refusedSecond runs a second "patcc http" beside p, with another free address
// and these changes to its environment. It must end without doing anything, and
// leave the first as it was.
func refusedSecond(p *program, h testkit.Hamlib, pids []int, want string, env ...string) {
	t := p.t
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	second := exec.CommandContext(ctx, p.cmd.Path, "http", "-a", "127.0.0.1:0")
	second.Env = append(slices.Clone(p.cmd.Env), env...)
	second.Cancel = func() error { return second.Process.Signal(syscall.SIGTERM) }
	var out, errOut bytes.Buffer
	second.Stdout, second.Stderr = &out, &errOut
	err := second.Run()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || ctx.Err() != nil {
		t.Errorf("the second patcc http ended with %v", err)
	}
	if errOut.String() != want+"\n" || out.Len() != 0 {
		t.Errorf("out %q, err %q, want only %q", out.String(), errOut.String(), want)
	}
	if runs := h.Runs(t); len(runs) != 1 {
		t.Errorf("rigctld was run again: %q", runs)
	}
	if got := p.pids(); !slices.Equal(got, pids) || !proc.Alive(pids[0]) {
		t.Errorf("the first one's rigctld: recorded %v, want %v alive", got, pids)
	}
	if got := (testService{t: t, addr: p.addr}).radio("D"); got.Name != "D" {
		t.Errorf("the first one answers %+v", got)
	}
}

// configDir is the config folder of the program.
func (p *program) configDir() string {
	for _, v := range p.cmd.Env {
		if dir, ok := strings.CutPrefix(v, "PATCC_CONFIG_DIR="); ok {
			return dir
		}
	}
	p.t.Fatal("no config folder")
	return ""
}

// A second patcc on the same state folder would stop the first one's rigctld as
// left over, and one on the same config folder would overwrite its radios. It
// does not run, whatever address it is given.
func TestHTTPOnePerFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a signal cannot be sent to a child on Windows")
	}
	h := testkit.NewHamlib(t, testkit.RigOK)
	p := startProgram(t, nil, standInEnv(h)...)
	pids := p.ready()

	t.Run("state folder", func(t *testing.T) {
		p.t = t
		refusedSecond(p, h, pids, "patcc is already running with the state folder "+p.state,
			"PATCC_CONFIG_DIR="+t.TempDir())
	})
	t.Run("config folder", func(t *testing.T) {
		p.t = t
		state := t.TempDir()
		refusedSecond(p, h, pids, "patcc is already running with the config folder "+p.configDir(),
			"PATCC_STATE_DIR="+state)
		if _, err := os.Stat(filepath.Join(state, eventlog.FileName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a log in the second one's state folder: %v", err)
		}
	})
	p.t = t
	p.signal(os.Interrupt)
	p.ends(pids)
}

// On macOS the two folders are one by default.
func TestHTTPWithOneFolderForBoth(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a signal cannot be sent to a child on Windows")
	}
	h := testkit.NewHamlib(t, testkit.RigOK)
	dir := t.TempDir()
	p := startProgram(t, nil, append(standInEnv(h), "PATCC_CONFIG_DIR="+dir, "PATCC_STATE_DIR="+dir)...)
	p.state = dir
	pids := p.ready()
	p.signal(os.Interrupt)
	p.ends(pids)
}

// Ctrl-C while patcc is still starting, here with a rigctl that hangs, is acted
// on at once.
func TestHTTPInterruptDuringStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a signal cannot be sent to a child on Windows")
	}
	h := testkit.NewHamlib(t, testkit.RigOK)
	hanging := testkit.HangRigctl(t)
	config := t.TempDir()
	radio := store.Radio{Name: "D", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testkit.FreePort(t)}
	if err := store.Save(config, store.File{Radios: []store.Radio{radio}}); err != nil {
		t.Fatal(err)
	}
	p := launchProgram(t, nil, append(standInEnv(h), "PATCC_CONFIG_DIR="+config)...)
	eventually(t, hanging)

	began := time.Now()
	p.signal(os.Interrupt)
	p.line("stopping")
	p.ends(nil)
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("ending took %v", took)
	}
	if runs := h.Runs(t); len(runs) != 0 {
		t.Errorf("rigctld was run: %q", runs)
	}
	select {
	case addr := <-p.served:
		t.Errorf("the page was served at %s", addr)
	default:
	}
}

// Only a taken address is another patcc's.
func TestHTTPAddressThatCannotBeUsed(t *testing.T) {
	t.Setenv("PATCC_CONFIG_DIR", t.TempDir())
	t.Setenv("PATCC_STATE_DIR", t.TempDir())
	// An address of no machine, and a port out of range. Neither is connected to.
	for _, addr := range []string{"192.0.2.1:45990", "127.0.0.1:70000"} {
		code, errOut := serveToExit(t, "-a", addr)
		if code != 1 || strings.Contains(errOut, "already running") {
			t.Errorf("%s: code %d, err %q", addr, code, errOut)
		}
		contains(t, errOut, "listen tcp")
	}
}

// Under nohup the hangup is ignored, and stays so.
func TestStopSignals(t *testing.T) {
	ignoring := func(ignored ...os.Signal) func(os.Signal) bool {
		return func(s os.Signal) bool { return slices.Contains(ignored, s) }
	}
	plain := []os.Signal{os.Interrupt, syscall.SIGTERM}
	withHangup := plain
	if runtime.GOOS != "windows" {
		withHangup = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
	}
	if got := stopSignals(ignoring()); !slices.Equal(got, withHangup) {
		t.Errorf("nothing ignored: %v, want %v", got, withHangup)
	}
	if got := stopSignals(ignoring(syscall.SIGHUP)); !slices.Equal(got, plain) {
		t.Errorf("hangup ignored: %v, want %v", got, plain)
	}
}

// From outside loopback, anyone can work the radios, and patcc says so.
func TestHTTPWarnsWhenOpen(t *testing.T) {
	for addr, open := range map[string]bool{
		"127.0.0.1:1": false,
		"[::1]:1":     false,
		"0.0.0.0:1":   true,
		"192.0.2.1:1": true,
		"[::]:1":      true,
	} {
		a, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := openWarning(a) != ""; got != open {
			t.Errorf("%s: warning %v, want %v", addr, got, open)
		}
	}
	contains(t, openWarning(&net.TCPAddr{}), "no password", "key radios")
}

// "patcc stop" ends a running "patcc http" as an interrupt does: its rigctld is
// stopped and it exits with status 0. Before that the log says how to start it
// again, with the program, its arguments and its PATCC_ variables.
func TestStopCommand(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	p := startProgram(t, []string{"--with-pat"}, standInEnv(h)...)
	pids := p.ready()
	s := testService{t: t, addr: p.addr}

	code, _, errOut := s.run("stop")
	if code != exitFailed {
		t.Errorf("stop without --yes and without a terminal: code %d", code)
	}
	contains(t, errOut, "confirm to stop patcc", "--yes")
	if !proc.Alive(pids[0]) {
		t.Fatal("rigctld stopped without a confirmation")
	}

	out := s.ok("stop", "--yes")
	// patcc names its program with links followed, which on Windows also
	// writes out a folder's short name (RUNNER~1) in full.
	exe, err := filepath.EvalSymlinks(p.cmd.Path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"PATCC_STATE_DIR=" + p.state, "PATCC_HAMLIB_DIR=" + h.Dir, exe, " http -a 127.0.0.1:0 --with-pat"}
	contains(t, out, append([]string{"patcc is stopping", "To start it again:"}, want...)...)
	p.ends(pids)
	// launchd relies on this: it starts patcc again only when it ends with
	// another status, also after "start with the computer" was switched off.
	if code := p.cmd.ProcessState.ExitCode(); code != 0 {
		t.Errorf("patcc http ended with status %d", code)
	}

	log, err := os.ReadFile(filepath.Join(p.state, "patcc.log"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(log)) {
		if strings.Contains(line, "to start it again: ") {
			contains(t, line, append([]string{"stopped by the operator"}, want...)...)
			return
		}
	}
	t.Errorf("the log does not say how to start patcc again:\n%s", log)
}

func TestStartCommand(t *testing.T) {
	environ := []string{"PATH=/bin", "PATCC_ADDR=127.0.0.1:8090", "PATCC_PAT_BIN=/my programs/pat", "PATCC_EMPTY=", "HOME=/home/me"}
	args := []string{"http", "--with-pat", "-a", "it's:1"}
	for _, c := range []struct{ goos, exe, want string }{
		{"linux", "/usr/local/bin/patcc", `PATCC_ADDR=127.0.0.1:8090 PATCC_PAT_BIN='/my programs/pat' /usr/local/bin/patcc http --with-pat -a 'it'\''s:1'`},
		{"darwin", "/Users/me/my bin/patcc", `PATCC_ADDR=127.0.0.1:8090 PATCC_PAT_BIN='/my programs/pat' '/Users/me/my bin/patcc' http --with-pat -a 'it'\''s:1'`},
		{"windows", `C:\Program Files\patcc\patcc.exe`, `"C:\Program Files\patcc\patcc.exe" http --with-pat -a it's:1 (with these variables set: PATCC_ADDR=127.0.0.1:8090, PATCC_PAT_BIN=/my programs/pat)`},
	} {
		if got := startCommand(c.goos, c.exe, args, environ); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.goos, got, c.want)
		}
	}
	if got := startCommand("linux", "/bin/patcc", []string{"http"}, []string{"PATH=/bin"}); got != "/bin/patcc http" {
		t.Errorf("without variables: %s", got)
	}
}

// The mount is gone when patcc has stopped, so the line names the AppImage.
func TestStartCommandFromAppImage(t *testing.T) {
	for _, c := range []struct {
		name, dir, words string
		gone             bool
	}{
		{name: "mounted", dir: ".mount_patccAAAAAA", words: " http"},
		{name: "unpacked", dir: "appimage_extracted_1", words: " --appimage-extract-and-run http"},
		{name: "deleted before the start", dir: ".mount_patccAAAAAA", words: " http", gone: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := answering(t, "linux")
			file := m.exe + ".AppImage"
			m.inAppImage(t, file, c.dir)
			if c.gone {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}
			addr := serveHere(t)
			code, out, errOut := run("stop", "--yes", "--addr", addr)
			if want := "\n  " + file + c.words + " -a " + addr + "\n"; code != 0 || !strings.HasSuffix(out, want) {
				t.Errorf("code %d, err %q, out %q, want at its end %q", code, errOut, out, want)
			}
		})
	}
}

// The page of an unpacked AppImage switches off what was set up before, and
// nothing on.
func TestUnpackedAppImageOnThePage(t *testing.T) {
	m := answering(t, "linux")
	if code, _, errOut := run("install", "--no-start"); code != 0 {
		t.Fatal(errOut)
	}
	m.inAppImage(t, m.exe+".AppImage", "appimage_extracted_1")
	addr := serveHere(t)
	if v := startupView(t, addr, ""); v.Refusal != saysUnpacked || v.Level != install.Login {
		t.Errorf("%+v", v)
	}
	unit := m.unit(t)
	resp, err := http.Post("http://"+addr+"/api/startup", "application/json", strings.NewReader(`{"level":"login"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK || !strings.Contains(string(body), saysUnpacked) || m.unit(t) != unit {
		t.Errorf("on: %s: %s", resp.Status, body)
	}
	if v := startupView(t, addr, install.Off); v.Level != install.Off {
		t.Errorf("off: %+v", v)
	}
}

// A variable given with --env counts as one that patcc was started with, and the
// line to start it again names it as that, once.
func TestHTTPEnvOption(t *testing.T) {
	first := "PATCC_FIRST_PORT=" + strconv.Itoa(testkit.FreePort(t))
	p := startProgram(t, []string{"--env", first}, standInEnv(testkit.NewHamlib(t, testkit.RigOK))...)
	s := testService{t: t, addr: p.addr}

	resp, err := http.Get("http://" + p.addr + "/api/settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var settings struct{ Env map[string]string }
	if err := json.NewDecoder(resp.Body).Decode(&settings); err != nil {
		t.Fatal(err)
	}
	if got := "PATCC_FIRST_PORT=" + settings.Env["PATCC_FIRST_PORT"]; got != first {
		t.Errorf("settings show %q, want %q", got, first)
	}

	out := s.ok("stop", "--yes")
	if strings.Count(out, "PATCC_FIRST_PORT=") != 1 || !strings.Contains(out, first) || strings.Contains(out, "--env") {
		t.Errorf("the start command does not name %q once: %q", first, out)
	}
	p.ends(nil)
}

func TestHTTPEnvUsage(t *testing.T) {
	t.Setenv("PATCC_CONFIG_DIR", t.TempDir())
	t.Setenv("PATCC_STATE_DIR", t.TempDir())
	home := os.Getenv("HOME")
	for _, v := range []string{"HOME=/x", "PATCC_X"} {
		code, errOut := serveToExit(t, "-a", "127.0.0.1:0", "--env", v)
		if code != exitUsage {
			t.Errorf("--env %s: code %d, err %q", v, code, errOut)
		}
		contains(t, errOut, "PATCC_NAME=VALUE", "usage: patcc http")
	}
	if os.Getenv("HOME") != home {
		t.Error("a refused variable was set")
	}
}
