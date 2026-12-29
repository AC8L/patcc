package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
)

// serveWith is startService for a service with options of the test's own.
func serveWith(t *testing.T, change func(*service.Options)) (testService, *service.Service) {
	t.Helper()
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, h.Dir, testkit.NoPat)
	if change != nil {
		change(&o)
	}
	svc := testkit.Start(t, o)
	server := httptest.NewServer(httpapi.New(svc, "test"))
	t.Cleanup(server.Close)
	return testService{t: t, addr: strings.TrimPrefix(server.URL, "http://"), hamlib: h}, svc
}

// withoutEnv makes the service run without these variables, so that the
// settings they go before count.
func withoutEnv(names ...string) func(*service.Options) {
	return func(o *service.Options) {
		env := o.Env
		o.Env = func(name string) string {
			if slices.Contains(names, name) {
				return ""
			}
			return env(name)
		}
	}
}

// A variable that the service runs with goes before its setting, so the value
// in force is shown, with the variable and the setting it hides.
func TestSettingsShowVariables(t *testing.T) {
	var o service.Options
	s, _ := serveWith(t, func(p *service.Options) { o = *p })
	const from = " (from %s in the service's environment; setting: %s)"
	port := o.Env("PATCC_FIRST_PORT")
	contains(t, s.ok("settings"),
		testkit.NoPat+fmt.Sprintf(from, "PATCC_PAT_ADDR", "not set"),
		s.hamlib.Dir+fmt.Sprintf(from, "PATCC_HAMLIB_DIR", "not set"),
		port+fmt.Sprintf(from, "PATCC_FIRST_PORT", "not set"),
		"not set (the Pat patcc carries, else the pat on the PATH)", // no variable
	)
	contains(t, s.ok("settings", "--pat-addr", "localhost:45999", "--first-port", "45950"),
		testkit.NoPat+fmt.Sprintf(from, "PATCC_PAT_ADDR", "localhost:45999"),
		port+fmt.Sprintf(from, "PATCC_FIRST_PORT", "45950"),
	)
}

// What a blank setting stands for holds for a patcc that carries programs and
// for one that carries none.
func TestSettingsShowBlank(t *testing.T) {
	var out strings.Builder
	printSettings(&Env{Stdout: &out}, shownSettings{})
	contains(t, out.String(),
		"not set (the Pat patcc carries, else the pat on the PATH)",
		"not set (the Hamlib patcc carries, else wherever rigctld is found)",
	)
}

// The --with-pat option of "patcc http" goes before the setting and before the
// variable.
func TestSettingsShowWithPatOption(t *testing.T) {
	s, _ := serveWith(t, func(o *service.Options) {
		o.WithPat = true
		env := o.Env
		o.Env = func(name string) string {
			if name == "PATCC_WITH_PAT" {
				return "false"
			}
			return env(name)
		}
	})
	contains(t, s.ok("settings"), `yes (from the --with-pat option of "patcc http"; setting: no)`)
	contains(t, s.ok("settings", "--with-pat"), `yes (from the --with-pat option of "patcc http"; setting: yes)`)
}

func TestSettingsShowWithPatVariable(t *testing.T) {
	s, _ := serveWith(t, func(o *service.Options) {
		env := o.Env
		o.Env = func(name string) string {
			if name == "PATCC_WITH_PAT" {
				return "false"
			}
			return env(name)
		}
	})
	contains(t, s.ok("settings", "--with-pat"), "false (from PATCC_WITH_PAT in the service's environment; setting: yes)")
}

func TestSettings(t *testing.T) {
	s, svc := serveWith(t, withoutEnv("PATCC_FIRST_PORT"))
	contains(t, s.ok("settings"), "Pat's address", "Pat program", "Hamlib's folder", "First port", "4532", "Start Pat with patcc", "no")
	if got := svc.Settings(); got != (store.Settings{}) {
		t.Errorf("printing them changed them: %+v", got)
	}

	// Each flag changes its own setting and leaves the others as they are.
	want := store.Settings{}
	for _, c := range []struct {
		args   []string
		change func()
		shown  string
	}{
		{[]string{"--pat-addr", "localhost:45999"}, func() { want.PatAddr = "localhost:45999" }, "localhost:45999"},
		{[]string{"--pat-bin", "/opt/pat"}, func() { want.PatBin = "/opt/pat" }, "/opt/pat"},
		{[]string{"--hamlib-dir=/opt/hamlib"}, func() { want.HamlibDir = "/opt/hamlib" }, "/opt/hamlib"},
		{[]string{"--with-pat"}, func() { want.WithPat = true }, "yes"},
		{[]string{"--first-port", "45950"}, func() { want.FirstPort = 45950 }, "45950"},
		{[]string{"--with-pat=false", "--pat-bin="}, func() { want.WithPat, want.PatBin = false, "" }, "no"},
		{[]string{"--first-port", "0"}, func() { want.FirstPort = 0 }, "4532"},
	} {
		c.change()
		contains(t, s.ok(append([]string{"settings"}, c.args...)...), c.shown)
		if got := svc.Settings(); got != want {
			t.Errorf("%v: %+v, want %+v", c.args, got, want)
		}
	}

	for _, args := range [][]string{{"settings", "--json"}, {"settings", "--first-port=45960", "--json"}} {
		var got store.Settings
		if err := json.Unmarshal([]byte(s.ok(args...)), &got); err != nil || got != svc.Settings() {
			t.Errorf("%v: %+v, %v", args, got, err)
		}
	}
}

func TestSettingsRefused(t *testing.T) {
	s, svc := serveWith(t, nil)
	for _, args := range [][]string{{"--first-port", "80"}, {"--pat-addr", "ftp://x"}} {
		code, out, errOut := s.run(append([]string{"settings"}, args...)...)
		if code != 1 || out != "" || errOut == "" {
			t.Errorf("%v: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
	if got := svc.Settings(); got != (store.Settings{}) {
		t.Errorf("a refused change left %+v", got)
	}
}

// A setting that is not given is not sent: it may have been changed since it was
// read, and an older patcc refuses a setting that it does not know.
func TestSettingsSendsOnlyGivenModemSettings(t *testing.T) {
	var sent map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			sent = nil
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				t.Error(err)
			}
		}
		w.Write([]byte(`{"xara_bin":"/x","xara_hf_addr":"h:1","xara_fm_addr":"f:3","first_modem_port":9000}`))
	}))
	t.Cleanup(server.Close)
	modems := []string{"xara_bin", "xara_hf_addr", "xara_fm_addr", "first_modem_port"}
	for _, c := range []struct {
		args        []string
		name, value string // the one setting of the modems that is sent
	}{
		{[]string{"--first-port", "5000"}, "", ""},
		{[]string{"--xara-bin", ""}, "xara_bin", `""`},
		{[]string{"--xara-hf-addr", "h:5"}, "xara_hf_addr", `"h:5"`},
		{[]string{"--xara-fm-addr", ""}, "xara_fm_addr", `""`},
		{[]string{"--first-modem-port", "0"}, "first_modem_port", `0`},
	} {
		sent = nil
		args := append([]string{"settings", "--addr", strings.TrimPrefix(server.URL, "http://")}, c.args...)
		if code, _, errOut := run(args...); code != 0 || sent == nil {
			t.Fatalf("%v: code %d, err %q, sent %v", c.args, code, errOut, sent)
		}
		for _, name := range modems {
			want := ""
			if name == c.name {
				want = c.value
			}
			if got := string(sent[name]); got != want {
				t.Errorf("%v: %s is sent as %q, want %q", c.args, name, got, want)
			}
		}
	}
}

func TestHamlibRescan(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	s, _ := serveWith(t, func(o *service.Options) {
		env := o.Env
		o.Env = func(name string) string {
			if name == "PATCC_HAMLIB_DIR" { // the setting is to count
				return ""
			}
			return env(name)
		}
	})
	code, out, errOut := s.run("hamlib", "rescan")
	if code != 1 || out != "" || !strings.Contains(errOut, "Hamlib cannot be used") {
		t.Errorf("without Hamlib: code %d, out %q, err %q", code, out, errOut)
	}
	s.ok("settings", "--hamlib-dir", s.hamlib.Dir)
	contains(t, s.ok("hamlib", "rescan"), "using Hamlib 9.9.9 stub in "+s.hamlib.Dir)
	contains(t, s.ok("hamlib", "rescan", "--json"), `"version":"9.9.9"`, `"build":"stub"`)
	s.ok("settings", "--hamlib-dir", missing)
	if code, _, errOut := s.run("hamlib", "rescan"); code != 1 || !strings.Contains(errOut, missing) {
		t.Errorf("a folder without Hamlib: code %d, err %q", code, errOut)
	}
}

func TestSettingsCommandLines(t *testing.T) {
	for _, args := range [][]string{{"settings"}, {"settings", "--with-pat"}, {"hamlib", "rescan"}} {
		code, out, errOut := run(append(args, "--addr", nowhere)...)
		if code != 1 || out != "" || !strings.Contains(errOut, "patcc is not running at "+nowhere) {
			t.Errorf("%v: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{
		{"settings", "extra"}, {"settings", "--first-port", "x"}, {"settings", "--with-pat=perhaps"},
		{"hamlib"}, {"hamlib", "nope"}, {"hamlib", "rescan", "extra"},
	} {
		code, out, errOut := run(append(args, "--addr", nowhere)...)
		if code != 2 || out != "" || !strings.Contains(errOut, "usage: patcc "+args[0]) {
			t.Errorf("%v: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
	_, help, _ := run("help")
	contains(t, help, "\n  settings ", "\n  hamlib ")
	_, help, _ = run("settings", "--help")
	contains(t, help, "--pat-addr", "--pat-bin", "--hamlib-dir", "--first-port", "--with-pat",
		"blank is the Pat that patcc carries, else the pat on the PATH",
		"blank is the Hamlib that patcc carries, else wherever rigctld is found")
	_, help, _ = run("help", "hamlib")
	contains(t, help, "patcc hamlib rescan")
}
