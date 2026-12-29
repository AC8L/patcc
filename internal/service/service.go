// Package service holds patcc's rules. It owns the stored file, the log, one
// supervised rigctld per radio that is switched on and, if wanted, Pat.
package service

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/modem"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/serialports"
	"github.com/AC8L/patcc/internal/store"
)

// Timings are the intervals and limits the service works with.
type Timings struct {
	PortPoll, FreqPoll, StopGrace time.Duration
	BackoffMin, BackoffMax        time.Duration // the pause doubles from one to the other
	RigTimeout                    time.Duration // for one question to a rigctld
	PatPoll, PatStopGrace         time.Duration
	ReloadPoll, ReloadWait        time.Duration // the pause between questions to a Pat that reloads, and the limit for all
	RigctldWait                   time.Duration // how long Pat's reading of its rigs waits for a rigctld that is starting
	// At a connect of Pat's: for its config, for an answer of the radio, and then
	// of the modem. Together they stay under the 15 s after which Pat gives up.
	ModemPatWait, ModemRigWait, ModemReady time.Duration
	Modem                                  modem.Timings
	// XaraAskAgain is how old a failed question to the program xara is when
	// the view asks again; 0 is the usual time.
	XaraAskAgain time.Duration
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
		ReloadPoll:   200 * time.Millisecond,
		ReloadWait:   10 * time.Second,
		RigctldWait:  10 * time.Second,
		ModemPatWait: time.Second,
		ModemRigWait: 3 * time.Second,
		ModemReady:   10 * time.Second,
		Modem:        modem.DefaultTimings(),
	}
}

// Options says how a Service is set up. ConfigDir and StateDir are required.
type Options struct {
	ConfigDir, StateDir string
	ListenAddr          string                       // patcc's own page address
	Hostname            string                       // this machine's name; "" means os.Hostname
	Env                 func(string) string          // nil means os.Getenv
	LookPath            func(string) (string, error) // nil means exec.LookPath
	LogOut              io.Writer                    // second destination of the log; may be nil
	Timings             Timings                      // the zero value means DefaultTimings
	WithPat             bool                         // start Pat too, whatever the environment and the setting say
	StartCommand        string                       // what to type to start this patcc again; "" means "patcc http"
	Carried             carried.Set                  // the programs inside this patcc; the zero Set carries nothing
	// Startup is this patcc and the system that can start it with the computer.
	// It is asked at every use; nil means that this cannot be set here.
	Startup func() install.Running
}

// Service is safe for use by several goroutines.
type Service struct {
	o   Options
	log *eventlog.Log
	run runFile

	// These have locks of their own, which are held for nothing else.
	claims     claims     // which modem has which radio
	modemPorts portsGiven // to modems that run or are being started

	// op is held for the whole of one operator action, so that two of them do
	// not mix. It is taken before mu.
	op sync.Mutex

	// checking is held while carried files are written: by unpacking and by the
	// check before a start. It is never taken while holding mu.
	checking sync.Mutex

	// asking is held while the program xara is asked what it can do, so that a
	// second caller finds the answer. It is never taken while holding mu.
	asking sync.Mutex

	// telling is held while a radio is told to receive later than it should have
	// been; see tellUntold. It is never taken while holding mu.
	telling sync.Mutex

	startup startup // starting with the computer; it has a lock of its own

	// starting is held for reading from the question whether a supervisor's
	// Hamlib is still in use until its rigctld is started, and for writing
	// while the Hamlibs in use are replaced. It is taken before mu.
	starting sync.RWMutex

	// mu guards what follows. It is never held while waiting for a rigctld, a
	// supervisor or the network.
	mu      sync.Mutex
	file    store.File
	sups    map[string]*supervisor // by radio name
	ctx     context.Context        // nil until Start
	closed  bool
	hamlibs []hamlibUse // the Hamlibs in use; see findHamlib
	// saidLacking are the radios, by name, of which the log has said since the
	// last look at the Hamlibs that theirs does not have their model, or has it
	// under another name.
	saidLacking map[string]bool
	portsErr    string
	pat         patState
	patRun      *patRun     // nil unless patcc runs Pat
	patChild    *proc.Proc  // the newest Pat that patcc started; kept for its output
	patCarried  bool        // patChild is the Pat that patcc carries
	xaraSeen    xaraOutcome // of the last question to the program xara
	xaraAsking  bool        // the view has a question under way
	listeners   map[modemMode]*modemListener
	// saidUnusable is why the log has said that patcc does not listen for a
	// modem.
	saidUnusable map[modemMode]string
	untold       map[string]bool     // the radios, by name, still to be told to receive; see tellToReceive
	hints        map[bindingKey]bool // bindings added in this run and not yet seen in use by Pat

	// What the service does with Pat in the background ends with bg.
	bg     context.Context
	stopBg context.CancelFunc
	wg     sync.WaitGroup // Add only while holding mu and not closed

	// The operator's request to stop patcc; see Stop.
	stopAsked chan struct{}
	stopOnce  sync.Once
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
	if o.Hostname == "" {
		o.Hostname, _ = os.Hostname() // without it, an address or localhost still does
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
	notYet := newHamlibUse("", "")
	notYet.err = refuse("no_hamlib", "Hamlib has not been looked for yet")
	notYet.view.Error = notYet.err.Error()
	bg, stopBg := context.WithCancel(context.Background())
	if o.StartCommand == "" {
		o.StartCommand = "patcc http"
	}
	return &Service{
		bg:        bg,
		stopBg:    stopBg,
		stopAsked: make(chan struct{}),
		pat: patState{
			owed:    map[string]bool{},
			owedAll: file.PatReloadOwed,
			sent:    map[string]patapi.Rig{},
			notes:   map[string]string{},
			found:   map[string]string{},
			first:   map[string]bool{},
		},
		o:       o,
		log:     log,
		run:     runFile{path: filepath.Join(o.StateDir, runFileName)},
		file:    file,
		sups:    map[string]*supervisor{},
		hamlibs: []hamlibUse{notYet},

		saidLacking:  map[string]bool{},
		listeners:    map[modemMode]*modemListener{},
		saidUnusable: map[modemMode]string{},
		untold:       map[string]bool{},
		hints:        map[bindingKey]bool{},
	}, nil
}

// Start stops what an earlier run left behind, finds Hamlib (unpacking the one
// patcc carries, if that is to be used), removes what an older patcc unpacked,
// starts the radios that are switched on, listens for the modems that are bound
// to radios, begins to follow Pat and, if that is wanted, starts Pat. When ctx
// ends, every modem, every rigctld and that Pat are stopped as by Close. A
// second call does nothing.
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

	running, unknown := s.stopLeftovers()
	s.findHamlib(s.bg) // ends with ctx, and with Close
	s.removeOlder(running, unknown)
	s.startIdle("patcc started")
	s.listenForPat()
	if s.withPat() {
		s.radiosTried()
		if err := s.startPat("patcc started"); err != nil && !isSilent(err) { // that is logged
			s.log.Add("", "Pat not started: %v", err)
		}
	}
}

// Close stops every modem and then every rigctld the service started, after
// telling a radio that transmits to stop, and then the Pat it started. It
// returns when they are gone and an operator action under way is over. It may be
// called again.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true // from here on startRadio, startListener, startPat and ready start nothing
	pat := s.patRun
	var sups []*supervisor
	for _, v := range s.sups {
		sups = append(sups, v)
	}
	s.mu.Unlock()

	s.stopBg() // it ends the modems, for which each rigctld waits
	for _, v := range sups {
		v.cancel(errClosed)
	}
	for _, v := range sups {
		<-v.done
	}
	if pat != nil {
		<-pat.done // it ends with bg, after the radios
	}
	s.wg.Wait()
	// An action under way ends before the log does; a later one is refused.
	s.op.Lock()
	defer s.op.Unlock()
	s.startup.mu.Lock()
	defer s.startup.mu.Unlock()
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
	return s.updateLocked(change)
}

// updateLocked is update for a caller that holds mu.
func (s *Service) updateLocked(change func(*store.File)) error {
	f := s.file
	f.Radios = slices.Clone(f.Radios)
	f.Bindings = slices.Clone(f.Bindings)
	change(&f)
	if err := store.Save(s.o.ConfigDir, f); err != nil {
		return err
	}
	s.file = f
	return nil
}

// ListenAddr is patcc's own page address, as given in Options.
func (s *Service) ListenAddr() string { return s.o.ListenAddr }

// HostNames are the names by which a machine called hostname can be reached and
// that no other site can have. patcc's page answers to these, and so do the pages
// of the modems it starts. A machine that does not tell its name has localhost.
func HostNames(hostname string) []string {
	names := []string{"localhost"}
	if hostname != "" {
		short := strings.TrimSuffix(strings.ToLower(hostname), ".local")
		first, _, _ := strings.Cut(hostname, ".")
		names = append(names, short, short+".local", first, first+".local")
	}
	return names
}

// LogError is why the last event could not be written to the log file, or "".
func (s *Service) LogError() string {
	if err := s.log.Err(); err != nil {
		return err.Error()
	}
	return ""
}

// Settings are the stored settings, whatever the environment says.
func (s *Service) Settings() store.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.file.Settings
}

// settingVars are the variables that go before a stored setting.
var settingVars = []string{"PATCC_PAT_ADDR", "PATCC_PAT_BIN", "PATCC_HAMLIB_DIR", "PATCC_WITH_PAT", "PATCC_FIRST_PORT",
	"PATCC_XARA_BIN", "PATCC_XARA_HF_ADDR", "PATCC_XARA_FM_ADDR", "PATCC_FIRST_MODEM_PORT"}

// SettingsEnv are the variables that the service runs with and that go before
// a stored setting, with their values. It is never nil.
func (s *Service) SettingsEnv() map[string]string {
	set := map[string]string{}
	for _, name := range settingVars {
		if value := s.o.Env(name); value != "" {
			set[name] = value
		}
	}
	return set
}

// WithPatOption says whether the service was told to start Pat by its own
// options, which goes before the variable and the setting.
func (s *Service) WithPatOption() bool { return s.o.WithPat }

// UpdateSettings replaces the stored settings. A blank value means the default.
// It starts and stops nothing, but patcc listens for a modem at its new address
// from then on. While that modem runs, a new address is refused.
func (s *Service) UpdateSettings(in store.Settings) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	in.PatAddr = strings.TrimSpace(in.PatAddr)
	in.PatBin = strings.TrimSpace(in.PatBin)
	in.HamlibDir = strings.TrimSpace(in.HamlibDir)
	in.XaraBin = strings.TrimSpace(in.XaraBin)
	in.XaraHFAddr = strings.TrimSpace(in.XaraHFAddr)
	in.XaraFMAddr = strings.TrimSpace(in.XaraFMAddr)
	if in.PatAddr != "" {
		if _, err := patapi.Normalize(in.PatAddr); err != nil {
			return refuse("invalid", "%v", err)
		}
	}
	if in.FirstPort != 0 && (in.FirstPort < minPort || in.FirstPort > maxPort) {
		return refuse("invalid", "the first port must be a number from %d to %d", minPort, maxPort)
	}
	if err := checkModemSettings(in); err != nil {
		return err
	}
	addrs, _ := s.modemAddrs(in)
	for _, l := range s.modemListeners() {
		st := l.launcher.State()
		if l.addr != addrs[l.modemMode] && st.Phase != modemIdle {
			return refuse("invalid", "%s; stop it before changing its address", l.about(cmp.Or(l.radioNow(st), "a radio")))
		}
	}

	old, base := s.Settings(), s.patClient().Base
	s.mu.Lock()
	patRuns := s.patRun != nil
	s.mu.Unlock()
	var fields []string
	for _, f := range []struct {
		what, env string
		changed   bool
		ofPat     bool // what a running Pat was started with
		ofHamlib  bool // what is read only when Hamlib is looked for
	}{
		{"Pat's address", "PATCC_PAT_ADDR", in.PatAddr != old.PatAddr, true, false},
		{"the program for Pat", "PATCC_PAT_BIN", in.PatBin != old.PatBin, true, false},
		{"Hamlib's folder", "PATCC_HAMLIB_DIR", in.HamlibDir != old.HamlibDir, false, true},
		{"start Pat with patcc", "PATCC_WITH_PAT", in.WithPat != old.WithPat, false, false},
		{"the first port", "PATCC_FIRST_PORT", in.FirstPort != old.FirstPort, false, false},
		{"the xara program", "PATCC_XARA_BIN", in.XaraBin != old.XaraBin, false, false},
		{"XARA's VARA HF address", "PATCC_XARA_HF_ADDR", in.XaraHFAddr != old.XaraHFAddr, false, false},
		{"XARA's VARA FM address", "PATCC_XARA_FM_ADDR", in.XaraFMAddr != old.XaraFMAddr, false, false},
		{"the first modem port", "PATCC_FIRST_MODEM_PORT", in.FirstModemPort != old.FirstModemPort, false, false},
	} {
		switch {
		case !f.changed:
			continue
		case s.o.Env(f.env) != "":
			f.what += " (without effect while " + f.env + " is set)"
		case f.ofPat && patRuns:
			f.what += " (used at the next start of Pat, which keeps running as it is)"
		case f.ofHamlib:
			f.what += " (used when Hamlib is looked for again)"
		}
		fields = append(fields, f.what)
	}
	if len(fields) == 0 {
		return nil
	}
	if err := s.update(func(f *store.File) { f.Settings = in }); err != nil {
		return err
	}
	if s.patClient().Base != base {
		s.mu.Lock()
		s.pat.forget()
		s.mu.Unlock()
	}
	s.log.Add("", "settings changed by the operator: %s", strings.Join(fields, ", "))
	s.listenForPat()
	return nil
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
