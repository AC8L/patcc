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
func init() {
	newRunner = func() install.Runner { panic("a test asked for the real runner") }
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

func TestInstallRefusesPassingPlace(t *testing.T) {
	for _, linked := range []bool{false, true} {
		m := pretend(t, "darwin")
		inTemp := filepath.Join(m.temp, "go-build1", "patcc")
		if err := os.MkdirAll(filepath.Dir(inTemp), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(inTemp, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if linked {
			link := m.exe + "-link"
			if err := os.Symlink(inTemp, link); err != nil {
				t.Skipf("no symlinks here: %v", err)
			}
			m.exe = link
		} else {
			m.exe = inTemp
		}
		c, out, errOut := run("install")
		if c != 1 || out != "" || !strings.Contains(errOut, "lasting place") {
			t.Errorf("linked %v: code %d, out %q, err %q", linked, c, out, errOut)
		}
		m.nothingDone(t)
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
