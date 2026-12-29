// Package testkit holds the stand-ins that tests of several packages share: a
// pretend Hamlib, a pretend Pat (as a server and as a program), a pretend xara,
// a pretend xdg-open, a set of them packed as patcc carries programs, and the
// options of a Service that reaches only these. It is imported by tests only,
// and by cmd/standin.
//
// The pretend Hamlib is the test binary itself, run under the names of Hamlib's
// programs, so a package that uses it calls Main from its TestMain, or StandIn
// if it has a TestMain of its own. A trial run, which has no test binary, takes
// the program of cmd/standin instead.
package testkit

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/carried"
)

// The ways in which the stand-in rigctld behaves.
const (
	RigOK     = "ok"     // it answers as a radio that receives on 7.074 MHz
	RigSilent = "silent" // it takes connections and commands and never answers
	RigNoPTT  = "noptt"  // as RigOK, but it refuses to key the radio and to unkey it
)

// The ways in which the stand-in xdg-open behaves.
const (
	BrowserOpens = "opens" // it ends at once, and all is well
	BrowserFails = "fails" // it finds no browser
	BrowserStays = "stays" // it does not end, as when it becomes the browser
)

const (
	envMode   = "PATCC_TESTKIT_MODE"
	envModels = "PATCC_TESTKIT_MODELS" // lines that rigctl lists as well
	envHang   = "PATCC_TESTKIT_HANG"   // file that rigctl makes before it hangs
)

// notesName is a file beside the stand-ins that says which Hamlib they are. It
// is a file and not a variable so that two Hamlibs of one test differ, and so
// that it can be copied with the programs.
const notesName = "testkit.json"

type notes struct {
	Runs     string   // file to which rigctld and xdg-open add their arguments when run, and pat its XDG variables
	Commands string   // file to which rigctld adds each command it gets, xara each question, pat each start and xdg-open its process id
	Version  string   // what rigctld says after "Hamlib", and pat after "Pat v"
	Models   []string // lines that rigctl lists as well
	Broken   string   // what rigctl says before it fails; "" to list its models
	Trial    bool     // of a trial run: rigctld and xara serve for hours, not for a minute
	Xara     XaraOptions
	Browser  string // how xdg-open behaves
}

// besideNotes are the notes in the folder of the program that runs.
func besideNotes() (n notes, ok bool) {
	program := os.Args[0]
	if path, err := exec.LookPath(program); err == nil { // it was started by its bare name
		program = path
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(program), notesName))
	if err != nil {
		return n, false
	}
	return n, json.Unmarshal(data, &n) == nil
}

// Main is the whole of a TestMain: under the names of Hamlib's programs the
// test binary stands in for them, and otherwise it runs the tests.
func Main(m *testing.M) {
	standInAs()
	os.Exit(m.Run())
}

// StandIn is for a test binary with a TestMain of its own that also stands in
// for programs: it serves the stand-ins of NewHamlib, and those only, and then
// does not return. Call it from an init of a test file.
func StandIn() {
	if _, ok := besideNotes(); ok {
		standInAs()
	}
}

// Run is the whole of cmd/standin: it stands in for the program that it is
// named as, and exits. Under another name it returns.
func Run() { standInAs() }

// standInAs serves the program whose name the test binary runs under, and exits.
// Under another name it returns.
func standInAs() {
	n, _ := besideNotes()
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "rigctl":
		if n.Broken != "" {
			fmt.Fprintln(os.Stderr, n.Broken)
			os.Exit(1)
		}
		if path := os.Getenv(envHang); path != "" {
			addLine(path, "hanging")
			time.Sleep(time.Minute) // never outlive a test run that was killed
			os.Exit(4)
		}
		fmt.Println(" Rig #  Mfg                    Model                   Version         Status      Macro")
		fmt.Println("     1  Hamlib                 Dummy                   20240709.0      Stable      RIG_MODEL_DUMMY")
		fmt.Println("  2057  QRPLabs                QMX                     20240101.0      Stable      RIG_MODEL_QRPLABS_QMX")
		for _, line := range n.Models {
			fmt.Println(line)
		}
		if more := os.Getenv(envModels); more != "" {
			fmt.Println(more)
		}
		os.Exit(0)
	case "rigctld":
		rigctld(n)
		os.Exit(0)
	case "pat":
		if len(os.Args) > 1 && os.Args[1] == "http" && n.Commands != "" {
			interrupted := make(chan os.Signal, 1)
			signal.Notify(interrupted, os.Interrupt)
			addLine(n.Commands, strings.Join(os.Args[1:], " "))
			select {
			case <-interrupted:
			case <-time.After(time.Minute): // never outlive a test run that was killed
			}
			os.Exit(0)
		}
		if !slices.Equal(os.Args[1:], []string{"version"}) {
			fmt.Fprintln(os.Stderr, "this stand-in for pat only knows \"version\"")
			os.Exit(2)
		}
		for _, name := range xdgVariables {
			addLine(n.Runs, name+"="+os.Getenv(name))
		}
		fmt.Printf("Pat v%s (stub)\n", n.Version)
		os.Exit(0)
	case "xara":
		standInXara(n)
		os.Exit(0)
	case "xdg-open":
		addLine(n.Commands, strconv.Itoa(os.Getpid()))
		addLine(n.Runs, strings.Join(os.Args[1:], " "))
		fmt.Println("stub: this goes nowhere")
		switch n.Browser {
		case BrowserFails:
			os.Exit(3)
		case BrowserStays:
			time.Sleep(time.Minute) // never outlive a test run that was killed
		}
		os.Exit(0)
	}
}

// xdgVariables say where Pat keeps its files.
var xdgVariables = []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"}

func rigctld(n notes) {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		if n.Version == "" {
			n.Version = "9.9.9 stub"
		}
		fmt.Println("rigctld Hamlib " + n.Version)
		return
	}
	addLine(n.Runs, strings.Join(args, " "))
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
	// Never outlive a test run, or a trial run, that was killed.
	life := time.Minute
	if n.Trial {
		life = 4 * time.Hour
	}
	time.AfterFunc(life, func() { os.Exit(4) })
	answers := map[string]string{"f": "7074000\n", "t": "0\n", "T 0": "RPRT 0\n"}
	switch os.Getenv(envMode) {
	case RigSilent:
		answers = nil
	case RigNoPTT:
		answers["T 0"] = "RPRT -11\n"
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
				addLine(n.Commands, lines.Text())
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
	Dir   string
	notes notes
}

// NewHamlib makes a Hamlib whose rigctld behaves as mode says.
func NewHamlib(t testing.TB, mode string) Hamlib {
	t.Helper()
	return NewHamlibWith(t, mode)
}

// NewHamlibWith is NewHamlib with a rigctl that lists these lines of
// "rigctl -l" besides the usual ones. The mode is that of the newest Hamlib
// for all of a test's.
func NewHamlibWith(t testing.TB, mode string, extraModels ...string) Hamlib {
	t.Helper()
	dir := t.TempDir()
	h := Hamlib{
		Dir: t.TempDir(),
		notes: notes{
			Runs:     filepath.Join(dir, "runs"),
			Commands: filepath.Join(dir, "commands"),
			Models:   extraModels,
		},
	}
	standIn(t, h.Dir, "rigctl")
	standIn(t, h.Dir, "rigctld")
	h.writeNotes(t)
	t.Setenv(envMode, mode)
	t.Setenv("GORACE", "atexit_sleep_ms=0") // under -race a program lingers for 1 s otherwise
	return h
}

// SetVersion has the stand-in for rigctld name itself "Hamlib " and then
// version, for example "4.7.2 main", instead of "9.9.9 stub".
func (h *Hamlib) SetVersion(t testing.TB, version string) {
	t.Helper()
	h.notes.Version = version
	h.writeNotes(t)
}

// BreakRigctl has the stand-in for rigctl of this Hamlib alone say message and
// exit with an error.
func (h *Hamlib) BreakRigctl(t testing.TB, message string) {
	t.Helper()
	h.notes.Broken = message
	h.writeNotes(t)
}

func (h Hamlib) writeNotes(t testing.TB) {
	t.Helper()
	data, err := json.Marshal(h.notes)
	if err == nil {
		err = os.WriteFile(filepath.Join(h.Dir, notesName), data, 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Runs are the arguments of each rigctld that was run, --version apart. The
// file that holds them is there only once one has been run.
func (h Hamlib) Runs(t testing.TB) []string { return readLines(t, h.notes.Runs) }

// Commands are the commands the stand-ins for rigctld have got.
func (h Hamlib) Commands(t testing.TB) []string { return readLines(t, h.notes.Commands) }

// PatProgram is a folder with a stand-in for the program pat. It answers "pat
// version", and as "pat http" it serves nothing and waits to be interrupted.
type PatProgram struct {
	Dir   string
	notes notes
}

// NewPatProgram makes a pat that names itself "Pat v" and then version.
func NewPatProgram(t testing.TB, version string) PatProgram {
	t.Helper()
	dir := t.TempDir()
	p := PatProgram{Dir: t.TempDir(), notes: notes{Runs: filepath.Join(dir, "runs"),
		Commands: filepath.Join(dir, "starts"), Version: version}}
	standIn(t, p.Dir, "pat")
	Hamlib{Dir: p.Dir, notes: p.notes}.writeNotes(t)
	return p
}

// Env is what each "pat version" was given of the XDG variables, a line
// "NAME=value" for each.
func (p PatProgram) Env(t testing.TB) []string { return readLines(t, p.notes.Runs) }

// Path is the stand-in program.
func (p PatProgram) Path() string { return programPath(p.Dir, "pat") }

// Starts are the arguments of each start as a service.
func (p PatProgram) Starts(t testing.TB) []string { return readLines(t, p.notes.Commands) }

// Browser is a folder with a stand-in for the program xdg-open, which opens no
// browser.
type Browser struct {
	Dir   string
	notes notes
}

// NewBrowser makes an xdg-open that behaves as mode says.
func NewBrowser(t testing.TB, mode string) Browser {
	t.Helper()
	dir := t.TempDir()
	b := Browser{Dir: t.TempDir(), notes: notes{Runs: filepath.Join(dir, "runs"),
		Commands: filepath.Join(dir, "pids"), Browser: mode}}
	standIn(t, b.Dir, "xdg-open")
	Hamlib{Dir: b.Dir, notes: b.notes}.writeNotes(t)
	return b
}

// Opened are the arguments of each run: the addresses that were opened.
func (b Browser) Opened(t testing.TB) []string { return readLines(t, b.notes.Runs) }

// PIDs are the process ids of the runs.
func (b Browser) PIDs(t testing.TB) []string { return readLines(t, b.notes.Commands) }

// IsStandIn says whether the program at path is one of the stand-ins.
func IsStandIn(path string) bool {
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), notesName)); err != nil {
		return false
	}
	if runtime.GOOS == "windows" { // there it is a copy
		return true
	}
	self, err := os.Executable()
	if err != nil {
		return false
	}
	program, err := os.Stat(self)
	if err != nil {
		return false
	}
	found, err := os.Stat(path)
	return err == nil && os.SameFile(program, found)
}

// Carried packs a set of carried programs and opens it: the files of dirs[i],
// all of them, are those of components[i], and "" gives a component none.
func Carried(t testing.TB, components []carried.Component, dirs ...string) carried.Set {
	t.Helper()
	m := carried.Manifest{Components: components}
	files := map[string]string{}
	for i, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir) // the programs and what they need
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			path := components[i].ID + "/" + e.Name()
			m.Files = append(m.Files, carried.File{Path: path})
			files[path] = filepath.Join(dir, e.Name())
		}
	}
	payload := t.TempDir()
	if err := carried.Pack(payload, m, files); err != nil {
		t.Fatal(err)
	}
	set, err := carried.Open(os.DirFS(payload))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// standIn puts the test binary into dir under the name of the program that it
// stands in for.
func standIn(t testing.TB, dir, name string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := programPath(dir, name)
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

// programPath is the file of a program in dir.
func programPath(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}
