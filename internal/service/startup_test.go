package service

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/fakesystem"
	"github.com/AC8L/patcc/internal/install"
)

// startupTest is a service, not started, whose start with the computer is set
// up on a pretend system and in a folder of the test.
type startupTest struct {
	*Service
	t      *testing.T
	system *fakesystem.System
	run    install.Running // what the service is told at its next question
}

func newStartupTest(t *testing.T, goos string) *startupTest {
	t.Helper()
	system := fakesystem.New(goos)
	st := &startupTest{t: t, system: system, run: install.Running{
		Machine: install.Machine{GOOS: goos, Home: t.TempDir(), User: install.User{Name: "ham", ID: "1000"},
			Runner: system, Entries: system},
		Params: install.Params{Exe: "/opt/ham/patcc", Path: "/usr/bin"},
	}}
	o := testOptions(t, t.TempDir())
	o.Startup = func() install.Running { return st.run }
	st.Service = unstarted(t, o)
	return st
}

func unstarted(t *testing.T, o Options) *Service {
	t.Helper()
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// set changes the level, which must succeed and lead to the level want.
func (st *startupTest) set(to, want install.Level) StartupView {
	st.t.Helper()
	v, err := st.SetStartup(to)
	if err != nil {
		st.t.Fatalf("to %s: %v", to, err)
	}
	if v.Level != want {
		st.t.Errorf("to %s: the level is %q, want %q", to, v.Level, want)
	}
	return v
}

// refused asks for a level that must be refused with this code, and checks that
// nothing was changed. It returns the refusal's words.
func (st *startupTest) refused(to install.Level, code string) string {
	st.t.Helper()
	before, unit, logged := st.system.Calls(), st.unit(), st.logged()
	_, err := st.SetStartup(to)
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != code {
		st.t.Fatalf("to %s: error %v, want the code %s", to, err, code)
	}
	for _, call := range st.system.Calls()[len(before):] {
		if !strings.Contains(call, "is-enabled") && !strings.Contains(call, "show-user") &&
			!strings.Contains(call, "print-disabled") {
			st.t.Errorf("to %s: refused, and it ran %q", to, call)
		}
	}
	if st.unit() != unit {
		st.t.Errorf("to %s: refused, and the unit changed", to)
	}
	if now := st.logged(); len(now) != len(logged) {
		st.t.Errorf("to %s: refused, and logged %q", to, now)
	}
	return refusal.Msg
}

func (st *startupTest) unitFile() string {
	return filepath.Join(st.run.Machine.Home, ".config", "systemd", "user", "patcc.service")
}

// unit is the text of the unit, or "" without one.
func (st *startupTest) unit() string {
	data, err := os.ReadFile(st.unitFile())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		st.t.Fatal(err)
	}
	return string(data)
}

// logged are the lines of the log about starting with the computer.
func (st *startupTest) logged() []string {
	var lines []string
	for _, e := range st.Log("", 0) {
		if strings.HasPrefix(e.Text, "start with the computer: ") {
			lines = append(lines, e.Text)
		}
	}
	return lines
}

// With lingering on, what is set up starts at boot, though that is not offered
// for an AppImage. "Set it up as it runs now" asks for the level that is there.
func TestStartupAppImageAgain(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.run.Machine.AppImage = true
	st.refused(install.Boot, "invalid")
	st.set(install.Login, install.Login)
	st.refused(install.Boot, "invalid")
	st.system.SetLinger(true)
	st.Startup() // which logs that this was not the page
	st.run.Params.Exe = "/opt/ham/patcc-0.4.0-x86_64.AppImage"
	if v := st.Startup(); len(v.Differs) != 1 || v.BootRefusal == "" {
		t.Errorf("a newer one runs: %+v", v)
	}
	if v := st.set(install.Boot, install.Boot); len(v.Differs) != 0 || !strings.Contains(st.unit(), st.run.Params.Exe) {
		t.Errorf("set up anew: %+v", v)
	}
	if !st.system.Linger() {
		t.Error("lingering was turned off")
	}
}

func TestStartupOnOff(t *testing.T) {
	for goos, wrote := range map[string]string{"linux": "ran: systemctl --user enable patcc.service",
		"darwin": "io.github.ac8l.patcc.plist", "windows": "wrote the value patcc in the registry"} {
		st := newStartupTest(t, goos)
		v := st.Startup()
		if v.Level != install.Off || v.SetUp != "" || v.Runs != "page 127.0.0.1:8090" || v.Refusal != "" || v.Error != "" ||
			v.Differs == nil || len(v.Differs) != 0 {
			t.Errorf("%s: off: %+v", goos, v)
		}
		for _, level := range []install.Level{install.Off, install.Login, install.Boot} {
			if step, ok := v.Steps[level]; !ok || step != (install.Step{}) {
				t.Errorf("%s: the step to %s: %+v, %v", goos, level, step, ok)
			}
		}
		if v = st.set(install.Login, install.Login); v.SetUp != v.Runs || len(v.Differs) != 0 {
			t.Errorf("%s: on: %+v", goos, v)
		}
		st.set(install.Off, install.Off)
		if st.system.Started() != 0 || st.system.Stopped() != 0 {
			t.Errorf("%s: started %d, stopped %d", goos, st.system.Started(), st.system.Stopped())
		}
		lines := st.logged()
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "start with the computer: now at login, by the page; ") ||
			!strings.Contains(lines[0], "wrote ") || !strings.Contains(lines[0], wrote) ||
			!strings.HasPrefix(lines[1], "start with the computer: now off, by the page; ") {
			t.Errorf("%s: log %q", goos, lines)
		}
		// What was off and stays off is no change.
		st.set(install.Off, install.Off)
		if again := st.logged(); len(again) != 2 {
			t.Errorf("%s: log %q", goos, again)
		}
	}
}

// Each change from the page is in the log with what was written or run, while the
// patcc that serves the page goes on.
func TestStartupLogsEveryChange(t *testing.T) {
	type change struct {
		to   install.Level
		want []string // in its line
	}
	for goos, changes := range map[string][]change{
		"linux": {
			{install.Login, []string{"now at login, by the page; wrote ", "ran: systemctl --user enable patcc.service"}},
			{install.Boot, []string{"now at boot, by the page; wrote ", "ran: loginctl --no-ask-password enable-linger ham"}},
			{install.Off, []string{"now off, by the page; ran: systemctl --user disable patcc.service"}},
		},
		"darwin": {
			{install.Login, []string{"now at login, by the page; wrote ", "io.github.ac8l.patcc.plist"}},
			{install.Off, []string{"now off, by the page; removed ", "io.github.ac8l.patcc.plist"}},
		},
		"windows": {
			{install.Login, []string{"now at login, by the page; wrote the value patcc in the registry"}},
			{install.Off, []string{"now off, by the page; removed the value patcc in the registry"}},
		},
	} {
		st := newStartupTest(t, goos)
		st.system.SetRunning(true)
		st.system.SetLoaded(true)
		for i, c := range changes {
			st.set(c.to, c.to)
			lines := st.logged()
			if len(lines) != i+1 {
				t.Fatalf("%s: to %s: log %q", goos, c.to, lines)
			}
			for _, want := range c.want {
				if !strings.Contains(lines[i], want) {
					t.Errorf("%s: to %s: the log lacks %q: %q", goos, c.to, want, lines[i])
				}
			}
		}
		if st.system.Started() != 0 || st.system.Stopped() != 0 {
			t.Errorf("%s: started %d, stopped %d", goos, st.system.Started(), st.system.Stopped())
		}
	}
}

func TestStartupHoldsHowItRuns(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.run.Params.Addr, st.run.Params.WithPat = "0.0.0.0:9000", true
	st.run.Params.Env = []string{`PATCC_PAT_BIN=/my "own" programs/pat`}
	v := st.set(install.Login, install.Login)
	if want := `page 0.0.0.0:9000, with Pat, with PATCC_PAT_BIN`; v.Runs != want || v.SetUp != want || len(v.Differs) != 0 {
		t.Errorf("view %+v", v)
	}
	for _, want := range []string{`ExecStart="/opt/ham/patcc" http -a 0.0.0.0:9000 --with-pat`,
		`Environment="PATCC_PAT_BIN=/my \"own\" programs/pat"`} {
		if !strings.Contains(st.unit(), want) {
			t.Errorf("the unit lacks %s:\n%s", want, st.unit())
		}
	}
	if log := strings.Join(st.logged(), "\n"); strings.Contains(log, "own") {
		t.Errorf("the value is in the log: %s", log)
	}
}

// Another copy of patcc, with folders of its own, may have been set up.
func TestStartupDiffers(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.run.Params.Env = []string{"PATCC_CONFIG_DIR=/secret/one"}
	st.set(install.Login, install.Login)
	before := st.unit()

	st.run.Params.Env = []string{"PATCC_CONFIG_DIR=/secret/two"}
	st.run.Params.Addr = "127.0.0.1:9000"
	v := st.Startup()
	want := []string{"the page's address: 127.0.0.1:8090 is set up, 127.0.0.1:9000 runs", "PATCC_CONFIG_DIR"}
	if !slices.Equal(v.Differs, want) || v.Level != install.Login {
		t.Errorf("view %+v", v)
	}
	if st.unit() != before {
		t.Error("reading changed the unit")
	}
	if v = st.set(install.Login, install.Login); len(v.Differs) != 0 || v.SetUp != v.Runs {
		t.Errorf("set up anew: %+v", v)
	}
	if lines := st.logged(); len(lines) != 2 {
		t.Errorf("log %q", lines)
	}

	// One that patcc did not write is started all the same.
	if err := os.WriteFile(st.unitFile(), []byte("[Service]\nExecStart=/bin/true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v = st.Startup()
	want = []string{"what is set up cannot be read, or was not made by patcc"}
	if v.Level != install.Login || v.SetUp != "" || v.Error != "" || !slices.Equal(v.Differs, want) {
		t.Errorf("another's unit: %+v", v)
	}
}

// The program may be moved or deleted while patcc runs, as in an update.
func TestStartupRefusedStillOff(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.system.SetLinger(true)
	st.set(install.Boot, install.Boot)

	st.run.Refusal = errors.New("cannot tell where patcc is")
	st.run.Params.Exe = ""
	v := st.Startup()
	if v.Level != install.Boot || v.Refusal != "cannot tell where patcc is" || len(v.Differs) != 0 {
		t.Errorf("view %+v", v)
	}
	// A command would name no program, or be refused as the switch is.
	for level, step := range v.Steps {
		if step != (install.Step{}) {
			t.Errorf("the step to %s: %+v", level, step)
		}
	}
	for _, level := range []install.Level{install.Login, install.Boot} {
		if msg := st.refused(level, "invalid"); msg != v.Refusal {
			t.Errorf("to %s: %q", level, msg)
		}
	}
	if v = st.set(install.Off, install.Off); !strings.Contains(v.Note, "That ends what runs for you without a login, patcc too") {
		t.Errorf("note %q", v.Note)
	}
}

func TestStartupLingerByHand(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.system.Fail("loginctl --no-ask-password enable-linger", "Access denied")
	v := st.set(install.Boot, install.Login)
	step := v.Steps[install.Boot]
	if step.Command != "sudo /opt/ham/patcc install --boot --user ham" || !strings.Contains(step.Why, "Access denied") {
		t.Errorf("the step to boot: %+v", step)
	}
	if lines := st.logged(); len(lines) != 1 || !strings.Contains(lines[0], "now at login, by the page") ||
		!strings.Contains(lines[0], "Access denied") {
		t.Errorf("log %q", lines)
	}
	if again := st.Startup().Steps[install.Boot]; again != step {
		t.Errorf("asked again: %+v", again)
	}
	if msg := st.refused(install.Boot, "needs_command"); msg != step.Why+"\nIt takes a command, run on the computer that patcc runs on." {
		t.Errorf("refusal %q", msg)
	}

	st.system.SetLinger(true) // as the command does
	if v = st.Startup(); v.Level != install.Boot || v.Steps[install.Boot] != (install.Step{}) {
		t.Errorf("after the command: %+v", v)
	}
	st.system.SetLinger(false)
	if v = st.Startup(); v.Level != install.Login || v.Steps[install.Boot] != (install.Step{}) {
		t.Errorf("the command came back: %+v", v)
	}
}

// The command names the program, so it goes once a moved one is set up.
func TestStartupLingerByHandAfterMove(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.system.Fail("loginctl --no-ask-password enable-linger", "Access denied")
	st.set(install.Boot, install.Login)
	st.run.Params.Exe = "/srv/patcc"
	if v := st.Startup(); len(v.Differs) != 1 {
		t.Fatalf("differs %q", v.Differs)
	}
	if v := st.set(install.Login, install.Login); len(v.Differs) != 0 || v.Steps[install.Boot] != (install.Step{}) {
		t.Errorf("set up as it runs now: %+v", v)
	}
	want := "sudo /srv/patcc install --boot --user ham"
	if v := st.set(install.Boot, install.Login); v.Steps[install.Boot].Command != want {
		t.Errorf("the step to boot: %+v, want %q", v.Steps[install.Boot], want)
	}
}

func TestStartupChangedOutside(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.set(install.Login, install.Login)
	st.system.SetLinger(true)
	for range 3 {
		st.Startup()
	}
	want := "start with the computer: now at boot, was at login; changed outside the page"
	if lines := st.logged(); len(lines) != 2 || lines[1] != want {
		t.Errorf("log %q", lines)
	}

	// A change just before one from the page is logged too.
	st.system.SetLinger(false)
	st.set(install.Off, install.Off)
	lines := st.logged()
	if len(lines) != 4 || lines[2] != "start with the computer: now at login, was at boot; changed outside the page" ||
		!strings.Contains(lines[3], "now off, by the page") {
		t.Errorf("log %q", lines)
	}
}

func TestStartupNeedsCommand(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.system.SetLinger(true)
	st.run.Params.Env = []string{"PATCC_PAT_BIN=/secret/pat"}
	v := st.set(install.Boot, install.Boot)
	step := v.Steps[install.Login]
	if step.Command != "/opt/ham/patcc install --no-start --boot=false --env PATCC_PAT_BIN=/secret/pat" || step.Why == "" {
		t.Errorf("the step to login: %+v", step)
	}
	if msg := st.refused(install.Login, "needs_command"); strings.Contains(msg, "secret") {
		t.Errorf("a value is in the error: %s", msg)
	}
}

func TestStartupBootNotOffered(t *testing.T) {
	for _, goos := range []string{"darwin", "windows"} {
		st := newStartupTest(t, goos)
		v := st.Startup()
		if !strings.Contains(v.BootRefusal, "Not offered on") || v.Refusal != "" {
			t.Errorf("%s: view %+v", goos, v)
		}
		if msg := st.refused(install.Boot, "invalid"); msg != v.BootRefusal {
			t.Errorf("%s: %q", goos, msg)
		}
		if v := st.Startup(); v.Level != install.Off {
			t.Errorf("%s: the level is %s", goos, v.Level)
		}
	}
}

func TestStartupUnknownLevelRefused(t *testing.T) {
	st := newStartupTest(t, "linux")
	for _, level := range []install.Level{"", "never"} {
		st.refused(level, "invalid")
	}
}

// Without a system to ask, there is a reason and nothing is run or guessed.
func TestStartupNil(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.run = install.Running{Refusal: errors.New("cannot tell which user you are")}
	for name, s := range map[string]*Service{
		"no Startup": unstarted(t, testOptions(t, t.TempDir())),
		"no Machine": st.Service,
	} {
		v := s.Startup()
		if v.Level != install.Off || v.Refusal == "" || v.Error != "" || v.Differs == nil || len(v.Steps) != 3 {
			t.Errorf("%s: view %+v", name, v)
		}
		for _, level := range []install.Level{install.Off, install.Login, install.Boot} {
			_, err := s.SetStartup(level)
			var refusal *Error
			if !errors.As(err, &refusal) || refusal.Code != "invalid" || refusal.Msg != v.Refusal {
				t.Errorf("%s: to %s: %v", name, level, err)
			}
		}
	}
	if calls := st.system.Calls(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
}

func TestStartupUnreadable(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.set(install.Login, install.Login)
	before := st.unit()
	st.run.Params.Addr = "127.0.0.1:9000"
	st.system.Fail("systemctl --user", "Failed to connect to bus")
	v := st.Startup()
	if v.Level != install.Off || !strings.Contains(v.Error, "Failed to connect to bus") || v.SetUp != "" || len(v.Differs) != 0 {
		t.Errorf("view %+v", v)
	}
	// What it takes to get there is not known either.
	if _, err := st.SetStartup(install.Login); err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Errorf("on: %v", err)
	}
	if st.unit() != before {
		t.Error("the unit changed")
	}
	if lines := st.logged(); len(lines) != 1 {
		t.Errorf("a level that cannot be read was taken for a change: %q", lines)
	}
	// Off is tried, and says why it fails.
	if _, err := st.SetStartup(install.Off); err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Errorf("off: %v", err)
	}
	if lines := st.logged(); len(lines) != 2 || !strings.Contains(lines[1], "now not known, by the page; ") ||
		!strings.Contains(lines[1], "Failed to connect to bus") {
		t.Errorf("log %q", lines)
	}
}

func TestStartupFailureIsLogged(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.system.Fail("systemctl --user enable", "Unit is masked")
	if _, err := st.SetStartup(install.Login); err == nil || !strings.Contains(err.Error(), "Unit is masked") {
		t.Errorf("error %v", err)
	}
	if lines := st.logged(); len(lines) != 1 || !strings.Contains(lines[0], "now off, by the page; wrote ") ||
		!strings.Contains(lines[0], "Unit is masked") {
		t.Errorf("log %q", lines)
	}
}

func TestStartupAfterClose(t *testing.T) {
	st := newStartupTest(t, "linux")
	st.Close()
	if v := st.Startup(); v.Error == "" {
		t.Errorf("view %+v", v)
	}
	if _, err := st.SetStartup(install.Login); err == nil {
		t.Error("no error")
	}
	if calls := st.system.Calls(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
}

// slowRunner answers when it is let go, and notes two commands at once.
type slowRunner struct {
	install.Runner
	began, letGo chan struct{}
	busy         chan struct{} // holds one while a command runs
	t            *testing.T
}

func (r slowRunner) Run(name string, args ...string) (string, error) {
	select {
	case r.busy <- struct{}{}:
		defer func() { <-r.busy }()
	default:
		r.t.Error("two commands ran at once")
	}
	select {
	case r.began <- struct{}{}:
	default:
	}
	<-r.letGo
	return r.Runner.Run(name, args...)
}

// A command of the system may take long. The page's other questions and the
// operator's other actions do not wait for it.
func TestStartupHoldsNothingUp(t *testing.T) {
	st := newStartupTest(t, "darwin")
	st.set(install.Login, install.Login) // with a file, reading asks launchctl
	slow := slowRunner{Runner: st.system, began: make(chan struct{}, 1), letGo: make(chan struct{}),
		busy: make(chan struct{}, 1), t: t}
	st.run.Machine.Runner = slow

	const askers = 3
	answered := make(chan StartupView, askers)
	for range askers {
		go func() { answered <- st.Startup() }()
	}
	<-slow.began
	st.Radios()
	st.Pat()
	if err := st.UpdateSettings(st.Settings()); err != nil {
		t.Error(err)
	}
	if len(answered) != 0 {
		t.Error("an answer before the system's")
	}
	close(slow.letGo)
	for range askers {
		if v := <-answered; v.Level != install.Login {
			t.Errorf("view %+v", v)
		}
	}
}

// refusingLinger is a system that lets nobody turn lingering on while refuses
// is set.
type refusingLinger struct {
	*fakesystem.System
	refuses bool
}

func (r *refusingLinger) Run(name string, args ...string) (string, error) {
	if r.refuses && slices.Contains(args, "enable-linger") {
		return "Access denied", errors.New("exit status 1")
	}
	return r.System.Run(name, args...)
}

// The command turns on lingering and no more, so it does not lead to boot from
// off. A press for boot must set the unit up again.
func TestStartupBootAfterLingerRefusedAndOff(t *testing.T) {
	st := newStartupTest(t, "linux")
	system := &refusingLinger{st.system, true}
	st.run.Machine.Runner = system
	st.set(install.Boot, install.Login)
	if v := st.set(install.Off, install.Off); v.Steps[install.Boot] != (install.Step{}) {
		t.Errorf("off: the step to boot: %+v", v.Steps[install.Boot])
	}
	// The press sets it up anew, and is told again what is left to do.
	if v := st.set(install.Boot, install.Login); v.Steps[install.Boot].Command == "" {
		t.Errorf("refused again: %+v", v)
	}
	// Switched off outside the page, the command is of no use either.
	if _, err := st.system.Run("systemctl", "--user", "disable", "patcc.service"); err != nil {
		t.Fatal(err)
	}
	if v := st.Startup(); v.Level != install.Off || v.Steps[install.Boot] != (install.Step{}) {
		t.Errorf("off outside the page: %+v", v)
	}
	system.refuses = false
	st.set(install.Boot, install.Boot)
}

// The command would bring to boot what is set up, not what runs.
func TestStartupBootAfterLingerRefusedAndDiffers(t *testing.T) {
	st := newStartupTest(t, "linux")
	system := &refusingLinger{st.system, true}
	st.run.Machine.Runner = system
	st.set(install.Boot, install.Login)
	st.run.Params.Addr = "127.0.0.1:9000"
	if v := st.Startup(); len(v.Differs) != 1 || v.Steps[install.Boot] != (install.Step{}) {
		t.Errorf("view %+v", v)
	}
	v := st.set(install.Boot, install.Login)
	if len(v.Differs) != 0 || v.Steps[install.Boot].Command != "sudo /opt/ham/patcc install --boot --user ham" {
		t.Errorf("refused again: %+v", v)
	}
	if !strings.Contains(st.unit(), "http -a 127.0.0.1:9000") {
		t.Errorf("the unit has another address:\n%s", st.unit())
	}

	st.run.Params.Addr = "127.0.0.1:9100"
	system.refuses = false
	if v = st.set(install.Boot, install.Boot); v.SetUp != "page 127.0.0.1:9100" {
		t.Errorf("at boot: %+v", v)
	}
}
