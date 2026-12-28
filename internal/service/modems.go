package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AC8L/patcc/internal/modem"
	"github.com/AC8L/patcc/internal/netport"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/vara"
	"github.com/AC8L/patcc/internal/xara"
)

const defaultFirstModemPort = 8320

// The states of a binding. Those between idle and cannot start are the phases of
// the launcher.
const (
	modemIdle        = "idle"
	modemStarting    = "starting"
	modemRunning     = "running"
	modemStopping    = "stopping"
	modemCannotStart = "cannot start"
	modemUnusable    = "unusable"
)

// modemMode is one modem in one mode: patcc listens for each at an address of
// its own.
type modemMode struct{ modem, mode string }

var modemModes = []modemMode{{modemXara, modeHF}, {modemXara, modeFM}}

func (m modemMode) String() string { return bindingName(store.Binding{Modem: m.modem, Mode: m.mode}) }

// sectionNames are what Pat's page calls the entries whose address may be that
// of one of patcc's listeners.
var sectionNames = map[string]string{modeHF: modeNames[modeHF], modeFM: modeNames[modeFM], "pactor_ptb": "Pactor PTB"}

// claims says which listener has which radio, as a radio serves one modem at a
// time, whatever its kind and mode. It is safe for use by several goroutines.
type claims struct {
	mu      sync.Mutex
	holders map[string]string // by radio
}

// take gives the radio to the listener, unless another one has it. It is ok too
// when this listener has it already.
func (c *claims) take(radio, listener string) (holder string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if holder := c.holders[radio]; holder != "" && holder != listener {
		return holder, false
	}
	if c.holders == nil {
		c.holders = map[string]string{}
	}
	c.holders[radio] = listener
	return listener, true
}

// give takes the radio back from the listener, if that has it.
func (c *claims) give(radio, listener string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.holders[radio] == listener {
		delete(c.holders, radio)
	}
}

// holder is the listener that has the radio, or "".
func (c *claims) holder(radio string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.holders[radio]
}

// modemPorts are the ports of one start: for commands, for data and for the
// modem's own page.
type modemPorts [3]int

// portsGiven are the ports that modems of patcc were given and may not have
// opened yet.
type portsGiven struct {
	mu    sync.Mutex // held while ports are looked at, so that two starts do not find the same
	ports map[int]bool
}

func (g *portsGiven) take(first int, skip map[int]bool) (modemPorts, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	skip = maps.Clone(skip)
	maps.Copy(skip, g.ports)
	for command := first; ; command++ {
		var err error
		if command, err = netport.NextFree(command, skip); err != nil {
			return modemPorts{}, err
		}
		if skip[command+1] || !netport.Free(command+1) {
			continue
		}
		page, err := netport.NextFree(command+2, skip)
		if err != nil {
			return modemPorts{}, err
		}
		if g.ports == nil {
			g.ports = map[int]bool{}
		}
		ports := modemPorts{command, command + 1, page}
		for _, port := range ports {
			g.ports[port] = true
		}
		return ports, nil
	}
}

func (g *portsGiven) give(ports modemPorts) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, port := range ports {
		delete(g.ports, port)
	}
}

// modemStart is a start that was handed to a launcher and whose After has not
// run yet.
type modemStart struct {
	radio store.Radio // as it was for the start
	ports modemPorts
	start modem.Start
	ran   bool     // the program was started
	entry runEntry // in the run file, once it was
}

// modemListener is where patcc listens for the connections of one of Pat's
// entries. It is the kind of modem that its launcher starts, which is XARA.
type modemListener struct {
	modemMode
	s        *Service
	addr     string
	launcher *modem.Launcher
	cancel   context.CancelFunc
	done     chan struct{} // closed when the launcher has ended, and its modem with it

	// mu guards what follows. It is held only to read or write that, and is
	// taken after Service.mu.
	mu      sync.Mutex
	asked   string        // the radio that the plan under way is for, once that is known
	starts  []*modemStart // oldest first; two only while one modem takes the place of another
	failure *failure      // the last refusal, or a failure whose radio is no longer what it was; see failed
}

// failure is why the last connect failed, and on which rows of the page that is
// shown.
type failure struct {
	problem string // as the launcher has it
	radio   string // whose row shows it; "" when that row is gone
	every   bool   // every row shows it, as it had no row of its own when it happened
}

// setModemAddr is the address set for a mode of XARA, and what sets it: a
// variable, or else the setting, whose blank means the usual address.
func (s *Service) setModemAddr(set store.Settings, mode string) (addr, from string) {
	variable, setting, value, usual := "PATCC_XARA_HF_ADDR", "xara_hf_addr", set.XaraHFAddr, defaultXaraHFAddr
	if mode == modeFM {
		variable, setting, value, usual = "PATCC_XARA_FM_ADDR", "xara_fm_addr", set.XaraFMAddr, defaultXaraFMAddr
	}
	if env := s.o.Env(variable); env != "" {
		return env, variable
	}
	return cmp.Or(value, usual), "the setting " + setting
}

// modemAddrs are the addresses to listen at with these settings, and for one
// that patcc cannot use the reason. Those of variables were checked by nobody
// before.
func (s *Service) modemAddrs(set store.Settings) (addrs, unusable map[modemMode]string) {
	addrs, unusable = map[modemMode]string{}, map[modemMode]string{}
	from := map[modemMode]string{}
	var ports []int
	for _, m := range modemModes {
		addrs[m], from[m] = s.setModemAddr(set, m.mode)
		port, err := checkModemAddr(m.mode, addrs[m])
		if err != nil {
			unusable[m] = fmt.Sprintf("%s cannot be used: %v", from[m], err)
			continue
		}
		ports = append(ports, port)
	}
	if len(ports) < len(modemModes) {
		return addrs, unusable
	}
	if err := checkApart(ports[0], ports[1]); err != nil {
		// The settings were checked when they were stored, so a variable is at
		// fault if there is one.
		variables := slices.ContainsFunc(modemModes, func(m modemMode) bool { return strings.HasPrefix(from[m], "PATCC_") })
		for _, m := range modemModes {
			if !variables || strings.HasPrefix(from[m], "PATCC_") {
				unusable[m] = fmt.Sprintf("%s cannot be used: %v", from[m], err)
			}
		}
	}
	return addrs, unusable
}

// listenForPat has patcc listen for each modem and mode that has a binding, at
// the address that is set now, and for no other. The caller holds op.
func (s *Service) listenForPat() {
	addrs, unusable := s.modemAddrs(s.Settings())
	s.mu.Lock()
	wanted := map[modemMode]bool{}
	for _, b := range s.file.Bindings {
		wanted[modemMode{b.Modem, b.Mode}] = true
	}
	have := maps.Clone(s.listeners)
	s.mu.Unlock()

	// All that end do so first: one may listen where another is to.
	for _, m := range modemModes {
		l := have[m]
		switch {
		case l == nil:
		case !wanted[m]:
			s.endListener(l, "it has no binding any more")
			s.sayPatPointsHere(l)
		case unusable[m] != "" || l.addr != addrs[m]:
			s.endListener(l, "its address was changed")
		}
	}
	for _, m := range modemModes {
		switch {
		case !wanted[m]:
		case unusable[m] == "":
			s.startListener(m, addrs[m])
		default:
			s.mu.Lock()
			news := s.saidUnusable[m] != unusable[m]
			s.saidUnusable[m] = unusable[m]
			s.mu.Unlock()
			if news {
				s.log.Add("", "patcc does not listen for %s: %s", m, unusable[m])
			}
		}
	}
}

// startListener starts a launcher, unless there is one already or patcc has not
// started or is stopping.
func (s *Service) startListener(m modemMode, addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.closed || s.listeners[m] != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.bg)
	l := &modemListener{modemMode: m, s: s, addr: addr, cancel: cancel, done: make(chan struct{})}
	l.launcher = modem.New(modem.Options{
		Name:      m.String(),
		Addr:      addr,
		Ports:     2,
		Kind:      l,
		Timings:   s.o.Timings.Modem,
		KeepLines: keepLines,
		Log:       s.log.Add,
		Started:   l.started,
	})
	s.listeners[m] = l
	s.log.Add("", "%s has a binding: patcc is to listen for Pat at %s and the next port", m, addr)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer close(l.done)
		l.launcher.Run(ctx)
	}()
	// Asked ahead, so that a connect of Pat's need not wait for that. A connect
	// asks again after a failure, and says so.
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.xaraProgram()
	}()
}

// endListener stops a listener's modem and then the listener. The caller holds
// op and not mu.
func (s *Service) endListener(l *modemListener, why string) {
	l.launcher.StopNow(true)
	l.cancel()
	<-l.done
	// Until here Close must find it.
	s.mu.Lock()
	delete(s.listeners, l.modemMode)
	s.mu.Unlock()
	s.log.Add("", "%s: patcc no longer listens at %s, as %s", l, l.addr, why)
}

// sayPatPointsHere logs that Pat's entry still has the address of a listener that
// has ended with its last binding, if it was so when Pat was last read. patcc
// leaves the entry as it is, and its page has no line for the mode any more.
func (s *Service) sayPatPointsHere(l *modemListener) {
	s.mu.Lock()
	points := s.pat.known && patapi.SameAddr(s.pat.vara[l.mode].Addr, l.addr)
	s.mu.Unlock()
	if points {
		name := modeNames[l.mode]
		s.log.Add("", "Pat's %s still points at %s, where patcc no longer listens, so its connects fail; "+
			"enter another modem's address under %s on Pat's Configure page, or bind a radio for %s again",
			name, l.addr, name, name)
	}
}

// modemListeners are the listeners there are, in the order of modemModes.
func (s *Service) modemListeners() []*modemListener {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []*modemListener
	for _, m := range modemModes {
		if l := s.listeners[m]; l != nil {
			all = append(all, l)
		}
	}
	return all
}

// modemsGone waits until every modem has ended, once patcc is stopping: a radio
// is told to receive through its rigctld, which must still run then.
func (s *Service) modemsGone() {
	for _, l := range s.modemListeners() {
		<-l.done
	}
}

// NewFollower is modem.Kind's.
func (l *modemListener) NewFollower() modem.Follower { return vara.New(time.Now) }

// Plan is modem.Kind's. It runs on the launcher's goroutine and may take
// seconds. It must not take op: an operator's action holds that while it waits
// for the launcher to stop.
func (l *modemListener) Plan(ctx context.Context) (modem.Start, error) {
	start, every, err := l.plan(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = ""
	var refusal *modem.Refusal
	if errors.As(err, &refusal) && ctx.Err() == nil {
		l.failure = &failure{problem: refusal.Reason, radio: refusal.Radio, every: every}
	}
	return start, err
}

// plan is Plan. every says of a refusal that it belongs to no row of its own: it
// is for no radio, or for one without a binding here.
func (l *modemListener) plan(ctx context.Context) (_ modem.Start, every bool, err error) {
	s, mode := l.s, modeNames[l.mode]
	bound := false
	refuse := func(radio, format string, args ...any) (modem.Start, bool, error) {
		return modem.Start{}, !bound, &modem.Refusal{Radio: radio, Reason: fmt.Sprintf(format, args...)}
	}

	pat := s.patClient()
	limited, cancel := context.WithTimeout(ctx, s.o.Timings.ModemPatWait)
	defer cancel()
	config, err := pat.Config(limited)
	switch {
	case isAnswer(err):
		return refuse("", "Pat's config cannot be read: %v", err)
	case err != nil:
		return refuse("", "Pat does not answer at %s, so its config cannot be read: %v", pat.Base, err)
	}
	var at []string
	for _, section := range config.SectionsAt(l.addr) {
		at = append(at, sectionNames[section])
	}
	switch {
	case len(at) > 1:
		return refuse("", "more than one entry of Pat points at %s: %s; only %s may", l.addr, strings.Join(at, ", "), mode)
	case len(at) == 1 && at[0] != mode:
		return refuse("", "Pat's %s points at %s, which is for %s", at[0], l.addr, mode)
	}
	entry := config.Vara(l.mode)
	if entry.Rig == "" {
		return refuse("", "Pat's %s has no rig; choose a rig under %s on Pat's Configure page", mode, mode)
	}

	s.mu.Lock()
	r, missing := s.radio(entry.Rig)
	b, has := s.binding(l.modem, l.mode, entry.Rig)
	bound = has && missing == nil
	if missing == nil {
		// Together with the reading: whoever changes the radio later finds this
		// plan, and stops it.
		l.mu.Lock()
		l.asked = r.Name
		l.mu.Unlock()
	}
	s.mu.Unlock()
	switch {
	case missing != nil:
		return refuse("", "%q, the rig of Pat's %s, is not a radio of patcc", entry.Rig, mode)
	case !r.InPat:
		return refuse(r.Name, "%q, the rig of Pat's %s, is not the rig that patcc keeps in Pat for its radio of that name", entry.Rig, mode)
	case !bound:
		return refuse(r.Name, "%s has no binding of %s", r.Name, l)
	}
	if why := rigNotKept(config, r); why != "" {
		return refuse(r.Name, "%s", why)
	}

	if holder, ok := s.claims.take(r.Name, l.String()); !ok {
		return refuse(r.Name, "%s is in use by %s", r.Name, holder)
	}
	defer func() {
		if err != nil {
			l.giveUnused(r.Name)
		}
	}()
	if !r.On {
		return refuse(r.Name, "%s is switched off", r.Name)
	}
	if err := s.awaitAnswer(ctx, r); err != nil {
		return refuse(r.Name, "%s does not answer: %v", r.Name, err)
	}
	s.tellUntold(r, l.String())
	if config.MyCall() == "" {
		return refuse(r.Name, "Pat's config has no callsign")
	}
	program, _, err := s.xaraProgram()
	if err != nil {
		return refuse(r.Name, "%v", err)
	}
	audio, has := xara.AudioSystem(runtime.GOOS)
	if !has {
		return refuse(r.Name, "XARA has no sound system on this computer's operating system (%s)", runtime.GOOS)
	}

	_, most := xara.Limit(r.Model, cmp.Or(r.ModelIs, s.listedName(r.Model)))
	run := xara.Run{
		Call:          config.MyCall(),
		Mode:          l.mode,
		Bandwidth:     entry.Bandwidth,
		FMWidth:       b.FMWidth,
		Audio:         audio,
		Capture:       b.Capture,
		Playback:      b.Playback,
		RigAddr:       address(r.TCPPort),
		PageAddr:      s.modemPageHost(),
		PageHosts:     s.modemPageNames(),
		Drive:         b.Drive,
		DriveMost:     most,
		KnowsDriveMax: program.DriveMax,
		Registered:    b.Registered,
		Extra:         b.Extra,
	}
	// The same ports for every key, as they differ from one start to the next.
	run.Port, run.PagePort = 1, 1
	args, err := xara.Args(run)
	if err != nil {
		return refuse(r.Name, "%v", err)
	}
	key := strings.Join(append([]string{program.Path}, args...), "\x00")
	if m := l.live(key); m != nil {
		return m.start, false, nil // nothing more is taken for a start that will be dropped
	}

	first, err := s.firstModemPort()
	if err != nil {
		return refuse(r.Name, "%v", err)
	}
	ports, err := s.modemPorts.take(first, s.portsNotForModems())
	if err != nil {
		return refuse(r.Name, "there are no ports for XARA: %v", err)
	}
	run.Port, run.PagePort = ports[0], ports[2]
	args, err = xara.Args(run)
	if err != nil {
		s.modemPorts.give(ports)
		return refuse(r.Name, "%v", err)
	}
	m := &modemStart{radio: r, ports: ports}
	m.start = modem.Start{
		Radio: r.Name,
		Label: strings.ToUpper(l.modem),
		Spec:  proc.Spec{Path: program.Path, Args: args},
		Addr:  address(ports[0]),
		Page:  ":" + strconv.Itoa(ports[2]),
		Ready: s.o.Timings.ModemReady,
		Key:   key,
		After: func() { l.after(m) },
	}
	l.mu.Lock()
	l.starts = append(l.starts, m)
	l.mu.Unlock()
	return m.start, false, nil
}

// live is the start with this key whose modem is not gone yet, or nil.
func (l *modemListener) live(key string) *modemStart {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i := slices.IndexFunc(l.starts, func(m *modemStart) bool { return m.start.Key == key }); i >= 0 {
		return l.starts[i]
	}
	return nil
}

// started is told by the launcher that the program of the newest start runs.
func (l *modemListener) started(radio string, p *proc.Proc) {
	l.mu.Lock()
	m := l.starts[len(l.starts)-1]
	m.ran = true
	m.entry = runEntry{Radio: radio, PID: p.PID(), TCPPort: m.ports[0], Program: m.start.Spec.Path, Modem: l.modem}
	entry := m.entry
	l.failure = nil // of a connect before this one
	l.mu.Unlock()
	l.s.recorded(l.s.run.add(entry))
}

// after is the After of a start: its modem is gone, or none came of it. The
// radio is told to receive before another modem can have it.
func (l *modemListener) after(m *modemStart) {
	l.mu.Lock()
	ran, entry := m.ran, m.entry
	l.mu.Unlock()
	if ran {
		l.s.run.ended(entry)
		if l.s.tellToReceive(m.radio) {
			l.s.recorded(l.s.run.told(m.radio.Name))
		}
	}
	l.s.modemPorts.give(m.ports)
	// The launcher keeps the problem of before when it did not take up the start.
	forgotten := !ran && l.launcher.State().Problem == ""
	l.mu.Lock()
	if forgotten {
		l.failure = nil
	}
	l.starts = slices.DeleteFunc(l.starts, func(other *modemStart) bool { return other == m })
	l.mu.Unlock()
	l.giveUnused(m.radio.Name)
}

// giveUnused gives a radio back that no start of this listener is for. The next
// start may already have it when the one before it ends.
func (l *modemListener) giveUnused(radio string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.ContainsFunc(l.starts, func(m *modemStart) bool { return m.radio.Name == radio }) {
		l.s.claims.give(radio, l.String())
	}
}

// tellToReceive ends a transmission that a modem may have left behind, and
// reports whether the radio took that. It does not ask first whether there is
// one: not every Hamlib can say. A radio that did not take it, or whose rigctld
// does not answer, is told again later; see tellUntold.
func (s *Service) tellToReceive(r store.Radio) bool {
	err := s.client(r).SetPTT(false)
	s.mu.Lock()
	if err != nil {
		s.untold[r.Name] = true
	} else {
		delete(s.untold, r.Name)
	}
	s.mu.Unlock()
	if noAnswer(err) {
		s.log.Add(r.Name, "radio could not be told to receive: %v; it is told when its rigctld answers", err)
	} else {
		s.logTold(r.Name, err)
	}
	return err == nil
}

func (s *Service) logTold(radio string, err error) {
	if err != nil {
		s.log.Add(radio, "radio could not be told to receive: %v", err)
		return
	}
	s.log.Add(radio, "radio told to receive")
}

// tellUntold tells a radio to receive that did not take it from tellToReceive,
// now that it answers. A refusal at this moment is final, as some of Hamlib's
// models cannot do that at all. It leaves a radio alone that a listener other than
// the one named has: that would cut off its modem's transmission.
func (s *Service) tellUntold(r store.Radio, listener string) {
	// Whoever takes the radio while it is being told waits here, before its modem
	// is started.
	s.telling.Lock()
	defer s.telling.Unlock()
	s.mu.Lock()
	untold := s.untold[r.Name]
	s.mu.Unlock()
	if holder := s.claims.holder(r.Name); !untold || holder != "" && holder != listener {
		return
	}
	err := s.client(r).SetPTT(false)
	if noAnswer(err) {
		return // the next time, then
	}
	s.mu.Lock()
	delete(s.untold, r.Name)
	s.mu.Unlock()
	s.recorded(s.run.told(r.Name))
	s.logTold(r.Name, err)
}

// noAnswer reports whether a command to a rigctld failed for want of an answer,
// and not because the answer was a refusal.
func noAnswer(err error) bool {
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// awaitAnswer waits up to ModemRigWait until the rigctld of a radio says the
// frequency. What answers at the port of a radio that patcc does not run now is
// another program's.
func (s *Service) awaitAnswer(ctx context.Context, r store.Radio) error {
	limit := time.Now().Add(s.o.Timings.ModemRigWait)
	for {
		v, err := s.viewOf(r.Name)
		switch {
		case err != nil: // it was removed
			return err
		case v.State == statePortConflict || v.State == stateUnplugged:
			err = errors.New(v.Detail)
		default:
			c := s.client(r)
			c.Timeout = max(min(c.Timeout, time.Until(limit)), time.Millisecond)
			_, err = c.Freq()
		}
		if err == nil || ctx.Err() != nil || time.Until(limit) <= listenPoll {
			return err
		}
		sleep(ctx, listenPoll)
	}
}

// firstModemPort is where the search for the ports of a modem begins.
func (s *Service) firstModemPort() (int, error) {
	first := cmp.Or(s.Settings().FirstModemPort, defaultFirstModemPort)
	if env := s.o.Env("PATCC_FIRST_MODEM_PORT"); env != "" {
		first, _ = strconv.Atoi(env) // 0 on failure, refused below
	}
	if first < minPort || first >= maxPort {
		return 0, fmt.Errorf("the first modem port (PATCC_FIRST_MODEM_PORT or first_modem_port) must be a number from %d to %d", minPort, maxPort-1)
	}
	return first, nil
}

// portsNotForModems are the ports that no modem gets, also when nothing uses
// them now: a default Pat's, those of the listeners and those of the radios.
func (s *Service) portsNotForModems() map[int]bool {
	skip := map[int]bool{patModemPort: true, patModemPort + 1: true}
	addrs, _ := s.modemAddrs(s.Settings())
	for _, addr := range addrs {
		if _, text, err := net.SplitHostPort(addr); err == nil {
			if port, err := strconv.Atoi(text); err == nil {
				skip[port], skip[port+1] = true, true
			}
		}
	}
	for _, r := range s.others("") {
		skip[r.TCPPort] = true
	}
	return skip
}

// modemPageHost is the host that a modem's own page is served on: that of
// patcc's page.
func (s *Service) modemPageHost() string {
	host, _, err := net.SplitHostPort(s.o.ListenAddr)
	switch {
	case err != nil || strings.EqualFold(host, "localhost"):
		return "127.0.0.1"
	case host == "":
		return "0.0.0.0" // a listener without a host is on every interface
	}
	return host
}

// modemPageNames are the host names of patcc's own page, each once.
func (s *Service) modemPageNames() []string {
	var names []string
	for _, name := range HostNames(s.o.Hostname) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// busyWith reports whether a modem of this listener runs or is being started for
// the radio.
func (l *modemListener) busyWith(radio string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.asked == radio || slices.ContainsFunc(l.starts, func(m *modemStart) bool { return m.radio.Name == radio })
}

// about says what the listener's modem does, for a question to the operator.
func (l *modemListener) about(radio string) string {
	st := l.launcher.State()
	switch {
	case st.Session && st.Peer != "":
		return fmt.Sprintf("%s on %s is in a session with %s", l, radio, st.Peer)
	case st.Session:
		return fmt.Sprintf("%s on %s is in a session", l, radio)
	case st.Phase == modemStarting:
		return fmt.Sprintf("%s is starting on %s", l, radio)
	}
	return fmt.Sprintf("%s is running on %s", l, radio)
}

// aboutModems is about for every modem of a radio, or "" if none runs.
func (s *Service) aboutModems(radio string) string {
	var text string
	for _, l := range s.modemListeners() {
		if l.busyWith(radio) {
			text = join(text, l.about(radio))
		}
	}
	return text
}

// stopModems stops the modem that runs on a radio, or is being started for it,
// and returns when it is gone. The caller holds op and not mu, and has stored
// before what keeps another from being started, if none is to be.
func (s *Service) stopModems(radio string) {
	for _, l := range s.modemListeners() {
		if l.busyWith(radio) {
			l.launcher.StopNow(true)
		}
	}
}

// listener is that of a modem and mode, nil if there is none.
func (s *Service) listener(modem, mode string) *modemListener {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listeners[modemMode{modem, mode}]
}

// ModemStop closes Pat's connections to a modem and stops it. During a session
// it needs confirm.
func (s *Service) ModemStop(modemName, mode string, confirm bool) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	m := modemMode{modemName, mode}
	if !slices.Contains(modemModes, m) {
		return refuse("not_found", "patcc has no modem %q for %q", modemName, mode)
	}
	l := s.listener(modemName, mode)
	var st modem.State
	if l != nil {
		st = l.launcher.State()
	}
	if l == nil || st.Phase == modemIdle && st.Connections == 0 {
		return refuse("invalid", "%s is not running", m)
	}
	radio := l.radioNow(st)
	if err := l.launcher.StopNow(confirm); errors.Is(err, modem.ErrSession) {
		return refuse("needs_confirm", "%s; confirm to stop it", l.about(radio))
	} else if err != nil {
		return err
	}
	s.log.Add(radio, "%s stopped by the operator", m)
	return nil
}

// BindingView is a binding as the page and the command line show it.
type BindingView struct {
	Modem        string    `json:"modem"`
	Mode         string    `json:"mode"`
	Radio        string    `json:"radio"`
	Capture      string    `json:"capture"` // as stored, like the names
	CaptureName  string    `json:"capture_name"`
	Playback     string    `json:"playback"`
	PlaybackName string    `json:"playback_name"`
	Drive        string    `json:"drive"`
	FMWidth      string    `json:"fm_width"`
	Extra        string    `json:"extra"`
	Registered   bool      `json:"registered"`
	DriveMost    int       `json:"drive_most"`
	State        string    `json:"state"`  // "idle", "starting", "running", "stopping", "cannot start", "unusable"
	Detail       string    `json:"detail"` // the reason, for the last two
	Session      bool      `json:"session"`
	Peer         string    `json:"peer"`
	Since        time.Time `json:"since"`
	PatListening bool      `json:"pat_listening"`
	Page         string    `json:"page"` // the port of the modem's own page, as ":8322", on the host of patcc's page; "" when none runs
	Command      []string  `json:"command"`
	Output       []string  `json:"output"`
	UsedByPat    bool      `json:"used_by_pat"` // Pat's entry of this mode holds this modem's address and this radio
	FirstHint    bool      `json:"first_hint"`  // added in this run of patcc and not yet chosen for Pat
}

// Bindings returns every binding in the order in which they were added, without
// Command and Output. It waits for nothing.
func (s *Service) Bindings() []BindingView {
	views := s.bindingViews()
	for i := range views {
		views[i].Command, views[i].Output = nil, nil
	}
	return views
}

// BindingDetails is one binding, with the command and the output of its last
// modem.
func (s *Service) BindingDetails(modem, mode, radio string) (BindingView, error) {
	modem, mode, radio = trimmed(modem, mode, radio)
	for _, v := range s.bindingViews() {
		if v.Modem == modem && v.Mode == mode && v.Radio == radio {
			return v, nil
		}
	}
	return BindingView{}, noBinding(modem, mode, radio)
}

func (s *Service) bindingViews() []BindingView {
	addrs, unusable := s.modemAddrs(s.Settings())
	s.mu.Lock()
	views := make([]BindingView, len(s.file.Bindings))
	for i, b := range s.file.Bindings {
		m := modemMode{b.Modem, b.Mode}
		v := BindingView{
			Modem: b.Modem, Mode: b.Mode, Radio: b.Radio,
			Capture: b.Capture, CaptureName: b.CaptureName,
			Playback: b.Playback, PlaybackName: b.PlaybackName,
			Drive: b.Drive, FMWidth: b.FMWidth, Extra: b.Extra, Registered: b.Registered,
			State: modemIdle, Detail: unusable[m],
		}
		if r, err := s.radio(b.Radio); err != nil {
			v.Detail = join(v.Detail, err.Error())
		} else {
			_, v.DriveMost = xara.Limit(r.Model, cmp.Or(r.ModelIs, s.modelName(r.Model)))
			if !r.InPat {
				_, why := s.inPat(r)
				v.Detail = join(v.Detail, join(r.Name+" is not in Pat as a rig of patcc", why))
			}
			entry := s.pat.vara[b.Mode]
			v.UsedByPat = s.pat.known && r.InPat && entry.Rig == b.Radio && patapi.SameAddr(entry.Addr, addrs[m])
		}
		if v.Detail != "" {
			v.State = modemUnusable
		}
		key := bindingKey{m, b.Radio}
		if v.UsedByPat {
			delete(s.hints, key)
		}
		v.FirstHint = s.hints[key]
		views[i] = v
	}
	s.mu.Unlock()

	for _, l := range s.modemListeners() {
		l.show(views)
	}
	return views
}

// bindingKey names a binding.
type bindingKey struct {
	modemMode
	radio string
}

// radioNow is the radio of the modem that runs or is being started, or "".
func (l *modemListener) radioNow(st modem.State) string {
	switch st.Phase {
	case modemIdle:
		return ""
	case modemStarting: // the state still names the modem before this one
		l.mu.Lock()
		defer l.mu.Unlock()
		if n := len(l.starts); n > 0 {
			return l.starts[n-1].radio.Name
		}
		return l.asked
	}
	return st.Radio
}

// failed is the failure that the launcher's state tells of; its problem is ""
// when there is none. One that is not kept is that of the last modem. The caller
// holds l.mu.
func (l *modemListener) failed(st modem.State) failure {
	if l.failure != nil && l.failure.problem == st.Problem {
		return *l.failure
	}
	return failure{problem: st.Problem, radio: st.Radio}
}

// moveFailures keeps what failed for a radio with it under its new name, or
// with to "" shows it no more, as the binding it was for is gone or another.
func (l *modemListener) moveFailures(radio, to string) {
	st := l.launcher.State()
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.failed(st)
	if f.problem == "" || f.radio != radio {
		return
	}
	f.radio, f.every = to, f.every && to != ""
	l.failure = &f
}

// show puts what the launcher does into the views of this listener's bindings.
func (l *modemListener) show(views []BindingView) {
	st := l.launcher.State()
	now := l.radioNow(st)

	l.mu.Lock()
	failed := l.failed(st)
	l.mu.Unlock()
	for i := range views {
		v := &views[i]
		if v.Modem != l.modem || v.Mode != l.mode {
			continue
		}
		switch {
		case v.Radio == now:
			v.State, v.Detail = st.Phase, ""
			if st.Phase != modemStarting {
				v.Session, v.Peer, v.Since = st.Session, st.Peer, st.Since
				v.PatListening, v.Page = st.PatListening, st.Page
			}
		case v.State == modemUnusable:
		case st.ListenError != "":
			v.State, v.Detail = modemUnusable, fmt.Sprintf("patcc cannot listen for Pat at %s: %s", l.addr, st.ListenError)
		case failed.problem != "" && (failed.every || v.Radio == failed.radio):
			v.State, v.Detail = modemCannotStart, failed.problem
		}
		if v.Radio == st.Radio {
			v.Command, v.Output = st.Command, st.Output
		}
	}
}
