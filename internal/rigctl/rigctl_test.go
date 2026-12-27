package rigctl

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fake is a pretend rigctld: it answers each command line as answers says and
// reports what it received. It never answers a command it does not know.
func fake(t *testing.T, answers map[string]string) (Client, <-chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got := make(chan string, 16)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					got <- line
					conn.Write([]byte(answers[line]))
				}
			}()
		}
	}()
	return Client{Addr: l.Addr().String()}, got
}

func TestFreq(t *testing.T) {
	c, got := fake(t, map[string]string{"f\n": "7074000\n"})
	freq, err := c.Freq()
	if err != nil || freq != 7074000 {
		t.Fatalf("Freq() = %d, %v; want 7074000", freq, err)
	}
	if line := <-got; line != "f\n" {
		t.Errorf("sent %q", line)
	}
}

func TestPTTAndSet(t *testing.T) {
	c, got := fake(t, map[string]string{"t\n": "1\n", "T 0\n": "RPRT 0\n", "T 1\n": "RPRT 0\n"})
	on, err := c.PTT()
	if err != nil || !on {
		t.Fatalf("PTT() = %v, %v; want true", on, err)
	}
	if line := <-got; line != "t\n" {
		t.Errorf("sent %q", line)
	}
	for set, want := range map[bool]string{false: "T 0\n", true: "T 1\n"} {
		if err := c.SetPTT(set); err != nil {
			t.Fatalf("SetPTT(%v): %v", set, err)
		}
		if line := <-got; line != want {
			t.Errorf("SetPTT(%v) sent %q, want %q", set, line, want)
		}
	}
}

// Hamlib also reports 2 (transmitting from the microphone) and 3 (from data).
func TestPTTValues(t *testing.T) {
	for answer, want := range map[string]bool{"0\n": false, "2\n": true, "3\n": true} {
		c, _ := fake(t, map[string]string{"t\n": answer})
		if on, err := c.PTT(); err != nil || on != want {
			t.Errorf("PTT() on %q = %v, %v; want %v", answer, on, err, want)
		}
	}
}

func TestUnexpectedAnswer(t *testing.T) {
	c, _ := fake(t, map[string]string{"f\n": "junk\n", "t\n": "9\n", "T 0\n": "junk\n"})
	if _, err := c.Freq(); err == nil {
		t.Error("Freq(): no error")
	}
	if _, err := c.PTT(); err == nil {
		t.Error("PTT(): no error")
	}
	if err := c.SetPTT(false); err == nil {
		t.Error("SetPTT(): no error")
	}
}

func TestRPRTError(t *testing.T) {
	c, _ := fake(t, map[string]string{"f\n": "RPRT -9\n", "t\n": "RPRT -9\n", "T 1\n": "RPRT -9\n"})
	_, freqErr := c.Freq()
	_, pttErr := c.PTT()
	for name, err := range map[string]error{"Freq": freqErr, "PTT": pttErr, "SetPTT": c.SetPTT(true)} {
		if err == nil || !strings.Contains(err.Error(), "RPRT -9") {
			t.Errorf("%s: error %v, want one containing RPRT -9", name, err)
		}
	}
}

func TestSilentServerTimesOut(t *testing.T) {
	c, _ := fake(t, nil)
	c.Timeout = 300 * time.Millisecond
	began := time.Now()
	if _, err := c.Freq(); err == nil {
		t.Fatal("no error")
	}
	if took := time.Since(began); took >= time.Second {
		t.Errorf("took %v", took)
	}
}

func TestNobodyListening(t *testing.T) {
	addr := "127.0.0.1:" + strconv.Itoa(freePort(t))
	began := time.Now()
	if _, err := (Client{Addr: addr}).Freq(); err == nil {
		t.Fatal("no error")
	}
	if took := time.Since(began); took >= 3*time.Second {
		t.Errorf("took %v", took)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// Hamlib's pretend radio, which opens no device. It has no PTT of its own, so
// it is told to key over CAT; without that "t" can answer RPRT -11.
func TestRealDummy(t *testing.T) {
	name := "rigctld"
	if dir := os.Getenv("PATCC_HAMLIB_DIR"); dir != "" {
		name = filepath.Join(dir, name)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip("no rigctld:", err)
	}
	port := strconv.Itoa(freePort(t))
	cmd := exec.Command(path, "-m", "1", "-P", "RIG", "-T", "127.0.0.1", "-t", port)
	cmd.Dir = t.TempDir()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})

	c := Client{Addr: "127.0.0.1:" + port}
	freq, err := c.Freq()
	for end := time.Now().Add(10 * time.Second); err != nil && time.Now().Before(end); freq, err = c.Freq() {
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || freq != 145000000 {
		t.Fatalf("Freq() = %d, %v; want 145000000", freq, err)
	}
	if on, err := c.PTT(); err != nil || on {
		t.Fatalf("PTT() = %v, %v; want false", on, err)
	}
	if err := c.SetPTT(false); err != nil {
		t.Fatalf("SetPTT(false): %v", err)
	}
}

// A rigctld in VFO mode is asked about the VFO that the radio is on.
func TestVFOMode(t *testing.T) {
	c, got := fake(t, map[string]string{
		"f currVFO\n": "7074000\n", "t currVFO\n": "1\n", "T currVFO 0\n": "RPRT 0\n", "T currVFO 1\n": "RPRT 0\n",
	})
	c.VFOMode = true
	if freq, err := c.Freq(); err != nil || freq != 7074000 {
		t.Errorf("Freq() = %d, %v", freq, err)
	}
	if on, err := c.PTT(); err != nil || !on {
		t.Errorf("PTT() = %v, %v", on, err)
	}
	for _, on := range []bool{false, true} {
		if err := c.SetPTT(on); err != nil {
			t.Errorf("SetPTT(%v): %v", on, err)
		}
	}
	for _, want := range []string{"f currVFO\n", "t currVFO\n", "T currVFO 0\n", "T currVFO 1\n"} {
		if line := <-got; line != want {
			t.Errorf("sent %q, want %q", line, want)
		}
	}
}
