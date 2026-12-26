// Package service holds patcc's rules. It owns the stored file, the log and one
// supervised rigctld per radio that is switched on.
package service

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/serialports"
	"github.com/AC8L/patcc/internal/store"
)

// Timings are the intervals and limits the service works with.
type Timings struct {
	PortPoll, FreqPoll, StopGrace time.Duration
	BackoffMin, BackoffMax        time.Duration // the pause doubles from one to the other
	RigTimeout                    time.Duration // for one question to a rigctld
	PatPoll, PatStopGrace         time.Duration
}

// DefaultTimings are the timings used outside tests.
func DefaultTimings() Timings {
	return Timings{
		PortPoll:     2 * time.Second,
		FreqPoll:     3 * time.Second,
		StopGrace:    3 * time.Second,
		BackoffMin:   2 * time.Second,
		BackoffMax:   30 * time.Second,
		RigTimeout:   2 * time.Second,
		PatPoll:      5 * time.Second,
		PatStopGrace: 10 * time.Second,
	}
}

// Options says how a Service is set up. ConfigDir and StateDir are required.
type Options struct {
	ConfigDir, StateDir string
	ListenAddr          string                       // patcc's own page address
	Env                 func(string) string          // nil means os.Getenv
	LookPath            func(string) (string, error) // nil means exec.LookPath
	LogOut              io.Writer                    // second destination of the log; may be nil
	Timings             Timings                      // the zero value means DefaultTimings
}

// Service is safe for use by several goroutines.
type Service struct {
	o   Options
	log *eventlog.Log
	run runFile

	// op is held for the whole of one operator action, so that two of them do
	// not mix. It is taken before mu.
	op sync.Mutex

	// mu guards what follows. It is never held while waiting for a rigctld, a
	// supervisor or the network.
	mu        sync.Mutex
	file      store.File
	sups      map[string]*supervisor // by radio name
	ctx       context.Context        // nil until Start
	closed    bool
	inst      hamlib.Install
	models    []hamlib.Model
	hamlibErr error // nil when Hamlib is usable
	portsErr  string
	pat       patState

	// What the service does with Pat in the background ends with bg.
	bg     context.Context
	stopBg context.CancelFunc
	wg     sync.WaitGroup // Add only while holding mu and not closed
}

var errClosed = errors.New("patcc is stopping")

// New loads the stored file and opens the log. It starts nothing. A stored
// file that cannot be understood is an error, and is left as it is.
func New(o Options) (*Service, error) {
	if o.ConfigDir == "" || o.StateDir == "" {
		return nil, errors.New("no folder given for patcc's stored file or state")
	}
	if o.Env == nil {
		o.Env = os.Getenv
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Timings == (Timings{}) {
		o.Timings = DefaultTimings()
	}
	file, err := store.Load(o.ConfigDir)
	if err != nil {
		return nil, err
	}
	log, err := eventlog.Open(eventlog.Options{
		Path: filepath.Join(o.StateDir, eventlog.FileName),
		Out:  o.LogOut,
	})
	if err != nil {
		return nil, err
	}
	bg, stopBg := context.WithCancel(context.Background())
	return &Service{
		bg:     bg,
		stopBg: stopBg,
		pat: patState{
			owed:    map[string]bool{},
			owedAll: file.PatReloadOwed,
			sent:    map[string]patapi.Rig{},
			notes:   map[string]string{},
			first:   map[string]bool{},
		},
		o:         o,
		log:       log,
		run:       runFile{path: filepath.Join(o.StateDir, runFileName)},
		file:      file,
		sups:      map[string]*supervisor{},
		hamlibErr: refuse("no_hamlib", "Hamlib has not been looked for yet"),
	}, nil
}

// Start stops what an earlier run left behind, finds Hamlib, starts the radios
// that are switched on and begins to follow Pat. When ctx ends, every rigctld is
// stopped as by Close. A second call does nothing.
func (s *Service) Start(ctx context.Context) {
	s.op.Lock()
	defer s.op.Unlock()

	s.mu.Lock()
	if s.ctx != nil || s.closed {
		s.mu.Unlock()
		return
	}
	s.ctx = ctx
	context.AfterFunc(ctx, s.stopBg)
	s.wg.Add(1)
	go s.readPat()
	s.mu.Unlock()

	s.stopLeftovers()
	s.findHamlib(s.bg) // ends with ctx, and with Close
	s.startIdle("patcc started")
}

// Close stops every rigctld the service started, after telling a radio that
// transmits to stop, and returns when they are gone and an operator action under
// way is over. It may be called again.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true // from here on startRadio and ready start nothing
	var sups []*supervisor
	for _, v := range s.sups {
		sups = append(sups, v)
	}
	s.mu.Unlock()

	s.stopBg()
	for _, v := range sups {
		v.cancel(errClosed)
	}
	for _, v := range sups {
		<-v.done
	}
	s.wg.Wait()
	// An action under way ends before the log does; a later one is refused.
	s.op.Lock()
	defer s.op.Unlock()
	s.log.Close()
}

// begin starts an operator action. The caller calls the returned function when
// the action is over.
func (s *Service) begin() (end func(), err error) {
	s.op.Lock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.op.Unlock()
		return nil, errClosed
	}
	return s.op.Unlock, nil
}

// update changes the stored file. When it cannot be written nothing changes.
func (s *Service) update(change func(*store.File)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.file
	f.Radios = slices.Clone(f.Radios)
	change(&f)
	if err := store.Save(s.o.ConfigDir, f); err != nil {
		return err
	}
	s.file = f
	return nil
}

// Hamlib is the installation in use, or the reason there is none.
func (s *Service) Hamlib() (hamlib.Install, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inst, s.hamlibErr
}

// RescanHamlib looks for Hamlib again and starts the radios that were waiting
// for it. A rigctld that runs is left running.
func (s *Service) RescanHamlib() error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()
	if err := s.findHamlib(s.bg); err != nil {
		return err
	}
	s.startIdle("Hamlib was found")
	return nil
}

// findHamlib finds Hamlib and reads its models. The caller holds op.
func (s *Service) findHamlib(ctx context.Context) error {
	s.mu.Lock()
	dir := s.file.Settings.HamlibDir
	s.mu.Unlock()
	if env := s.o.Env("PATCC_HAMLIB_DIR"); env != "" {
		dir = env
	}

	var models []hamlib.Model
	inst, err := hamlib.Find(dir, s.o.LookPath)
	if err == nil {
		models, err = inst.Models(ctx)
	}
	switch {
	case err != nil:
		err = refuse("no_hamlib", "Hamlib cannot be used: %v", err)
	case len(models) == 0:
		err = refuse("no_hamlib", "Hamlib cannot be used: %s lists no radio models", inst.Rigctl)
	}
	if err != nil {
		inst, models = hamlib.Install{}, nil
		s.log.Add("", "%v", err)
	} else {
		s.log.Add("", "using Hamlib %s in %s", inst.Version, inst.Dir)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.inst, s.models, s.hamlibErr = inst, models, err
	return err
}

// Models lists the radio models Hamlib knows, with its own stand-ins only when
// showTest is set.
func (s *Service) Models(showTest bool) []hamlib.Model {
	s.mu.Lock()
	defer s.mu.Unlock()
	models := []hamlib.Model{}
	for _, m := range s.models {
		if showTest || !hamlib.IsTest(m) {
			models = append(models, m)
		}
	}
	return models
}

// Ports lists the names of the system's serial ports.
func (s *Service) Ports() []string {
	ports, err := serialports.List()
	var failure string
	if err != nil {
		failure = err.Error()
	}
	s.mu.Lock()
	changed := failure != s.portsErr
	s.portsErr = failure
	s.mu.Unlock()
	if changed && failure != "" {
		s.log.Add("", "the serial ports cannot be listed: %s", failure)
	}
	if ports == nil {
		ports = []string{}
	}
	return ports
}

// Log returns the newest n events of a radio, or of everything when radio is
// "", newest last; n <= 0 means all that are held.
func (s *Service) Log(radio string, n int) []eventlog.Event {
	return s.log.Tail(radio, n)
}
