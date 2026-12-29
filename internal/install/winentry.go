package install

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// On Windows patcc starts at login through a value under the user's registry
// key Run. This file has no build tag, so that it is tested on every system;
// only what opens the registry is in loginentries_windows.go.

// entryName is the name of patcc's value under Run.
const entryName = "patcc"

// entryLimit is how many characters Windows takes in a value under Run.
const entryLimit = 260

// windowsArguments are the words after the program in the entry. Windows has no
// place for variables there, so --env gives them. PATH is left out: at login
// Windows gives a program the user's own.
func windowsArguments(p Params) []string {
	args := p.Arguments()
	args = append([]string{args[0], "--no-window"}, args[1:]...)
	return append(args, p.EnvArguments()...)
}

// windowsLine is a command line as programs on Windows split it. The program is
// always in quotes, for a folder with a space.
func windowsLine(exe string, args []string) string {
	words := []string{windowsQuote(exe)}
	for _, arg := range args {
		if arg == "" || strings.ContainsAny(arg, " \t\"") {
			arg = windowsQuote(arg)
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}

// windowsQuote is s in quotes. A "\" is only special in front of a quote, the
// one that ends the word too: there each one is doubled.
func windowsQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := range len(s) {
		switch s[i] {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteByte(s[i])
	}
	b.WriteString(strings.Repeat(`\`, slashes) + `"`)
	return b.String()
}

// splitWindowsLine splits a command line into its words, the program first, as
// programs on Windows do. Its errors do not quote the line, which may hold the
// value of a variable.
func splitWindowsLine(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord, quoted := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if !quoted && (c == ' ' || c == '\t') {
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
			continue
		}
		inWord = true
		switch c {
		case '\\':
			slashes := 1
			for i+1 < len(line) && line[i+1] == '\\' {
				slashes++
				i++
			}
			if i+1 == len(line) || line[i+1] != '"' {
				word.WriteString(strings.Repeat(`\`, slashes))
				break
			}
			word.WriteString(strings.Repeat(`\`, slashes/2))
			if slashes%2 == 1 { // the quote is a part of the word
				word.WriteByte('"')
				i++
			}
		case '"':
			if quoted && i+1 < len(line) && line[i+1] == '"' {
				return nil, errors.New("the entry has two quotes in a row, which programs read in different ways")
			}
			quoted = !quoted
		default:
			word.WriteByte(c)
		}
	}
	if quoted {
		return nil, errors.New("the entry has a quote that is not closed")
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// parseEntry reads back the entry that Arm wrote. One that starts anything else
// is an error.
func parseEntry(line string) (Params, error) {
	words, err := splitWindowsLine(line)
	if err != nil {
		return Params{}, err
	}
	if len(words) == 0 {
		return Params{}, errors.New("the entry starts no program")
	}
	p, err := parseArguments(words[1:])
	if err != nil {
		return Params{}, err
	}
	p.Exe = words[0]
	return p, nil
}

// markedOff reads the mark that Windows keeps for an entry under "Startup
// apps". An odd first byte means that the operator switched the entry off.
func markedOff(mark []byte) bool { return len(mark) > 0 && mark[0]&1 == 1 }

// refusedByEntry says what of p a command line cannot hold safely, or is nil.
func refusedByEntry(p Params) error {
	carries := func(r rune) bool { return !unicode.IsControl(r) }
	for _, c := range []struct{ what, word string }{{"program's path", p.Exe}, {"page's address", p.Addr}} {
		if !utf8.ValidString(c.word) || strings.ContainsFunc(c.word, unicode.IsControl) {
			return fmt.Errorf("Windows cannot take the %s %q: it holds a control character or a byte that is no text.",
				c.what, c.word)
		}
	}
	return p.refusedVariables("Windows", carries)
}

// loginEntries is the registry, or an error where there is none.
func (m Machine) loginEntries() (LoginEntries, error) {
	if m.Entries == nil {
		return nil, errors.New("patcc cannot reach the registry of Windows, where starting at login is set up")
	}
	return m.Entries, nil
}

// entryPlace names the entry in a message.
func (m Machine) entryPlace() string {
	return fmt.Sprintf(`the value %s in the registry, under HKEY_USERS\%s`, entryName, m.User.ID+runKey)
}

// The user's keys, below the one that is named by the SID.
const (
	runKey      = `\Software\Microsoft\Windows\CurrentVersion\Run`
	approvedKey = `\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

// readWindows is Machine.Read on Windows.
func (m Machine) readWindows() (Status, error) {
	entries, err := m.loginEntries()
	if err != nil {
		return Status{}, err
	}
	command, on, err := entries.Entry(m.User.ID)
	switch {
	case err != nil:
		return Status{}, err
	case command == "":
		return Status{Level: Off}, nil
	case !on:
		return Status{Level: Off, Note: "Switched off in Windows, under Startup apps."}, nil
	}
	status := Status{Level: Login}
	// An entry that patcc did not write is started all the same, so that it
	// cannot be read is no error.
	if p, err := parseEntry(command); err == nil {
		status.SetUp = &p
	}
	return status, nil
}

// armWindows is Machine.Arm on Windows. It is allowed to an administrator too:
// the SID leads to the operator's entry.
func (d *done) armWindows(m Machine, p Params, to Level) error {
	if to == Boot {
		return errors.New(m.BootRefusal())
	}
	entries, err := m.loginEntries()
	if err != nil {
		return err
	}
	if err := refusedByEntry(p); err != nil {
		return err
	}
	line := windowsLine(p.Exe, windowsArguments(p))
	if n := len(utf16.Encode([]rune(line))); n > entryLimit {
		return fmt.Errorf("the command that Windows would run at login has %d characters, and Windows takes at most %d.\n"+
			"Move patcc to a shorter folder, or use patcc's settings in place of variables.", n, entryLimit)
	}
	if err := entries.SetEntry(m.User.ID, line); err != nil {
		return err
	}
	d.say("wrote %s", m.entryPlace())
	return nil
}

// disarmWindows is Machine.Disarm on Windows.
func (d *done) disarmWindows(m Machine) error {
	entries, err := m.loginEntries()
	if err != nil {
		return err
	}
	command, _, err := entries.Entry(m.User.ID)
	if err != nil {
		return err
	}
	if command == "" && m.Admin {
		// The keys of a user who is not logged in are not loaded, which reads as
		// no entry. Theirs may be there, and would start patcc at their next login.
		d.say("no entry of patcc was found for the user %s. The entry of a user who is not logged in cannot be "+
			"seen from another account: if %[1]s is not logged in now, log in as that user and run this again.", m.User.Name)
		return nil
	}
	if command == "" {
		d.say("nothing was set up: there is no %s", strings.TrimPrefix(m.entryPlace(), "the "))
		return nil
	}
	if err := entries.DeleteEntry(m.User.ID); err != nil {
		return err
	}
	d.say("removed %s", m.entryPlace())
	return nil
}
