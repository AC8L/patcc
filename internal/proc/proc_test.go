package proc

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const childEnv = "PATCC_TEST_CHILD"

// The test binary is its own child: childEnv says what to do.
func TestMain(m *testing.M) {
	if mode := os.Getenv(childEnv); mode != "" {
		child(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func child(mode string) {
	switch mode {
	case "echo3":
		fmt.Println("one")
		fmt.Fprintln(os.Stderr, "two")
		fmt.Println("three")
	case "sleep":
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		fmt.Println("up")
		select {
		case <-c:
			fmt.Println("bye")
		case <-time.After(60 * time.Second):
		}
	case "deaf":
		signal.Ignore(os.Interrupt, syscall.SIGTERM)
		fmt.Println("up")
		time.Sleep(60 * time.Second)
	case "exit7":
		os.Exit(7)
	case "noeol":
		fmt.Print("one\r\ntwo")
	case "long":
		fmt.Print(strings.Repeat("a", maxLine) + "tail\n")
	case "orphan":
		// Leaves behind a process that holds the output pipe open.
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), childEnv+"=deaf")
		cmd.Stdout = os.Stdout
		if err := cmd.Start(); err != nil {
			os.Exit(1)
		}
		fmt.Println("orphan", cmd.Process.Pid)
	}
}

func start(t *testing.T, mode string, keep int, args ...string) *Proc {
	t.Helper()
	p, err := Start(Spec{
		Path: os.Args[0],
		Args: args,
		// Under -race a program sleeps 1 s as it exits, which would count
		// against the times measured here.
		Env: append(os.Environ(), childEnv+"="+mode, "GORACE=atexit_sleep_ms=0"),
		Dir: t.TempDir(),
	}, keep)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Stop(0) })
	return p
}

func wait(t *testing.T, p *Proc, within time.Duration) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(within):
		t.Fatalf("still running after %v; output %q", within, p.Output())
	}
}

func waitLine(t *testing.T, p *Proc, prefix string) string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		for _, line := range p.Output() {
			if strings.HasPrefix(line, prefix) {
				return line
			}
		}
	}
	t.Fatalf("no line %q; output %q", prefix, p.Output())
	return ""
}

func checkOutput(t *testing.T, p *Proc, want ...string) {
	t.Helper()
	if got := p.Output(); !slices.Equal(got, want) {
		t.Errorf("Output() = %q, want %q", got, want)
	}
}

func TestOutputAndExit(t *testing.T) {
	p := start(t, "echo3", 10)
	wait(t, p, 10*time.Second)
	checkOutput(t, p, "one", "two", "three")
	if got := p.ExitCode(); got != 0 {
		t.Errorf("ExitCode() = %d, want 0", got)
	}
}

func TestExitCode(t *testing.T) {
	p := start(t, "exit7", 10)
	wait(t, p, 10*time.Second)
	if got := p.ExitCode(); got != 7 {
		t.Errorf("ExitCode() = %d, want 7", got)
	}
}

func TestRingKeepsLast(t *testing.T) {
	p := start(t, "echo3", 2)
	wait(t, p, 10*time.Second)
	checkOutput(t, p, "two", "three")
}

func TestUnfinishedAndCRLFLines(t *testing.T) {
	p := start(t, "noeol", 10)
	wait(t, p, 10*time.Second)
	checkOutput(t, p, "one", "two")
}

func TestLongLineIsSplit(t *testing.T) {
	p := start(t, "long", 10)
	wait(t, p, 10*time.Second)
	checkOutput(t, p, strings.Repeat("a", maxLine), "tail")
}

func TestOrphanHoldingPipe(t *testing.T) {
	p := start(t, "orphan", 10)
	line := waitLine(t, p, "orphan ")
	pid, err := strconv.Atoi(strings.TrimPrefix(line, "orphan "))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if orphan, err := os.FindProcess(pid); err == nil {
			orphan.Kill()
		}
	})
	wait(t, p, 5*time.Second)
	if got := p.ExitCode(); got != 0 {
		t.Errorf("ExitCode() = %d, want 0", got)
	}
}

func TestStopIsGentle(t *testing.T) {
	p := start(t, "sleep", 10)
	waitLine(t, p, "up")
	began := time.Now()
	p.Stop(3 * time.Second)
	if took := time.Since(began); took >= time.Second {
		t.Errorf("Stop took %v", took)
	}
	select {
	case <-p.Done():
	default:
		t.Fatal("Stop returned before Done")
	}
	if runtime.GOOS != "windows" { // there Stop is a kill
		checkOutput(t, p, "up", "bye")
	}
	p.Stop(3 * time.Second) // again, on an exited process
}

func TestStopKillsAfterGrace(t *testing.T) {
	p := start(t, "deaf", 10)
	waitLine(t, p, "up")
	began := time.Now()
	p.Stop(300 * time.Millisecond)
	took := time.Since(began)
	if took >= 2*time.Second {
		t.Errorf("Stop took %v", took)
	}
	if runtime.GOOS != "windows" {
		if took < 300*time.Millisecond {
			t.Errorf("Stop killed after %v, before the grace time", took)
		}
		if got := p.ExitCode(); got != -1 {
			t.Errorf("ExitCode() = %d, want -1", got)
		}
	}
	if Alive(p.PID()) {
		t.Error("Alive() = true after Stop")
	}
}

func TestStopFromSeveralGoroutines(t *testing.T) {
	p := start(t, "sleep", 10)
	waitLine(t, p, "up")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			p.Stop(3 * time.Second)
			p.Output()
			p.ExitCode()
		})
	}
	wg.Wait()
}

func TestInterrupt(t *testing.T) {
	p := start(t, "sleep", 10)
	waitLine(t, p, "up")
	if err := p.Interrupt(); err != nil {
		t.Fatal(err)
	}
	wait(t, p, 2*time.Second)
	checkOutput(t, p, "up", "bye")
	if err := p.Interrupt(); err == nil {
		t.Error("Interrupt() on an exited process: no error")
	}
}

func TestAlive(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Error("Alive(own pid) = false")
	}
	for _, pid := range []int{0, -1} {
		if Alive(pid) {
			t.Errorf("Alive(%d) = true", pid)
		}
		if got := CommandLine(pid); got != "" {
			t.Errorf("CommandLine(%d) = %q", pid, got)
		}
	}
}

func TestCommandLine(t *testing.T) {
	// ps cuts the line to this width unless told not to.
	t.Setenv("COLUMNS", "40")
	last := strings.Repeat("x", 200)
	p := start(t, "sleep", 10, last)
	waitLine(t, p, "up")
	got := CommandLine(p.PID())
	if base := filepath.Base(os.Args[0]); !strings.Contains(got, base) {
		t.Errorf("CommandLine() = %q, want it to contain %q", got, base)
	}
	if runtime.GOOS != "windows" && !strings.HasSuffix(got, " "+last) { // there only the image name
		t.Errorf("CommandLine() = %q, want the whole line", got)
	}
	p.Stop(3 * time.Second)
	if got := CommandLine(p.PID()); got != "" {
		t.Errorf("CommandLine() after Stop = %q", got)
	}
}

func TestStartError(t *testing.T) {
	if p, err := Start(Spec{Path: filepath.Join(t.TempDir(), "absent")}, 10); err == nil {
		t.Fatalf("Start of a missing program: no error, pid %d", p.PID())
	}
}

// A line of exactly maxLine is one line, however the writes cut it.
func TestRingFullLine(t *testing.T) {
	full := strings.Repeat("a", maxLine)
	for name, writes := range map[string][]string{
		"one write":     {full + "\nb\n"},
		"newline later": {full, "\nb\n"},
		"two halves":    {full[:100], full[100:] + "\n", "b\n"},
	} {
		r := ring{keep: 10}
		for _, w := range writes {
			r.Write([]byte(w))
		}
		if got := r.lines(); !slices.Equal(got, []string{full, "b"}) {
			t.Errorf("%s: %d lines, want the full one and b", name, len(got))
		}
	}
}
