// Package fakesystem is a pretend system that starts patcc with the computer,
// for tests and trial runs. It answers the commands that patcc gives the real
// one, runs none of them, and reads and writes no file. It is also a pretend
// registry of Windows, for the programs that start at login.
package fakesystem

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

const (
	unit  = "patcc.service"
	label = "io.github.ac8l.patcc"
)

// System is a pretend system with one user, who is logged in.
type System struct {
	goos string

	mu               sync.Mutex
	calls            []string
	failing          []failure
	enabled          bool // the unit, for the next start
	running          bool
	linger           bool
	loaded           bool              // the launchd agent
	disabled         map[string]string // what print-disabled says of a launchd service
	started, stopped int
	entries          map[string]string // the programs that Windows starts at login, by SID
	switchedOff      map[string]bool   // Windows' own mark for them
	entryError       error             // of the next call about an entry
}

type failure struct{ prefix, output string }

// New is a system on which nothing is set up. goos is named as in
// runtime.GOOS.
func New(goos string) *System {
	return &System{goos: goos, entries: map[string]string{}, switchedOff: map[string]bool{}}
}

var errExit = errors.New("exit status 1")

// Run does what the command would do. One that it does not know fails.
func (s *System) Run(name string, args ...string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	call := strings.Join(append([]string{name}, args...), " ")
	s.calls = append(s.calls, call)
	for _, f := range s.failing {
		if strings.HasPrefix(call, f.prefix) {
			return f.output, errExit
		}
	}
	switch {
	case s.goos == "linux" && name == "systemctl":
		return s.systemctl(strings.Join(args, " "))
	case s.goos == "linux" && name == "loginctl":
		return s.loginctl(args)
	case s.goos == "darwin" && name == "launchctl":
		return s.launchctl(args)
	}
	return unknown(call)
}

func unknown(call string) (string, error) {
	return "fakesystem: unknown command: " + call, errExit
}

func (s *System) systemctl(args string) (string, error) {
	switch args {
	case "--user daemon-reload":
	case "--user enable " + unit:
		s.enabled = true
	case "--user enable --now " + unit:
		s.enabled = true
		if !s.running {
			s.running = true
			s.started++
		}
	case "--user disable " + unit:
		s.enabled = false
	case "--user disable --now " + unit:
		s.enabled = false
		if s.running {
			s.running = false
			s.stopped++
		}
	case "--user is-enabled " + unit:
		if !s.enabled {
			return "disabled\n", errExit
		}
		return "enabled\n", nil
	default:
		return unknown("systemctl " + args)
	}
	return "", nil
}

// loginctl takes any user's name for that of the one user.
func (s *System) loginctl(args []string) (string, error) {
	words := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--no-ask-password" })
	if len(words) > 0 {
		switch words[0] {
		case "enable-linger":
			s.linger = true
			return "", nil
		case "disable-linger":
			s.linger = false
			return "", nil
		case "show-user":
			if words[len(words)-1] != "--property=Linger" {
				break
			}
			if s.linger {
				return "Linger=yes\n", nil
			}
			return "Linger=no\n", nil
		}
	}
	return unknown("loginctl " + strings.Join(args, " "))
}

// launchctl takes any number for that of the one user. It answers a failure in
// launchctl's words, on which patcc and its operator have to go.
func (s *System) launchctl(args []string) (string, error) {
	call := "launchctl " + strings.Join(args, " ")
	if len(args) < 2 {
		return unknown(call)
	}
	command, target := args[0], args[1]
	uid, service, _ := strings.Cut(strings.TrimPrefix(target, "gui/"), "/")
	if !strings.HasPrefix(target, "gui/") || uid == "" {
		return unknown(call)
	}
	switch {
	case command == "bootstrap" && len(args) == 3 && service == "" && strings.HasSuffix(args[2], label+".plist"):
		if s.loaded || s.disabled[label] == "disabled" || s.disabled[label] == "true" {
			return "Bootstrap failed: 5: Input/output error\n", errExit
		}
		s.loaded = true
		s.started++
	case command == "print-disabled" && len(args) == 2 && service == "":
		var b strings.Builder
		b.WriteString("disabled services = {\n")
		for _, name := range slices.Sorted(maps.Keys(s.disabled)) {
			fmt.Fprintf(&b, "\t%q => %s\n", name, s.disabled[name])
		}
		b.WriteString("}\n")
		return b.String(), nil
	case len(args) != 2 || service != label:
		return unknown(call)
	case command == "bootout":
		if !s.loaded {
			return "Boot-out failed: 3: No such process\n", errExit
		}
		s.loaded = false
		s.stopped++
	case command == "print":
		if !s.loaded {
			return fmt.Sprintf("Bad request.\nCould not find service %q in domain for user gui: %s\n", label, uid), errExit
		}
		return target + " = {\n}\n", nil
	case command == "enable":
		s.setDisabled(label, "enabled")
	default:
		return unknown(call)
	}
	return "", nil
}

// Calls are the commands so far, those that failed too.
func (s *System) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// Fail makes every command that begins with prefix fail with this output from
// now on, and do nothing.
func (s *System) Fail(prefix, output string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing = append(s.failing, failure{prefix, output})
}

// SetRunning says whether the service runs. It does not count as a start or a
// stop.
func (s *System) SetRunning(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = on
}

// SetLoaded says whether launchd has the agent loaded. It does not count as a
// start or a stop.
func (s *System) SetLoaded(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = on
}

// Loaded says whether launchd has the agent loaded.
func (s *System) Loaded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loaded
}

// SetDisabled names a launchd service in print-disabled's answer with this
// word: "disabled" or "true" for one that is off, "enabled" or "false" for one
// that is not.
func (s *System) SetDisabled(service, word string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setDisabled(service, word)
}

func (s *System) setDisabled(service, word string) {
	if s.disabled == nil {
		s.disabled = map[string]string{}
	}
	s.disabled[service] = word
}

// Started is how often a command started the service.
func (s *System) Started() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started
}

// Stopped is how often a command stopped the service.
func (s *System) Stopped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

// SetLinger turns lingering on or off for the user.
func (s *System) SetLinger(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.linger = on
}

// Linger says whether lingering is on for the user.
func (s *System) Linger() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.linger
}

// Entry is the command that Windows starts when the user with this SID logs in,
// or "". on is false for one that was switched off in Windows. This and the two
// below run no command, so Calls does not have them.
func (s *System) Entry(sid string) (command string, on bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.takeEntryError(); err != nil {
		return "", false, err
	}
	command = s.entries[sid]
	return command, command != "" && !s.switchedOff[sid], nil
}

// SetEntry sets the user's entry, and takes Windows' own "off" mark away.
func (s *System) SetEntry(sid, command string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.takeEntryError(); err != nil {
		return err
	}
	s.entries[sid] = command
	delete(s.switchedOff, sid)
	return nil
}

// DeleteEntry deletes the user's entry. As in Windows, a mark stays.
func (s *System) DeleteEntry(sid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.takeEntryError(); err != nil {
		return err
	}
	delete(s.entries, sid)
	return nil
}

// SetSwitchedOff says whether the user switched the entry off in Windows, under
// "Startup apps".
func (s *System) SetSwitchedOff(sid string, off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.switchedOff[sid] = off
}

// FailNextEntry makes the next call of Entry, SetEntry or DeleteEntry fail with
// err, and do nothing.
func (s *System) FailNextEntry(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entryError = err
}

func (s *System) takeEntryError() error {
	err := s.entryError
	s.entryError = nil
	return err
}
