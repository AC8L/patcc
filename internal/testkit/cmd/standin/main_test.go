package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/testkit"
)

// Each program that the stand-in is for does, under its name, what a trial run
// asks of it.
func TestStandsInByName(t *testing.T) {
	dir := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	built := filepath.Join(dir, "standin"+suffix)
	if out, err := exec.Command("go", "build", "-o", built, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	data, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	program := func(name string) string { return filepath.Join(dir, name+suffix) }
	for _, name := range []string{"rigctl", "rigctld", "pat"} {
		if err := os.WriteFile(program(name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	notes := `{"Version":"4.7.2","Models":["  2060  Lab599                 TX-500MP"],"Trial":true}`
	if err := os.WriteFile(filepath.Join(dir, "testkit.json"), []byte(notes), 0o644); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]struct{ arg, says string }{
		"rigctl":  {"-l", "TX-500MP"},
		"rigctld": {"--version", "Hamlib 4.7.2"},
		"pat":     {"version", "Pat v4.7.2"},
	} {
		out, err := exec.Command(program(name), want.arg).CombinedOutput()
		if err != nil || !strings.Contains(string(out), want.says) {
			t.Errorf("%s %s: %v, said %q, want %q", name, want.arg, err, out, want.says)
		}
	}

	// rigctld answers as a radio does.
	port := strconv.Itoa(testkit.FreePort(t))
	rigctld := exec.Command(program("rigctld"), "-m", "2060", "-t", port)
	if err := rigctld.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		rigctld.Process.Kill()
		rigctld.Wait()
	}()
	var conn net.Conn
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if conn, err = net.Dial("tcp", "127.0.0.1:"+port); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintln(conn, "f")
	if freq, err := bufio.NewReader(conn).ReadString('\n'); freq != "7074000\n" {
		t.Errorf("f: %q, %v", freq, err)
	}

	// Under another name it is no program.
	out, err := exec.Command(built).CombinedOutput()
	if err == nil {
		t.Errorf("standin under its own name succeeded: %q", out)
	}
}
