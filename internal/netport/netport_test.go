package netport

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// hold listens on a port the system picks, until the test ends.
func hold(t *testing.T) (net.Listener, int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l, l.Addr().(*net.TCPAddr).Port
}

func TestFreeAndBusy(t *testing.T) {
	l, p := hold(t)
	if Free(p) {
		t.Errorf("Free(%d) = true while it is listened on", p)
	}
	l.Close()
	if !Free(p) {
		t.Errorf("Free(%d) = false after the listener closed", p)
	}
}

func TestFreeOutOfRange(t *testing.T) {
	for _, p := range []int{-1, 0, 65536} {
		if Free(p) {
			t.Errorf("Free(%d) = true, want false", p)
		}
	}
}

func TestNextFreeSkips(t *testing.T) {
	_, p := hold(t)
	got, err := NextFree(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got <= p {
		t.Errorf("NextFree(%d) = %d, want more than the held port", p, got)
	}

	l, q := hold(t)
	l.Close()
	got, err = NextFree(q, map[int]bool{q: true})
	if err != nil {
		t.Fatal(err)
	}
	if got <= q {
		t.Errorf("NextFree(%d) skipping it = %d, want more", q, got)
	}
}

func TestNextFreeRunsOut(t *testing.T) {
	if got, err := NextFree(65535, map[int]bool{65535: true}); err == nil {
		t.Errorf("NextFree = %d, want an error", got)
	}
}

// Two rigctld processes can share a port without an error on some systems, so
// a port with a real rigctld on it must be reported busy.
func TestBusyWhenSharedPort(t *testing.T) {
	name := "rigctld"
	if dir := os.Getenv("PATCC_HAMLIB_DIR"); dir != "" {
		name = filepath.Join(dir, name)
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("Hamlib not found: %v", err)
	}
	l, p := hold(t)
	l.Close()

	cmd := exec.Command(bin, "-m", "1", "-T", "127.0.0.1", "-t", strconv.Itoa(p))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(p))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rigctld did not answer on %s: %v", addr, err)
		}
	}
	if Free(p) {
		t.Errorf("Free(%d) = true while rigctld listens on it", p)
	}
}
