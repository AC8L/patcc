package fakesystem

import (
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
