package service_test

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
)

// twoOnHF has "Test" and "Second" both bound for VARA HF; Pat uses Test.
func twoOnHF(t *testing.T, opts testkit.XaraOptions) *station {
	t.Helper()
	st := newStation(t, opts)
	st.radio("Second")
	st.bind("varahf", "Second")
	return st
}

func (st *station) checkRow(radio, state string) {
	st.t.Helper()
	if v := st.view("varahf", radio); v.State != state {
		st.t.Errorf("%s is %q (%s), want %q", radio, v.State, v.Detail, state)
	}
}

// A failure is that of one radio, and is never shown as another's.
func TestFailureStaysWithItsRadio(t *testing.T) {
	for failure, opts := range map[string]testkit.XaraOptions{
		"died": {Fail: "no such device"}, "off": {},
	} {
		for name, act := range map[string]func(s *service.Service) error{
			"unbind": func(s *service.Service) error { return s.Unbind("xara", "varahf", "Test", true) },
			"remove": func(s *service.Service) error { return s.RemoveRadio("Test", true) },
			"rename": func(s *service.Service) error {
				_, err := s.EditRadio("Test", service.RadioInput{Name: "Other", Model: 1, Keying: "cat"}, true)
				return err
			},
		} {
			t.Run(failure+" "+name, func(t *testing.T) {
				st := twoOnHF(t, opts)
				st.file.Radios[0].On = failure != "off"
				st.start()
				st.refused("varahf")
				st.untilState("varahf", "Test", "cannot start")
				st.checkRow("Second", "idle")
				if err := act(st.s); err != nil {
					t.Fatal(err)
				}
				st.checkRow("Second", "idle")
				if name == "rename" {
					st.checkRow("Other", "cannot start")
				}
			})
		}
	}
}

// A binding that is made anew or changed has not failed yet, and shows it when it
// does, also with the same words.
func TestFailureGoesWithItsBinding(t *testing.T) {
	st := twoOnHF(t, testkit.XaraOptions{Fail: "no such device"})
	st.start()
	st.refused("varahf")
	st.untilState("varahf", "Test", "cannot start")
	if err := st.s.Unbind("xara", "varahf", "Test", true); err != nil {
		t.Fatal(err)
	}
	bind(t, st.s, newBinding("Test", "varahf"))
	st.checkRow("Test", "idle")
	st.refused("varahf")
	st.untilState("varahf", "Test", "cannot start")
	st.checkRow("Second", "idle")

	in := newBinding("Test", "varahf")
	in.Drive = text("-7")
	bind(t, st.s, in)
	st.checkRow("Test", "idle")
}

func TestRefusalForNoBindingEndsWithTheBinding(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.radio("Second")
	st.section("varahf")["rig"] = "Second"
	st.start()
	st.refused("varahf")
	st.untilState("varahf", "Test", "cannot start") // it has no row of its own
	bind(t, st.s, newBinding("Second", "varahf"))
	st.checkRow("Second", "idle")
	st.checkRow("Test", "idle")
}

// told waits until the radio was told to receive once more than before, and
// checks that it is not told again.
func (st *station) told(before int) {
	st.t.Helper()
	st.until("told to receive", func() bool { return st.unkeyed() > before })
	st.until("in the log", func() bool { return st.logged("radio told to receive") > 0 })
	st.polled()
	if n := st.unkeyed(); n != before+1 {
		st.t.Errorf("told %d times", n-before)
	}
}

// polled waits until a rigctld was asked its frequency a few times more.
func (st *station) polled() {
	st.t.Helper()
	asked := func() (n int) {
		for _, command := range st.hamlib.Commands(st.t) {
			if command == "f" {
				n++
			}
		}
		return n
	}
	before := asked()
	st.until("asked again", func() bool { return asked() >= before+4 })
}

// leaveXara leaves an XARA of an earlier run behind, without a rigctld.
func (st *station) leaveXara() {
	st.t.Helper()
	port := testkit.FreePort(st.t)
	pid, _ := byHand(st.t, st.xara.Path, port, "--call", "N0CALL", "--port", strconv.Itoa(port))
	st.leaveRunFile(runEntry{Radio: "Test", PID: pid, TCPPort: port, Program: st.xara.Path, Modem: "xara"})
}

func TestLeftoverXaraWithoutRigctld(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.leaveXara()
	st.start()
	st.told(0)
}

func TestRadioOffIsToldLater(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.leaveXara()
	st.file.Radios[0].On = false
	st.start()
	if n := st.unkeyed(); n != 0 {
		t.Fatalf("told %d times while off", n)
	}
	in := service.RadioInput{Name: "Other", Model: 1, Keying: "cat"} // it is the same radio
	if _, err := st.s.EditRadio("Test", in, true); err != nil {
		t.Fatal(err)
	}
	if err := st.s.SetOn("Other", true, true); err != nil {
		t.Fatal(err)
	}
	st.told(0)
}

func TestRemovedRadioIsNotTold(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.leaveXara()
	st.file.Radios[0].On = false
	st.start()
	if err := st.s.RemoveRadio("Test", true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.s.AddRadio(service.RadioInput{Name: "Test", Model: 1, Keying: "cat"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, st.s, "Test", "ready")
	st.polled()
	if n := len(st.modemEntries()); n != 0 {
		t.Errorf("%d modems still recorded", n)
	}
	if n := st.unkeyed(); n != 0 {
		t.Errorf("another radio of that name was told %d times", n)
	}
}

// XARA ends while the rigctld is away.
func TestToldWhenRigctldIsBack(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.BackoffMin, st.o.Timings.BackoffMax = 2*time.Second, 2*time.Second
	st.start()
	st.dial("varahf")
	p, err := os.FindProcess(pid(t, st.o, "Test"))
	if err == nil {
		err = p.Kill()
	}
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, st.s, "Test", "stopped")
	before := st.unkeyed()
	if err := st.s.ModemStop("xara", "varahf", true); err != nil {
		t.Fatal(err)
	}
	if st.logged("could not be told to receive") != 1 || st.unkeyed() != before {
		t.Fatalf("log: %q", lines(t, st.o, "receive"))
	}
	st.told(before)
}

// The waits of a connect together stay under the time that Pat gives.
func TestSlowPatIsRefused(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.ModemPatWait = 200 * time.Millisecond
	st.start()
	const late = 3 * time.Second
	st.pat.SetDelay(late)
	began := time.Now()
	st.refused("varahf")
	if took := time.Since(began); took >= late {
		t.Errorf("refused after %v", took)
	}
	v := st.untilState("varahf", "Test", "cannot start")
	if !strings.Contains(v.Detail, "Pat does not answer at") || !strings.Contains(v.Detail, "so its config cannot be read") {
		t.Errorf("the view says %q", v.Detail)
	}
}

func TestXaraIsAskedAhead(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	st.until("asked", func() bool { return len(st.xara.Asked(t)) == 2 })
	st.dial("varahf")
	if asked := st.xara.Asked(t); len(asked) != 2 {
		t.Errorf("asked %q", asked)
	}
}

// A question ahead that fails says nothing, and the connect asks again.
func TestFailedQuestionAheadIsQuiet(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	there := st.xara.Path + ".away"
	if err := os.Rename(st.xara.Path, there); err != nil {
		t.Fatal(err)
	}
	st.start()
	st.refused("varahf")
	st.untilState("varahf", "Test", "cannot start")
	if n := st.logged("cannot be used"); n != 1 {
		t.Errorf("%d lines in the log", n)
	}
	if err := os.Rename(there, st.xara.Path); err != nil {
		t.Fatal(err)
	}
	st.dial("varahf")
}

// An XARA that ended while no patcc ran may have left its radio keyed, as much
// as one that patcc stops itself.
func TestRadioOfXaraThatIsGoneIsTold(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	cmd := exec.Command(st.xara.Path, "--version") // a process id that is free again
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	st.leaveRunFile(runEntry{Radio: "Test", PID: cmd.Process.Pid, TCPPort: testkit.FreePort(t),
		Program: st.xara.Path, Modem: "xara"})
	st.start()
	st.told(0)
	if st.logged("is no longer there; nothing stopped") != 1 || len(st.modemEntries()) != 0 {
		t.Errorf("recorded %v, log: %q", st.modemEntries(), lines(t, st.o, ""))
	}
}

// A radio that refuses is asked at the stop and once more when it answers.
func TestRadioThatRefusesIsAskedTwice(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	t.Setenv("PATCC_TESTKIT_MODE", testkit.RigNoPTT)
	st.start()
	st.dial("varahf")
	before := st.unkeyed()
	if err := st.s.ModemStop("xara", "varahf", true); err != nil {
		t.Fatal(err)
	}
	st.until("asked again", func() bool { return st.unkeyed() >= before+2 })
	st.polled()
	if n := st.unkeyed(); n != before+2 {
		t.Errorf("asked %d times", n-before)
	}
	if n := len(st.modemEntries()); n != 0 {
		t.Errorf("%d modems still recorded", n)
	}
}

// again ends patcc and starts another one with the same files, after change.
func (st *station) again(change func()) {
	st.t.Helper()
	st.s.Close()
	f, err := store.Load(st.o.ConfigDir)
	if err != nil {
		st.t.Fatal(err)
	}
	st.file = f
	if change != nil {
		change()
	}
	st.start()
}

// That a radio is still to be told to receive outlives the patcc that could not
// tell it, however often patcc is started before the radio answers.
func TestUntoldRadioIsToldByALaterPatcc(t *testing.T) {
	for name, rename := range map[string]bool{"same name": false, "renamed": true} {
		t.Run(name, func(t *testing.T) {
			st := newStation(t, testkit.XaraOptions{})
			st.leaveXara()
			st.file.Radios[0].On = false
			st.start()
			if rename {
				in := service.RadioInput{Name: "Other", Model: 1, Keying: "cat"}
				if _, err := st.s.EditRadio("Test", in, true); err != nil {
					t.Fatal(err)
				}
			}
			st.again(nil)
			if n := len(st.modemEntries()); n != 1 || st.unkeyed() != 0 {
				t.Fatalf("%d entries, told %d times while the radio was off", n, st.unkeyed())
			}
			st.again(func() { st.file.Radios[0].On = true })
			st.told(0)
			if n := len(st.modemEntries()); n != 0 {
				t.Errorf("%d modems still recorded", n)
			}
		})
	}
}

// The same for an XARA that this patcc started, and that ended while the rigctld
// was away.
func TestUntoldRadioOfThisRunIsToldByTheNext(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.BackoffMin, st.o.Timings.BackoffMax = time.Minute, time.Minute
	st.start()
	st.dial("varahf")
	p, err := os.FindProcess(pid(t, st.o, "Test"))
	if err == nil {
		err = p.Kill()
	}
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, st.s, "Test", "stopped")
	before := st.unkeyed()
	if err := st.s.ModemStop("xara", "varahf", true); err != nil {
		t.Fatal(err)
	}
	if n := len(st.modemEntries()); n != 1 || st.unkeyed() != before {
		t.Fatalf("%d modems recorded, told %d times", n, st.unkeyed()-before)
	}
	st.again(nil)
	st.told(before)
	if n := len(st.modemEntries()); n != 0 {
		t.Errorf("%d modems still recorded", n)
	}
}
