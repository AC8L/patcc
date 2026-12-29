package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/AC8L/patcc/internal/netport"
	"github.com/AC8L/patcc/internal/proc"
)

const runFileName = "run.json"

// runEntry is one program that patcc started and has not stopped: the rigctld
// of a radio, a modem, or Pat. That of a modem stays until its radio was told to
// receive, so that the next patcc does it if this one cannot.
type runEntry struct {
	Radio   string `json:"radio"` // "" for Pat, as in the log
	PID     int    `json:"pid"`
	TCPPort int    `json:"tcp_port"`           // 0 for Pat; of a modem, its command port
	VFOMode bool   `json:"vfo_mode,omitempty"` // the rigctld takes a VFO with every command
	Program string `json:"program,omitempty"`  // the file that runs; "" in an older patcc's entry
	Modem   string `json:"modem,omitempty"`    // "xara"; "" for a rigctld and for Pat

	// over: the modem is gone, and its radio is still to be told. By now its
	// process id may be that of another program, also of one in this list.
	over bool
}

// runFile records the running programs, so that the next patcc knows of them if
// this one ends without stopping them.
type runFile struct {
	path string

	mu      sync.Mutex
	entries []runEntry
}

func (r *runFile) add(e runEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	return r.save()
}

// remove takes out the program that runs, or ran until now, with this id.
func (r *runFile) remove(pid int) error {
	return r.removeIf(func(e runEntry) bool { return e.PID == pid && !e.over })
}

// told takes out the modems of a radio that are gone, as it was told to receive.
func (r *runFile) told(radio string) error {
	return r.removeIf(func(e runEntry) bool { return e.over && e.Radio == radio })
}

// removeIf writes the file only when there is something to take out.
func (r *runFile) removeIf(which func(runEntry) bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.ContainsFunc(r.entries, which) {
		return nil
	}
	r.entries = slices.DeleteFunc(r.entries, which)
	return r.save()
}

// ended notes that the modem of an entry is gone. The file does not say so: the
// next patcc sees for itself.
func (r *runFile) ended(e runEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.Index(r.entries, e); i >= 0 {
		r.entries[i].over = true
	}
}

// rename has the modems of a radio follow its new name.
func (r *runFile) rename(old, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := false
	for i, e := range r.entries {
		if e.Modem != "" && e.Radio == old {
			r.entries[i].Radio, found = name, true
		}
	}
	if !found {
		return nil
	}
	return r.save()
}

// load reads the entries of the run before this one.
func (r *runFile) load() ([]runEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []runEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", r.path, err)
	}
	r.entries = entries
	return slices.Clone(entries), nil
}

// save replaces the file in one step. The caller holds mu.
func (r *runFile) save() error {
	entries := r.entries
	if entries == nil {
		entries = []runEntry{} // [] and not null
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

// recorded logs a failure to write the run file. The program runs all the same.
func (s *Service) recorded(err error) {
	if err != nil {
		s.log.Add("", "the list of running programs cannot be written: %v", err)
	}
}

// stopLeftovers stops each modem and each rigctld that an earlier run started
// and did not stop. A Pat of that run is left alone. The modems come first: a
// radio is told to receive through its rigctld. Those of a kind are dealt with
// side by side, as a silent rigctld takes seconds. It returns the entries of the
// earlier run whose program still runs afterwards, a Pat among them, and why
// they are not known if the run file cannot be read.
func (s *Service) stopLeftovers() ([]runEntry, error) {
	entries, err := s.run.load()
	if err != nil {
		s.log.Add("", "a rigctld left over from an earlier run cannot be looked for: %v", err)
	}
	for _, modems := range []bool{true, false} {
		var wg sync.WaitGroup
		for _, e := range entries {
			if (e.Modem != "") != modems {
				continue
			}
			wg.Go(func() {
				if s.stopLeftover(e) {
					s.recorded(s.run.removeIf(func(other runEntry) bool { return other == e }))
				}
			})
		}
		wg.Wait()
	}
	return alive(entries), err
}

// stopLeftover reports whether the entry is dealt with, and so leaves the run
// file.
func (s *Service) stopLeftover(e runEntry) bool {
	if e.Modem != "" {
		return s.stopLeftoverModem(e)
	}
	if e.Radio == "" {
		// A Pat that runs from a carried set stays in the run file, or the
		// start after this one would remove the set from under it.
		return !s.leavePat(e.PID) || !below(s.carriedRoot(), e.Program)
	}
	if !isOurRigctld(proc.CommandLine(e.PID), e.TCPPort) {
		s.log.Add(e.Radio, "the rigctld of an earlier run (process %d) is no longer there; nothing stopped", e.PID)
		return true
	}
	// The radio may be gone or changed since: only its keying is taken from it.
	r, _ := s.lookup(e.Radio)
	r.Name, r.TCPPort, r.VFO = e.Radio, e.TCPPort, ""
	if e.VFOMode {
		r.VFO = "A" // either says VFO mode
	}
	s.unkey(r)
	if err := stopPID(e.PID, s.o.Timings.StopGrace); err != nil {
		s.log.Add(e.Radio, "leftover rigctld of an earlier run (process %d) could not be stopped: %v", e.PID, err)
		return false
	}
	s.log.Add(e.Radio, "leftover rigctld of an earlier run (process %d, port %d) stopped", e.PID, e.TCPPort)
	return true
}

// stopLeftoverModem is stopLeftover for a modem. Its entry stays while its radio
// is still to be told to receive.
func (s *Service) stopLeftoverModem(e runEntry) bool {
	name := strings.ToUpper(e.Modem)
	if !isOurModem(proc.CommandLine(e.PID), e.Program, e.TCPPort) {
		s.log.Add(e.Radio, "the %s of an earlier run (process %d) is no longer there; nothing stopped", name, e.PID)
	} else if err := stopPID(e.PID, s.o.Timings.StopGrace); err != nil {
		s.log.Add(e.Radio, "leftover %s of an earlier run (process %d) could not be stopped: %v", name, e.PID, err)
		return false
	} else {
		s.log.Add(e.Radio, "leftover %s of an earlier run (process %d, port %d) stopped", name, e.PID, e.TCPPort)
	}
	// However it ended, also while no patcc ran, it may have left the radio keyed.
	if r, err := s.lookup(e.Radio); err == nil && !s.tellToReceive(r) {
		s.run.ended(e)
		return false
	}
	return true
}

// leavePat logs what became of the Pat of an earlier run, and reports whether
// it still runs. It is not stopped, as it may be in a Winlink session, and from
// now on it is like any other Pat.
func (s *Service) leavePat(pid int) (runs bool) {
	if isPat(proc.CommandLine(pid)) {
		s.log.Add("", "the Pat of an earlier run (process %d) is still running; patcc will not stop it", pid)
		return true
	}
	s.log.Add("", "the Pat of an earlier run (process %d) is no longer there; nothing stopped", pid)
	return false
}

// isPat reports whether a process with this command line is "pat http".
func isPat(commandLine string) bool {
	named := func(word string) bool {
		name := strings.ToLower(filepath.Base(word))
		return strings.HasPrefix(name, "pat") && !strings.HasPrefix(name, "patcc")
	}
	if runtime.GOOS == "windows" {
		return named(commandLine) // only the program's name; see proc.CommandLine
	}
	words := strings.Fields(commandLine)
	for i, word := range words {
		if i > 0 && word == "http" && named(words[i-1]) {
			return true
		}
	}
	return false
}

// isOurRigctld reports whether a process with this command line is the rigctld
// that patcc started on the port. The process id alone says nothing: the system
// may have given it to another program since.
func isOurRigctld(commandLine string, tcpPort int) bool {
	return isOurs(commandLine, "rigctld", "-t", tcpPort)
}

// isOurModem is isOurRigctld for a modem that was started from the file program.
func isOurModem(commandLine, program string, tcpPort int) bool {
	return program != "" && isOurs(commandLine, filepath.Base(program), "--port", tcpPort)
}

// isOurs reports whether a command line holds the program's name, and the port
// after the option.
func isOurs(commandLine, name, option string, tcpPort int) bool {
	if !strings.Contains(commandLine, name) {
		return false
	}
	if runtime.GOOS == "windows" {
		// Only the program's name is known there; see proc.CommandLine.
		return !netport.Free(tcpPort)
	}
	words := strings.Fields(commandLine)
	for i, word := range words[:len(words)-1] {
		if word == option && words[i+1] == strconv.Itoa(tcpPort) {
			return true
		}
	}
	return false
}

// stopPID ends a process that is not a child of this patcc, killing it if it
// has not gone after grace.
func stopPID(pid int, grace time.Duration) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	defer p.Release()
	// Windows has no SIGTERM and gives an error; the kill covers that.
	if p.Signal(syscall.SIGTERM) == nil && gone(pid, grace) {
		return nil
	}
	err = p.Kill()
	if gone(pid, time.Second) {
		return nil
	}
	if err == nil {
		err = errors.New("it does not end")
	}
	return err
}

// gone waits up to limit for a process to end.
func gone(pid int, limit time.Duration) bool {
	for end := time.Now().Add(limit); proc.Alive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}
