package install

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/AC8L/patcc/internal/fakesystem"
)

const operatorSID = "S-1-5-21-1-2-3-1001"

// windows is a pretend Windows with nothing set up, and the operator's view of
// it.
func windows(t *testing.T) (Machine, *fakesystem.System) {
	t.Helper()
	s := fakesystem.New("windows")
	return Machine{GOOS: "windows", Home: t.TempDir(), User: User{Name: `PC\ham`, ID: operatorSID},
		Runner: s, Entries: s}, s
}

// armedOnWindows has something of everything that an entry holds.
var armedOnWindows = Params{Exe: `C:\ham radio\patcc.exe`, WithPat: true, Addr: "0.0.0.0:8090",
	Env: []string{`PATCC_CONFIG_DIR=C:\my data\`, `PATCC_X=é "x"`}}

// entry is the operator's entry in the pretend registry.
func entry(t *testing.T, s *fakesystem.System) string {
	t.Helper()
	command, _, err := s.Entry(operatorSID)
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func TestWindowsLineRoundTrip(t *testing.T) {
	got := windowsLine(`C:\ham radio\patcc.exe`, []string{"http", "--no-window", "-a", "0.0.0.0:8090", "--with-pat"})
	if want := `"C:\ham radio\patcc.exe" http --no-window -a 0.0.0.0:8090 --with-pat`; got != want {
		t.Errorf("line\n got %s\nwant %s", got, want)
	}
	for _, c := range []struct{ word, written string }{
		{`a b`, `"a b"`},
		{"a\tb", "\"a\tb\""},
		{`a"b`, `"a\"b"`},
		{`a\"b`, `"a\\\"b"`},
		{`C:\a b\`, `"C:\a b\\"`},
		{`C:\a b\\`, `"C:\a b\\\\"`},
		{`C:\a\`, `C:\a\`},
		{`C:\a\b c`, `"C:\a\b c"`},
		{``, `""`},
		{`"`, `"\""`},
		{`é`, `é`},
		{`PATCC_X=é "x"`, `"PATCC_X=é \"x\""`},
		{`%PATH%`, `%PATH%`},
	} {
		line := windowsLine(`C:\p.exe`, []string{c.word, "last"})
		if want := `"C:\p.exe" ` + c.written + " last"; line != want {
			t.Errorf("%q: line\n got %s\nwant %s", c.word, line, want)
		}
		words, err := splitWindowsLine(line)
		if want := []string{`C:\p.exe`, c.word, "last"}; err != nil || !slices.Equal(words, want) {
			t.Errorf("%q: read back as %q, %v", c.word, words, err)
		}
	}
}

func TestSplitWindowsLine(t *testing.T) {
	words, err := splitWindowsLine("  C:\\p.exe \t http  -a\t\"\" ")
	if want := []string{`C:\p.exe`, "http", "-a", ""}; err != nil || !slices.Equal(words, want) {
		t.Errorf("got %q, %v", words, err)
	}
	// The second one is read in two ways, by the age of the program.
	for _, line := range []string{`"C:\p.exe" "secret`, `"C:\p.exe" "secret""b"`} {
		if words, err := splitWindowsLine(line); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %q, %v", line, words, err)
		}
	}
}

// The first byte of Windows' mark is odd for an entry that is switched off.
func TestMarkedOff(t *testing.T) {
	for _, c := range []struct {
		mark []byte
		off  bool
	}{{nil, false}, {[]byte{}, false}, {[]byte{2, 0, 0}, false}, {[]byte{6}, false}, {[]byte{3, 0, 0}, true}, {[]byte{7}, true}} {
		if got := markedOff(c.mark); got != c.off {
			t.Errorf("%v: %v", c.mark, got)
		}
	}
}

func TestWindowsArmLogin(t *testing.T) {
	m, s := windows(t)
	has(t, m, Off, nil)
	p := armedOnWindows
	// PATH is left out: Windows gives a program that it starts at login the
	// user's own.
	p.Path = `C:\Windows`
	messages := arm(t, m, p, Login)
	want := `"C:\ham radio\patcc.exe" http --no-window -a 0.0.0.0:8090 --with-pat ` +
		`--env "PATCC_CONFIG_DIR=C:\my data\\" --env "PATCC_X=é \"x\""`
	if got := entry(t, s); got != want {
		t.Errorf("entry\n got %s\nwant %s", got, want)
	}
	if len(messages) != 1 || !strings.Contains(messages[0], operatorSID) || strings.Contains(messages[0], "my data") {
		t.Errorf("messages %q", messages)
	}
	if status := has(t, m, Login, &armedOnWindows); status.Note != "" {
		t.Errorf("note %q", status.Note)
	}
	equal(t, "calls", s.Calls(), nil)
	if !empty(t, m.Home) {
		t.Error("a file was written")
	}

	// By SID, an administrator reaches the operator's.
	m.Admin = true
	other := Params{Exe: `C:\new\patcc.exe`}
	arm(t, m, other, Login)
	has(t, m, Login, &other)
	m.User.ID = "S-1-5-21-1-2-3-1002"
	has(t, m, Off, nil)
}

// refusesOnWindows checks that Arm leaves the entry that is there, and gives the
// error.
func refusesOnWindows(t *testing.T, p Params, to Level) error {
	t.Helper()
	m, s := windows(t)
	arm(t, m, Params{Exe: `C:\old\patcc.exe`}, Login)
	before := entry(t, s)
	messages, err := m.Arm(p, to)
	if err == nil {
		t.Fatalf("no error for %+v", p)
	}
	if entry(t, s) != before || len(messages) != 0 || len(s.Calls()) != 0 {
		t.Errorf("something was done: %q %q %q", entry(t, s), messages, s.Calls())
	}
	return err
}

func TestWindowsArmBoot(t *testing.T) {
	if err := refusesOnWindows(t, armedOnWindows, Boot); err.Error() != (Machine{GOOS: "windows"}).BootRefusal() {
		t.Errorf("err %v", err)
	}
}

func TestWindowsEntryTooLong(t *testing.T) {
	// Of this length in Windows' characters: "é" is one and "😀" is two.
	ofLength := func(n int) Params {
		p := Params{Exe: `C:\p.exe`, Env: []string{"PATCC_X=é😀"}}
		n -= len(utf16.Encode([]rune(windowsLine(p.Exe, windowsArguments(p)))))
		p.Env[0] += strings.Repeat("s", n)
		return p
	}
	m, _ := windows(t)
	longest := ofLength(260)
	arm(t, m, longest, Login)
	has(t, m, Login, &longest)

	err := refusesOnWindows(t, ofLength(261), Login)
	for _, want := range []string{"261", "260", "shorter folder", "settings"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "ssss") {
		t.Errorf("a value is shown: %v", err)
	}
}

func TestWindowsArmRefusesCharacters(t *testing.T) {
	for _, value := range []string{"secret\n", "secret\x00", "secret\x7f", "secret\xff"} {
		p := armedOnWindows
		p.Env = []string{"PATCC_X=" + value}
		err := refusesOnWindows(t, p, Login)
		if !strings.Contains(err.Error(), "PATCC_X") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: err %v", value, err)
		}
	}
	p := armedOnWindows
	p.Exe = "C:\\a\nb\\patcc.exe"
	if err := refusesOnWindows(t, p, Login); !strings.Contains(err.Error(), "program") {
		t.Errorf("err %v", err)
	}
	p = armedOnWindows
	p.Addr = "127.0.0.1:1\r"
	if err := refusesOnWindows(t, p, Login); !strings.Contains(err.Error(), "address") {
		t.Errorf("err %v", err)
	}
}

func TestWindowsSwitchedOff(t *testing.T) {
	m, s := windows(t)
	arm(t, m, armedOnWindows, Login)
	s.SetSwitchedOff(operatorSID, true)
	if status := has(t, m, Off, nil); status.Note != "Switched off in Windows, under Startup apps." {
		t.Errorf("note %q", status.Note)
	}
	arm(t, m, armedOnWindows, Login)
	if status := has(t, m, Login, &armedOnWindows); status.Note != "" {
		t.Errorf("note %q", status.Note)
	}
}

func TestWindowsDisarm(t *testing.T) {
	m, s := windows(t)
	messages, err := m.Disarm()
	if err != nil || len(messages) != 1 || !strings.Contains(messages[0], "nothing was set up") {
		t.Errorf("with nothing there: %q, %v", messages, err)
	}
	for _, off := range []bool{false, true} {
		arm(t, m, armedOnWindows, Login)
		s.SetSwitchedOff(operatorSID, off)
		m.Admin = off // an administrator may do it too
		messages, err = m.Disarm()
		if err != nil || len(messages) != 1 || !strings.Contains(messages[0], "removed") {
			t.Errorf("%q, %v", messages, err)
		}
		if got := entry(t, s); got != "" {
			t.Errorf("still there: %s", got)
		}
		if status := has(t, m, Off, nil); status.Note != "" {
			t.Errorf("note %q", status.Note)
		}
	}
	equal(t, "calls", s.Calls(), nil)
}

// The entry of a user who is not logged in reads as none, so an administrator
// is not told that there is nothing.
func TestWindowsDisarmAdminSeesNone(t *testing.T) {
	m, s := windows(t)
	m.Admin = true
	messages, err := m.Disarm()
	if err != nil || len(messages) != 1 {
		t.Fatalf("%q, %v", messages, err)
	}
	for _, want := range []string{"no entry", `PC\ham`, "not logged in", "log in"} {
		if !strings.Contains(messages[0], want) {
			t.Errorf("the message lacks %q: %q", want, messages[0])
		}
	}
	if strings.Contains(messages[0], "nothing was set up") {
		t.Errorf("message %q", messages[0])
	}
	equal(t, "calls", s.Calls(), nil)
}

func TestWindowsHandMadeEntry(t *testing.T) {
	m, s := windows(t)
	for _, line := range []string{
		`C:\Windows\notepad.exe`,
		`"C:\p.exe" status`,
		`"C:\p.exe" http --json`,
		`"C:\p.exe" http "-a`,
		`C:\ham radio\patcc.exe http`,
		`   `,
	} {
		if err := s.SetEntry(operatorSID, line); err != nil {
			t.Fatal(err)
		}
		has(t, m, Login, nil)
	}
	// One without --no-window is patcc's all the same.
	if err := s.SetEntry(operatorSID, `C:\p.exe http --with-pat`); err != nil {
		t.Fatal(err)
	}
	has(t, m, Login, &Params{Exe: `C:\p.exe`, WithPat: true})
}

func TestWindowsRegistryFails(t *testing.T) {
	m, s := windows(t)
	arm(t, m, armedOnWindows, Login)
	broken := errors.New("access is denied")
	s.FailNextEntry(broken)
	if status, err := m.Read(); !errors.Is(err, broken) || status != (Status{}) {
		t.Errorf("Read: %+v, %v", status, err)
	}
	s.FailNextEntry(broken)
	if messages, err := m.Arm(armedOnWindows, Login); !errors.Is(err, broken) || len(messages) != 0 {
		t.Errorf("Arm: %q, %v", messages, err)
	}
	s.FailNextEntry(broken)
	if messages, err := m.Disarm(); !errors.Is(err, broken) || len(messages) != 0 {
		t.Errorf("Disarm: %q, %v", messages, err)
	}
	has(t, m, Login, &armedOnWindows)
}

func TestWindowsWithoutRegistry(t *testing.T) {
	m, _ := windows(t)
	m.Entries = nil
	_, readErr := m.Read()
	_, armErr := m.Arm(armedOnWindows, Login)
	_, disarmErr := m.Disarm()
	for what, err := range map[string]error{"Read": readErr, "Arm": armErr, "Disarm": disarmErr} {
		if err == nil || !strings.Contains(err.Error(), "registry") {
			t.Errorf("%s: err %v", what, err)
		}
	}
}
