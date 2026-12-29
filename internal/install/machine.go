package install

import (
	"fmt"
	"strings"
	"unicode"
)

// Level is when the system starts patcc by itself.
type Level string

const (
	Off   Level = "off"
	Login Level = "login" // when the operator logs in
	Boot  Level = "boot"  // with the computer, also with nobody logged in
)

// User is a user of the system. ID is the user's number, on Windows the SID.
type User struct{ Name, ID, Group string }

// LoginEntries are the programs that Windows starts when a user logs in, for the one named "patcc".
type LoginEntries interface {
	Entry(sid string) (command string, on bool, err error) // "" when there is none; on is false when Windows has it switched off
	SetEntry(sid, command string) error                    // also takes Windows' own "off" mark away
	DeleteEntry(sid string) error                          // none there is no error
}

// Machine is a system as one operator's patcc sees it. Its functions set up or
// take back the next start only, and start no patcc and stop none, with two
// exceptions on Linux, both through lingering. Turning it off, as Arm with
// EndLinger and EndLingering do, ends the patcc of an operator who is not logged
// in. Turning it on as an administrator, as Arm with Admin does, starts the
// patcc of a user who is not logged in.
type Machine struct {
	GOOS      string
	AppImage  bool   // patcc runs from an AppImage
	Home      string // the operator's
	User      User   // the operator
	Admin     bool   // an administrator acts for User, as under sudo
	Runner    Runner
	Entries   LoginEntries // Windows only
	Daemons   string       // "" is /Library/LaunchDaemons
	EndLinger bool         // Linux: Arm(Login) turns lingering off, or gives ByHand; only --boot=false sets it
}

// Running is the patcc that runs now, and the system that it runs on.
type Running struct {
	Machine Machine // the zero Machine when the system or its user is not known
	Params  Params  // Exe is "" when the program is no longer there
	Refusal error   // why it cannot be set up, or nil
}

// Status is what the system has set up.
type Status struct {
	Level Level
	SetUp *Params // what the next start will be; nil when off, or when its file cannot be read
	Note  string  // what the operator should know of it, or ""
}

// Step is how a level is reached from the one that is set up.
type Step struct {
	Command string `json:"command"` // what to type; "" when patcc does it at once
	Why     string `json:"why"`     // why it is a command
}

// ByHand is the error of an Arm that did its part and needs a command for the
// rest.
type ByHand struct{ Step Step }

func (e *ByHand) Error() string {
	return e.Step.Why + "\nTo finish it, run: " + e.Step.Command
}

// Read asks the system what is set up. Nothing of it is remembered.
func (m Machine) Read() (Status, error) {
	switch m.GOOS {
	case "linux":
		return m.readSystemd()
	case "darwin":
		return m.readLaunchd()
	case "windows":
		return m.readWindows()
	}
	return Status{}, unsupported(m.GOOS)
}

// Arm has the system start p at the level to, which is Login or Boot, from the
// next time on. It replaces what was set up. The messages say what was done,
// also when there is an error.
func (m Machine) Arm(p Params, to Level) (messages []string, err error) {
	if to != Login && to != Boot {
		return nil, fmt.Errorf("patcc cannot be set to start at %q", to)
	}
	d := &done{runner: m.Runner}
	p.Home = m.Home
	switch m.GOOS {
	case "linux":
		err = d.armSystemd(m, p, to)
	case "darwin":
		err = d.armLaunchd(m, p, to)
	case "windows":
		err = d.armWindows(m, p, to)
	default:
		err = unsupported(m.GOOS)
	}
	return d.messages, err
}

// EndLingering turns lingering off for the operator, as an Arm with EndLinger
// does, for a caller that has set up the rest in another way.
func (m Machine) EndLingering() (messages []string, err error) {
	d := &done{runner: m.Runner}
	if m.GOOS != "linux" {
		return nil, fmt.Errorf("there is no lingering on %s", m.GOOS)
	}
	err = d.endLinger(m)
	return d.messages, err
}

// Disarm has the system no longer start patcc. That nothing is set up is no
// error.
func (m Machine) Disarm() (messages []string, err error) {
	d := &done{runner: m.Runner}
	switch m.GOOS {
	case "linux":
		err = d.disarmSystemd(m)
	case "darwin":
		err = d.disarmLaunchd(m)
	case "windows":
		err = d.disarmWindows(m)
	default:
		err = unsupported(m.GOOS)
	}
	return d.messages, err
}

// Step says how p gets from the level now to the level to: at once, by Arm or
// Disarm, or by a command that the operator types.
func (m Machine) Step(p Params, now, to Level) Step {
	// With an AppImage lingering stays as it is, so there Arm does it at once.
	if m.GOOS == "linux" && !m.AppImage && now == Boot && to == Login {
		return Step{
			Command: p.command("install", "--no-start", "--boot=false"),
			Why: "It turns lingering off for your user. When you are not logged in, that ends patcc and " +
				"everything else that runs as you, so do it in a terminal of that computer.",
		}
	}
	return Step{}
}

// BootRefusal says why the boot level is not offered here, or is "".
func (m Machine) BootRefusal() string {
	switch m.GOOS {
	case "linux":
		if m.AppImage {
			return "Not offered for an AppImage: starting one with nobody logged in has not been shown to work. " +
				"Take the archive for Linux."
		}
	case "darwin":
		return "Not offered on macOS: starting patcc with nobody logged in has not been shown to work there."
	case "windows":
		return "Not offered on Windows: starting patcc with nobody logged in has not been shown to work there."
	}
	return ""
}

// ProgramRefusal says why the system would not start a program at this file, or
// is "". What to do about it is for the caller to say.
func (m Machine) ProgramRefusal(exe string) string {
	// systemd refuses these characters however they are quoted.
	if m.GOOS == "linux" &&
		(strings.ContainsAny(exe, `"'\`) || strings.IndexFunc(exe, unicode.IsControl) >= 0) {
		return fmt.Sprintf("systemd cannot run a program whose path holds a quote (\" or '), "+
			"a backslash or a control character: %q", exe)
	}
	return ""
}

// AdminRefusal says why an administrator cannot bring another user's patcc to
// the level to here, or is "".
func (m Machine) AdminRefusal(to Level) string {
	switch {
	case m.GOOS == "darwin" && m.BootRefusal() != "": // that level alone needs an administrator
		return "Acting for another user is not offered on macOS.\n" + m.BootRefusal()
	case m.GOOS == "linux" && to == Off:
		return "On Linux an administrator can only turn lingering on for another user. " +
			"To switch patcc off, that user runs: patcc uninstall"
	case m.GOOS == "linux":
		return m.BootRefusal() // lingering leads to no other level
	}
	return ""
}

// command is a command line of p's program with these words and then the
// options of p.
func (p Params) command(words ...string) string {
	words = append(words, p.Arguments()[1:]...) // without "http"
	return shellLine(append(append([]string{p.Exe}, words...), p.EnvArguments()...)...)
}

// shellLine is a command line to paste into a shell.
func shellLine(words ...string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = ShellWord(w)
	}
	return strings.Join(quoted, " ")
}
