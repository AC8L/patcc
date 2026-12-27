// Package testkit holds the stand-ins that tests of several packages share: a
// pretend Hamlib, a pretend Pat and the options of a Service that reaches only
// these. It is imported by tests only.
//
// The pretend Hamlib is the test binary itself, run under the names of Hamlib's
// programs, so a package that uses it calls Main from its TestMain.
package testkit

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The ways in which the stand-in rigctld behaves.
const (
	RigOK     = "ok"     // it answers as a radio that receives on 7.074 MHz
	RigSilent = "silent" // it takes connections and commands and never answers
)

const (
	envMode     = "PATCC_TESTKIT_MODE"
	envCommands = "PATCC_TESTKIT_COMMANDS" // file to which rigctld adds each command it gets
	envRuns     = "PATCC_TESTKIT_RUNS"     // file to which rigctld adds its arguments when run
	envModels   = "PATCC_TESTKIT_MODELS"   // lines that rigctl lists as well
	envHang     = "PATCC_TESTKIT_HANG"     // file that rigctl makes before it hangs
)

// Main is the whole of a TestMain: under the names of Hamlib's programs the
// test binary stands in for them, and otherwise it runs the tests.
func Main(m *testing.M) {
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "rigctl":
		if path := os.Getenv(envHang); path != "" {
			addLine(path, "hanging")
			time.Sleep(time.Minute) // never outlive a test run that was killed
			os.Exit(4)
		}
		fmt.Println(" Rig #  Mfg                    Model                   Version         Status      Macro")
		fmt.Println("     1  Hamlib                 Dummy                   20240709.0      Stable      RIG_MODEL_DUMMY")
		fmt.Println("  2057  QRPLabs                QMX                     20240101.0      Stable      RIG_MODEL_QRPLABS_QMX")
		if more := os.Getenv(envModels); more != "" {
			fmt.Println(more)
		}
		os.Exit(0)
	case "rigctld":
		rigctld()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func rigctld() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("rigctld Hamlib 9.9.9 stub")
		return
	}
	addLine(os.Getenv(envRuns), strings.Join(args, " "))
	var port string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-t" {
			port = args[i+1]
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
	// Never outlive a test run that was killed.
	time.AfterFunc(time.Minute, func() { os.Exit(4) })
	answers := map[string]string{"f": "7074000\n", "t": "0\n", "T 0": "RPRT 0\n"}
	if os.Getenv(envMode) == RigSilent {
		answers = nil
	}
	if slices.Contains(args, "--vfo") { // then every command names the VFO
		answers = map[string]string{"f currVFO": "7074000\n", "t currVFO": "0\n", "T currVFO 0": "RPRT 0\n"}
	}
	fmt.Println("stub: serving")
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			lines := bufio.NewScanner(conn)
			for lines.Scan() {
				addLine(os.Getenv(envCommands), lines.Text())
				io.WriteString(conn, answers[lines.Text()])
			}
		}()
	}
}

func addLine(path, line string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, line)
		f.Close()
	}
}

func readLines(t testing.TB, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// MoreModels has the stand-in for rigctl list these lines of "rigctl -l" too,
// until the test ends.
func MoreModels(t testing.TB, lines ...string) {
	t.Helper()
	t.Setenv(envModels, strings.Join(lines, "\n"))
}

// HangRigctl has the stand-in for rigctl answer nothing, until the test ends.
// hanging says whether one has been run.
func HangRigctl(t testing.TB) (hanging func() bool) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hanging")
	t.Setenv(envHang, path)
	return func() bool { return len(readLines(t, path)) > 0 }
}

// Hamlib is a folder of stand-ins for Hamlib's programs.
type Hamlib struct {
	Dir            string
	runs, commands string
}

// NewHamlib makes a Hamlib whose rigctld behaves as mode says.
func NewHamlib(t testing.TB, mode string) Hamlib {
	t.Helper()
	notes := t.TempDir()
	h := Hamlib{
		Dir:      t.TempDir(),
		runs:     filepath.Join(notes, "runs"),
		commands: filepath.Join(notes, "commands"),
	}
	standIn(t, h.Dir, "rigctl")
	standIn(t, h.Dir, "rigctld")
	t.Setenv(envMode, mode)
	t.Setenv(envRuns, h.runs)
	t.Setenv(envCommands, h.commands)
	t.Setenv("GORACE", "atexit_sleep_ms=0") // under -race a program lingers for 1 s otherwise
	return h
}

// Runs are the arguments of each rigctld that was run, --version apart. The
// file that holds them is there only once one has been run.
func (h Hamlib) Runs(t testing.TB) []string { return readLines(t, h.runs) }

// Commands are the commands the stand-ins for rigctld have got.
func (h Hamlib) Commands(t testing.TB) []string { return readLines(t, h.commands) }

// standIn puts the test binary into dir under the name of the program that it
// stands in for.
func standIn(t testing.TB, dir, name string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	// On Windows a program started through a link runs under the name of the
	// file linked to, and there patcc knows a leftover only by its name.
	if runtime.GOOS != "windows" && os.Symlink(self, path) == nil {
		return
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
}
