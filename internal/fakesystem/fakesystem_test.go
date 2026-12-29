package fakesystem

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// run runs a command line on s, which must succeed or fail as ok says.
func run(t *testing.T, s *System, line string, ok bool) string {
	t.Helper()
	words := strings.Fields(line)
	out, err := s.Run(words[0], words[1:]...)
	if (err == nil) != ok {
		t.Fatalf("%s: %q, %v", line, out, err)
	}
	return out
}

func TestFakeSystemd(t *testing.T) {
	s := New("linux")
	const isEnabled = "systemctl --user is-enabled patcc.service"
	if out := run(t, s, isEnabled, false); out != "disabled\n" {
		t.Errorf("at first: %q", out)
	}
	// systemctl reads the unit file itself, so no daemon-reload is needed first.
	run(t, s, "systemctl --user enable patcc.service", true)
	run(t, s, "systemctl --user daemon-reload", true)
	if out := run(t, s, isEnabled, true); out != "enabled\n" {
		t.Errorf("after enable: %q", out)
	}
	if s.Started() != 0 {
		t.Errorf("enable started it %d times", s.Started())
	}
	run(t, s, "systemctl --user enable --now patcc.service", true)
	run(t, s, "systemctl --user enable --now patcc.service", true) // it runs already
	if s.Started() != 1 {
		t.Errorf("enable --now started it %d times", s.Started())
	}
	run(t, s, "systemctl --user disable patcc.service", true)
	if out := run(t, s, isEnabled, false); out != "disabled\n" {
		t.Errorf("after disable: %q", out)
	}
	if s.Stopped() != 0 {
		t.Errorf("disable stopped it %d times", s.Stopped())
	}
	run(t, s, "systemctl --user disable --now patcc.service", true)
	run(t, s, "systemctl --user disable --now patcc.service", true) // it is stopped already
	if s.Stopped() != 1 {
		t.Errorf("disable --now stopped it %d times", s.Stopped())
	}
	s.SetRunning(true)
	run(t, s, "systemctl --user enable --now patcc.service", true)
	if s.Started() != 1 {
		t.Errorf("one that ran was started again")
	}
}

func TestFakeLinger(t *testing.T) {
	s := New("linux")
	const show = "loginctl show-user ham --property=Linger"
	if out := run(t, s, show, true); out != "Linger=no\n" {
		t.Errorf("at first: %q", out)
	}
	run(t, s, "loginctl --no-ask-password enable-linger ham", true)
	if out := run(t, s, show, true); out != "Linger=yes\n" || !s.Linger() {
		t.Errorf("after enable-linger: %q, %v", out, s.Linger())
	}
	run(t, s, "loginctl disable-linger ham", true)
	if s.Linger() {
		t.Error("disable-linger left it on")
	}

	s.Fail("loginctl --no-ask-password", "Interactive authentication required.")
	if out := run(t, s, "loginctl --no-ask-password enable-linger ham", false); out != "Interactive authentication required." {
		t.Errorf("refused with %q", out)
	}
	if s.Linger() {
		t.Error("a refused command turned lingering on")
	}
	run(t, s, "loginctl enable-linger ham", true)
	if !s.Linger() {
		t.Error("lingering is off")
	}
	s.SetLinger(false)
	if s.Linger() {
		t.Error("SetLinger(false) left it on")
	}
}

func TestFakeUnknownCommand(t *testing.T) {
	s := New("linux")
	lines := []string{"systemctl daemon-reload", "systemctl --user enable other.service", "loginctl", "launchctl list"}
	for _, line := range lines {
		run(t, s, line, false)
	}
	if got := s.Calls(); !slices.Equal(got, lines) {
		t.Errorf("calls %q", got)
	}
	run(t, New("darwin"), "systemctl --user daemon-reload", false)
}

func TestFakeLaunchd(t *testing.T) {
	s := New("darwin")
	const (
		target    = "gui/501/io.github.ac8l.patcc"
		bootstrap = "launchctl bootstrap gui/501 /home/ham/io.github.ac8l.patcc.plist"
		print     = "launchctl print " + target
		bootout   = "launchctl bootout " + target
		disabled  = "launchctl print-disabled gui/501"
	)
	if out := run(t, s, print, false); !strings.Contains(out, "Bad request.") ||
		!strings.Contains(out, `Could not find service "io.github.ac8l.patcc" in domain for user gui: 501`) {
		t.Errorf("print of an agent that is not loaded: %q", out)
	}
	if out := run(t, s, bootout, false); out != "Boot-out failed: 3: No such process\n" {
		t.Errorf("bootout of an agent that is not loaded: %q", out)
	}
	if out := run(t, s, disabled, true); out != "disabled services = {\n}\n" {
		t.Errorf("print-disabled: %q", out)
	}
	run(t, s, "launchctl enable "+target, true)
	if s.Loaded() || s.Started() != 0 {
		t.Errorf("enable loaded %v, started %d", s.Loaded(), s.Started())
	}
	run(t, s, bootstrap, true)
	run(t, s, print, true)
	if out := run(t, s, bootstrap, false); out != "Bootstrap failed: 5: Input/output error\n" {
		t.Errorf("a second bootstrap: %q", out)
	}
	if !s.Loaded() || s.Started() != 1 {
		t.Errorf("loaded %v, started %d times", s.Loaded(), s.Started())
	}
	run(t, s, bootout, true)
	if s.Loaded() || s.Stopped() != 1 {
		t.Errorf("loaded %v, stopped %d times", s.Loaded(), s.Stopped())
	}

	s.SetDisabled("io.github.ac8l.patcc", "disabled")
	want := "disabled services = {\n\t\"io.github.ac8l.patcc\" => disabled\n}\n"
	if out := run(t, s, disabled, true); out != want {
		t.Errorf("print-disabled: %q", out)
	}
	// launchd loads no agent that is switched off.
	run(t, s, bootstrap, false)
	run(t, s, "launchctl enable "+target, true)
	run(t, s, bootstrap, true)

	s.SetLoaded(false)
	if s.Loaded() || s.Stopped() != 1 {
		t.Errorf("SetLoaded(false): loaded %v, stopped %d times", s.Loaded(), s.Stopped())
	}
	for _, line := range []string{"launchctl list", "launchctl print gui/501/other", "launchctl bootstrap gui/501",
		"launchctl", "systemctl --user daemon-reload"} {
		run(t, s, line, false)
	}
}

func TestFakeLoginEntries(t *testing.T) {
	s := New("windows")
	is := func(sid, command string, on bool) {
		t.Helper()
		if gotCommand, gotOn, err := s.Entry(sid); err != nil || gotCommand != command || gotOn != on {
			t.Errorf("%s: %q, %v, %v; want %q, %v", sid, gotCommand, gotOn, err, command, on)
		}
	}
	set := func(command string) {
		t.Helper()
		if err := s.SetEntry("S-1", command); err != nil {
			t.Fatal(err)
		}
	}
	is("S-1", "", false)
	if err := s.DeleteEntry("S-1"); err != nil {
		t.Errorf("deleting none: %v", err)
	}
	set("a")
	is("S-1", "a", true)
	is("S-2", "", false)
	s.SetSwitchedOff("S-1", true)
	is("S-1", "a", false)
	set("b")
	is("S-1", "b", true)

	broken := errors.New("broken")
	s.FailNextEntry(broken)
	if err := s.DeleteEntry("S-1"); err != broken {
		t.Errorf("err %v", err)
	}
	is("S-1", "b", true)

	if err := s.DeleteEntry("S-1"); err != nil {
		t.Fatal(err)
	}
	is("S-1", "", false)
	if len(s.Calls()) != 0 {
		t.Errorf("calls %q", s.Calls())
	}
}
