package service

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/AC8L/patcc/internal/install"
)

// StartupView is what the system has set up for starting patcc with the
// computer, and how that can be changed. Of a variable it shows only the name,
// but for the commands in Steps, which are there to be pasted.
type StartupView struct {
	Level       install.Level                  `json:"level"`
	Runs        string                         `json:"runs"`         // how this patcc was started
	SetUp       string                         `json:"set_up"`       // how the next one will be; "" when off or unreadable
	Differs     []string                       `json:"differs"`      // never null
	Steps       map[install.Level]install.Step `json:"steps"`        // to "off", "login" and "boot"
	Refusal     string                         `json:"refusal"`      // why it cannot be switched on
	BootRefusal string                         `json:"boot_refusal"` // why the boot level is not offered
	Note        string                         `json:"note"`
	Error       string                         `json:"error"` // why the level cannot be read, in the system's words
}

// startup is what the service remembers of starting with the computer. The level
// itself is not among it: that is always read from the system.
type startup struct {
	// mu is held while the system is asked or changed, so that two of its
	// programs never run at once and no reading falls into a change. They may
	// take 20 seconds each, so it is not Service.mu, for which every request
	// waits, and not Service.op either: a page that only shows its settings would
	// hold up the switching of a radio. It is never taken while holding
	// Service.mu; Close takes it after op.
	mu   sync.Mutex
	last install.Level // of the last reading; "" when it is not known
	// byHand is what an Arm for the boot level left to the operator. The command
	// only turns lingering on, so it leads to boot from the login level alone,
	// and only while what is set up is the patcc that runs. Otherwise Arm has to
	// run again.
	byHand install.Step
}

// Startup asks the system what is set up. It may take long.
func (s *Service) Startup() StartupView {
	s.startup.mu.Lock()
	defer s.startup.mu.Unlock()
	run := s.running()
	if err := s.open(); err != nil {
		v := unread(run)
		v.Error = err.Error()
		return v
	}
	return s.readStartup(run, false)
}

// SetStartup has the system start the patcc that runs now at the level to, from
// the next time on, or no longer start it. It starts and stops nothing. A level
// that the system has already is set up anew. When a part is left to the
// operator, the view has the command.
func (s *Service) SetStartup(to install.Level) (StartupView, error) {
	if to != install.Off && to != install.Login && to != install.Boot {
		return StartupView{}, refuse("invalid", "the level must be %q, %q or %q", install.Off, install.Login, install.Boot)
	}
	s.startup.mu.Lock()
	defer s.startup.mu.Unlock()
	if err := s.open(); err != nil {
		return StartupView{}, err
	}
	run := s.running()
	m := run.Machine
	// Without a Machine there is nothing to switch off either.
	if run.Refusal != nil && (to != install.Off || m.GOOS == "") {
		return StartupView{}, refuse("invalid", "%v", run.Refusal)
	}
	before := s.readStartup(run, false)
	if text := m.BootRefusal(); to == install.Boot && text != "" {
		// Lingering may have what is set up start at boot all the same. To set
		// that up anew takes no more than a start at login does.
		if before.Level != install.Boot {
			return StartupView{}, refuse("invalid", "%s", text)
		}
		to = install.Login
	}
	if to != install.Off && before.Error != "" { // whether it takes a command is not known
		return StartupView{}, errors.New(before.Error)
	}
	if step := before.Steps[to]; step.Command != "" {
		return StartupView{}, refuse("needs_command", "%s\nIt takes a command, run on the computer that patcc runs on.", step.Why)
	}

	var messages []string
	var err error
	if to == install.Off {
		if messages, err = m.Disarm(); err == nil {
			s.startup.byHand = install.Step{}
		}
	} else {
		messages, err = m.Arm(run.Params, to)
		// An earlier command may name a program that has been moved since.
		s.startup.byHand = install.Step{}
	}
	var byHand *install.ByHand
	if errors.As(err, &byHand) {
		s.startup.byHand = byHand.Step
		messages = append(messages, byHand.Step.Why)
		err = nil
	}
	after := s.readStartup(run, true)
	if err != nil {
		messages = append(messages, err.Error())
	}
	// What was off and stays off is no change.
	if err != nil || before.Error != "" || before.Level != install.Off || after.Error != "" || after.Level != install.Off {
		s.log.Add("", "start with the computer: now %s, by the page; %s", levelWords(s.startup.last), strings.Join(messages, "; "))
	}
	return after, err
}

// running is the patcc that runs now, asked anew: its program may have been
// moved or deleted since.
func (s *Service) running() install.Running {
	if s.o.Startup == nil {
		return install.Running{
			Params:  install.Params{Addr: s.o.ListenAddr, WithPat: s.o.WithPat},
			Refusal: errors.New("This patcc cannot be set here to start with the computer."),
		}
	}
	return s.o.Startup()
}

// open is an error once the service is closed.
func (s *Service) open() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	return nil
}

// unread is the view without what the system says.
func unread(run install.Running) StartupView {
	v := StartupView{
		Level:       install.Off,
		Runs:        run.Params.Words(),
		Differs:     []string{},
		Steps:       map[install.Level]install.Step{install.Off: {}, install.Login: {}, install.Boot: {}},
		BootRefusal: run.Machine.BootRefusal(),
	}
	if run.Refusal != nil {
		v.Refusal = run.Refusal.Error()
	}
	return v
}

// readStartup asks the system, for a caller that holds startup.mu. changed says
// that the service itself has just changed what is set up; without it, another
// level than at the last reading goes into the log.
func (s *Service) readStartup(run install.Running, changed bool) StartupView {
	v := unread(run)
	if run.Machine.GOOS == "" {
		return v
	}
	status, err := run.Machine.Read()
	if err != nil {
		v.Error = err.Error()
		if changed {
			s.startup.last = ""
		}
		return v
	}
	// An administrator's command writes no log of its own: this is the only
	// record of it.
	if last := s.startup.last; !changed && last != "" && last != status.Level {
		s.log.Add("", "start with the computer: now %s, was %s; changed outside the page",
			levelWords(status.Level), levelWords(last))
	}
	s.startup.last = status.Level
	if status.Level != install.Login {
		s.startup.byHand = install.Step{}
	}

	v.Level, v.Note = status.Level, status.Note
	switch {
	case status.SetUp != nil:
		v.SetUp = status.SetUp.Words()
		now := run.Params
		now.Exe = cmp.Or(now.Exe, status.SetUp.Exe) // one that cannot be told is no difference
		v.Differs = append(v.Differs, status.SetUp.Differences(now)...)
	case status.Level != install.Off:
		v.Differs = append(v.Differs, "what is set up cannot be read, or was not made by patcc")
	}
	// The commands would set up what is refused, and be refused themselves.
	if run.Refusal == nil {
		for to := range v.Steps {
			v.Steps[to] = run.Machine.Step(run.Params, status.Level, to)
		}
		if s.startup.byHand.Command != "" && len(v.Differs) == 0 {
			v.Steps[install.Boot] = s.startup.byHand
		}
	}
	return v
}

func levelWords(level install.Level) string {
	switch level {
	case "":
		return "not known"
	case install.Off:
		return "off"
	}
	return fmt.Sprintf("at %s", level)
}
