package install

import (
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/fakesystem"
)

// fakeRunner records what would have run. fail holds the output of the commands
// that are to fail, by their start.
type fakeRunner struct {
	calls []string
	fail  map[string]string
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	call := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, call)
	for prefix, out := range f.fail {
		if strings.HasPrefix(call, prefix) {
			return out, errors.New("exit status 1")
		}
	}
	return "", nil
}

// stubUser makes the user's number and name the same on every machine.
func stubUser(t *testing.T) {
	t.Helper()
	uid, name := userID, userName
	userID = func() int { return 501 }
	userName = func() string { return "ham" }
	t.Cleanup(func() { userID, userName = uid, name })
}

const awkward = `/opt/my apps/a "b" 100%&<c`

// plistStrings reads the whole document and returns what its <key> and <string>
// elements hold, in order.
func plistStrings(t *testing.T, s string) []string {
	t.Helper()
	var all []string
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		token, err := d.Token()
		if err == io.EOF {
			return all
		}
		if err != nil {
			t.Fatalf("not well-formed XML: %v\n%s", err, s)
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "key", "string", "integer":
			var text string
			if err := d.DecodeElement(&text, &start); err != nil {
				t.Fatal(err)
			}
			all = append(all, text)
		case "true", "false":
			all = append(all, start.Name.Local)
		}
	}
}

func TestPlist(t *testing.T) {
	s := Plist(Params{Exe: "/opt/patcc", WithPat: true, Path: "/opt/homebrew/bin:/usr/bin", Home: "/home/ham"})
	for _, want := range []string{
		"<string>io.github.ac8l.patcc</string>", "<string>/opt/patcc</string>", "<string>http</string>",
		"<string>--with-pat</string>", "<key>PATH</key>", "<string>/opt/homebrew/bin:/usr/bin</string>",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("plist has no %s:\n%s", want, s)
		}
	}
	log := filepath.Join("/home/ham", "Library", "Logs", "patcc.log")
	want := []string{
		"Label", "io.github.ac8l.patcc",
		"ProgramArguments", "/opt/patcc", "http", "--with-pat",
		"RunAtLoad", "true",
		"KeepAlive", "SuccessfulExit", "false",
		"ExitTimeOut", "45",
		"EnvironmentVariables", "PATH", "/opt/homebrew/bin:/usr/bin",
		"StandardOutPath", log,
		"StandardErrorPath", log,
	}
	if got := plistStrings(t, s); !slices.Equal(got, want) {
		t.Errorf("plist holds %q, want %q", got, want)
	}
	if !strings.Contains(s, "<integer>45</integer>") {
		t.Errorf("ExitTimeOut is not an integer:\n%s", s)
	}
}

func TestPlistAddress(t *testing.T) {
	got := plistStrings(t, Plist(Params{Exe: "/opt/patcc", Addr: "127.0.0.1:9000", WithPat: true}))
	want := []string{"ProgramArguments", "/opt/patcc", "http", "-a", "127.0.0.1:9000", "--with-pat", "RunAtLoad"}
	i := slices.Index(got, "ProgramArguments")
	if i < 0 || len(got) < i+len(want) || !slices.Equal(got[i:i+len(want)], want) {
		t.Errorf("plist holds %q", got)
	}
}

func TestPlistEscapes(t *testing.T) {
	s := Plist(Params{Exe: awkward + "/patcc", Path: awkward + ":/usr/bin"})
	got := plistStrings(t, s)
	for _, want := range []string{awkward + "/patcc", awkward + ":/usr/bin"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q does not come back from the plist: %q", want, got)
		}
	}
	if strings.Contains(s, "&<") || !strings.Contains(s, "&amp;&lt;c") {
		t.Errorf("not escaped:\n%s", s)
	}
}

// hasLines checks that each of want is a whole line of s.
func hasLines(t *testing.T, s string, want ...string) {
	t.Helper()
	lines := strings.Split(s, "\n")
	for _, w := range want {
		if !slices.Contains(lines, w) {
			t.Errorf("no line %s in:\n%s", w, s)
		}
	}
}

func TestUnit(t *testing.T) {
	s := Unit(Params{Exe: "/opt/patcc", Path: "/usr/local/bin:/usr/bin"})
	hasLines(t, s,
		"[Service]", `ExecStart="/opt/patcc" http`, "Restart=on-failure", "RestartSec=5",
		"KillMode=process", "TimeoutStopSec=45", `Environment="PATH=/usr/local/bin:/usr/bin"`,
		"[Install]", "WantedBy=default.target")
}

func TestUnitArguments(t *testing.T) {
	s := Unit(Params{Exe: "/opt/patcc", Addr: "127.0.0.1:9000", WithPat: true})
	hasLines(t, s, `ExecStart="/opt/patcc" http -a 127.0.0.1:9000 --with-pat`)
	if strings.Contains(s, "Environment=") {
		t.Errorf("an empty PATH is set:\n%s", s)
	}
}

func TestUnitQuotes(t *testing.T) {
	s := Unit(Params{Exe: "/opt/my apps/100%&<c/patcc", Path: awkward + `\d:/usr/bin`})
	hasLines(t, s,
		`ExecStart="/opt/my apps/100%%&<c/patcc" http`,
		`Environment="PATH=/opt/my apps/a \"b\" 100%%&<c\\d:/usr/bin"`)
}

// A $ in ExecStart is taken for a variable unless the line begins with ":".
func TestUnitDollar(t *testing.T) {
	s := Unit(Params{Exe: "/opt/a$b/patcc", Path: "/opt/a$b"})
	hasLines(t, s, `ExecStart=:"/opt/a$b/patcc" http`, `Environment="PATH=/opt/a$b"`)
}

// A line break in a value must not start a new line of the unit.
func TestUnitLineBreak(t *testing.T) {
	s := Unit(Params{Exe: "/opt/patcc", Path: "/a\nExecStartPre=/bin/false"})
	hasLines(t, s, `Environment="PATH=/a\nExecStartPre=/bin/false"`)
}

var params = Params{Exe: "/opt/patcc", Path: "/usr/bin"}

func plistPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", "io.github.ac8l.patcc.plist")
}

func unitPath(home string) string {
	return filepath.Join(home, ".config", "systemd", "user", "patcc.service")
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInstallDarwin(t *testing.T) {
	stubUser(t)
	home, r := t.TempDir(), &fakeRunner{}
	messages, err := Install("darwin", params, home, r, false)
	if err != nil {
		t.Fatal(err)
	}
	file := plistPath(home)
	p := params
	p.Home = home
	if got := read(t, file); got != Plist(p) {
		t.Errorf("plist:\n%s", got)
	}
	equal(t, "calls", r.calls, []string{"launchctl bootstrap gui/501 " + file})
	equal(t, "messages", messages, []string{"wrote " + file, "ran: launchctl bootstrap gui/501 " + file})
	if info, err := os.Stat(filepath.Join(home, "Library", "Logs")); err != nil || !info.IsDir() {
		t.Errorf("no folder for the log: %v", err)
	}
}

func TestInstallTwiceReplaces(t *testing.T) {
	stubUser(t)
	home := t.TempDir()
	if _, err := Install("darwin", params, home, &fakeRunner{}, false); err != nil {
		t.Fatal(err)
	}
	// The agent may not be loaded: that bootout fails is no error.
	r := &fakeRunner{fail: map[string]string{
		"launchctl bootout": "No such process", "launchctl print": "Could not find service"}}
	p := params
	p.WithPat = true
	messages, err := Install("darwin", p, home, r, false)
	if err != nil {
		t.Fatal(err)
	}
	file := plistPath(home)
	equal(t, "calls", r.calls, []string{
		"launchctl bootout gui/501/io.github.ac8l.patcc",
		"launchctl print gui/501/io.github.ac8l.patcc",
		"launchctl bootstrap gui/501 " + file,
	})
	if len(messages) != 4 || !strings.HasPrefix(messages[0], "ran: launchctl bootout") ||
		!strings.Contains(messages[0], "No such process") ||
		!strings.HasPrefix(messages[1], "ran: launchctl print") || messages[2] != "wrote "+file {
		t.Errorf("messages: %q", messages)
	}
	if !strings.Contains(read(t, file), "--with-pat") {
		t.Error("the plist was not replaced")
	}
}

func TestInstallCommandFails(t *testing.T) {
	stubUser(t)
	for _, c := range []struct{ goos, command string }{
		{"darwin", "launchctl bootstrap"},
		{"linux", "systemctl --user daemon-reload"},
		{"linux", "systemctl --user enable"},
		{"linux", "loginctl"},
	} {
		r := &fakeRunner{fail: map[string]string{c.command: "Failed to connect to bus\n"}}
		messages, err := Install(c.goos, params, t.TempDir(), r, true)
		if err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") ||
			!strings.Contains(err.Error(), c.command) {
			t.Errorf("%s: err %v", c.command, err)
		}
		if last := r.calls[len(r.calls)-1]; !strings.HasPrefix(last, c.command) {
			t.Errorf("%s: went on to %s", c.command, last)
		}
		if len(messages) == 0 || !strings.Contains(messages[len(messages)-1], c.command) {
			t.Errorf("%s: messages %q", c.command, messages)
		}
	}
}

func TestInstallLinuxBoot(t *testing.T) {
	stubUser(t)
	home, r := t.TempDir(), &fakeRunner{}
	messages, err := Install("linux", params, home, r, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, unitPath(home)); got != Unit(params) {
		t.Errorf("unit:\n%s", got)
	}
	commands := []string{
		"systemctl --user daemon-reload",
		"systemctl --user enable --now patcc.service",
		"loginctl enable-linger ham",
	}
	equal(t, "calls", r.calls, commands)
	equal(t, "messages", messages, []string{"wrote " + unitPath(home),
		"ran: " + commands[0], "ran: " + commands[1], "ran: " + commands[2]})
}

func TestInstallLinuxNoBootSaysHow(t *testing.T) {
	stubUser(t)
	r := &fakeRunner{}
	messages, err := Install("linux", params, t.TempDir(), r, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(messages, "\n"), "patcc install --boot") {
		t.Errorf("messages: %q", messages)
	}
	for _, call := range r.calls {
		if strings.HasPrefix(call, "loginctl") {
			t.Errorf("ran %s", call)
		}
	}
}

func TestInstallLinuxAppImage(t *testing.T) {
	stubUser(t)
	p := params
	p.AppImage = true
	for _, boot := range []bool{false, true} {
		r := &fakeRunner{}
		messages, err := Install("linux", p, t.TempDir(), r, boot)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(messages, "\n")
		if strings.Contains(all, "install --boot") || !strings.Contains(all, "patcc starts when you log in.") ||
			strings.Contains(all, "Not offered for an AppImage") != boot {
			t.Errorf("boot %v: messages %q", boot, messages)
		}
		equal(t, "calls", r.calls, []string{"systemctl --user daemon-reload", "systemctl --user enable --now patcc.service"})
	}
}

// "enable --now" leaves a running service as it is.
func TestInstallLinuxAgainSaysRestart(t *testing.T) {
	stubUser(t)
	home := t.TempDir()
	const restart = "systemctl --user restart patcc.service"
	first, err := Install("linux", params, home, &fakeRunner{}, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Install("linux", params, home, &fakeRunner{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(first, "\n"), restart) || !strings.Contains(strings.Join(second, "\n"), restart) {
		t.Errorf("first %q\nsecond %q", first, second)
	}
}

// empty says whether nothing was made under the folder.
func empty(t *testing.T, folder string) bool {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries) == 0
}

// Windows is set up through Machine alone.
func TestOtherSystems(t *testing.T) {
	home, r := t.TempDir(), &fakeRunner{}
	for _, goos := range []string{"plan9", "windows"} {
		if messages, err := Install(goos, params, home, r, false); err == nil || len(messages) != 0 {
			t.Errorf("install on %s: %q, %v", goos, messages, err)
		}
		if messages, err := Uninstall(goos, home, r); err == nil || len(messages) != 0 {
			t.Errorf("uninstall on %s: %q, %v", goos, messages, err)
		}
	}
	if !empty(t, home) || len(r.calls) != 0 {
		t.Errorf("something was done: calls %q", r.calls)
	}
}

func TestInstallDarwinBoot(t *testing.T) {
	stubUser(t)
	messages, err := Install("darwin", params, t.TempDir(), &fakeRunner{}, true)
	if err != nil || !slices.Contains(messages, Machine{GOOS: "darwin"}.BootRefusal()) {
		t.Errorf("messages %q, %v", messages, err)
	}
}

func TestUninstallRemovesFile(t *testing.T) {
	stubUser(t)
	for _, c := range []struct {
		goos  string
		file  func(string) string
		calls []string
	}{
		{"darwin", plistPath, []string{"launchctl bootout gui/501/io.github.ac8l.patcc"}},
		{"linux", unitPath, []string{"systemctl --user disable --now patcc.service", "systemctl --user daemon-reload"}},
	} {
		home := t.TempDir()
		if _, err := Install(c.goos, params, home, &fakeRunner{}, false); err != nil {
			t.Fatal(err)
		}
		file := c.file(home)
		r := &fakeRunner{}
		messages, err := Uninstall(c.goos, home, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the file is still there: %v", c.goos, err)
		}
		equal(t, c.goos+" calls", r.calls, c.calls)
		want := []string{"ran: " + c.calls[0], "removed " + file}
		for _, call := range c.calls[1:] {
			want = append(want, "ran: "+call)
		}
		if c.goos == "linux" {
			want = append(want, lingering)
		}
		equal(t, c.goos+" messages", messages, want)

		// Again, with nothing there and every command failing.
		r = &fakeRunner{fail: map[string]string{"launchctl": "No such process", "systemctl": "not loaded"}}
		messages, err = Uninstall(c.goos, home, r)
		if err != nil {
			t.Errorf("%s: a second uninstall: %v", c.goos, err)
		}
		equal(t, c.goos+" calls again", r.calls, c.calls)
		if !strings.Contains(strings.Join(messages, "\n"), "nothing was installed") {
			t.Errorf("%s: messages %q", c.goos, messages)
		}
		if c.goos == "linux" && messages[len(messages)-1] != lingering {
			t.Errorf("messages do not end with lingering: %q", messages)
		}
	}
}

const lingering = "If patcc was installed with --boot, lingering is still on for your user. " +
	"If nothing else needs it: loginctl disable-linger"

// installed is a home folder with patcc installed, and the service file there.
func installed(t *testing.T, goos string, file func(string) string) (home, content string) {
	t.Helper()
	home = t.TempDir()
	if _, err := Install(goos, params, home, &fakeRunner{}, false); err != nil {
		t.Fatal(err)
	}
	return home, read(t, file(home))
}

func TestUninstallLinuxDisableFails(t *testing.T) {
	stubUser(t)
	home, content := installed(t, "linux", unitPath)
	r := &fakeRunner{fail: map[string]string{"systemctl --user disable": "Failed to connect to bus\n"}}
	messages, err := Uninstall("linux", home, r)
	if err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Errorf("err %v", err)
	}
	if read(t, unitPath(home)) != content {
		t.Error("the unit changed")
	}
	equal(t, "calls", r.calls, []string{"systemctl --user disable --now patcc.service"})
	equal(t, "messages", messages, []string{"ran: systemctl --user disable --now patcc.service (failed)", lingering})
}

func TestUninstallLinuxReloadFails(t *testing.T) {
	stubUser(t)
	home, _ := installed(t, "linux", unitPath)
	r := &fakeRunner{fail: map[string]string{"systemctl --user daemon-reload": "Failed to reload\n"}}
	messages, err := Uninstall("linux", home, r)
	if err == nil || !strings.Contains(err.Error(), "Failed to reload") {
		t.Errorf("err %v", err)
	}
	if len(messages) == 0 || messages[len(messages)-1] != lingering {
		t.Errorf("messages %q", messages)
	}
}

// loaded is a launchd that fails to boot the agent out and still has it.
func loaded() *fakeRunner {
	return &fakeRunner{fail: map[string]string{"launchctl bootout": "Operation now in progress\n"}}
}

var stillLoadedCalls = []string{
	"launchctl bootout gui/501/io.github.ac8l.patcc",
	"launchctl print gui/501/io.github.ac8l.patcc",
}

func TestUninstallDarwinStillLoaded(t *testing.T) {
	stubUser(t)
	home, content := installed(t, "darwin", plistPath)
	r := loaded()
	_, err := Uninstall("darwin", home, r)
	if err == nil || !strings.Contains(err.Error(), "Operation now in progress") {
		t.Errorf("err %v", err)
	}
	if read(t, plistPath(home)) != content {
		t.Error("the plist changed")
	}
	equal(t, "calls", r.calls, stillLoadedCalls)
}

func TestUninstallDarwinNotLoaded(t *testing.T) {
	stubUser(t)
	home, _ := installed(t, "darwin", plistPath)
	r := &fakeRunner{fail: map[string]string{
		"launchctl bootout": "No such process", "launchctl print": "Could not find service"}}
	if _, err := Uninstall("darwin", home, r); err != nil {
		t.Errorf("err %v", err)
	}
	if _, err := os.Stat(plistPath(home)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the plist is still there: %v", err)
	}
	equal(t, "calls", r.calls, stillLoadedCalls)
}

func TestInstallTwiceStillLoaded(t *testing.T) {
	stubUser(t)
	home, content := installed(t, "darwin", plistPath)
	p := params
	p.WithPat = true
	r := loaded()
	_, err := Install("darwin", p, home, r, false)
	if err == nil || !strings.Contains(err.Error(), "Operation now in progress") {
		t.Errorf("err %v", err)
	}
	if read(t, plistPath(home)) != content {
		t.Error("the plist was rewritten")
	}
	equal(t, "calls", r.calls, stillLoadedCalls)
}

// systemd refuses a program path with these, however it is quoted.
func TestInstallLinuxRefusesPath(t *testing.T) {
	for _, exe := range []string{`/opt/a"b/patcc`, "/opt/a'b/patcc", `/opt/a\b/patcc`, "/opt/a\nb/patcc", "/opt/a\tb/patcc"} {
		home, r := t.TempDir(), &fakeRunner{}
		p := params
		p.Exe = exe
		messages, err := Install("linux", p, home, r, true)
		if err == nil || !strings.Contains(err.Error(), "quote") || !strings.Contains(err.Error(), "backslash") ||
			!strings.Contains(err.Error(), "control character") || !strings.Contains(err.Error(), "Move patcc") {
			t.Errorf("%q: err %v", exe, err)
		}
		if !empty(t, home) || len(r.calls) != 0 || len(messages) != 0 {
			t.Errorf("%q: something was done: %q %q", exe, r.calls, messages)
		}
	}
}

// After the switch on the page is turned off, the agent is loaded and has no
// file. launchd refuses a second bootstrap, so install has to replace it.
func TestDarwinInstallAfterDisarm(t *testing.T) {
	stubUser(t)
	home, s := t.TempDir(), fakesystem.New("darwin")
	s.SetLoaded(true)
	messages, err := Install("darwin", params, home, s, false)
	if err != nil {
		t.Fatal(err)
	}
	file := plistPath(home)
	const target = "gui/501/io.github.ac8l.patcc"
	calls := []string{
		"launchctl bootstrap gui/501 " + file,
		"launchctl print " + target,
		"launchctl bootout " + target,
		"launchctl bootstrap gui/501 " + file,
	}
	equal(t, "calls", s.Calls(), calls)
	equal(t, "messages", messages, []string{"wrote " + file, "ran: " + calls[0] + " (failed)",
		"ran: " + calls[1], "ran: " + calls[2], "ran: " + calls[3]})
	if !s.Loaded() || s.Stopped() != 1 || s.Started() != 1 {
		t.Errorf("loaded %v, stopped %d times, started %d times", s.Loaded(), s.Stopped(), s.Started())
	}
}

// A bootstrap that fails with no agent loaded has another cause, which stands.
func TestDarwinInstallBootstrapFails(t *testing.T) {
	stubUser(t)
	home, s := t.TempDir(), fakesystem.New("darwin")
	s.Fail("launchctl bootstrap", "Bootstrap failed: 125: Domain does not support specified action\n")
	messages, err := Install("darwin", params, home, s, false)
	file := plistPath(home)
	bootstrap := "launchctl bootstrap gui/501 " + file
	want := bootstrap + ": exit status 1\nBootstrap failed: 125: Domain does not support specified action"
	if err == nil || err.Error() != want {
		t.Errorf("err %v, want %s", err, want)
	}
	equal(t, "calls", s.Calls(), []string{bootstrap, "launchctl print gui/501/io.github.ac8l.patcc"})
	equal(t, "messages", messages, []string{"wrote " + file, "ran: " + bootstrap + " (failed)"})
}

// The agent that was unloaded may still be stopping when the new one is loaded.
func TestDarwinInstallSecondBootstrapFails(t *testing.T) {
	stubUser(t)
	s := fakesystem.New("darwin")
	s.SetLoaded(true)
	s.Fail("launchctl bootstrap", "Bootstrap failed: 5: Input/output error\n")
	_, err := Install("darwin", params, t.TempDir(), s, false)
	if err == nil || !strings.Contains(err.Error(), "Input/output error") ||
		!strings.Contains(err.Error(), "run patcc install again in a minute") {
		t.Errorf("err %v", err)
	}
	if calls := s.Calls(); len(calls) != 4 {
		t.Errorf("calls %q", calls)
	}
}
