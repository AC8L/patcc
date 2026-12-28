package testkit

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/testport"
	"github.com/AC8L/patcc/internal/xara"
)

func TestMain(m *testing.M) { Main(m) }

func say(t *testing.T, x Xara, option string) string {
	t.Helper()
	out, err := exec.Command(x.Path, option).Output()
	if err != nil {
		t.Fatalf("xara %s: %v", option, err)
	}
	return string(out)
}

func TestStandInXaraAnswers(t *testing.T) {
	x := NewXara(t, XaraOptions{})
	got, err := xara.Probe(context.Background(), x.Path)
	if err != nil {
		t.Fatal(err)
	}
	if want := (xara.Program{Path: x.Path, Version: "1.3.0", DriveMax: true}); got != want {
		t.Errorf("Probe: got %+v, want %+v", got, want)
	}
	devices := xara.ParseDevices(say(t, x, "--list-devices"))
	capture := []xara.Device{
		{ID: "AppleUSBAudioEngine:QRP Labs:QMX Transceiver:2110000:3", Name: "QMX Transceiver"},
		{ID: "com.vbaudio.vbcable:B6E6D02E-CD32-4C95-B60B-2FC2621CA4E0", Name: "VB-Cable, virtual"},
	}
	playback := []xara.Device{
		{ID: "AppleUSBAudioEngine:C-Media Electronics Inc.:USB PnP Sound Device:2112000:2,1", Name: "USB PnP Sound Device"},
		{ID: "BuiltInSpeakerDevice", Name: "Mac Studio Speakers"},
	}
	if !slices.Equal(devices.Capture, capture) || !slices.Equal(devices.Playback, playback) {
		t.Errorf("devices: %q", devices)
	}
	if runs := x.Runs(t); len(runs) != 0 {
		t.Errorf("questions were recorded as modem starts: %q", runs)
	}

	other := NewXara(t, XaraOptions{Version: "0.9", NoDriveMax: true, Devices: "alsa capture:\n  hw:1  (One)\n"})
	got, err = xara.Probe(context.Background(), other.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "0.9" || got.DriveMax {
		t.Errorf("Probe: %+v", got)
	}
	devices = xara.ParseDevices(say(t, other, "--list-devices"))
	if !slices.Equal(devices.Capture, []xara.Device{{ID: "hw:1", Name: "One"}}) || len(devices.Playback) != 0 {
		t.Errorf("devices: %q", devices)
	}
}

// modemRun is a stand-in xara that was started as a modem.
type modemRun struct {
	cmd    *exec.Cmd
	exited chan struct{}
	err    error // of Wait, once exited is closed
	stderr strings.Builder
}

func startModem(t *testing.T, x Xara, args ...string) *modemRun {
	t.Helper()
	r := &modemRun{cmd: exec.Command(x.Path, args...), exited: make(chan struct{})}
	r.cmd.Stderr = &r.stderr
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		r.err = r.cmd.Wait()
		close(r.exited)
	}()
	t.Cleanup(func() {
		r.cmd.Process.Kill()
		<-r.exited
	})
	return r
}

// status waits for the end of the program.
func (r *modemRun) status(t *testing.T) int {
	t.Helper()
	select {
	case <-r.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the program did not end")
	}
	var exit *exec.ExitError
	if errors.As(r.err, &exit) {
		return exit.ExitCode()
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	return 0
}

// connect connects as Pat does, trying until the modem takes the client: it
// takes a moment to listen, and to see that the client before has left.
func connect(t *testing.T, addr string) *fakepat.VaraClient {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		c, err := fakepat.DialVara(addr, "varahf", "N0CALL", 10*time.Second)
		if err == nil {
			t.Cleanup(c.Close)
			return c
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no " + what)
		}
	}
}

func TestStandInXaraAsModem(t *testing.T) {
	x := NewXara(t, XaraOptions{})
	port := testport.Block(t)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	args := []string{"--call", "N0CALL", "--capture", "a device: with, spaces", "--radio",
		"--port", strconv.Itoa(port), "--addr", "127.0.0.1", "--waveform", "legacy"}
	r := startModem(t, x, args...)

	c := connect(t, addr)
	if !slices.Contains(c.Lines(), "VERSION,1.3.0") {
		t.Errorf("lines: %q", c.Lines())
	}
	if err := c.Connect("W1AW"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.Lines(), "CONNECTED N0CALL W1AW 2300") {
		t.Errorf("lines: %q", c.Lines())
	}
	if err := c.Send([]byte("hello\rbye\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "DISCONNECTED", func() bool { return slices.Contains(c.Lines(), "DISCONNECTED") })

	// A second client of either port is turned away while the first is there.
	for _, p := range []int{port, port + 1} {
		other, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			t.Fatal(err)
		}
		other.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := other.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("second client of port %d was not closed: %v", p, err)
		}
		other.Close()
	}
	c.Close()
	connect(t, addr) // and the next is taken

	runs := x.Runs(t)
	if len(runs) != 1 || !slices.Equal(runs[0], args) {
		t.Errorf("runs: %q, want one of %q", runs, args)
	}

	if runtime.GOOS == "windows" {
		return // there a test cannot send one process an interrupt
	}
	if err := r.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if status := r.status(t); status != 0 {
		t.Errorf("status %d after SIGTERM", status)
	}
}

func TestStandInXaraFailsIsSlowAndDies(t *testing.T) {
	port := strconv.Itoa(testport.Block(t))
	addr := net.JoinHostPort("127.0.0.1", port)

	failing := NewXara(t, XaraOptions{Fail: "no such sound device"})
	r := startModem(t, failing, "--port", port)
	if status := r.status(t); status != 3 || r.stderr.String() != "no such sound device\n" {
		t.Errorf("Fail: status %d, %q", status, r.stderr.String())
	}
	if len(failing.Runs(t)) != 1 {
		t.Errorf("a failed start is a start: %q", failing.Runs(t))
	}

	// Slow is long, so that nothing but the end asked for can end it.
	if runtime.GOOS != "windows" {
		slow := NewXara(t, XaraOptions{Slow: 30 * time.Second})
		r = startModem(t, slow, "--port", port)
		waitFor(t, "start", func() bool { return len(slow.Runs(t)) == 1 })
		if conn, err := net.Dial("tcp", addr); err == nil {
			conn.Close()
			t.Error("Slow: it listens already")
		}
		r.cmd.Process.Signal(os.Interrupt)
		if status := r.status(t); status != 0 {
			t.Errorf("status %d after an interrupt", status)
		}
	}

	begun := time.Now()
	startModem(t, NewXara(t, XaraOptions{Slow: 300 * time.Millisecond}), "--port", port)
	connect(t, addr).Close()
	if took := time.Since(begun); took < 300*time.Millisecond {
		t.Errorf("Slow: answered after %s", took)
	}

	port = strconv.Itoa(testport.Block(t))
	dying := NewXara(t, XaraOptions{DieAfter: 2 * time.Second})
	r = startModem(t, dying, "--port", port)
	c := connect(t, net.JoinHostPort("127.0.0.1", port))
	select {
	case <-c.Closed():
	case <-time.After(10 * time.Second):
		t.Fatal("DieAfter: the connection stayed")
	}
	if status := r.status(t); status != 1 {
		t.Errorf("DieAfter: status %d", status)
	}
}
