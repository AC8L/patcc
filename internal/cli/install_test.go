package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/fakesystem"
	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/testkit"
)

// No test may reach the real runner or registry: it would change this machine's
// services. None may depend on this machine's users either, or start a patcc that
// goes on after the test.
func init() {
	newRunner = func() install.Runner { panic("a test asked for the real runner") }
	newPageRunner = func() install.Runner { panic("a test asked for the page's real runner") }
	loginEntries = func() install.LoginEntries { panic("a test asked for the real registry") }
	lookupUser = func(string) (*user.User, error) { panic("a test looked up a real user") }
	currentUser = func() (*user.User, error) { panic("a test asked for the real user") }
	isRoot = func() bool { panic("a test asked whether it is root") }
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
// temporary folder, patcc's state folder and where the running program is, all
// in folders of the test. Its one user is ham.
type loginMachine struct {
	home, temp, state, exe string
	runner                 *recorder
	system                 *fakesystem.System // its registry, and with answering its commands too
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
	m := &loginMachine{home: folder(), temp: folder(), state: folder(), runner: &recorder{},
		system: fakesystem.New(system)}
	m.exe = filepath.Join(folder(), "patcc")
	if err := os.WriteFile(m.exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	oldRunner, oldPageRunner, oldGOOS, oldExe := newRunner, newPageRunner, goos, executable
	oldHome, oldTemp, oldEnviron := homeDir, passingFolders, environ
	oldEntries, oldLookup, oldCurrent, oldRoot := loginEntries, lookupUser, currentUser, isRoot
	t.Cleanup(func() {
		newRunner, newPageRunner, goos, executable = oldRunner, oldPageRunner, oldGOOS, oldExe
		homeDir, passingFolders, environ = oldHome, oldTemp, oldEnviron
		loginEntries, lookupUser, currentUser, isRoot = oldEntries, oldLookup, oldCurrent, oldRoot
	})
	ham := &user.User{Username: "ham", Uid: hamID, Gid: "1000", HomeDir: m.home}
	loginEntries = func() install.LoginEntries { return m.system }
	currentUser = func() (*user.User, error) { return ham, nil }
	lookupUser = func(name string) (*user.User, error) {
		if name != ham.Username {
			return nil, user.UnknownUserError(name)
		}
		return ham, nil
	}
	isRoot = func() bool { return false }
	newRunner = func() install.Runner { return m.runner }
	goos = system
	executable = func() (string, error) { return m.exe, nil }
	homeDir = func() (string, error) { return m.home, nil }
	passingFolders = func() []string { return []string{m.temp} }
	environ = func() []string { return environment }
	t.Setenv("PATH", "/opt/ham/bin:/usr/bin")
	// Without it the log would be this machine's own.
	t.Setenv("PATCC_STATE_DIR", m.state)
	// Of this machine too, and running looks at them.
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	return m
}

const hamID = "1000"

// answering is pretend with a system that does what its commands say.
func answering(t *testing.T, system string, environment ...string) *loginMachine {
	t.Helper()
	if system == "linux" {
		needsSlashes(t)
	}
	m := pretend(t, system, environment...)
	newRunner = func() install.Runner { return m.system }
	newPageRunner = newRunner
	return m
}

// level is what the pretend system has set up.
func (m *loginMachine) level(t *testing.T) install.Status {
	t.Helper()
	status, err := install.Machine{GOOS: goos, Home: m.home, User: install.User{Name: "ham", ID: hamID},
		Runner: m.system, Entries: m.system}.Read()
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// has checks the level that the pretend system has.
func (m *loginMachine) has(t *testing.T, want install.Level) {
	t.Helper()
	if got := m.level(t); got.Level != want {
		t.Errorf("the level is %q, want %q", got.Level, want)
	}
}

// startLog makes patcc.log, as a patcc that ran before did.
func (m *loginMachine) startLog(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(m.state, eventlog.FileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (m *loginMachine) log(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.state, eventlog.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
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

// nothingDone checks that no file was written, no command run and no entry made.
func (m *loginMachine) nothingDone(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(m.home)
	if err != nil {
		t.Fatal(err)
	}
	calls := append(m.system.Calls(), m.runner.calls...)
	if len(entries) != 0 || len(calls) != 0 {
		t.Errorf("something was done: %d entries in home, calls %q", len(entries), calls)
	}
	if entry, _, _ := m.system.Entry(hamID); entry != "" {
		t.Errorf("something was done: the entry %q", entry)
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
	for _, option := range []string{"", "--no-start", "--boot=false"} {
		m := answering(t, "windows")
		args := []string{"install", "--with-pat"}
		if option != "" {
			args = append(args, option)
		}
		c, out, errOut := run(args...)
		if c != 0 || errOut != "" ||
			!strings.Contains(out, "patcc starts when you log in next. To start it now: patcc http\n") {
			t.Errorf("%q: code %d, out %q, err %q", option, c, out, errOut)
		}
		entry, on, _ := m.system.Entry(hamID)
		if want := `"` + m.exe + `" http --no-window --with-pat`; !on || !strings.HasPrefix(entry, `"`) ||
			runtime.GOOS != "windows" && entry != want {
			t.Errorf("%q: entry %q, want %q", option, entry, want)
		}
		m.has(t, install.Login)

		if c, out, errOut := run("uninstall"); c != 0 || errOut != "" || !strings.Contains(out, "removed ") {
			t.Errorf("uninstall: code %d, out %q, err %q", c, out, errOut)
		}
		m.nothingDone(t)
	}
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
		{"install", "--env", "PATCC_FIRST_PORT"}, {"install", "--env", "HOME=/x"}, {"install", "--user", ""},
		{"install", "--show", "--boot"}, {"install", "--show", "--user", "ham"}, {"install", "--show", "extra"},
		{"install", "--show=false"},
		{"install", "--no-stop"}, {"uninstall", "--no-start"}, {"uninstall", "--user", ""},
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

func TestInstallNoStart(t *testing.T) {
	for _, c := range []struct {
		system string
		option string
		want   install.Level
		says   string
	}{
		{"linux", "", install.Login, ""},
		{"linux", "--boot", install.Boot, ""},
		{"darwin", "", install.Login, ""},
		{"darwin", "--boot", install.Login, "Not offered on macOS"},
		{"darwin", "--boot=false", install.Login, ""},
		{"windows", "--boot", install.Login, "Not offered on Windows"},
	} {
		m := answering(t, c.system)
		args := []string{"install", "--no-start", "-a", "127.0.0.1:9000", "--with-pat"}
		if c.option != "" {
			args = append(args, c.option)
		}
		code, out, errOut := run(args...)
		if code != 0 || errOut != "" || !strings.Contains(out, "wrote ") || !strings.Contains(out, c.says) {
			t.Errorf("%s %s: code %d, out %q, err %q", c.system, c.option, code, out, errOut)
		}
		if c.says == "" && strings.Contains(out, "Not offered") {
			t.Errorf("%s %s: out %q", c.system, c.option, out)
		}
		m.has(t, c.want)
		if p := m.level(t).SetUp; p == nil || p.Addr != "127.0.0.1:9000" || !p.WithPat || p.Exe != m.exe {
			t.Errorf("%s: set up %+v", c.system, p)
		}
		if m.system.Started() != 0 || m.system.Stopped() != 0 {
			t.Errorf("%s %s: calls %q", c.system, c.option, m.system.Calls())
		}
	}
}

// Without --no-start, --boot on macOS installs as without it and says why.
func TestInstallBootNotOffered(t *testing.T) {
	m := answering(t, "darwin")
	c, out, errOut := run("install", "--boot")
	if c != 0 || errOut != "" || !strings.Contains(out, "Not offered on macOS") || strings.Contains(out, "for Linux") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	if m.system.Started() != 1 {
		t.Errorf("calls %q", m.system.Calls())
	}
	m.has(t, install.Login)
}

// What the system does not let patcc do is said with the command for it, and is
// no success: the level that was asked for is not reached.
func TestInstallLingerRefused(t *testing.T) {
	m := answering(t, "linux")
	m.system.Fail("loginctl --no-ask-password", "Interactive authentication required.\n")
	c, out, errOut := run("install", "--no-start", "--boot")
	if c != 1 || !strings.Contains(out, "wrote ") ||
		!strings.Contains(errOut, "sudo "+m.exe+" install --boot --user ham") ||
		!strings.Contains(errOut, "Interactive authentication required.") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	m.has(t, install.Login)
}

func TestInstallRefusals(t *testing.T) {
	for _, system := range []string{"linux", "darwin", "windows"} {
		for _, option := range []string{"--with-pat", "--no-start"} {
			m := answering(t, system)
			c, out, errOut := run("install", option, "--env", "PATCC_PAT_BIN=se\x01cret")
			if c != 1 || !strings.Contains(errOut, "PATCC_PAT_BIN") || strings.Contains(out+errOut, "cret") {
				t.Errorf("%s %s: code %d, out %q, err %q", system, option, c, out, errOut)
			}
			m.nothingDone(t)

			m = answering(t, system)
			m.temp = filepath.Dir(m.exe)
			c, out, errOut = run("install", option)
			if c != 1 || out != "" || !strings.Contains(errOut, "lasting place") {
				t.Errorf("%s %s: code %d, out %q, err %q", system, option, c, out, errOut)
			}
			m.nothingDone(t)
		}
	}
}

func TestInstallEnv(t *testing.T) {
	for _, option := range []string{"--no-start", "--with-pat"} { // with and without the start
		m := answering(t, "linux", "PATCC_PAT_ADDR=http://secret.example:1", "PATCC_FIRST_PORT=4700")
		c, out, errOut := run("install", option, "--env", "PATCC_PAT_ADDR=http://old.example:2",
			"--env", "PATCC_PAT_ADDR=http://secret.example:2", "--env", "PATH=/srv/secret/bin",
			"--env", "PATCC_ADDR=127.0.0.1:9000")
		if c != 0 || errOut != "" {
			t.Fatalf("code %d, err %q", c, errOut)
		}
		for _, want := range []string{`Environment="PATCC_PAT_ADDR=http://secret.example:2"`,
			`Environment="PATH=/srv/secret/bin"`, ` http -a 127.0.0.1:9000`} {
			if !strings.Contains(m.unit(t), want) {
				t.Errorf("the unit lacks %s:\n%s", want, m.unit(t))
			}
		}
		if strings.Contains(m.unit(t), "old.example") {
			t.Errorf("the last one does not count:\n%s", m.unit(t))
		}
		if strings.Contains(out, "secret") || strings.Contains(out, "4700") {
			t.Errorf("a value is shown: %q", out)
		}
		if !strings.Contains(out, "variables set here: PATCC_FIRST_PORT.") {
			t.Errorf("out %q", out)
		}
	}
}

// A usage error is no place for a value either.
func TestInstallEnvUsage(t *testing.T) {
	for _, v := range []string{"secret", "TOKEN=secret", "PATCC_ADDR=secret", "PATCC_ADDR=127.0.0.1:secret"} {
		m := pretend(t, "linux")
		c, out, errOut := run("install", "--env", v)
		if c != 2 || out != "" || strings.Contains(errOut, "secret") {
			t.Errorf("%q: code %d, out %q, err %q", v, c, out, errOut)
		}
		m.nothingDone(t)
	}
}

func TestInstallEnvPathWindows(t *testing.T) {
	answering(t, "windows")
	c, out, _ := run("install", "--env", `PATH=C:\secret`)
	if c != 0 || !strings.Contains(out, "PATH") || strings.Contains(out, "secret") {
		t.Errorf("code %d, out %q", c, out)
	}
}

func TestInstallBootFalse(t *testing.T) {
	for _, noStart := range []bool{true, false} {
		args := []string{"install", "--boot=false"}
		started := 1
		if noStart {
			args, started = append(args, "--no-start"), 0
		}
		m := answering(t, "linux")
		m.system.SetLinger(true)
		if c, out, errOut := run(args...); c != 0 || errOut != "" ||
			!strings.Contains(out, "ran: loginctl disable-linger ham\n") {
			t.Errorf("%q: code %d, out %q, err %q", args, c, out, errOut)
		}
		m.has(t, install.Login)
		if m.system.Started() != started {
			t.Errorf("%q: started %d times", args, m.system.Started())
		}

		m = answering(t, "linux")
		m.system.SetLinger(true)
		m.system.Fail("loginctl disable-linger", "Access denied\n")
		if c, _, errOut := run(args...); c != 1 || !strings.Contains(errOut, "Access denied") ||
			!strings.Contains(errOut, "sudo loginctl disable-linger ham") {
			t.Errorf("%q refused: code %d, err %q", args, c, errOut)
		}
		m.has(t, install.Boot)
	}
	// Without the option lingering stays as it is.
	for _, option := range []string{"--no-start", "--with-pat"} {
		m := answering(t, "linux")
		m.system.SetLinger(true)
		if c, _, errOut := run("install", option); c != 0 {
			t.Errorf("%s: code %d, err %q", option, c, errOut)
		}
		m.has(t, install.Boot)
	}
}

func TestInstallUserNeedsRoot(t *testing.T) {
	m := answering(t, "linux")
	c, out, errOut := run("install", "--user", "ham", "--boot")
	if c != 1 || out != "" || !strings.Contains(errOut, "sudo "+install.ShellWord(m.exe)+" install --boot --user ham\n") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	m.nothingDone(t)
}

// Where an administrator can do nothing for another user, that is said at once,
// and no command that would be refused as well.
func TestUserLeadsNowhere(t *testing.T) {
	for _, c := range []struct {
		system string
		args   []string
		want   []string
	}{
		{"darwin", []string{"install"}, []string{"another user", "Not offered on macOS"}},
		{"darwin", []string{"install", "--boot", "--no-start"}, []string{"another user", "Not offered on macOS"}},
		{"darwin", []string{"uninstall"}, []string{"another user", "Not offered on macOS"}},
		{"linux", []string{"uninstall"}, []string{"lingering", "patcc uninstall"}},
		{"linux", []string{"uninstall", "--no-stop"}, []string{"lingering", "patcc uninstall"}},
	} {
		for _, root := range []bool{false, true} {
			m := answering(t, c.system)
			isRoot = func() bool { return root }
			code, out, errOut := run(append(c.args, "--user", "ham")...)
			if code != 1 || out != "" || strings.Contains(errOut, "sudo") {
				t.Errorf("%s %q, root %v: code %d, out %q, err %q", c.system, c.args, root, code, out, errOut)
			}
			for _, want := range c.want {
				if !strings.Contains(errOut, want) {
					t.Errorf("%s %q: err %q lacks %q", c.system, c.args, errOut, want)
				}
			}
			m.nothingDone(t)
		}
	}
}

// Under sudo these would set up, or show, the start of a patcc of root's, and
// look like a success.
func TestNotAsRoot(t *testing.T) {
	for _, system := range []string{"linux", "darwin"} {
		for _, args := range [][]string{
			{"install", "--no-start"}, {"install", "--no-start", "--boot"}, {"install", "--boot=false"},
			{"install", "--show"}, {"uninstall", "--no-stop"},
		} {
			m := answering(t, system)
			isRoot = func() bool { return true }
			m.startLog(t)
			c, out, errOut := run(args...)
			if c != 1 || out != "" || !strings.Contains(errOut, "without sudo") {
				t.Errorf("%s %q: code %d, out %q, err %q", system, args, c, out, errOut)
			}
			m.nothingDone(t)
			if got := m.log(t); got != "" {
				t.Errorf("%s %q: the log is %q", system, args, got)
			}
		}
	}
}

// Without the options for the next start alone, root gets what it always did.
func TestPlainInstallAsRoot(t *testing.T) {
	for _, system := range []string{"linux", "darwin"} {
		m := answering(t, system)
		isRoot = func() bool { return true }
		if c, _, errOut := run("install", "--boot"); c != 0 || errOut != "" {
			t.Errorf("%s: code %d, err %q", system, c, errOut)
		}
		if m.system.Started() != 1 {
			t.Errorf("%s: calls %q", system, m.system.Calls())
		}
		if c, _, errOut := run("uninstall"); c != 0 || errOut != "" {
			t.Errorf("%s: uninstall: code %d, err %q", system, c, errOut)
		}
		if m.system.Stopped() != 1 {
			t.Errorf("%s: calls %q", system, m.system.Calls())
		}
	}
}

// Root turns lingering on for a user who has set patcc up, and nothing else.
func TestInstallBootForUser(t *testing.T) {
	m := answering(t, "linux")
	if c, _, errOut := run("install", "--no-start"); c != 0 {
		t.Fatalf("code %d, err %q", c, errOut)
	}
	isRoot = func() bool { return true }
	before := len(m.system.Calls())
	c, _, errOut := run("install", "--boot", "--user", "ham")
	if c != 0 || errOut != "" {
		t.Errorf("code %d, err %q", c, errOut)
	}
	if calls := m.system.Calls()[before:]; !slices.Equal(calls, []string{"loginctl enable-linger ham"}) {
		t.Errorf("calls %q", calls)
	}
	m.has(t, install.Boot)
}

func TestInstallUserLinuxOnlyBoot(t *testing.T) {
	for _, args := range [][]string{
		{}, {"--boot=false"}, {"--boot", "--no-start"}, {"--boot", "--with-pat"}, {"--boot", "-a", ":9000"},
		{"--boot", "--env", "PATCC_FIRST_PORT=1"},
	} {
		m := answering(t, "linux")
		isRoot = func() bool { return true }
		c, out, errOut := run(append([]string{"install", "--user", "ham"}, args...)...)
		if c != 2 || out != "" || !strings.Contains(errOut, "--boot alone") {
			t.Errorf("%q: code %d, out %q, err %q", args, c, out, errOut)
		}
		m.nothingDone(t)
	}
}

// An administrator reaches the user that is named, and nobody else.
func TestUserOption(t *testing.T) {
	m := answering(t, "windows")
	currentUser = func() (*user.User, error) { return &user.User{Username: "admin", Uid: "500"}, nil }
	m.startLog(t)
	c, out, errOut := run("install", "--user", "ham")
	if c != 0 || errOut != "" || !strings.Contains(out, "patcc starts when ham logs in next.") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	m.has(t, install.Login)
	if entry, _, _ := m.system.Entry("500"); entry != "" {
		t.Errorf("the administrator's entry: %q", entry)
	}
	if c, _, errOut := run("uninstall", "--user", "ham"); c != 0 {
		t.Errorf("uninstall: code %d, err %q", c, errOut)
	}
	m.nothingDone(t)
	if got := m.log(t); got != "" {
		t.Errorf("an administrator's command wrote to the log: %q", got)
	}
}

func TestUnknownUser(t *testing.T) {
	for _, c := range []struct {
		system string
		args   []string
	}{
		{"linux", []string{"install", "--boot", "--user", "nobody"}},
		{"windows", []string{"install", "--user", "nobody"}}, {"windows", []string{"uninstall", "--user", "nobody"}},
	} {
		args := c.args
		m := answering(t, c.system)
		isRoot = func() bool { return true }
		c, out, errOut := run(args...)
		if c != 1 || out != "" || !strings.Contains(errOut, "nobody") {
			t.Errorf("%q: code %d, out %q, err %q", args, c, out, errOut)
		}
		m.nothingDone(t)
	}
}

// loginctl without a name acts for whoever calls it.
func TestUserWithoutName(t *testing.T) {
	for _, args := range [][]string{{"install", "--no-start"}, {"install", "--boot=false"}, {"install", "--show"},
		{"uninstall", "--no-stop"}, {"install", "--boot", "--user", "ham"}} {
		m := answering(t, "linux")
		currentUser = func() (*user.User, error) { return &user.User{Uid: hamID, HomeDir: m.home}, nil }
		lookupUser = func(string) (*user.User, error) { return currentUser() }
		isRoot = func() bool { return slices.Contains(args, "--user") }
		c, out, errOut := run(args...)
		if c != 1 || out != "" || !strings.Contains(errOut, "name") {
			t.Errorf("%q: code %d, out %q, err %q", args, c, out, errOut)
		}
		m.nothingDone(t)
	}
}

func TestInstallShow(t *testing.T) {
	for _, c := range []struct {
		system  string
		options []string // of install before it, or nil
		linger  bool
		want    []string
	}{
		{"linux", nil, false, []string{"Start with the computer: off"}},
		{"linux", nil, true, []string{"Start with the computer: off", "Lingering is on"}},
		{"linux", []string{"-a", ":9000", "--with-pat", "--env", "PATCC_FIRST_PORT=4700"}, false,
			[]string{"Start with the computer: at login", "Set up: page :9000, with Pat, with PATCC_FIRST_PORT"}},
		{"linux", []string{"--boot"}, false, []string{"Start with the computer: at boot", "Set up: page 127.0.0.1:8090"}},
		{"darwin", nil, false, []string{"Start with the computer: off", "Not offered on macOS"}},
		{"darwin", []string{"--with-pat"}, false,
			[]string{"Start with the computer: at login", "Set up: page 127.0.0.1:8090, with Pat", "Not offered on macOS"}},
		{"windows", []string{"--with-pat"}, false,
			[]string{"Start with the computer: at login", "Set up: page 127.0.0.1:8090, with Pat", "Not offered on Windows"}},
	} {
		m := answering(t, c.system, "PATCC_FIRST_PORT=1")
		if c.options != nil {
			if code, _, errOut := run(append([]string{"install", "--no-start"}, c.options...)...); code != 0 {
				t.Fatalf("code %d, err %q", code, errOut)
			}
		}
		if c.linger {
			m.system.SetLinger(true)
		}
		m.startLog(t)
		status, before := m.level(t), len(m.system.Calls())
		code, out, errOut := run("install", "--show")
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if code != 0 || errOut != "" || len(lines) != len(c.want) {
			t.Fatalf("%s %q: code %d, out %q, err %q", c.system, c.options, code, out, errOut)
		}
		for i, want := range c.want {
			if !strings.HasPrefix(lines[i], want) {
				t.Errorf("%s %q: line %q, want %q", c.system, c.options, lines[i], want)
			}
		}
		for _, call := range m.system.Calls()[before:] {
			if !strings.Contains(call, "is-enabled") && !strings.Contains(call, "show-user") &&
				!strings.Contains(call, "print-disabled") {
				t.Errorf("%s: it ran %q", c.system, call)
			}
		}
		if after := m.level(t); after.Level != status.Level || m.log(t) != "" {
			t.Errorf("%s: level %q, was %q; log %q", c.system, after.Level, status.Level, m.log(t))
		}
	}
}

// Someone else's unit is started all the same, and is not patcc's to read.
func TestInstallShowUnreadable(t *testing.T) {
	m := answering(t, "linux")
	if c, _, errOut := run("install", "--no-start"); c != 0 {
		t.Fatal(errOut)
	}
	unit := filepath.Join(m.home, ".config", "systemd", "user", "patcc.service")
	if err := os.WriteFile(unit, []byte("[Service]\nExecStart=/bin/other secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, out, _ := run("install", "--show")
	if c != 0 || !strings.Contains(out, "at login\nSet up: ") || strings.Contains(out, "secret") {
		t.Errorf("code %d, out %q", c, out)
	}
}

func TestInstallShowFails(t *testing.T) {
	m := answering(t, "windows")
	m.system.FailNextEntry(errors.New("no registry today"))
	if c, out, errOut := run("install", "--show"); c != 1 || out != "" || !strings.Contains(errOut, "no registry today") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
}

func TestUninstallNoStop(t *testing.T) {
	for _, system := range []string{"linux", "darwin", "windows"} {
		m := answering(t, system)
		if c, _, errOut := run("install"); c != 0 {
			t.Fatalf("%s: code %d, err %q", system, c, errOut)
		}
		c, out, errOut := run("uninstall", "--no-stop")
		if c != 0 || errOut != "" || strings.Contains(out, "Lingering") {
			t.Errorf("%s: code %d, out %q, err %q", system, c, out, errOut)
		}
		m.has(t, install.Off)
		if m.system.Stopped() != 0 {
			t.Errorf("%s: calls %q", system, m.system.Calls())
		}
	}
	// Lingering stays on, and that is said.
	m := answering(t, "linux")
	run("install", "--no-start", "--boot")
	c, out, _ := run("uninstall", "--no-stop")
	if c != 0 || !strings.Contains(out, "Lingering is on") || !m.system.Linger() {
		t.Errorf("code %d, out %q, lingering %v", c, out, m.system.Linger())
	}
}

func TestInstallWritesLog(t *testing.T) {
	for _, c := range []struct {
		system string
		args   []string
		want   []string
	}{
		{"linux", []string{"install"}, []string{"now at login", `by "patcc install"`, "wrote ",
			"ran: systemctl --user enable --now patcc.service"}},
		{"linux", []string{"install", "--boot"}, []string{"now at boot"}},
		{"linux", []string{"install", "--no-start", "--boot"}, []string{"now at boot", "ran: systemctl --user enable patcc.service"}},
		{"linux", []string{"install", "--no-start", "--env", "PATCC_PAT_BIN=secret"}, []string{"now at login"}},
		{"linux", []string{"uninstall"}, []string{"now off", `by "patcc uninstall"`, "removed "}},
		{"linux", []string{"uninstall", "--no-stop"}, []string{"now off", "ran: systemctl --user disable patcc.service"}},
		{"darwin", []string{"install"}, []string{"now at login", "wrote ", "ran: launchctl bootstrap"}},
		{"darwin", []string{"uninstall", "--no-stop"}, []string{"now off", "removed "}},
		{"windows", []string{"install"}, []string{"now at login", "wrote the value patcc in the registry"}},
		{"windows", []string{"uninstall"}, []string{"now off", "removed the value patcc in the registry"}},
	} {
		m := answering(t, c.system)
		if c.args[0] == "uninstall" {
			run("install", "--no-start")
		}
		m.startLog(t)
		if code, _, errOut := run(c.args...); code != 0 || errOut != "" {
			t.Errorf("%s %q: code %d, err %q", c.system, c.args, code, errOut)
		}
		got := m.log(t)
		for _, want := range append(c.want, "start with the computer: now ") {
			if !strings.Contains(got, want) {
				t.Errorf("%s %q: the log lacks %q: %q", c.system, c.args, want, got)
			}
		}
		if strings.Count(got, "\n") != 1 || strings.Contains(got, "secret") {
			t.Errorf("%s %q: the log is %q", c.system, c.args, got)
		}
	}
}

// Of a command that failed only the command is in the log: what the system
// answered may be long, and may hold anything.
func TestInstallLogsWhatWasDone(t *testing.T) {
	m := answering(t, "linux")
	m.startLog(t)
	m.system.Fail("loginctl --no-ask-password", "no\n")
	run("install", "--no-start", "--boot")
	got := m.log(t)
	if !strings.Contains(got, "now at login") || !strings.HasSuffix(got, "enable-linger ham (failed)\n") {
		t.Errorf("the log is %q", got)
	}
}

func TestInstallLogsNothingUnchanged(t *testing.T) {
	for _, c := range []struct {
		system string
		args   []string
	}{
		{"darwin", []string{"uninstall"}}, {"darwin", []string{"uninstall", "--no-stop"}},
		{"linux", []string{"uninstall", "--no-stop"}}, {"windows", []string{"uninstall"}},
		{"linux", []string{"install", "--env", "PATCC_PAT_BIN=\x01"}},
	} {
		m := answering(t, c.system)
		m.startLog(t)
		run(c.args...)
		if got := m.log(t); got != "" {
			t.Errorf("%s %q: the log is %q", c.system, c.args, got)
		}
	}
}

// The log has the changes of the level, and each time that patcc is set up anew.
func TestLogOnlyAfterChange(t *testing.T) {
	m := answering(t, "linux")
	m.startLog(t)
	for _, c := range []struct {
		args  []string
		lines int // in the log, after it
	}{
		{[]string{"install", "--no-start"}, 1},
		{[]string{"install", "--no-start"}, 2},
		{[]string{"uninstall", "--no-stop"}, 3},
		{[]string{"uninstall", "--no-stop"}, 3},
	} {
		if code, _, errOut := run(c.args...); code != 0 {
			t.Fatalf("%q: code %d, err %q", c.args, code, errOut)
		}
		if got := m.log(t); strings.Count(got, "\n") != c.lines {
			t.Errorf("after %q the log wants %d lines: %q", c.args, c.lines, got)
		}
	}
	if got := m.log(t); strings.Count(got, "now off") != 1 {
		t.Errorf("the log is %q", got)
	}
}

func TestInstallMakesNoLog(t *testing.T) {
	m := answering(t, "darwin")
	missing := filepath.Join(m.state, "missing")
	for _, state := range []string{m.state, missing} {
		t.Setenv("PATCC_STATE_DIR", state)
		for _, command := range []string{"install", "uninstall"} {
			if c, _, errOut := run(command); c != 0 || errOut != "" {
				t.Errorf("%s: code %d, err %q", command, c, errOut)
			}
		}
	}
	if files, err := os.ReadDir(m.state); err != nil || len(files) != 0 {
		t.Errorf("in the state folder: %v, %v", files, err)
	}
	// Without a log, nothing is asked for its sake.
	if calls := m.system.Calls(); slices.ContainsFunc(calls, func(s string) bool { return strings.Contains(s, "print-disabled") }) {
		t.Errorf("calls %q", calls)
	}
}

// The log is that of the patcc that is set up, and is never renamed: a new file
// could then be made.
func TestInstallLogFolder(t *testing.T) {
	m := answering(t, "darwin")
	other := t.TempDir()
	log := filepath.Join(other, eventlog.FileName)
	if err := os.WriteFile(log, make([]byte, 600*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	m.startLog(t)
	if c, _, errOut := run("install", "--no-start", "--env", "PATCC_STATE_DIR="+other); c != 0 {
		t.Fatalf("code %d, err %q", c, errOut)
	}
	files, err := os.ReadDir(other)
	if err != nil || len(files) != 1 {
		t.Errorf("in the state folder: %v, %v", files, err)
	}
	if data, _ := os.ReadFile(log); !strings.Contains(string(data), "now at login") {
		t.Error("the log lacks the line")
	}
	if got := m.log(t); got != "" {
		t.Errorf("the other log is %q", got)
	}
}

// shellSplit splits a line as a shell does, for the quotes that ShellWord makes.
func shellSplit(t *testing.T, line string) []string {
	t.Helper()
	var words []string
	var word strings.Builder
	inWord, quoted := false, false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\'':
			quoted, inWord = !quoted, true
		case quoted:
			word.WriteByte(c)
		case c == '\\':
			i++
			word.WriteByte(line[i])
			inWord = true
		case c == ' ':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	if quoted {
		t.Fatalf("a quote is not closed: %s", line)
	}
	if inWord {
		words = append(words, word.String())
	}
	return words
}

// The commands that patcc tells an operator to type do what they are for.
func TestCommandFromStepRuns(t *testing.T) {
	m := answering(t, "linux")
	spaced := filepath.Join(filepath.Dir(m.exe), "my apps")
	if err := os.Mkdir(spaced, 0o755); err != nil {
		t.Fatal(err)
	}
	m.exe = filepath.Join(spaced, "patcc")
	if err := os.WriteFile(m.exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	typed := func(command string) {
		t.Helper()
		words := shellSplit(t, command)
		if words[0] != m.exe {
			t.Fatalf("%q does not start %s", words, m.exe)
		}
		if c, out, errOut := run(words[1:]...); c != 0 || errOut != "" {
			t.Fatalf("%s: code %d, out %q, err %q", command, c, out, errOut)
		}
	}
	machine, err := machine("", newRunner())
	if err != nil {
		t.Fatal(err)
	}
	p := install.Params{Exe: m.exe, WithPat: true, Addr: "127.0.0.1:9000", Path: "/opt/ham/bin:/usr/bin",
		Env: []string{"PATCC_CONFIG_DIR=/srv/it's here", "PATCC_PAT_BIN=/a b/$pat"}}

	// To boot, where the system refuses lingering.
	m.system.Fail("loginctl --no-ask-password", "Access denied\n")
	_, err = machine.Arm(p, install.Boot)
	var byHand *install.ByHand
	if !errors.As(err, &byHand) {
		t.Fatalf("Arm: %v", err)
	}
	m.has(t, install.Login)
	command, ok := strings.CutPrefix(byHand.Step.Command, "sudo ")
	if !ok {
		t.Fatalf("command %q", byHand.Step.Command)
	}
	isRoot = func() bool { return true }
	typed(command)
	m.has(t, install.Boot)
	isRoot = func() bool { return false }

	// And back to login, with the same patcc.
	typed(machine.Step(p, install.Boot, install.Login).Command)
	m.has(t, install.Login)
	if got := m.level(t).SetUp; got == nil || len(p.Differences(*got)) != 0 || got.Path != p.Path {
		t.Errorf("set up is %+v, want %+v", got, p)
	}
	if m.system.Started() != 0 || m.system.Stopped() != 0 {
		t.Errorf("calls %q", m.system.Calls())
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

// What the service is told of this patcc, and why it cannot be set up.
func TestRunningRefusals(t *testing.T) {
	const addr = "127.0.0.1:9000"
	for name, c := range map[string]struct {
		change  func(m *loginMachine)
		addr    string
		want    string // of the refusal; "" for none
		noAsker bool   // nothing can be read either
	}{
		"none": {},
		"a temporary folder": {want: "Put patcc in a lasting folder and start it from there.", change: func(m *loginMachine) {
			m.exe = filepath.Join(m.temp, "patcc")
			if err := os.WriteFile(m.exe, nil, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		"the program is gone": {want: "cannot tell where patcc is", change: func(m *loginMachine) {
			if err := os.Remove(m.exe); err != nil {
				t.Fatal(err)
			}
		}},
		"root": {want: "patcc runs with administrator rights. Start it as an ordinary user to set this.",
			change: func(*loginMachine) { isRoot = func() bool { return true } }},
		"a path that systemd refuses": {want: "Put patcc in another folder and start it from there.",
			change: func(m *loginMachine) {
				m.exe = filepath.Join(filepath.Dir(m.exe), "ham's patcc")
				if err := os.WriteFile(m.exe, nil, 0o755); err != nil {
					t.Fatal(err)
				}
			}},
		"port 0":         {want: `The address "127.0.0.1:0" has the system choose another port at each start`, addr: "127.0.0.1:0"},
		"a port by name": {want: "is not a number", addr: "127.0.0.1:http"},
		"an unknown system": {want: "on plan9", noAsker: true, change: func(*loginMachine) {
			goos = "plan9"
			isRoot = func() bool { return true } // the system goes first
		}},
		"no user": {want: "cannot tell which user you are", noAsker: true, change: func(*loginMachine) {
			currentUser = func() (*user.User, error) { return nil, errors.New("no such user") }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			m := answering(t, "linux", "PATCC_PAT_BIN=/x/pat", "PATCC_ADDR=:1", "HOME=/x")
			if c.change != nil {
				c.change(m)
			}
			if c.addr == "" {
				c.addr = addr
			}
			run := running(c.addr, true)
			if c.want == "" && run.Refusal != nil ||
				c.want != "" && (run.Refusal == nil || !strings.Contains(run.Refusal.Error(), c.want)) {
				t.Errorf("refusal %v, want %q", run.Refusal, c.want)
			}
			// That is for the command line; this is read on the page.
			if run.Refusal != nil && strings.Contains(run.Refusal.Error(), "run install") {
				t.Errorf("refusal %v", run.Refusal)
			}
			if c.noAsker != (run.Machine.GOOS == "") {
				t.Errorf("machine %+v", run.Machine)
			}
			if run.Machine.Admin || run.Machine.EndLinger {
				t.Errorf("machine %+v", run.Machine)
			}
			p := run.Params
			if p.Addr != c.addr || !p.WithPat || p.Path != "/opt/ham/bin:/usr/bin" ||
				!slices.Equal(p.Env, []string{"PATCC_PAT_BIN=/x/pat"}) {
				t.Errorf("params %+v", p)
			}
			m.nothingDone(t)
		})
	}
}

// serveHere runs "patcc http" in this process, with a stand-in Hamlib and no
// Pat, until the test ends or stops it.
func serveHere(t *testing.T) (addr string) {
	t.Helper()
	addr = "127.0.0.1:" + strconv.Itoa(testkit.FreePort(t))
	t.Setenv("PATCC_CONFIG_DIR", t.TempDir())
	t.Setenv("PATCC_HAMLIB_DIR", testkit.NewHamlib(t, testkit.RigOK).Dir)
	t.Setenv("PATCC_PAT_ADDR", testkit.NoPat)
	ended := make(chan string, 1)
	go func() {
		_, _, errOut := run("http", "-a", addr)
		ended <- errOut
	}()
	t.Cleanup(func() {
		if resp, err := http.Post("http://"+addr+"/api/stop?confirm=1", "", nil); err == nil {
			resp.Body.Close()
		}
		select {
		case <-ended:
		case <-time.After(20 * time.Second):
			t.Error("patcc http did not end")
		}
	})
	eventually(t, func() bool {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	})
	return addr
}

// startupView asks the patcc at addr for its start with the computer. With a
// level it switches to that one first.
func startupView(t *testing.T, addr string, to install.Level) (v service.StartupView) {
	t.Helper()
	url := "http://" + addr + "/api/startup"
	var resp *http.Response
	var err error
	if to == "" {
		resp, err = http.Get(url)
	} else {
		resp, err = http.Post(url, "application/json", strings.NewReader(`{"level":"`+string(to)+`"}`))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("to %q: %s: %s", to, resp.Status, body)
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// "patcc http" gives the service what it needs, and asks anew each time.
func TestHTTPServesStartup(t *testing.T) {
	m := answering(t, "linux")
	addr := serveHere(t)
	v := startupView(t, addr, install.Login)
	if v.Level != install.Login || v.SetUp != "page "+addr || m.system.Started() != 0 {
		t.Errorf("on: %+v", v)
	}
	if err := os.Remove(m.exe); err != nil {
		t.Fatal(err)
	}
	if v = startupView(t, addr, ""); v.Level != install.Login || !strings.Contains(v.Refusal, "cannot tell where patcc is") {
		t.Errorf("after the program was deleted: %+v", v)
	}
	if v = startupView(t, addr, install.Off); v.Level != install.Off {
		t.Errorf("off: %+v", v)
	}
}

const (
	saysUnpacked = "This AppImage runs unpacked, because this system cannot mount it. patcc could not be stopped " +
		"properly as a service. Install the package fuse3, or take the archive for Linux."
)

// inAppImage has the pretend patcc run from now on from an AppImage at file,
// which it makes. Its program lies in the folder dir of the temporary folder;
// .mount_ at the beginning of dir stands for a mounted one.
func (m *loginMachine) inAppImage(t *testing.T, file, dir string) {
	t.Helper()
	dir = filepath.Join(m.temp, dir)
	m.exe = filepath.Join(dir, "usr", "bin", "patcc")
	if err := os.MkdirAll(filepath.Dir(m.exe), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, m.exe} {
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	environ = func() []string { return []string{"APPIMAGE=" + file, "APPDIR=" + dir, "OWD=" + m.home} }
}

func TestInstallFromAppImage(t *testing.T) {
	for _, option := range []string{"--with-pat", "--no-start"} {
		m := answering(t, "linux")
		file := filepath.Join(m.home, "patcc-0.3.0-x86_64.AppImage")
		m.inAppImage(t, file, ".mount_patccAAAAAA")
		c, out, errOut := run("install", option, "-a", "127.0.0.1:9000")
		if c != 0 || errOut != "" {
			t.Fatalf("%s: code %d, out %q, err %q", option, c, out, errOut)
		}
		unit := m.unit(t)
		if !strings.Contains(unit, `ExecStart="`+file+`" http -a 127.0.0.1:9000`) || strings.Contains(unit, ".mount_") {
			t.Errorf("%s: the unit is\n%s", option, unit)
		}
		if strings.Contains(out, "install --boot") != (option != "--no-start") || strings.Contains(out, ".mount_") {
			t.Errorf("%s: out %q", option, out)
		}
		m.has(t, install.Login)
	}
}

// With a relative TMPDIR the runtime gives a relative APPDIR. A service starts in
// another folder, so its file holds full paths all the same.
func TestInstallFromAppImageByRelativePath(t *testing.T) {
	for _, option := range []string{"--with-pat", "--no-start"} {
		m := answering(t, "linux")
		file := filepath.Join(m.home, "patcc-0.3.0-x86_64.AppImage")
		m.inAppImage(t, file, ".mount_patccAAAAAA")
		t.Chdir(m.home)
		dir, err := filepath.Rel(m.home, filepath.Join(m.temp, ".mount_patccAAAAAA"))
		if err != nil {
			t.Fatal(err)
		}
		environ = func() []string { return []string{"APPIMAGE=" + filepath.Base(file), "APPDIR=" + dir} }
		if c, out, errOut := run("install", option); c != 0 || errOut != "" {
			t.Fatalf("%s: code %d, out %q, err %q", option, c, out, errOut)
		}
		if unit := m.unit(t); !strings.Contains(unit, `ExecStart="`+file+`" http`) || strings.Contains(unit, ".mount_") {
			t.Errorf("%s: the unit is\n%s", option, unit)
		}
		if p := running("127.0.0.1:8090", false).Params; p.Exe != file {
			t.Errorf("%s: %s runs, want %s", option, p.Exe, file)
		}
	}
}

// What counts is where the AppImage is: its mount always is in the folder for
// temporary files.
func TestAppImageInPassingPlace(t *testing.T) {
	m := answering(t, "linux")
	file := filepath.Join(m.temp, "patcc-0.3.0-x86_64.AppImage")
	m.inAppImage(t, file, ".mount_patccAAAAAA")
	c, out, errOut := run("install")
	if c != 1 || out != "" || !strings.Contains(errOut, file+" is in a temporary folder") || strings.Contains(errOut, ".mount_") {
		t.Errorf("code %d, out %q, err %q", c, out, errOut)
	}
	if err := running("127.0.0.1:8090", false).Refusal; err == nil || !strings.Contains(err.Error(), file+" is in") {
		t.Errorf("the page's refusal: %v", err)
	}
	m.nothingDone(t)
}

func TestInstallFromUnpackedAppImage(t *testing.T) {
	m := answering(t, "linux")
	m.inAppImage(t, m.exe+".AppImage", "appimage_extracted_1")
	for _, args := range [][]string{{"install"}, {"install", "--no-start"}, {"install", "--boot"}} {
		if c, out, errOut := run(args...); c != 1 || out != "" || !strings.Contains(errOut, saysUnpacked) {
			t.Errorf("%q: code %d, out %q, err %q", args, c, out, errOut)
		}
	}
	m.nothingDone(t)
}

// The AppImage may be moved or deleted while it runs, or between two commands.
func TestAppImageGone(t *testing.T) {
	m := answering(t, "linux")
	file := m.exe + ".AppImage"
	m.inAppImage(t, file, ".mount_patccAAAAAA")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	now := running("127.0.0.1:8090", false)
	c, out, errOut := run("install")
	if c != 1 || out != "" || now.Refusal == nil || now.Params.Exe != "" {
		t.Fatalf("code %d, out %q, running %+v", c, out, now)
	}
	for _, text := range []string{errOut, now.Refusal.Error()} {
		if !strings.Contains(text, "cannot tell where patcc is") || strings.Contains(text, ".mount_") {
			t.Errorf("it says %q", text)
		}
	}
	m.nothingDone(t)
}

func TestInstallBootFromAppImage(t *testing.T) {
	for _, args := range [][]string{{"install", "--boot"}, {"install", "--boot", "--no-start"}} {
		m := answering(t, "linux")
		m.inAppImage(t, m.exe+".AppImage", ".mount_patccAAAAAA")
		c, out, errOut := run(args...)
		if c != 0 || errOut != "" || strings.Contains(out, "Not offered") {
			t.Errorf("%q: code %d, out %q, err %q", args, c, out, errOut)
		}
		m.has(t, install.Boot)
		if !m.system.Linger() {
			t.Errorf("%q: calls %q", args, m.system.Calls())
		}
		c, out, errOut = run("install", "--show")
		if c != 0 || !strings.Contains(out, "Start with the computer: at boot\n") {
			t.Errorf("--show: code %d, out %q, err %q", c, out, errOut)
		}
	}

	m := answering(t, "linux")
	file := m.exe + ".AppImage"
	m.inAppImage(t, file, ".mount_patccAAAAAA")
	c, out, errOut := run("install", "--boot", "--user", "ham")
	if c != 1 || out != "" || !strings.Contains(errOut, "sudo "+install.ShellWord(file)+" install --boot --user ham\n") {
		t.Errorf("--user without root: code %d, out %q, err %q", c, out, errOut)
	}
	m.nothingDone(t)
	if c, _, errOut := run("install", "--no-start"); c != 0 {
		t.Fatalf("code %d, err %q", c, errOut)
	}
	isRoot = func() bool { return true }
	before := len(m.system.Calls())
	if c, _, errOut := run("install", "--boot", "--user", "ham"); c != 0 || errOut != "" {
		t.Errorf("--user as root: code %d, err %q", c, errOut)
	}
	if calls := m.system.Calls()[before:]; !slices.Equal(calls, []string{"loginctl enable-linger ham"}) {
		t.Errorf("calls %q", calls)
	}
	m.has(t, install.Boot)

	// One that runs unpacked stays refused.
	m = answering(t, "linux")
	m.inAppImage(t, m.exe+".AppImage", "appimage_extracted_1")
	if c, out, errOut := run("install", "--boot"); c != 1 || out != "" || !strings.Contains(errOut, saysUnpacked) {
		t.Errorf("unpacked: code %d, out %q, err %q", c, out, errOut)
	}
	m.nothingDone(t)
}

// As on a Raspberry Pi that was set up from the archive before.
func TestAppImageWithLingerOn(t *testing.T) {
	const saysLinger = "Lingering is on for your user, so patcc also starts with nobody logged in."
	m := answering(t, "linux")
	m.system.SetLinger(true)
	file := m.exe + ".AppImage"
	m.inAppImage(t, file, ".mount_patccAAAAAA")
	for _, args := range [][]string{{"install"}, {"install", "--boot"}, {"install", "--no-start"}, {"install", "--no-start", "--boot"}} {
		c, out, errOut := run(args...)
		// Only the one that is set up at login says that lingering is on.
		says := slices.Equal(args, []string{"install", "--no-start"})
		if c != 0 || errOut != "" || says && !strings.Contains(out, saysLinger+"\n") ||
			strings.Contains(out, "shown to work") {
			t.Errorf("%q: code %d, out %q, err %q", args, c, out, errOut)
		}
		m.has(t, install.Boot) // what the system really does
	}
	addr := serveHere(t)
	for _, to := range []install.Level{"", install.Boot} { // the last to set it up anew
		v := startupView(t, addr, to)
		if v.Level != install.Boot || v.BootRefusal != "" || v.Refusal != "" || v.Error != "" {
			t.Errorf("to %q: %+v", to, v)
		}
		if to != "" && len(v.Differs) != 0 {
			t.Errorf("to %q: it differs: %q", to, v.Differs)
		}
		if step := v.Steps[install.Login]; !strings.Contains(step.Command, "--boot=false") ||
			!strings.HasPrefix(step.Command, install.ShellWord(file)+" ") || strings.Contains(step.Command, ".mount_") {
			t.Errorf("to %q: the step to login: %+v", to, step)
		}
	}
	if !m.system.Linger() || slices.ContainsFunc(m.system.Calls(), func(s string) bool { return strings.Contains(s, "disable-linger") }) {
		t.Errorf("lingering was turned off: %q", m.system.Calls())
	}
}

// A newer AppImage has another name. The mount is another one at every start.
func TestAppImageDiffers(t *testing.T) {
	m := answering(t, "linux")
	folder := filepath.Dir(m.exe)
	older, newer := filepath.Join(folder, "patcc-0.3.0-x86_64.AppImage"), filepath.Join(folder, "patcc-0.4.0-x86_64.AppImage")
	m.inAppImage(t, older, ".mount_patccAAAAAA")
	if c, _, errOut := run("install", "--no-start"); c != 0 {
		t.Fatal(errOut)
	}
	setUp := m.level(t).SetUp
	m.inAppImage(t, older, ".mount_patccBBBBBB")
	if differs := setUp.Differences(running("127.0.0.1:8090", false).Params); len(differs) != 0 {
		t.Errorf("the same file in another mount: %q", differs)
	}
	m.inAppImage(t, newer, ".mount_patccCCCCCC")
	differs := setUp.Differences(running("127.0.0.1:8090", false).Params)
	if want := []string{"the program: " + older + " is set up, " + newer + " runs"}; !slices.Equal(differs, want) {
		t.Errorf("a newer one: %q, want %q", differs, want)
	}
}

// The page must not wait for ever for a program of the system.
func TestPageRunnerHasALimit(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	began := time.Now()
	_, err = limitedRunner{50 * time.Millisecond}.Run(sleep, "10")
	if err == nil || !strings.Contains(err.Error(), "no answer within 50ms") {
		t.Errorf("error %v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
	if _, err := (limitedRunner{10 * time.Second}).Run(sleep, "0"); err != nil {
		t.Error(err)
	}
}
