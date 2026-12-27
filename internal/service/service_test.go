package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/netport"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/rigctl"
	"github.com/AC8L/patcc/internal/store"
)

const (
	stubMode = "PATCC_TEST_STUB_MODE" // how the stub rigctld behaves
	stubLog  = "PATCC_TEST_STUB_LOG"  // file to which it adds each command it gets
)

// Under the names of Hamlib's programs the test binary is a stand-in for them.
func TestMain(m *testing.M) {
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "rigctl":
		fmt.Println(" Rig #  Mfg                    Model                   Version         Status      Macro")
		fmt.Println("     1  Hamlib                 Dummy                   20240709.0      Stable      RIG_MODEL_DUMMY")
		fmt.Println("  2057  QRPLabs                QMX                     20240101.0      Stable      RIG_MODEL_QRPLABS_QMX")
		os.Exit(0)
	case "rigctld":
		stubRigctld()
		os.Exit(0)
	case "pat":
		stubPat()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func stubRigctld() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("rigctld Hamlib 9.9.9 stub")
		return
	}
	mode := os.Getenv(stubMode)
	if mode == "exit" {
		fmt.Println("stub: no radio")
		os.Exit(3)
	}
	if strings.HasPrefix(mode, "refused") {
		fmt.Println(`rig_open: cannot set RTS with hardware handshake "/dev/x"`)
	}
	if mode == "refused, exit" {
		os.Exit(2)
	}
	var port string
	for i, a := range args[:len(args)-1] {
		if a == "-t" {
			port = args[i+1]
		}
	}
	// Never outlive a test run that was killed.
	time.AfterFunc(time.Minute, func() { os.Exit(4) })
	switch mode {
	case "slow": // as a rigctld that opens its radio before it takes connections
		time.Sleep(400 * time.Millisecond)
	case "deaf": // it runs and never takes a connection
		select {}
	}
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
	answers := map[string]string{"f": "7074000\n", "t": "0\n", "T 0": "RPRT 0\n"}
	switch mode {
	case "silent":
		answers = nil
	case "noptt":
		answers["t"] = "RPRT -11\n"
	case "keyed":
		answers["t"] = "1\n"
	case "stuck":
		answers["t"], answers["T 0"] = "1\n", "RPRT -9\n"
	case "refused": // as rigctld does when it could not open the radio
		answers = map[string]string{"f": "RPRT -6\n", "t": "RPRT -6\n", "T 0": "RPRT -6\n"}
	}
	if slices.Contains(args, "--vfo") {
		answers = inVFOModeAnswers(answers)
	}
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			lines := bufio.NewScanner(conn)
			for lines.Scan() {
				if path := os.Getenv(stubLog); path != "" {
					f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
					if err == nil {
						fmt.Fprintln(f, lines.Text())
						f.Close()
					}
				}
				io.WriteString(conn, answers[lines.Text()])
			}
		}()
	}
}

// inVFOModeAnswers are the answers of a rigctld in VFO mode: it takes the VFO
// after the command's letter, and gives no answer to a command without one.
func inVFOModeAnswers(answers map[string]string) map[string]string {
	with := map[string]string{}
	for cmd, answer := range answers {
		letter, rest, _ := strings.Cut(cmd, " ")
		with[strings.TrimSpace(letter+" currVFO "+rest)] = answer
	}
	return with
}

// standIn puts the test binary into dir under the name of the program that it
// stands in for, and returns its path.
func standIn(t *testing.T, dir, name string) string {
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
		return path
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// stubHamlib makes a Hamlib folder of stand-ins whose rigctld behaves as mode
// says, and returns it with the file in which the commands are noted.
func stubHamlib(t *testing.T, mode string) (dir, commands string) {
	t.Helper()
	dir = t.TempDir()
	for _, name := range []string{"rigctl", "rigctld"} {
		standIn(t, dir, name)
	}
	commands = filepath.Join(t.TempDir(), "commands")
	t.Setenv(stubMode, mode)
	t.Setenv(stubLog, commands)
	t.Setenv("GORACE", "atexit_sleep_ms=0") // under -race a program lingers for 1 s otherwise
	return dir, commands
}

// needHamlib returns the folder of the installed Hamlib.
func needHamlib(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("PATCC_HAMLIB_DIR"); dir != "" {
		return dir
	}
	path, err := exec.LookPath("rigctld")
	if err != nil {
		t.Skip("no rigctld:", err)
	}
	return filepath.Dir(path)
}

var portBlock atomic.Int32

// testPort returns a free TCP port with room for a few more after it. The
// numbers start at 45900, away from the radio control programs of this machine.
func testPort(t *testing.T) int {
	t.Helper()
	for range 300 {
		port := 45900 + 10*int(portBlock.Add(1)%300)
		if netport.Free(port) {
			return port
		}
	}
	t.Fatal("no free port for the test")
	return 0
}

func hold(t *testing.T, port int) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", address(port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func testTimings() Timings {
	return Timings{
		PortPoll:     50 * time.Millisecond,
		FreqPoll:     50 * time.Millisecond,
		StopGrace:    3 * time.Second,
		BackoffMin:   100 * time.Millisecond,
		BackoffMax:   400 * time.Millisecond,
		RigTimeout:   500 * time.Millisecond,
		PatPoll:      50 * time.Millisecond,
		PatStopGrace: time.Second,
		ReloadPoll:   10 * time.Millisecond,
		ReloadWait:   10 * time.Second,
		RigctldWait:  5 * time.Second,
	}
}

// testOptions are the options of a service that uses the Hamlib in hamlibDir
// and reaches no Pat.
func testOptions(t *testing.T, hamlibDir string) Options {
	t.Helper()
	env := map[string]string{
		"PATCC_PAT_ADDR":   "http://127.0.0.1:1",
		"PATCC_FIRST_PORT": strconv.Itoa(testPort(t)),
		"PATCC_HAMLIB_DIR": hamlibDir,
	}
	return Options{
		ConfigDir: filepath.Join(t.TempDir(), "config"),
		StateDir:  filepath.Join(t.TempDir(), "state"),
		Env:       func(name string) string { return env[name] },
		LookPath:  func(string) (string, error) { return "", exec.ErrNotFound },
		Timings:   testTimings(),
	}
}

func startSvc(t *testing.T, o Options) *Service {
	t.Helper()
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		if entries := runEntries(t, o.StateDir); len(entries) > 0 {
			t.Errorf("still recorded as running after Close: %v", entries)
		}
	})
	s.Start(context.Background())
	return s
}

func newSvc(t *testing.T, hamlibDir string) *Service {
	t.Helper()
	return startSvc(t, testOptions(t, hamlibDir))
}

func runEntries(t *testing.T, stateDir string) []runEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(stateDir, runFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var entries []runEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

func eventually(t *testing.T, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not happen in time")
		}
	}
}

// listening waits until a program takes connections at the address.
func listening(t *testing.T, addr string) {
	t.Helper()
	eventually(t, 5*time.Second, func() bool {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	})
}

func get(t *testing.T, s *Service, name string) RadioView {
	t.Helper()
	for _, r := range s.Radios() {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no radio %q", name)
	return RadioView{}
}

func waitState(t *testing.T, s *Service, name, state string) RadioView {
	t.Helper()
	var last RadioView
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if last = get(t, s, name); last.State == state {
			return last
		}
	}
	for _, e := range s.Log("", 0) {
		t.Log(e.Radio, e.Text)
	}
	if lines, err := s.Output(name); err == nil {
		for _, line := range lines {
			t.Log("rigctld printed:", line)
		}
	}
	t.Fatalf("%s: state %q (%s), want %q", name, last.State, last.Detail, state)
	return last
}

func wantCode(t *testing.T, err error, codes ...string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Errorf("error %v, want one with code %v", err, codes)
		return
	}
	for _, c := range codes {
		if e.Code == c {
			return
		}
	}
	t.Errorf("error code %q (%s), want %v", e.Code, e.Msg, codes)
}

// logged counts the lines about a radio that contain text.
func logged(s *Service, radio, text string) int {
	n := 0
	for _, e := range s.Log(radio, 0) {
		if strings.Contains(e.Text, text) {
			n++
		}
	}
	return n
}

// pidOf is the process id of a radio's rigctld, or 0.
func pidOf(s *Service, name string) int {
	s.mu.Lock()
	v := s.sups[name]
	s.mu.Unlock()
	if v == nil {
		return 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.child == nil {
		return 0
	}
	return v.child.PID()
}

func dummy(name string) RadioInput {
	return RadioInput{Name: name, Model: 1, Keying: "cat"}
}

func add(t *testing.T, s *Service, in RadioInput) RadioView {
	t.Helper()
	v, err := s.AddRadio(in)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// tempDevice is a plain file that stands in for a serial port.
func tempDevice(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "radio")
	plug(t, path)
	return path
}

func plug(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// unplug removes the stand-in. Windows refuses that while rigctld has it open.
func unplug(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("cannot take the file from rigctld:", err)
		}
		t.Fatal(err)
	}
}

func kill(t *testing.T, pid int) {
	t.Helper()
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
}

func TestCloseStopsEverything(t *testing.T) {
	o := testOptions(t, needHamlib(t))
	s := startSvc(t, o)
	var pids []int
	for _, name := range []string{"A", "B"} {
		add(t, s, dummy(name))
		waitState(t, s, name, stateReady)
		pids = append(pids, pidOf(s, name))
	}
	if n := len(runEntries(t, o.StateDir)); n != 2 {
		t.Errorf("run.json has %d entries while two run", n)
	}
	s.Close()
	for _, pid := range pids {
		if proc.Alive(pid) {
			t.Errorf("rigctld %d still runs", pid)
		}
	}
	if entries := runEntries(t, o.StateDir); len(entries) != 0 {
		t.Errorf("run.json still has %v", entries)
	}
	s.Close()
	if _, err := s.AddRadio(dummy("C")); err == nil {
		t.Error("a radio could be added after Close")
	}
	if err := s.Restart("A", true); err == nil {
		t.Error("a radio could be restarted after Close")
	}
}

// Close comes while one radio waits for its serial port, one for its TCP port
// and one for its next try, and twice at the same time.
func TestCloseWhileWaiting(t *testing.T) {
	dir, _ := stubHamlib(t, "exit")
	o := testOptions(t, dir)
	o.Timings.PortPoll = time.Minute
	o.Timings.BackoffMin, o.Timings.BackoffMax = time.Minute, time.Minute
	s := startSvc(t, o)

	add(t, s, dummy("backoff"))
	waitState(t, s, "backoff", stateStopped)

	in := dummy("unplugged")
	in.Port = filepath.Join(t.TempDir(), "missing")
	add(t, s, in)
	waitState(t, s, "unplugged", stateUnplugged)

	v := add(t, s, dummy("conflict"))
	if err := s.SetOn("conflict", false, true); err != nil {
		t.Fatal(err)
	}
	hold(t, v.TCPPort)
	if err := s.SetOn("conflict", true, true); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, "conflict", statePortConflict)

	closed := make(chan struct{}, 2)
	for range 2 {
		go func() {
			s.Close()
			closed <- struct{}{}
		}()
	}
	for range 2 {
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("Close hangs")
		}
	}
}

// The end of the context given to Start stops the children as Close does.
func TestContextEndStopsEverything(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s, err := New(testOptions(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx)
	add(t, s, dummy("QMX"))
	waitState(t, s, "QMX", stateReady)
	pid := pidOf(s, "QMX")
	cancel()
	waitState(t, s, "QMX", stateStopped)
	if proc.Alive(pid) {
		t.Error("rigctld still runs")
	}
}

func TestStartRunsOnlyRadiosThatAreOn(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	o := testOptions(t, dir)
	s := startSvc(t, o)
	add(t, s, dummy("on"))
	add(t, s, dummy("off"))
	if err := s.SetOn("off", false, false); err != nil {
		t.Fatal(err)
	}
	s.Close()

	again := startSvc(t, o)
	waitState(t, again, "on", stateReady)
	if v := get(t, again, "off"); v.State != stateOff {
		t.Errorf("state %q", v.State)
	}
	if logged(again, "off", "started") != 0 {
		t.Error("the radio that is off was started")
	}
}

func startByHand(t *testing.T, path string, args ...string) (pid int, exited <-chan struct{}) {
	t.Helper()
	cmd := exec.Command(path, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-done
	})
	return cmd.Process.Pid, done
}

func writeRunFile(t *testing.T, stateDir string, entries ...runEntry) {
	t.Helper()
	r := runFile{path: filepath.Join(stateDir, runFileName), entries: entries}
	if err := r.save(); err != nil {
		t.Fatal(err)
	}
}

func TestLeftoverIsStopped(t *testing.T) {
	dir := needHamlib(t)
	o := testOptions(t, dir)
	port := testPort(t)
	pid, exited := startByHand(t, filepath.Join(dir, "rigctld"), "-m", "1", "-T", "127.0.0.1", "-t", strconv.Itoa(port))
	c := rigctl.Client{Addr: address(port)}
	eventually(t, 5*time.Second, func() bool { _, err := c.Freq(); return err == nil })
	writeRunFile(t, o.StateDir, runEntry{Radio: "QMX", PID: pid, TCPPort: port})

	s := startSvc(t, o)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the leftover still runs")
	}
	if logged(s, "QMX", "leftover") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
	if entries := runEntries(t, o.StateDir); len(entries) != 0 {
		t.Errorf("run.json still has %v", entries)
	}
}

func TestLeftoverIsUnkeyed(t *testing.T) {
	dir, commands := stubHamlib(t, "keyed")
	o := testOptions(t, dir)
	port := testPort(t)
	pid, exited := startByHand(t, filepath.Join(dir, "rigctld"), "-t", strconv.Itoa(port), "-m", "1")
	c := rigctl.Client{Addr: address(port)}
	eventually(t, 5*time.Second, func() bool { _, err := c.Freq(); return err == nil })
	writeRunFile(t, o.StateDir, runEntry{Radio: "QMX", PID: pid, TCPPort: port})

	startSvc(t, o)
	<-exited
	if got := received(t, commands); !strings.Contains(got, "T 0\n") {
		t.Errorf("the leftover was sent %q", got)
	}
}

func TestLeftoverPidOfAnotherProgramIsLeft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sleep")
	}
	o := testOptions(t, "")
	pid, exited := startByHand(t, "sleep", "60")
	writeRunFile(t, o.StateDir, runEntry{Radio: "QMX", PID: pid, TCPPort: testPort(t)})
	s := startSvc(t, o)
	select {
	case <-exited:
		t.Error("another program was stopped")
	case <-time.After(200 * time.Millisecond):
	}
	if entries := runEntries(t, o.StateDir); len(entries) != 0 {
		t.Errorf("run.json still has %v", entries)
	}
	if logged(s, "QMX", "nothing stopped") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
}

func TestIsOurRigctld(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("only the name is known there")
	}
	for line, want := range map[string]bool{
		"":        false,
		"rigctld": false,
		"/opt/x/rigctld -m 1 -T 127.0.0.1 -t 45901 --set-conf=a=b": true,
		"/opt/x/rigctld -m 1 -T 127.0.0.1 -t 45901":                true,
		"/opt/x/rigctld -m 1 -T 127.0.0.1 -t 459012":               false,
		"/opt/x/rigctld -m 45901 -t 45902":                         false,
		"/usr/bin/other -t 45901":                                  false,
	} {
		if got := isOurRigctld(line, 45901); got != want {
			t.Errorf("isOurRigctld(%q) = %v", line, got)
		}
	}
}

func TestDamagedRunFileDoesNotStopStart(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	o := testOptions(t, dir)
	if err := os.MkdirAll(o.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.StateDir, runFileName), []byte("[{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startSvc(t, o)
	if logged(s, "", "damaged") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
	add(t, s, dummy("QMX")) // writes a whole file again
	waitState(t, s, "QMX", stateReady)
}

func TestNoHamlib(t *testing.T) {
	o := testOptions(t, "")
	s := startSvc(t, o)
	_, err := s.AddRadio(dummy("QMX"))
	wantCode(t, err, "no_hamlib")
	if got := s.Radios(); got == nil || len(got) != 0 {
		t.Errorf("Radios() = %v", got)
	}
	_, err = s.Hamlib()
	wantCode(t, err, "no_hamlib")
	if err == nil || !strings.Contains(err.Error(), "rigctld") {
		t.Errorf("Hamlib() error %v does not name rigctld", err)
	}
	if got := s.Models(true); got == nil || len(got) != 0 {
		t.Errorf("Models() = %v", got)
	}
}

// A radio that is on waits, with the reason shown, until Hamlib is there.
func TestRescanStartsRadios(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	o := testOptions(t, "")
	port := testPort(t)
	err := store.Save(o.ConfigDir, store.File{Radios: []store.Radio{
		{Name: "QMX", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: port},
	}})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	o.LookPath = func(name string) (string, error) {
		if !found {
			return "", exec.ErrNotFound
		}
		return filepath.Join(dir, name), nil
	}
	s := startSvc(t, o)
	if v := get(t, s, "QMX"); v.State != stateStopped || !strings.Contains(v.Detail, "rigctld") {
		t.Errorf("state %q, detail %q", v.State, v.Detail)
	}
	wantCode(t, s.RescanHamlib(), "no_hamlib")
	found = true
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, "QMX", stateReady)
	if inst, err := s.Hamlib(); err != nil || inst.Version != "9.9.9" || inst.Build != "stub" {
		t.Errorf("Hamlib() = %v, %v", inst, err)
	}
}

func TestModels(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	if got := s.Models(false); len(got) != 1 || got[0].ID != 2057 {
		t.Errorf("Models(false) = %v", got)
	}
	if got := s.Models(true); len(got) != 2 {
		t.Errorf("Models(true) = %v", got)
	}
}

func TestDamagedStoreStopsNew(t *testing.T) {
	o := testOptions(t, "")
	if err := os.MkdirAll(o.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(o.ConfigDir, store.FileName)
	const damaged = `{"version":1,"radios":[{"na`
	if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(o); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("error %v does not name %s", err, path)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != damaged {
		t.Errorf("the file is now %q, %v", data, err)
	}
}

func TestLogGoesToFileAndOut(t *testing.T) {
	var out strings.Builder
	o := testOptions(t, "")
	o.LogOut = &out
	s := startSvc(t, o)
	s.Close()
	data, err := os.ReadFile(filepath.Join(o.StateDir, "patcc.log"))
	if err != nil || len(data) == 0 || string(data) != out.String() {
		t.Errorf("file %q (%v), out %q", data, err, out.String())
	}
}

func TestLogError(t *testing.T) {
	o := testOptions(t, t.TempDir())
	s := startSvc(t, o)
	if got := s.LogError(); got != "" {
		t.Errorf("LogError %q", got)
	}

	o = testOptions(t, t.TempDir())
	// A folder where the log file should be.
	if err := os.MkdirAll(filepath.Join(o.StateDir, eventlog.FileName), 0o700); err != nil {
		t.Fatal(err)
	}
	s = startSvc(t, o)
	if got := s.LogError(); !strings.Contains(got, eventlog.FileName) {
		t.Errorf("LogError %q", got)
	}
}

func TestListenAddr(t *testing.T) {
	o := testOptions(t, t.TempDir())
	o.ListenAddr = "127.0.0.1:1"
	if got := startSvc(t, o).ListenAddr(); got != o.ListenAddr {
		t.Errorf("ListenAddr %q", got)
	}
}

// Stopping patcc from its page: asked first, and before anything stops the log
// says how to start it again.
func TestStop(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	o := testOptions(t, dir)
	o.StartCommand = "/opt/patcc http --with-pat"
	s := startSvc(t, o)

	command, err := s.Stop(false)
	wantCode(t, err, "needs_confirm")
	if command != "" {
		t.Errorf("command %q before the confirmation", command)
	}
	select {
	case <-s.StopRequested():
		t.Fatal("asked to stop before the confirmation")
	default:
	}

	for range 2 { // a second click does no harm
		command, err = s.Stop(true)
		if err != nil || command != o.StartCommand {
			t.Fatalf("Stop(true) = %q, %v", command, err)
		}
	}
	select {
	case <-s.StopRequested():
	default:
		t.Fatal("not asked to stop")
	}
	said := 0
	for _, e := range s.Log("", 100) {
		if strings.Contains(e.Text, "stopped by the operator") && strings.Contains(e.Text, "to start it again: "+o.StartCommand) {
			said++
		}
	}
	if said != 1 {
		t.Errorf("%d lines of the log say how to start patcc again, want 1", said)
	}
}
