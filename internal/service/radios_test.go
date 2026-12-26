package service

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/netport"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/rigctl"
	"github.com/AC8L/patcc/internal/store"
)

func first(t *testing.T, s *Service) int {
	t.Helper()
	port, err := s.firstPort()
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// received is every command the stub rigctld got.
func received(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func radiosFile(t *testing.T, s *Service) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.o.ConfigDir, store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAddAssignsFirstFreePort(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	p := first(t, s)
	if v := add(t, s, dummy("A")); v.TCPPort != p || v.Address != address(p) {
		t.Errorf("port %d, address %s; want %d", v.TCPPort, v.Address, p)
	}
	// A number stays with its radio while that is off.
	if err := s.SetOn("A", false, false); err != nil {
		t.Fatal(err)
	}
	if v := add(t, s, dummy("B")); v.TCPPort <= p {
		t.Errorf("second port %d, want one above %d", v.TCPPort, p)
	}
}

func TestAddSkipsBusyPort(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	p := first(t, s)
	hold(t, p)
	if v := add(t, s, dummy("A")); v.TCPPort <= p {
		t.Errorf("port %d, want one above %d", v.TCPPort, p)
	}
}

func TestFirstPort(t *testing.T) {
	var env string
	s := &Service{o: Options{Env: func(string) string { return env }}}
	for _, c := range []struct {
		env     string
		setting int
		want    int // 0 = refused
	}{
		{"", 0, 4532}, {"", 46000, 46000}, {"47000", 46000, 47000},
		{"x", 46000, 0}, {"80", 0, 0}, {"", 70000, 0},
	} {
		env, s.file.Settings.FirstPort = c.env, c.setting
		got, err := s.firstPort()
		if got != c.want || (err != nil) != (c.want == 0) {
			t.Errorf("%+v: %d, %v", c, got, err)
		}
	}
}

func TestNameRules(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	for _, name := range []string{"", "  ", strings.Repeat("ä", 41), "a/b", "a\nb", "a\x7fb"} {
		_, err := s.AddRadio(dummy(name))
		wantCode(t, err, "invalid")
	}
	if v := add(t, s, dummy("  QMX+ ")); v.Name != "QMX+" {
		t.Errorf("name %q", v.Name)
	}
	_, err := s.AddRadio(dummy("qmx+"))
	wantCode(t, err, "name_taken")
	add(t, s, dummy(strings.Repeat("ä", 40)))
	if n := len(s.Radios()); n != 2 {
		t.Errorf("%d radios", n)
	}
}

func TestInputRules(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	for what, change := range map[string]func(*RadioInput){
		"unknown model":        func(in *RadioInput) { in.Model = 99999 },
		"real model, no port":  func(in *RadioInput) { in.Model = 2057 },
		"negative speed":       func(in *RadioInput) { in.Speed = -1 },
		"unknown keying":       func(in *RadioInput) { in.Keying = "vox" },
		"extra listen address": func(in *RadioInput) { in.Extra = "-T 0.0.0.0" },
		"extra RTS":            func(in *RadioInput) { in.Extra = "--set-conf=rts_state=ON" },
		"port number too low":  func(in *RadioInput) { in.TCPPort = 80 },
		"port number too high": func(in *RadioInput) { in.TCPPort = 65536 },
	} {
		in := dummy("X")
		change(&in)
		if _, err := s.AddRadio(in); err == nil {
			t.Errorf("%s: accepted", what)
		} else {
			wantCode(t, err, "invalid")
		}
	}
	add(t, s, dummy("X"))
	in := dummy("X")
	in.Extra = "-T 0.0.0.0"
	_, err := s.EditRadio("X", in, true)
	wantCode(t, err, "invalid")
	in = dummy("X")
	in.Extra, in.LeaveLines = "--set-conf=rts_state=ON", true
	if _, err := s.EditRadio("X", in, true); err != nil {
		t.Errorf("RTS with the lines left alone: %v", err)
	}
}

func TestSerialPortUsedTwice(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	port := tempDevice(t)
	a := dummy("A")
	a.Port = port
	add(t, s, a)
	b := dummy("B")
	b.Port = port
	_, err := s.AddRadio(b)
	wantCode(t, err, "serial_in_use")

	// The radio itself may keep its port.
	a.Speed = 9600
	if _, err := s.EditRadio("A", a, true); err != nil {
		t.Error(err)
	}

	b.Port = filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(port, b.Port); err != nil {
		t.Skip("no symlinks:", err)
	}
	_, err = s.AddRadio(b)
	wantCode(t, err, "serial_in_use")
}

func TestKeyingNeedsPort(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	for _, keying := range []string{"rts", "dtr"} {
		in := dummy("A")
		in.Keying = keying
		_, err := s.AddRadio(in)
		wantCode(t, err, "invalid")
	}
}

func TestUnknownRadio(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	_, editErr := s.EditRadio("X", dummy("X"), true)
	_, moveErr := s.Move("X", 0, true)
	_, outputErr := s.Output("X")
	for _, err := range []error{editErr, moveErr, outputErr,
		s.RemoveRadio("X", true), s.SetOn("X", true, true), s.Restart("X", true)} {
		wantCode(t, err, "not_found")
	}
}

func TestBecomesReady(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	add(t, s, dummy("QMX"))
	v := waitState(t, s, "QMX", stateReady)
	inst, err := s.Hamlib()
	if err != nil {
		t.Fatal(err)
	}
	if v.Freq != 145000000 || v.Command[0] != inst.Rigctld || v.ModelName != "Hamlib Dummy" || v.Pat != "unknown" {
		t.Errorf("view %+v", v)
	}
	if logged(s, "QMX", "started on "+v.Address) != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
}

func TestRestartsAfterKill(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	add(t, s, dummy("QMX"))
	waitState(t, s, "QMX", stateReady)
	pid := pidOf(s, "QMX")
	kill(t, pid)
	eventually(t, 5*time.Second, func() bool { return pidOf(s, "QMX") != pid })
	waitState(t, s, "QMX", stateReady)
	if logged(s, "QMX", "rigctld exited") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
}

func TestPauseGrows(t *testing.T) {
	dir, _ := stubHamlib(t, "exit")
	s := newSvc(t, dir)
	add(t, s, dummy("QMX"))
	eventually(t, 10*time.Second, func() bool { return logged(s, "QMX", "exited, status 3; starting again in 400ms") == 2 })
	for _, pause := range []string{"100ms", "200ms"} {
		if n := logged(s, "QMX", "starting again in "+pause); n != 1 {
			t.Errorf("%d pauses of %s", n, pause)
		}
	}
	v := waitState(t, s, "QMX", stateStopped)
	if !strings.Contains(v.Detail, "status 3") {
		t.Errorf("detail %q", v.Detail)
	}
	if lines, err := s.Output("QMX"); err != nil || len(lines) != 1 || lines[0] != "stub: no radio" {
		t.Errorf("Output() = %q, %v", lines, err)
	}
}

// needFileAsPort skips a test that gives the real Hamlib a file in place of a
// serial port. Hamlib takes a Windows path, with the colon after its drive
// letter, for a network address; a real port there has a name like COM3.
func needFileAsPort(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Hamlib takes a Windows path for a network address")
	}
}

func TestUnplugAndPlug(t *testing.T) {
	needFileAsPort(t)
	s := newSvc(t, needHamlib(t))
	in := dummy("QMX")
	in.Port = tempDevice(t)
	add(t, s, in)
	waitState(t, s, "QMX", stateReady)
	pid := pidOf(s, "QMX")
	unplug(t, in.Port)
	waitState(t, s, "QMX", stateUnplugged)
	if proc.Alive(pid) {
		t.Error("rigctld still runs")
	}
	time.Sleep(200 * time.Millisecond) // several looks at the port
	if n := logged(s, "QMX", "radio unplugged"); n != 1 {
		t.Errorf("%d lines about the unplugging: %v", n, s.Log("", 0))
	}
	if pidOf(s, "QMX") != pid {
		t.Error("a rigctld was started without the port")
	}
	plug(t, in.Port)
	waitState(t, s, "QMX", stateReady)
	if logged(s, "QMX", "plugged in again") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
}

// A radio unplugged during the pause after an exit is shown as that, and is
// started when it is back without waiting for the rest of the pause.
func TestUnplugDuringPause(t *testing.T) {
	dir, _ := stubHamlib(t, "exit")
	o := testOptions(t, dir)
	o.Timings.BackoffMin, o.Timings.BackoffMax = time.Minute, time.Minute
	s := startSvc(t, o)
	in := dummy("QMX")
	in.Port = tempDevice(t)
	add(t, s, in)
	waitState(t, s, "QMX", stateStopped)
	unplug(t, in.Port)
	waitState(t, s, "QMX", stateUnplugged)
	plug(t, in.Port)
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX", "rigctld started") == 2 })
}

func TestOffFreesThePort(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	add(t, s, dummy("QMX"))
	port := waitState(t, s, "QMX", stateReady).TCPPort
	if err := s.SetOn("QMX", false, false); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX"); v.State != stateOff || v.TCPPort != port || v.Freq != 0 {
		t.Errorf("view %+v", v)
	}
	if !netport.Free(port) {
		t.Error("the port is still in use")
	}
	wantCode(t, s.Restart("QMX", true), "invalid")
}

func TestRemove(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	add(t, s, dummy("QMX"))
	waitState(t, s, "QMX", stateReady)
	pid := pidOf(s, "QMX")
	if err := s.RemoveRadio("QMX", true); err != nil {
		t.Fatal(err)
	}
	if proc.Alive(pid) {
		t.Error("rigctld still runs")
	}
	if n := len(s.Radios()); n != 0 {
		t.Errorf("%d radios", n)
	}
	if strings.Contains(radiosFile(t, s), "QMX") {
		t.Error("the radio is still stored")
	}
}

func TestEdit(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	port := add(t, s, dummy("QMX")).TCPPort
	waitState(t, s, "QMX", stateReady)
	pid := pidOf(s, "QMX")

	// The same settings again: nothing happens.
	if _, err := s.EditRadio("QMX", dummy("QMX"), true); err != nil {
		t.Fatal(err)
	}
	if pidOf(s, "QMX") != pid || logged(s, "QMX", "edited") != 0 {
		t.Error("an edit that changes nothing had an effect")
	}

	in := dummy("qmx") // only the case differs from its own name
	in.Speed = 9600
	v, err := s.EditRadio("QMX", in, true)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "qmx" || v.Speed != 9600 || v.TCPPort != port || !v.On {
		t.Errorf("view %+v", v)
	}
	if proc.Alive(pid) {
		t.Error("the old rigctld still runs")
	}
	v = waitState(t, s, "qmx", stateReady)
	if !strings.Contains(strings.Join(v.Command, " "), "-s 9600") {
		t.Errorf("command %q", v.Command)
	}
	if logged(s, "qmx", "edited by the operator: name (was QMX), speed") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}

	// A port number given in an edit is a move.
	in.TCPPort = testPort(t)
	if v, err = s.EditRadio("qmx", in, true); err != nil || v.TCPPort != in.TCPPort {
		t.Errorf("port %d, %v; want %d", v.TCPPort, err, in.TCPPort)
	}
	if logged(s, "qmx", fmt.Sprintf("port changed %d -> %d by the operator", port, in.TCPPort)) != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
	in.TCPPort = testPort(t)
	hold(t, in.TCPPort)
	_, err = s.EditRadio("qmx", in, true)
	wantCode(t, err, "port_busy")

	add(t, s, dummy("other"))
	_, err = s.EditRadio("other", dummy("QMX"), true)
	wantCode(t, err, "name_taken")
}

// If the stored file cannot be written the radio goes on as it was.
func TestSaveFailureChangesNothing(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	before := add(t, s, dummy("QMX"))
	waitState(t, s, "QMX", stateReady)
	pid := pidOf(s, "QMX")
	if err := os.RemoveAll(s.o.ConfigDir); err != nil {
		t.Fatal(err)
	}
	plug(t, s.o.ConfigDir) // a file where the folder should be
	in := dummy("other")
	if _, err := s.EditRadio("QMX", in, true); err == nil {
		t.Error("no error from the edit")
	}
	if err := s.SetOn("QMX", false, true); err == nil {
		t.Error("no error from switching off")
	}
	if v := get(t, s, "QMX"); v.Radio != before.Radio || pidOf(s, "QMX") != pid || !proc.Alive(pid) {
		t.Errorf("view %+v", v)
	}
}

// inConflict sets up a radio whose TCP port another listener holds.
func inConflict(t *testing.T, s *Service) (port int, release func()) {
	t.Helper()
	port = testPort(t)
	in := dummy("QMX")
	in.TCPPort = port
	add(t, s, in)
	if err := s.SetOn("QMX", false, false); err != nil {
		t.Fatal(err)
	}
	l := hold(t, port)
	if err := s.SetOn("QMX", true, false); err != nil {
		t.Fatal(err)
	}
	v := waitState(t, s, "QMX", statePortConflict)
	if want := fmt.Sprintf("port %d is in use", port); v.Detail != want {
		t.Errorf("detail %q, want %q", v.Detail, want)
	}
	return port, func() { l.Close() }
}

func TestConflictIsNotResolvedByPatcc(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	port, release := inConflict(t, s)
	starts := logged(s, "QMX", "rigctld started")
	time.Sleep(300 * time.Millisecond) // several looks at the port
	if v := get(t, s, "QMX"); v.TCPPort != port || v.State != statePortConflict {
		t.Errorf("view %+v", v)
	}
	if pid := pidOf(s, "QMX"); pid != 0 || logged(s, "QMX", "rigctld started") != starts {
		t.Errorf("a rigctld was started (%d)", pid)
	}
	if n := logged(s, "QMX", "port conflict:"); n != 1 {
		t.Errorf("%d conflict lines", n)
	}
	release()
	if v := waitState(t, s, "QMX", stateReady); v.TCPPort != port {
		t.Errorf("port %d, want %d", v.TCPPort, port)
	}
	if logged(s, "QMX", "conflict ended") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
}

func TestMoveToNextFree(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	port, _ := inConflict(t, s)
	v, err := s.Move("QMX", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if v.TCPPort == port {
		t.Errorf("still port %d", port)
	}
	if got := waitState(t, s, "QMX", stateReady); got.TCPPort != v.TCPPort {
		t.Errorf("port %d, then %d", v.TCPPort, got.TCPPort)
	}
	if logged(s, "QMX", fmt.Sprintf("port changed %d -> %d by the operator", port, v.TCPPort)) != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
}

func TestMoveToGivenPort(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	add(t, s, dummy("QMX"))
	other := add(t, s, dummy("other"))
	if err := s.SetOn("other", false, false); err != nil {
		t.Fatal(err)
	}
	q := testPort(t)
	if v, err := s.Move("QMX", q, false); err != nil || v.TCPPort != q {
		t.Fatalf("port %d, %v; want %d", v.TCPPort, err, q)
	}
	waitState(t, s, "QMX", stateReady)

	held := testPort(t)
	hold(t, held)
	_, err := s.Move("QMX", held, false)
	wantCode(t, err, "port_busy")
	_, err = s.Move("QMX", other.TCPPort, false)
	wantCode(t, err, "port_busy")
	_, err = s.Move("QMX", 80, false)
	wantCode(t, err, "invalid")
	if v := get(t, s, "QMX"); v.TCPPort != q {
		t.Errorf("port %d after refused moves, want %d", v.TCPPort, q)
	}
}

// Some versions of the real Dummy report the transmit state only for a moment
// after it was set, so either wording may be in the log here. The exact ones are
// tested with the stub below.
func TestUnkeysBeforeStop(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	add(t, s, dummy("QMX"))
	v := waitState(t, s, "QMX", stateReady)
	c := rigctl.Client{Addr: v.Address}
	if err := c.SetPTT(true); err != nil {
		t.Fatal(err)
	}
	if err := s.Restart("QMX", false); err != nil {
		t.Fatal(err)
	}
	if logged(s, "QMX", "transmit ended")+logged(s, "QMX", "sent the command to unkey it") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
	waitState(t, s, "QMX", stateReady)
	if on, err := c.PTT(); on {
		t.Error("the radio transmits after the restart")
	} else if err != nil {
		t.Log("this Hamlib does not report the transmit state:", err)
	}
}

func TestStopAsksAndUnkeys(t *testing.T) {
	for _, c := range []struct {
		mode    string
		command bool   // "T 0" is sent
		says    string // in the log; "" = nothing about transmitting
	}{
		{"ok", false, ""},
		{"keyed", true, "the radio was transmitting; transmit ended"},
		{"noptt", true, "sent the command to unkey it to be safe"},
		{"stuck", true, "command to end that failed"},
	} {
		t.Run(c.mode, func(t *testing.T) {
			dir, commands := stubHamlib(t, c.mode)
			s := newSvc(t, dir)
			add(t, s, dummy("QMX"))
			// Also when the transmit state is unknown the radio is ready.
			waitState(t, s, "QMX", stateReady)
			pid := pidOf(s, "QMX")
			if err := s.SetOn("QMX", false, false); err != nil {
				t.Fatal(err)
			}
			if proc.Alive(pid) {
				t.Error("rigctld still runs")
			}
			got := received(t, commands)
			if !strings.Contains(got, "t\n") || strings.Contains(got, "T 0\n") != c.command {
				t.Errorf("sent %q", got)
			}
			if c.says == "" {
				if logged(s, "QMX", "before the stop") != 0 {
					t.Errorf("log: %v", s.Log("", 0))
				}
			} else if logged(s, "QMX", c.says) != 1 {
				t.Errorf("log: %v", s.Log("", 0))
			}
			if c.mode != "keyed" && logged(s, "QMX", "transmit ended") != 0 {
				t.Error("the log claims that transmit was ended")
			}
		})
	}
}

func TestNotAnswering(t *testing.T) {
	dir, _ := stubHamlib(t, "silent")
	s := newSvc(t, dir)
	add(t, s, dummy("QMX"))
	slowest := time.Duration(0)
	radios := func() RadioView {
		began := time.Now()
		v := get(t, s, "QMX")
		slowest = max(slowest, time.Since(began))
		return v
	}
	eventually(t, 10*time.Second, func() bool { return radios().State == stateNotAnswering })
	pid := pidOf(s, "QMX")
	if !proc.Alive(pid) {
		t.Error("rigctld does not run")
	}

	// Also while the silent rigctld is being stopped.
	stopped := make(chan error, 1)
	go func() { stopped <- s.SetOn("QMX", false, false) }()
	for done := false; !done; {
		select {
		case err := <-stopped:
			if err != nil {
				t.Error(err)
			}
			done = true
		case <-time.After(5 * time.Millisecond):
			radios()
		}
	}
	// One question to it takes 500 ms, so this shows that Radios asks nothing.
	if slowest >= 400*time.Millisecond {
		t.Errorf("Radios() took %v", slowest)
	}
	if proc.Alive(pid) {
		t.Error("rigctld still runs")
	}
	if n := logged(s, "QMX", "does not answer"); n != 1 {
		t.Errorf("%d lines about the silence", n)
	}
}

func TestAutomaticActionsChangeNoSetting(t *testing.T) {
	needFileAsPort(t)
	s := newSvc(t, needHamlib(t))
	in := dummy("QMX")
	in.Port = tempDevice(t)
	port := add(t, s, in).TCPPort
	before := radiosFile(t, s)
	waitState(t, s, "QMX", stateReady)

	pid := pidOf(s, "QMX")
	kill(t, pid)
	eventually(t, 5*time.Second, func() bool { return pidOf(s, "QMX") != pid })
	waitState(t, s, "QMX", stateReady)

	unplug(t, in.Port)
	waitState(t, s, "QMX", stateUnplugged)
	l := hold(t, port)
	plug(t, in.Port)
	waitState(t, s, "QMX", statePortConflict)
	l.Close()
	waitState(t, s, "QMX", stateReady)

	if after := radiosFile(t, s); after != before {
		t.Errorf("the stored file changed from\n%s\nto\n%s", before, after)
	}
}

// "." and ".." cannot be part of a URL path, so no page could name such a radio.
func TestDotNamesRefused(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	for _, name := range []string{".", "..", " .. "} {
		_, err := s.AddRadio(RadioInput{Name: name, Model: 1, Keying: "cat"})
		wantCode(t, err, "invalid")
	}
	if _, err := s.AddRadio(RadioInput{Name: "...", Model: 1, Keying: "cat"}); err != nil {
		t.Fatal(err)
	}
	_, err := s.EditRadio("...", RadioInput{Name: "..", Model: 1, Keying: "cat"}, true)
	wantCode(t, err, "invalid")
}
