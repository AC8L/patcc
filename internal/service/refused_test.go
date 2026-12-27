package service

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/rigctl"
	"github.com/AC8L/patcc/internal/store"
)

// boxLabel is what the page calls the setting that the hint asks for.
const boxLabel = `"Leave RTS and DTR as Hamlib sets them"`

func TestHintWhenHamlibRefusesTheLines(t *testing.T) {
	dir, _ := stubHamlib(t, "refused")
	s := newSvc(t, dir)
	add(t, s, dummy("QMX"))
	v := waitState(t, s, "QMX", stateNotAnswering)
	for _, part := range []string{"Hamlib refused", "RTS", "DTR", boxLabel} {
		if !strings.Contains(v.Detail, part) {
			t.Errorf("detail %q does not contain %q", v.Detail, part)
		}
	}
	// What rigctld is started with stays as it is.
	if got := strings.Join(v.Command, " "); !strings.Contains(got, "--set-conf=rts_state=OFF,dtr_state=OFF") {
		t.Errorf("command %q", got)
	}
}

func TestHintWhenRigctldExits(t *testing.T) {
	dir, _ := stubHamlib(t, "refused, exit")
	o := testOptions(t, dir)
	o.Timings.BackoffMin, o.Timings.BackoffMax = time.Second, time.Second
	s := startSvc(t, o)
	add(t, s, dummy("QMX"))
	v := waitState(t, s, "QMX", stateStopped)
	if !strings.Contains(v.Detail, "status 2") || !strings.Contains(v.Detail, boxLabel) {
		t.Errorf("detail %q", v.Detail)
	}
}

// With the box ticked, patcc does not set the lines, and the hint would not help.
func TestNoHintWhereItDoesNotHelp(t *testing.T) {
	for what, c := range map[string]struct {
		mode  string
		leave bool
	}{
		"lines left alone": {"refused", true},
		"another reason":   {"silent", false},
	} {
		t.Run(what, func(t *testing.T) {
			dir, _ := stubHamlib(t, c.mode)
			s := newSvc(t, dir)
			in := dummy("QMX")
			in.LeaveLines = c.leave
			add(t, s, in)
			if v := waitState(t, s, "QMX", stateNotAnswering); v.Detail == "" || strings.Contains(v.Detail, boxLabel) {
				t.Errorf("detail %q", v.Detail)
			}
		})
	}
}

func TestLinesRefused(t *testing.T) {
	for line, want := range map[string]bool{
		`rig_open: cannot set RTS with hardware handshake "/dev/x"`: true,
		`rig_open: cannot set RTS with PTT by RTS "/dev/x"`:         true,
		`rig_open: cannot set DTR with PTT by DTR "/dev/x"`:         true,
		`rig_open: cannot set RTS`:                                  false,
		`serial_open: Unable to open /dev/x`:                        false,
	} {
		if got := hamlib.LinesRefused([]string{"before", line, "after"}); got != want {
			t.Errorf("LinesRefused(%q) = %v", line, got)
		}
	}
	if hamlib.LinesRefused(nil) {
		t.Error("no output counts as a refusal")
	}
}

// Without keying there is nothing to say about a radio that cannot tell whether
// it transmits. It is still asked, and sent the command.
func TestQuietStopWithoutKeying(t *testing.T) {
	for _, mode := range []string{"noptt", "refused", "keyed"} {
		t.Run(mode, func(t *testing.T) {
			dir, commands := stubHamlib(t, mode)
			s := newSvc(t, dir)
			in := dummy("QMX")
			in.Keying = "none"
			add(t, s, in)
			state := stateReady
			if mode == "refused" {
				state = stateNotAnswering
			}
			waitState(t, s, "QMX", state)
			if err := s.SetOn("QMX", false, false); err != nil {
				t.Fatal(err)
			}
			if got := received(t, commands); !strings.Contains(got, "t\n") || !strings.Contains(got, "T 0\n") {
				t.Errorf("sent %q", got)
			}
			if logged(s, "QMX", "cannot tell whether") != 0 {
				t.Errorf("log: %v", s.Log("", 0))
			}
			// That it did transmit is worth a line all the same.
			if got := logged(s, "QMX", "was transmitting"); (got == 1) != (mode == "keyed") {
				t.Errorf("log: %v", s.Log("", 0))
			}
		})
	}
}

// The same for a rigctld that an earlier run left behind.
func TestQuietLeftoverWithoutKeying(t *testing.T) {
	for _, keying := range []string{"none", "cat"} {
		t.Run(keying, func(t *testing.T) {
			dir, commands := stubHamlib(t, "noptt")
			o := testOptions(t, dir)
			port := testPort(t)
			f := store.File{Radios: []store.Radio{{Name: "QMX", Kind: "serial", Model: 1, Keying: keying, TCPPort: port}}}
			if err := store.Save(o.ConfigDir, f); err != nil {
				t.Fatal(err)
			}
			pid, _ := startByHand(t, filepath.Join(dir, "rigctld"), "-t", strconv.Itoa(port), "-m", "1")
			c := rigctl.Client{Addr: address(port)}
			eventually(t, 5*time.Second, func() bool { _, err := c.Freq(); return err == nil })
			writeRunFile(t, o.StateDir, runEntry{Radio: "QMX", PID: pid, TCPPort: port})
			s := startSvc(t, o)
			if logged(s, "QMX", "leftover rigctld") != 1 || !strings.Contains(received(t, commands), "T 0\n") {
				t.Errorf("log: %v", s.Log("", 0))
			}
			if got := logged(s, "QMX", "cannot tell whether"); (got == 0) != (keying == "none") {
				t.Errorf("log: %v", s.Log("", 0))
			}
		})
	}
}
