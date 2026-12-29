package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/install"
)

// No test may reach the real runner: it would change this machine's services.
// Nor may one start a patcc that goes on after the test.
func init() {
	newRunner = func() install.Runner { panic("a test asked for the real runner") }
	startWithoutWindow = func(string, []string, string) error { panic("a test started a patcc without a window") }
}

type recorder struct {
	calls []string
	err   error
}

func (r *recorder) Run(name string, args ...string) (string, error) {
	r.calls = append(r.calls, strings.Join(append([]string{name}, args...), " "))
	return "the output", r.err
}

// loginMachine is a pretend machine for install and uninstall: its home, its
// temporary folder and where the running program is, all in folders of the test.
type loginMachine struct {
	home, temp, exe string
	runner          *recorder
}

// pretend replaces all that install and uninstall take from the machine.
func pretend(t *testing.T, system string, environment ...string) *loginMachine {
	t.Helper()
	// Symlinks are resolved in the program's path, so resolve them here too.
	folder := func() string {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	m := &loginMachine{home: folder(), temp: folder(), runner: &recorder{}}
	m.exe = filepath.Join(folder(), "patcc")
	if err := os.WriteFile(m.exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	oldRunner, oldGOOS, oldExe := newRunner, goos, executable
	oldHome, oldTemp, oldEnviron := homeDir, passingFolders, environ
	t.Cleanup(func() {
		newRunner, goos, executable = oldRunner, oldGOOS, oldExe
		homeDir, passingFolders, environ = oldHome, oldTemp, oldEnviron
	})
	newRunner = func() install.Runner { return m.runner }
	goos = system
	executable = func() (string, error) { return m.exe, nil }
	homeDir = func() (string, error) { return m.home, nil }
	passingFolders = func() []string { return []string{m.temp} }
	environ = func() []string { return environment }
	t.Setenv("PATH", "/opt/ham/bin:/usr/bin")
	return m
}

// needsSlashes skips on Windows: its paths hold backslashes, which a pretend
// Linux refuses in the program's path.
func needsSlashes(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a systemd unit cannot hold a Windows path")
	}
}

// unit is the file that install writes on the pretend Linux.
func (m *loginMachine) unit(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.home, ".config", "systemd", "user", "patcc.service"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// nothingDone checks that no file was written and no command run.
func (m *loginMachine) nothingDone(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(m.home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 || len(m.runner.calls) != 0 {
		t.Errorf("something was done: %d entries in home, calls %q", len(entries), m.runner.calls)
	}
}

func TestInstallCommand(t *testing.T) {
	needsSlashes(t)
	m := pretend(t, "linux", "HOME=/x")
	c, out, errOut := run("install", "--with-pat", "-a", "127.0.0.1:9000")
	if c != 0 || errOut != "" {
		t.Fatalf("code %d, err %q", c, errOut)
	}
	for _, want := range []string{
		`ExecStart="` + m.exe + `" http -a 127.0.0.1:9000 --with-pat`,
		`Environment="PATH=/opt/ham/bin:/usr/bin"`,
	} {
		if !strings.Contains(m.unit(t), want) {
			t.Errorf("the unit lacks %s:\n%s", want, m.unit(t))
		}
	}
	for _, want := range []string{"wrote ", "ran: systemctl --user daemon-reload\n",
		"ran: systemctl --user enable --now patcc.service\n", "patcc install --boot"} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q: %q", want, out)
		}
	}
	if strings.Contains(out, "PATCC_") {
		t.Errorf("a warning without variables: %q", out)
	}
}

func TestInstallCommandBoot(t *testing.T) {
	needsSlashes(t)
	m := pretend(t, "linux")
	if c, _, errOut := run("install", "--boot"); c != 0 {
		t.Fatalf("code %d, err %q", c, errOut)
	}
	if !slices.ContainsFunc(m.runner.calls, func(s string) bool { return strings.HasPrefix(s, "loginctl enable-linger") }) {
		t.Errorf("calls %q", m.runner.calls)
	}
}

func TestInstallNamesTheVariables(t *testing.T) {
	needsSlashes(t)
	m := pretend(t, "linux", "PATCC_PAT_ADDR=http://secret.example:1", "HOME=/x", "PATCC_ADDR=127.0.0.1:9999")
	c, out, _ := run("install")
	if c != 0 {
		t.Fatalf("code %d", c)
	}
	var naming []string
	for line := range strings.Lines(out) {
		if strings.Contains(line, "PATCC_") {
			naming = append(naming, line)
		}
	}
	if len(naming) != 1 || !strings.Contains(naming[0], "PATCC_ADDR, PATCC_PAT_ADDR") ||
		!strings.Contains(naming[0], "will not see") || !strings.Contains(naming[0], "settings on the page") ||
		!strings.Contains(naming[0], "patcc settings") {
		t.Errorf("out %q", out)
	}
	if strings.Contains(out, "secret") || strings.Contains(out, "9999") {
		t.Errorf("a value is shown: %q", out)
	}
	if strings.Contains(m.unit(t), "9999") {
		t.Error("PATCC_ADDR reached the unit")
	}
}

func TestInstallResolvesLinks(t *testing.T) {
	needsSlashes(t)
	m := pretend(t, "linux")
	target := m.exe
	link := filepath.Join(filepath.Dir(target), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	m.exe = link
	if c, _, errOut := run("install"); c != 0 {
		t.Fatalf("code %d, err %q", c, errOut)
	}
	if strings.Contains(m.unit(t), "link") {
		t.Errorf("the link is not resolved:\n%s", m.unit(t))
	}
}

// "go run" leaves its program in the temporary folder or, the second time, in
// Go's build cache.
func TestPassingFolders(t *testing.T) {
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skipf("no cache folder here: %v", err)
	}
	t.Setenv("GOCACHE", "")
	got := passingFolders()
	for _, want := range []string{os.TempDir(), filepath.Join(cache, "go-build")} {
		if !slices.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if runtime.GOOS != "windows" && !slices.Contains(got, "/tmp") {
		t.Errorf("%q lacks /tmp", got)
	}
	t.Setenv("GOCACHE", "/elsewhere/cache")
	if got := passingFolders(); !slices.Contains(got, "/elsewhere/cache") {
		t.Errorf("%q lacks GOCACHE", got)
	}
}

func TestInstallCommandWindows(t *testing.T) {
	m := pretend(t, "windows")
	c, out, errOut := run("install")
	if c != 1 || !strings.Contains(out, "shell:startup") || !strings.Contains(errOut, "Windows") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	m.nothingDone(t)
}

func TestInstallCommandFailure(t *testing.T) {
	m := pretend(t, "darwin")
	m.runner.err = os.ErrPermission
	c, out, errOut := run("install")
	if c != 1 || !strings.Contains(out, "wrote ") || !strings.Contains(errOut, "the output") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
}

func TestInstallUsage(t *testing.T) {
	for _, args := range [][]string{
		{"install", "--nope"}, {"install", "extra"}, {"install", "-a", "nonsense"}, {"install", "--json"},
		{"uninstall", "--nope"}, {"uninstall", "extra"}, {"uninstall", "--addr", "127.0.0.1:1"},
	} {
		m := pretend(t, "linux")
		c, out, errOut := run(args...)
		if c != 2 || out != "" || !strings.Contains(errOut, "usage: patcc "+args[0]) {
			t.Errorf("%v: code %d, out %q, err %q", args, c, out, errOut)
		}
		m.nothingDone(t)
	}
}

func TestInstallPort(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:abc", "127.0.0.1:", "127.0.0.1:0", "127.0.0.1:65536", ":-1", ":http"} {
		m := pretend(t, "darwin")
		c, out, errOut := run("install", "-a", addr)
		if c != 2 || out != "" || !strings.Contains(errOut, "65535") {
			t.Errorf("%q: code %d, out %q, err %q", addr, c, out, errOut)
		}
		m.nothingDone(t)
	}
	for _, addr := range []string{"127.0.0.1:1", ":65535", "[::1]:9000"} {
		pretend(t, "darwin")
		if c, _, errOut := run("install", "-a", addr); c != 0 {
			t.Errorf("%q: code %d, err %q", addr, c, errOut)
		}
	}
}

func TestUninstallCommand(t *testing.T) {
	m := pretend(t, "darwin")
	c, out, errOut := run("uninstall")
	if c != 0 || errOut != "" || !strings.Contains(out, "nothing was installed") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	if len(m.runner.calls) != 1 || !strings.HasPrefix(m.runner.calls[0], "launchctl bootout gui/") {
		t.Errorf("calls %q", m.runner.calls)
	}
}

// noWindow is a pretend system on which patcc http --no-window would start what
// it returns. The folders are the test's, and nothing may appear in them.
func noWindow(t *testing.T, system string) (m *loginMachine, state string, started *[]string) {
	t.Helper()
	m = pretend(t, system)
	config := t.TempDir()
	state = filepath.Join(t.TempDir(), "state")
	t.Setenv("PATCC_CONFIG_DIR", config)
	t.Setenv("PATCC_STATE_DIR", state)
	started = new([]string)
	old := startWithoutWindow
	t.Cleanup(func() {
		startWithoutWindow = old
		if files, err := os.ReadDir(config); err != nil || len(files) != 0 {
			t.Errorf("in the config folder: %v, %v", files, err)
		}
	})
	startWithoutWindow = func(exe string, args []string, output string) error {
		*started = append([]string{exe, output}, args...)
		return nil
	}
	return m, state, started
}

func TestNoWindow(t *testing.T) {
	m, state, started := noWindow(t, "windows")
	// Setenv has the variable put back that --env sets in this process.
	t.Setenv("PATCC_FIRST_PORT", "")
	c, out, errOut := run("http", "--env", "PATCC_FIRST_PORT=4600", "--no-window", "-a", "127.0.0.1:0", "--with-pat")
	output := filepath.Join(state, "output.log")
	if c != 0 || errOut != "" || !strings.Contains(out, output) {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	want := []string{m.exe, output, "http", "--env", "PATCC_FIRST_PORT=4600", "-a", "127.0.0.1:0", "--with-pat"}
	if !slices.Equal(*started, want) {
		t.Errorf("started\n got %q\nwant %q", *started, want)
	}
	// The folder is made for output.log, and no lock is taken in it.
	if files, err := os.ReadDir(state); err != nil || len(files) != 0 {
		t.Errorf("in the state folder: %v, %v", files, err)
	}

	*started = nil
	other := filepath.Join(t.TempDir(), "other")
	if c, _, errOut := run("http", "--no-window=true", "--env", "PATCC_STATE_DIR="+other); c != 0 {
		t.Fatalf("code %d, err %q", c, errOut)
	}
	want = []string{m.exe, filepath.Join(other, "output.log"), "http", "--env", "PATCC_STATE_DIR=" + other}
	if !slices.Equal(*started, want) {
		t.Errorf("started\n got %q\nwant %q", *started, want)
	}
}

func TestNoWindowFails(t *testing.T) {
	noWindow(t, "windows")
	startWithoutWindow = func(string, []string, string) error { return os.ErrPermission }
	c, out, errOut := run("http", "--no-window")
	if c != 1 || out != "" || !strings.Contains(errOut, os.ErrPermission.Error()) {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
}

func TestNoWindowElsewhere(t *testing.T) {
	for _, system := range []string{"linux", "darwin"} {
		_, state, started := noWindow(t, system)
		c, out, errOut := run("http", "--no-window")
		if c != 2 || out != "" || !strings.Contains(errOut, "--no-window is for Windows") {
			t.Errorf("%s: code %d, out %q, err %q", system, c, out, errOut)
		}
		if _, err := os.Stat(state); err == nil || *started != nil {
			t.Errorf("%s: something was done: %q", system, *started)
		}
	}
}
