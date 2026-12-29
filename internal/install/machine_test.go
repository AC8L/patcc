package install

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/fakesystem"
)

// linux is a pretend Linux with an empty home folder, and the operator's view
// of it.
func linux(t *testing.T) (Machine, *fakesystem.System) {
	t.Helper()
	s := fakesystem.New("linux")
	return Machine{GOOS: "linux", Home: t.TempDir(), User: User{Name: "ham", ID: "1000"}, Runner: s}, s
}

var armed = Params{Exe: "/opt/patcc", WithPat: true, Addr: "127.0.0.1:9000", Path: "/usr/bin",
	Env: []string{"PATCC_CONFIG_DIR=/srv/patcc"}}

const (
	reload     = "systemctl --user daemon-reload"
	enable     = "systemctl --user enable patcc.service"
	showLinger = "loginctl show-user ham --property=Linger"
	askLinger  = "loginctl --no-ask-password enable-linger ham"

	lingerNote = "Lingering is on for your user. This turns it off: loginctl disable-linger. " +
		"That ends what runs for you without a login, patcc too if it was started that way."
	lingerSays = "Lingering is on for your user, so patcc also starts with nobody logged in."
)

func arm(t *testing.T, m Machine, p Params, to Level) []string {
	t.Helper()
	messages, err := m.Arm(p, to)
	if err != nil {
		t.Fatalf("Arm(%s): %v", to, err)
	}
	return messages
}

// has checks the level and what is set up; nil is for nothing.
func has(t *testing.T, m Machine, level Level, setUp *Params) Status {
	t.Helper()
	status, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	if status.Level != level || !reflect.DeepEqual(status.SetUp, setUp) {
		t.Errorf("level %q with %+v, want %q with %+v", status.Level, status.SetUp, level, setUp)
	}
	return status
}

func TestLinuxArmLogin(t *testing.T) {
	m, s := linux(t)
	has(t, m, Off, nil)
	before := len(s.Calls())
	messages := arm(t, m, armed, Login)
	// The last one only asks, for the message when lingering is on.
	equal(t, "calls", s.Calls()[before:], []string{reload, enable, showLinger})
	equal(t, "messages", messages, []string{"wrote " + unitPath(m.Home), "ran: " + reload, "ran: " + enable})
	if s.Started() != 0 {
		t.Errorf("started %d times", s.Started())
	}
	if got := read(t, unitPath(m.Home)); got != Unit(armed) {
		t.Errorf("unit:\n%s", got)
	}
	if status := has(t, m, Login, &armed); status.Note != "" {
		t.Errorf("note %q", status.Note)
	}
}

func TestLinuxArmBoot(t *testing.T) {
	m, s := linux(t)
	messages := arm(t, m, armed, Boot)
	equal(t, "calls", s.Calls(), []string{reload, enable, showLinger, askLinger})
	equal(t, "messages", messages, []string{"wrote " + unitPath(m.Home),
		"ran: " + reload, "ran: " + enable, "ran: " + askLinger})
	if s.Started() != 0 || !s.Linger() {
		t.Errorf("started %d times, lingering %v", s.Started(), s.Linger())
	}
	has(t, m, Boot, &armed)

	// Lingering that is on is not asked for again.
	before := len(s.Calls())
	arm(t, m, armed, Boot)
	equal(t, "calls again", s.Calls()[before:], []string{reload, enable, showLinger})
}

func TestLinuxLingerRefused(t *testing.T) {
	m, s := linux(t)
	s.Fail("loginctl --no-ask-password", "Interactive authentication required.\n")
	p := armed
	p.Exe = "/opt/my apps/patcc"
	messages, err := m.Arm(p, Boot)
	// The refusal ends it: patcc does not try again with more rights.
	equal(t, "calls", s.Calls(), []string{reload, enable, showLinger, askLinger})
	var byHand *ByHand
	if !errors.As(err, &byHand) {
		t.Fatalf("err %v", err)
	}
	if want := "sudo '/opt/my apps/patcc' install --boot --user ham"; byHand.Step.Command != want {
		t.Errorf("command %q, want %q", byHand.Step.Command, want)
	}
	if !strings.Contains(byHand.Step.Why, "Interactive authentication required.") {
		t.Errorf("why %q", byHand.Step.Why)
	}
	if !strings.Contains(err.Error(), byHand.Step.Command) || !strings.Contains(err.Error(), byHand.Step.Why) {
		t.Errorf("the error does not say what to do: %v", err)
	}
	if len(messages) == 0 || messages[len(messages)-1] != "ran: "+askLinger+" (failed)" {
		t.Errorf("messages %q", messages)
	}
	has(t, m, Login, &p)
}

func TestLinuxAdminOnlyLingers(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Login)
	content, before := read(t, unitPath(m.Home)), len(s.Calls())
	m.Admin = true
	other := armed
	other.WithPat = false
	messages := arm(t, m, other, Boot)
	equal(t, "calls", s.Calls()[before:], []string{"loginctl enable-linger ham"})
	equal(t, "messages", messages, []string{"ran: loginctl enable-linger ham"})
	if read(t, unitPath(m.Home)) != content {
		t.Error("the unit changed")
	}
	m.Admin = false
	has(t, m, Boot, &armed)
}

func TestLinuxAdminWithoutUnit(t *testing.T) {
	m, s := linux(t)
	m.Admin = true
	if _, err := m.Arm(armed, Boot); err == nil || !strings.Contains(err.Error(), "ham") {
		t.Errorf("err %v", err)
	}
	if !empty(t, m.Home) || len(s.Calls()) != 0 {
		t.Errorf("something was done: %q", s.Calls())
	}
}

// "systemctl --user" of an administrator would reach the administrator's own
// services.
func TestLinuxAdminDoesNothingElse(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Login)
	before := len(s.Calls())
	m.Admin = true
	if _, err := m.Arm(armed, Login); err == nil || !strings.Contains(err.Error(), "ham") {
		t.Errorf("Arm(Login): err %v", err)
	}
	if _, err := m.Disarm(); err == nil || !strings.Contains(err.Error(), "ham") {
		t.Errorf("Disarm: err %v", err)
	}
	equal(t, "calls", s.Calls()[before:], nil)
}

func TestLinuxDisarm(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Boot)
	s.SetRunning(true)
	before := len(s.Calls())
	messages, err := m.Disarm()
	if err != nil {
		t.Fatal(err)
	}
	const disable = "systemctl --user disable patcc.service"
	equal(t, "calls", s.Calls()[before:], []string{disable})
	equal(t, "messages", messages, []string{"ran: " + disable})
	if got := read(t, unitPath(m.Home)); got != Unit(armed) {
		t.Errorf("unit:\n%s", got)
	}
	if status := has(t, m, Off, nil); status.Note != lingerNote {
		t.Errorf("note %q", status.Note)
	}
	if !s.Linger() {
		t.Error("lingering was turned off")
	}
	// It still runs: to start it now changes nothing.
	if _, err := s.Run("systemctl", "--user", "enable", "--now", unitName); err != nil {
		t.Fatal(err)
	}
	if s.Stopped() != 0 || s.Started() != 0 {
		t.Errorf("stopped %d times, started %d times", s.Stopped(), s.Started())
	}
}

func TestLinuxDisarmNothing(t *testing.T) {
	m, s := linux(t)
	messages, err := m.Disarm()
	if err != nil || len(messages) != 1 || !strings.Contains(messages[0], unitPath(m.Home)) {
		t.Errorf("%q, %v", messages, err)
	}
	if len(s.Calls()) != 0 {
		t.Errorf("calls %q", s.Calls())
	}
}

func TestLinuxBootToLoginIsACommand(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Boot)
	step := m.Step(armed, Boot, Login)
	if want := "/opt/patcc install --no-start --boot=false -a 127.0.0.1:9000 --with-pat " +
		"--env PATCC_CONFIG_DIR=/srv/patcc"; step.Command != want {
		t.Errorf("command\n got %s\nwant %s", step.Command, want)
	}
	if want := "It turns lingering off for your user. When you are not logged in, that ends patcc and " +
		"everything else that runs as you, so do it in a terminal of that computer."; step.Why != want {
		t.Errorf("why %q", step.Why)
	}
	for _, c := range [][2]Level{{Off, Login}, {Off, Boot}, {Login, Boot}, {Login, Off}, {Boot, Off}, {Boot, Boot}} {
		if step := m.Step(armed, c[0], c[1]); step != (Step{}) {
			t.Errorf("from %s to %s: %+v", c[0], c[1], step)
		}
	}

	// What that command does.
	before := len(s.Calls())
	m.EndLinger = true
	messages := arm(t, m, armed, Login)
	equal(t, "calls", s.Calls()[before:], []string{reload, enable, "loginctl disable-linger ham"})
	if slices.Contains(messages, lingerSays) {
		t.Errorf("messages %q", messages)
	}
	has(t, m, Login, &armed)
}

func TestLinuxEndLingeringRefused(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Boot)
	s.Fail("loginctl disable-linger", "Access denied\n")
	m.EndLinger = true
	_, armErr := m.Arm(armed, Login)
	messages, err := m.EndLingering()
	for _, err := range []error{armErr, err} {
		var byHand *ByHand
		if !errors.As(err, &byHand) {
			t.Fatalf("err %v", err)
		}
		if byHand.Step.Command != "sudo loginctl disable-linger ham" || !strings.Contains(byHand.Step.Why, "Access denied") {
			t.Errorf("step %+v", byHand.Step)
		}
	}
	equal(t, "messages", messages, []string{"ran: loginctl disable-linger ham (failed)"})
	has(t, m, Boot, &armed)
}

// The level is what the system has: with lingering on, patcc starts at boot.
func TestLinuxOnWithLingerLeftOn(t *testing.T) {
	m, s := linux(t)
	s.SetLinger(true)
	has(t, m, Off, nil)
	before := len(s.Calls())
	messages := arm(t, m, armed, Login)
	for _, call := range s.Calls()[before:] {
		if strings.HasPrefix(call, "loginctl") && call != showLinger { // which only asks
			t.Errorf("ran %s", call)
		}
	}
	if len(messages) == 0 || messages[len(messages)-1] != lingerSays {
		t.Errorf("messages %q", messages)
	}
	if status := has(t, m, Boot, &armed); status.Note != "" {
		t.Errorf("note %q", status.Note)
	}
}

// Lingering is the operator's: an AppImage neither turns it on nor asks to have
// it turned off, and says what is not known of a start with nobody logged in.
func TestLinuxAppImage(t *testing.T) {
	m, s := linux(t)
	m.AppImage = true
	const refusal = "Not offered for an AppImage: starting one with nobody logged in has not been shown to work. " +
		"Take the archive for Linux."
	if got := m.BootRefusal(); got != refusal {
		t.Errorf("BootRefusal %q", got)
	}
	if got := m.AdminRefusal(Boot); got != refusal {
		t.Errorf("AdminRefusal %q", got)
	}
	if got := m.AdminRefusal(Off); !strings.Contains(got, "patcc uninstall") {
		t.Errorf("AdminRefusal(Off) %q", got)
	}
	if _, err := m.Arm(armed, Boot); err == nil || err.Error() != refusal {
		t.Errorf("Arm(Boot): %v", err)
	}
	if !empty(t, m.Home) || len(s.Calls()) != 0 {
		t.Errorf("something was done: %q", s.Calls())
	}

	arm(t, m, armed, Login)
	has(t, m, Login, &armed)
	s.SetLinger(true)
	before := len(s.Calls())
	messages := arm(t, m, armed, Login)
	equal(t, "calls", s.Calls()[before:], []string{reload, enable, showLinger})
	if want := lingerSays + " That has not been shown to work for an AppImage."; messages[len(messages)-1] != want {
		t.Errorf("messages %q", messages)
	}
	has(t, m, Boot, &armed)
	if step := m.Step(armed, Boot, Login); step != (Step{}) {
		t.Errorf("the step from boot to login: %+v", step)
	}

	// "--boot=false" still does what it says.
	m.EndLinger = true
	arm(t, m, armed, Login)
	has(t, m, Login, &armed)
}

func TestLinuxReadWithoutBus(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Login)
	s.Fail("systemctl --user", "Failed to connect to bus: No medium found\n")
	if _, err := m.Read(); err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Errorf("err %v", err)
	}
}

// loginctl fails for a user who is not logged in and has no lingering.
func TestLinuxReadWithoutLoginctl(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Login)
	s.Fail("loginctl", "Failed to get user: User ID 1000 is not logged in or lingering\n")
	has(t, m, Login, &armed)
}

func TestLinuxReadHandMadeUnit(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Login)
	unit := "[Service]\nExecStart=/bin/sh -c 'exec patcc http'\n[Install]\nWantedBy=default.target\n"
	if err := os.WriteFile(unitPath(m.Home), []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	has(t, m, Login, nil)
	s.SetLinger(true)
	has(t, m, Boot, nil)
}

func TestArmTwiceReplaces(t *testing.T) {
	m, s := linux(t)
	arm(t, m, armed, Login)
	p := Params{Exe: "/opt/new/patcc", Path: "/bin"}
	arm(t, m, p, Login)
	has(t, m, Login, &p)
	if s.Started() != 0 || s.Stopped() != 0 {
		t.Errorf("started %d times, stopped %d times", s.Started(), s.Stopped())
	}
}

// refusesToArm checks that nothing is done with p, and gives the error.
func refusesToArm(t *testing.T, p Params) error {
	t.Helper()
	m, s := linux(t)
	messages, err := m.Arm(p, Boot)
	if err == nil {
		t.Fatalf("no error for %+v", p)
	}
	if !empty(t, m.Home) || len(s.Calls()) != 0 || len(messages) != 0 {
		t.Errorf("something was done: %q %q", s.Calls(), messages)
	}
	return err
}

func TestArmRefusesPath(t *testing.T) {
	for _, exe := range []string{`/opt/a"b/patcc`, "/opt/a'b/patcc", `/opt/a\b/patcc`, "/opt/a\nb/patcc", "/opt/a\tb/patcc"} {
		p := armed
		p.Exe = exe
		if err := refusesToArm(t, p); !strings.Contains(err.Error(), "Move patcc") {
			t.Errorf("%q: err %v", exe, err)
		}
	}
}

func TestArmRefusesVariables(t *testing.T) {
	for _, v := range []string{"PATCC_A-B=x", "PATCC_X=secret\x01"} {
		p := armed
		p.Env = []string{v}
		err := refusesToArm(t, p)
		if !strings.Contains(err.Error(), variableName(v)) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: err %v", v, err)
		}
	}
}

func TestArmRefusesLevel(t *testing.T) {
	for _, to := range []Level{Off, "", "sometimes"} {
		m, s := linux(t)
		if _, err := m.Arm(armed, to); err == nil {
			t.Errorf("%q: no error", to)
		}
		if !empty(t, m.Home) || len(s.Calls()) != 0 {
			t.Errorf("%q: something was done: %q", to, s.Calls())
		}
	}
}

func TestStepQuotes(t *testing.T) {
	m, _ := linux(t)
	p := Params{Exe: "/opt/my apps/patcc", Env: []string{"PATCC_CONFIG_DIR=/srv/ham's data"}}
	want := `'/opt/my apps/patcc' install --no-start --boot=false --env 'PATCC_CONFIG_DIR=/srv/ham'\''s data'`
	if got := m.Step(p, Boot, Login).Command; got != want {
		t.Errorf("command\n got %s\nwant %s", got, want)
	}
}

func TestBootRefusal(t *testing.T) {
	for goos, want := range map[string]string{
		"linux":   "",
		"darwin":  "Not offered on macOS: starting patcc with nobody logged in has not been shown to work there.",
		"windows": "Not offered on Windows: starting patcc with nobody logged in has not been shown to work there.",
	} {
		if got := (Machine{GOOS: goos}).BootRefusal(); got != want {
			t.Errorf("%s: %q", goos, got)
		}
	}
}

// mac is a pretend macOS with an empty home folder, and the operator's view of
// it. The operator's number is not the one of the process, as under sudo.
func mac(t *testing.T) (Machine, *fakesystem.System) {
	t.Helper()
	stubUser(t)
	s := fakesystem.New("darwin")
	return Machine{GOOS: "darwin", Home: t.TempDir(), User: User{Name: "ham", ID: "502"}, Runner: s}, s
}

const (
	printDisabled = "launchctl print-disabled gui/502"
	enableAgent   = "launchctl enable gui/502/io.github.ac8l.patcc"
)

// armedAt is armed as the plist holds it, which also has the home folder.
func armedAt(m Machine) Params {
	p := armed
	p.Home = m.Home
	return p
}

func TestDarwinArm(t *testing.T) {
	m, s := mac(t)
	has(t, m, Off, nil)
	equal(t, "calls of Read with nothing there", s.Calls(), nil)
	messages := arm(t, m, armed, Login)
	equal(t, "calls", s.Calls(), []string{printDisabled})
	file := plistPath(m.Home)
	equal(t, "messages", messages, []string{"wrote " + file})
	p := armedAt(m)
	if got := read(t, file); got != Plist(p) {
		t.Errorf("plist:\n%s", got)
	}
	if info, err := os.Stat(filepath.Join(m.Home, "Library", "Logs")); err != nil || !info.IsDir() {
		t.Errorf("no folder for the log: %v", err)
	}
	if s.Started() != 0 || s.Loaded() {
		t.Errorf("started %d times, loaded %v", s.Started(), s.Loaded())
	}
	has(t, m, Login, &p)
	equal(t, "calls", s.Calls(), []string{printDisabled, printDisabled})
}

func TestDarwinArmWhileRunning(t *testing.T) {
	m, s := mac(t)
	s.SetLoaded(true)
	arm(t, m, armed, Login)
	equal(t, "calls", s.Calls(), []string{printDisabled})
	if !s.Loaded() || s.Started() != 0 || s.Stopped() != 0 {
		t.Errorf("loaded %v, started %d times, stopped %d times", s.Loaded(), s.Started(), s.Stopped())
	}
	p := armedAt(m)
	has(t, m, Login, &p)
}

func TestDarwinDisarm(t *testing.T) {
	m, s := mac(t)
	arm(t, m, armed, Login)
	s.SetLoaded(true)
	before := len(s.Calls())
	messages, err := m.Disarm()
	if err != nil {
		t.Fatal(err)
	}
	file := plistPath(m.Home)
	equal(t, "calls", s.Calls()[before:], nil)
	equal(t, "messages", messages, []string{"removed " + file})
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the plist is still there: %v", err)
	}
	if !s.Loaded() || s.Started() != 0 || s.Stopped() != 0 {
		t.Errorf("loaded %v, started %d times, stopped %d times", s.Loaded(), s.Started(), s.Stopped())
	}
	has(t, m, Off, nil)
}

func TestDarwinDisarmNothing(t *testing.T) {
	m, s := mac(t)
	messages, err := m.Disarm()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "messages", messages, []string{"nothing was set up: there is no " + plistPath(m.Home)})
	equal(t, "calls", s.Calls(), nil)
}

// Both ways in which launchctl has spelled that an agent is off.
func TestDarwinDisabledElsewhere(t *testing.T) {
	for _, word := range []string{"disabled", "true"} {
		m, s := mac(t)
		arm(t, m, armed, Login)
		s.SetDisabled("io.github.ac8l.patcc", word)
		has(t, m, Off, nil)
		before := len(s.Calls())
		messages := arm(t, m, armed, Login)
		equal(t, word+" calls", s.Calls()[before:], []string{printDisabled, enableAgent})
		equal(t, word+" messages", messages, []string{"wrote " + plistPath(m.Home), "ran: " + enableAgent})
		if s.Started() != 0 || s.Loaded() {
			t.Errorf("%s: started %d times, loaded %v", word, s.Started(), s.Loaded())
		}
		p := armedAt(m)
		has(t, m, Login, &p)
	}
}

// What launchd refuses is an error in its own words, and the level stays off.
func TestDarwinEnableRefused(t *testing.T) {
	m, s := mac(t)
	s.SetDisabled("io.github.ac8l.patcc", "disabled")
	s.Fail("launchctl enable", "Operation not permitted\n")
	messages, err := m.Arm(armed, Login)
	if err == nil || !strings.Contains(err.Error(), "Operation not permitted") {
		t.Errorf("err %v", err)
	}
	equal(t, "messages", messages, []string{"wrote " + plistPath(m.Home), "ran: " + enableAgent + " (failed)"})
	has(t, m, Off, nil)
}

func TestDarwinNotNamedAsOff(t *testing.T) {
	for _, c := range []struct{ label, word string }{
		{"io.github.ac8l.patcc", "enabled"},
		{"io.github.ac8l.patcc", "false"},
		{"io.github.ac8l.patcc-trial", "disabled"}, // another service
		{"io.github.ac8l.patcc-trial", "true"},
	} {
		m, s := mac(t)
		s.SetDisabled(c.label, c.word)
		before := len(s.Calls())
		arm(t, m, armed, Login)
		equal(t, c.label+" "+c.word+" calls", s.Calls()[before:], []string{printDisabled})
		p := armedAt(m)
		has(t, m, Login, &p)
	}
}

func TestDarwinReadWithoutPrintDisabled(t *testing.T) {
	m, s := mac(t)
	arm(t, m, armed, Login)
	s.Fail("launchctl print-disabled", `"io.github.ac8l.patcc" => disabled`)
	p := armedAt(m)
	has(t, m, Login, &p)
}

func TestDarwinReadHandMadePlist(t *testing.T) {
	m, s := mac(t)
	arm(t, m, armed, Login)
	for _, plist := range []string{
		"not a plist",
		strings.Replace(Plist(armedAt(m)), "<key>Label</key>", "<key>Program</key>\n\t<string>/bin/sh</string>\n\t<key>Label</key>", 1),
	} {
		if err := os.WriteFile(plistPath(m.Home), []byte(plist), 0o644); err != nil {
			t.Fatal(err)
		}
		has(t, m, Login, nil)
	}
	s.SetDisabled("io.github.ac8l.patcc", "disabled")
	has(t, m, Off, nil)
}

// refusesOnMac checks that Arm does nothing with p, and gives the error.
func refusesOnMac(t *testing.T, m Machine, s *fakesystem.System, p Params, to Level) error {
	t.Helper()
	messages, err := m.Arm(p, to)
	if err == nil {
		t.Fatalf("no error for %+v", p)
	}
	if !empty(t, m.Home) || len(s.Calls()) != 0 || len(messages) != 0 {
		t.Errorf("something was done: %q %q", s.Calls(), messages)
	}
	return err
}

func TestDarwinArmRefusesVariables(t *testing.T) {
	m, s := mac(t)
	p := armed
	p.Env = []string{"PATCC_X=secret\x01"}
	err := refusesOnMac(t, m, s, p, Login)
	if !strings.Contains(err.Error(), "PATCC_X") || strings.Contains(err.Error(), "secret") {
		t.Errorf("err %v", err)
	}
}

func TestDarwinArmBoot(t *testing.T) {
	m, s := mac(t)
	if err := refusesOnMac(t, m, s, armed, Boot); !strings.Contains(err.Error(), m.BootRefusal()) {
		t.Errorf("err %v", err)
	}
}

func TestDarwinAdmin(t *testing.T) {
	m, s := mac(t)
	arm(t, m, armed, Login)
	content, before := read(t, plistPath(m.Home)), len(s.Calls())
	m.Admin = true
	other := armed
	other.WithPat = false
	if _, err := m.Arm(other, Login); err == nil || !strings.Contains(err.Error(), "without sudo") {
		t.Errorf("Arm(Login): err %v", err)
	}
	if _, err := m.Disarm(); err == nil || !strings.Contains(err.Error(), "without sudo") {
		t.Errorf("Disarm: err %v", err)
	}
	equal(t, "calls", s.Calls()[before:], nil)
	if read(t, plistPath(m.Home)) != content {
		t.Error("the plist changed")
	}
}
