// Package modem starts a modem program when Pat connects, passes the traffic
// through unchanged, and stops the program when Pat is done with it. It knows no
// modem by name: what differs from one to the next is a Kind.
package modem

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AC8L/patcc/internal/proc"
)

// Follower reads a copy of what passes on the modem's first port. Its methods
// are called from several goroutines.
type Follower interface {
	FromClient(p []byte)
	FromModem(p []byte)
	Session() (on bool, peer string)
	Listening() bool
	LastActivity() time.Time
}

// Start is what a kind wants run for one connect.
type Start struct {
	Radio string        // for the log and the state
	Label string        // the modem's name for the log
	Spec  proc.Spec     // the program
	Addr  string        // where the modem's first port will answer; the others follow it
	Page  string        // the address of the modem's own page, or ""
	Stop  *proc.Spec    // a command that stops the modem, run before the process is asked to end; nil for none
	Ready time.Duration // how long the modem may take to answer
	Key   string        // two starts with one key are the same start
	After func()        // run once when this start's modem is gone, or when the start was taken up and no modem came of it
}

// Refusal is the error of a kind that will not start a modem.
type Refusal struct{ Radio, Reason string }

func (r *Refusal) Error() string { return r.Reason }

// Kind is a kind of modem.
type Kind interface {
	// Plan is asked at a connection that arrives when none is open. Its Start is
	// dropped, and After not run, if a modem with an equal Key still runs: so
	// asking again for an equal Key must do no harm.
	Plan(ctx context.Context) (Start, error)
	// NewFollower is asked once for each modem that is started.
	NewFollower() Follower
}

// Timings are the launcher's times. A zero means the default.
type Timings struct {
	Retry       time.Duration // between two tries of the modem's address
	Grace       time.Duration // from the last connection's end to the modem's
	IdleRelease time.Duration // without a session, until Pat's connections are closed
	StopGrace   time.Duration // from asking a program to end to killing it
	ListenRetry time.Duration // between two tries to listen
}

// DefaultTimings are the times for real use.
func DefaultTimings() Timings {
	return Timings{
		Retry:       500 * time.Millisecond,
		Grace:       15 * time.Second,
		IdleRelease: 5 * time.Minute,
		StopGrace:   3 * time.Second,
		ListenRetry: 3 * time.Second,
	}
}

func (t Timings) orDefault() Timings {
	d := DefaultTimings()
	for _, f := range []struct {
		have *time.Duration
		def  time.Duration
	}{
		{&t.Retry, d.Retry},
		{&t.Grace, d.Grace},
		{&t.IdleRelease, d.IdleRelease},
		{&t.StopGrace, d.StopGrace},
		{&t.ListenRetry, d.ListenRetry},
	} {
		if *f.have == 0 {
			*f.have = f.def
		}
	}
	return t
}

// tick is how often the stop rules are looked at: often enough that they act
// soon after their time.
func (t Timings) tick() time.Duration {
	return min(max(min(t.Grace, t.IdleRelease)/20, 5*time.Millisecond), time.Second)
}

// Options say what a launcher does. Log, Started and Ended may be nil. They are
// called from several goroutines, and may call State but not StopNow.
type Options struct {
	Name      string // of the listener, for the log
	Addr      string // host:port of the first port
	Ports     int    // how many ports in a row
	Kind      Kind
	Timings   Timings
	KeepLines int                                     // of the modem's output; 0 means 200
	Log       func(radio, format string, args ...any) // radio may be ""
	Started   func(radio string, p *proc.Proc)        // to record the process
	Ended     func(pid int)
}

// ErrSession is StopNow's answer during a session.
var ErrSession = errors.New("a session is under way")

var (
	errGivenUp = errors.New("the start was given up")
	errPatLeft = errors.New("Pat went away before the modem was started")
)

// Launcher runs one modem at a time behind one listener.
//
// The goroutine of Run owns the modem and Pat's connections: it alone starts and
// stops, and it alone keeps the fields of owner. Everything else reaches it over
// the channels here, or reads the board.
type Launcher struct {
	o     Options
	board board

	arrived chan *link     // a connection was accepted
	left    chan *link     // a connection has ended
	stops   chan stopOrder // StopNow was called
	over    chan struct{}  // closed when Run returns
}

type stopOrder struct {
	confirm bool
	done    chan error // has room for the one answer
}

// New returns a launcher that does nothing until Run.
func New(o Options) *Launcher {
	o.Timings = o.Timings.orDefault()
	if o.KeepLines == 0 {
		o.KeepLines = 200
	}
	if o.Log == nil {
		o.Log = func(string, string, ...any) {}
	}
	if o.Started == nil {
		o.Started = func(string, *proc.Proc) {}
	}
	if o.Ended == nil {
		o.Ended = func(int) {}
	}
	return &Launcher{
		o:       o,
		board:   board{state: State{Phase: idle}},
		arrived: make(chan *link),
		left:    make(chan *link),
		stops:   make(chan stopOrder),
		over:    make(chan struct{}),
	}
}

// State says what the launcher does now. It never waits for the modem.
func (l *Launcher) State() State { return l.board.read() }

// StopNow closes Pat's connections, stops the modem, and returns when it is
// gone. During a session it does so only with confirm.
func (l *Launcher) StopNow(confirm bool) error {
	if s := l.State(); s.Phase == idle && s.Connections == 0 {
		return nil
	}
	order := stopOrder{confirm, make(chan error, 1)}
	select {
	case l.stops <- order:
		return <-order.done // Run answers every order it takes
	case <-l.over:
		return nil
	}
}

// Run listens until ctx is done, then stops the modem and returns. It can be
// called once.
func (l *Launcher) Run(ctx context.Context) {
	defer close(l.over)
	listeners := l.listen(ctx)
	if listeners == nil {
		return
	}
	defer context.AfterFunc(ctx, func() { closeAll(listeners) })()
	var accepting sync.WaitGroup
	for i, ln := range listeners {
		accepting.Go(func() { l.accept(ctx, i, ln) })
	}

	o := &owner{l: l, ctx: ctx, links: map[*link]bool{}, giveUp: func() {}}
	ticker := time.NewTicker(l.o.Timings.tick())
	defer ticker.Stop()
	o.tick = ticker.C
	o.run()

	accepting.Wait()
	l.board.set(func(s *State) { s.Listening = false })
	o.drop(func(*link) bool { return true })
	if o.modem != nil {
		o.end("patcc is stopping")
	}
	o.answer()
}

// listen takes all ports or none, and tries until it has them. It returns nil
// when ctx ends first.
func (l *Launcher) listen(ctx context.Context) []net.Listener {
	for ctx.Err() == nil {
		listeners, err := listenAll(l.o.Addr, l.o.Ports)
		before := l.State().ListenError
		if err == nil {
			l.board.set(func(s *State) { s.Listening, s.ListenError = true, "" })
			if before != "" {
				l.o.Log("", "listening for %s on %s now", l.o.Name, l.o.Addr)
			}
			return listeners
		}
		l.board.set(func(s *State) { s.ListenError = err.Error() })
		if before == "" {
			l.o.Log("", "cannot listen for %s: %v; trying again every %s", l.o.Name, err, inWords(l.o.Timings.ListenRetry))
		}
		select {
		case <-ctx.Done():
		case <-time.After(l.o.Timings.ListenRetry):
		}
	}
	return nil
}

func listenAll(addr string, ports int) (listeners []net.Listener, err error) {
	for i := range ports {
		var ln net.Listener
		a, err := portAfter(addr, i)
		if err == nil {
			ln, err = net.Listen("tcp", a)
		}
		if err != nil {
			closeAll(listeners)
			return nil, err
		}
		listeners = append(listeners, ln)
	}
	return listeners, nil
}

func closeAll(listeners []net.Listener) {
	for _, ln := range listeners {
		ln.Close()
	}
}

// portAfter is addr with its port raised by i.
func portAfter(addr string, i int) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", fmt.Errorf("the port of %q is not a number", addr)
	}
	return net.JoinHostPort(host, strconv.Itoa(n+i)), nil
}

func (l *Launcher) accept(ctx context.Context, index int, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				conn.Close()
			}
			return
		}
		if err != nil { // as when too many files are open, which passes
			select {
			case <-ctx.Done():
			case <-time.After(l.o.Timings.Retry):
			}
			continue
		}
		k := newLink(index, conn)
		select {
		case l.arrived <- k:
		case <-ctx.Done():
			k.close()
		}
	}
}

// modem is a program that was started.
type modem struct {
	l       *Launcher
	start   Start
	proc    *proc.Proc
	traffic *traffic
	ready   bool // it has answered; for the owner only
}

func (m *modem) log(format string, args ...any) { m.l.o.Log(m.start.Radio, format, args...) }

func (m *modem) exited() bool {
	select {
	case <-m.proc.Done():
		return true
	default:
		return false
	}
}

// waitReady returns nil once the modem answers.
func (m *modem) waitReady(ctx context.Context) error {
	t := m.l.o.Timings
	waiting, cancel := context.WithTimeout(ctx, m.start.Ready)
	defer cancel()
	go func() { // no more tries once the program has exited
		select {
		case <-m.proc.Done():
			cancel()
		case <-waiting.Done():
		}
	}()
	// No program listens at once, so the first try comes after a pause as well. It
	// gives one that fails at once the time to, before another program at the same
	// address could be taken for it.
	select {
	case <-waiting.Done():
	case <-time.After(t.Retry):
	}
	conn, err := dial(waiting, m.start.Addr, t.Retry)
	if err == nil {
		conn.Close()
	}
	switch {
	case ctx.Err() != nil:
		return errGivenUp
	case m.exited():
		return errors.New(m.start.Label + " ended before it was ready" + m.lastLines())
	case err != nil:
		return fmt.Errorf("%s did not answer on %s within %s", m.start.Label, m.start.Addr, inWords(m.start.Ready))
	}
	return nil
}

// dialPort connects to one of the modem's ports. The first has answered before,
// but the others may open a little later.
func (m *modem) dialPort(ctx context.Context, index int) (net.Conn, error) {
	addr, err := portAfter(m.start.Addr, index)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, m.start.Ready)
	defer cancel()
	return dial(ctx, addr, m.l.o.Timings.Retry)
}

// stop ends the program, and returns when it is gone.
func (m *modem) stop() {
	grace := m.l.o.Timings.StopGrace
	if m.start.Stop != nil {
		command, err := proc.Start(*m.start.Stop, m.l.o.KeepLines)
		if err != nil {
			m.log("the stop command of %s could not be started: %v", m.start.Label, err)
		} else {
			select {
			case <-command.Done():
			case <-time.After(grace):
				command.Stop(0)
			}
		}
	}
	m.proc.Stop(grace)
}

// lastLines are the last lines that the program printed, to put after a reason.
func (m *modem) lastLines() string {
	lines := m.proc.Output()
	lines = lines[max(len(lines)-3, 0):]
	if len(lines) == 0 {
		return ""
	}
	return ": " + strings.Join(lines, " / ")
}

// owner is what the goroutine of Run knows and does. While something takes time,
// a plan, a start or a stop, that goroutine waits in await, which goes on taking
// connections and orders to stop.
type owner struct {
	l    *Launcher
	ctx  context.Context
	tick <-chan time.Time

	links  map[*link]bool // Pat's open connections
	empty  time.Time      // when the last of them ended
	modem  *modem         // the one that runs, or nil
	giveUp func()         // ends the start under way, if there is one
	asked  []chan error   // of StopNow, answered when the modem is gone
}

func (o *owner) run() {
	for o.ctx.Err() == nil {
		switch {
		case len(o.asked) > 0:
			if o.modem != nil {
				o.end("on request")
			}
			o.answer()
		case o.waiting():
			o.open()
		default:
			o.next()
		}
	}
}

// next takes one event while no connection waits for a modem.
func (o *owner) next() {
	var exited <-chan struct{}
	if o.modem != nil {
		exited = o.modem.proc.Done()
	}
	select {
	case <-o.ctx.Done():
	case k := <-o.l.arrived:
		joins := o.modem != nil && o.passing()
		o.add(k)
		if joins {
			o.serve(k)
		}
	case k := <-o.l.left:
		o.remove(k)
	case order := <-o.l.stops:
		o.take(order)
	case <-exited:
		o.exited()
	case <-o.tick:
		o.rules()
	}
}

// await does work in another goroutine and takes events until it is done.
func (o *owner) await(work func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		work()
	}()
	for {
		select {
		case <-done:
			return
		case k := <-o.l.arrived:
			o.add(k)
		case k := <-o.l.left:
			o.remove(k)
		case order := <-o.l.stops:
			o.take(order)
		case <-o.tick:
			// A modem that is slow to start is not kept longer without a client
			// than one that runs.
			if o.modem != nil && o.unused() {
				o.giveUp()
			}
		}
	}
}

func (o *owner) add(k *link) {
	o.links[k] = true
	o.count()
	go func() {
		k.run()
		o.l.left <- k // the owner takes events until every link has left
	}()
}

func (o *owner) remove(k *link) {
	delete(o.links, k)
	if len(o.links) == 0 {
		o.empty = time.Now()
	}
	o.count()
}

func (o *owner) count() {
	o.l.board.set(func(s *State) { s.Connections = len(o.links) })
}

func (o *owner) serve(k *link) {
	o.modem.traffic.touch()
	k.serve(o.modem)
}

// waiting reports whether a connection is not joined to a modem yet.
func (o *owner) waiting() bool {
	for k := range o.links {
		if k.modem == nil && !k.closing() {
			return true
		}
	}
	return false
}

// passing reports whether a connection is joined to the modem.
func (o *owner) passing() bool {
	for k := range o.links {
		if k.modem != nil && !k.closing() {
			return true
		}
	}
	return false
}

// drop closes the connections that which picks, and returns when they are.
func (o *owner) drop(which func(*link) bool) {
	left := 0
	for k := range o.links {
		if which(k) {
			k.close()
			left++
		}
	}
	for left > 0 {
		k := <-o.l.left
		if which(k) {
			left--
		}
		o.remove(k)
	}
}

// take accepts an order to stop, or refuses it during a session. It closes the
// connections that are there now; one that comes later is a new connect.
func (o *owner) take(order stopOrder) {
	if o.modem != nil && !order.confirm {
		if o.modem.traffic.inSession() {
			order.done <- ErrSession
			return
		}
	}
	o.asked = append(o.asked, order.done)
	for k := range o.links {
		k.close()
	}
	o.giveUp()
}

func (o *owner) answer() {
	for _, done := range o.asked {
		done <- nil
	}
	o.asked = nil
}

func (o *owner) phase(phase string) {
	o.l.board.set(func(s *State) { s.Phase = phase })
}

// settle sets the phase that goes with having a modem or none.
func (o *owner) settle() {
	if o.modem != nil {
		o.phase(running)
	} else {
		o.phase(idle)
	}
}

// problem says why Pat's connections are about to be closed.
func (o *owner) problem(text string) {
	o.l.board.set(func(s *State) { s.Problem = text })
}

// unused reports whether the modem has had no connection for the grace.
func (o *owner) unused() bool {
	return len(o.links) == 0 && time.Since(o.empty) >= o.l.o.Timings.Grace
}

// rules stops a modem that nobody uses, and closes the connections that Pat
// keeps after it is done with them. They act on a running modem.
func (o *owner) rules() {
	m := o.modem
	if m == nil {
		return
	}
	t := o.l.o.Timings
	if o.unused() {
		o.end("Pat let go " + inWords(t.Grace) + " ago")
		return
	}
	if !o.passing() {
		return
	}
	if since, idle := m.traffic.idleSince(); idle && time.Since(since) >= t.IdleRelease {
		m.log("no session for %s: Pat's connection for %s closed", inWords(t.IdleRelease), o.l.o.Name)
		o.drop(func(*link) bool { return true })
	}
}

// open finds a modem for the connections that wait: the one of a moment ago, or
// a new one. If there is none for them, it closes them.
func (o *owner) open() {
	ctx, cancel := context.WithCancel(o.ctx)
	defer cancel()
	o.giveUp = cancel
	defer func() { o.giveUp = func() {} }()
	if o.modem == nil {
		o.phase(starting)
	}
	before, empty := o.modem, o.empty

	if err := o.find(ctx); err != nil {
		o.problem(err.Error())
		o.drop(func(*link) bool { return true })
		if m := o.modem; m != nil && !m.ready {
			why := "it was not ready"
			if m.exited() {
				why = "" // find has said so
			}
			o.end(why)
		}
		if o.modem != nil && o.modem == before {
			// A connect that was refused gives the modem of a moment ago no more
			// time.
			o.empty = empty
		}
		o.settle()
		return
	}
	o.problem("")
	o.settle()
	for k := range o.links {
		if !k.closing() {
			o.serve(k)
		}
	}
}

// find leaves a modem that is ready in o.modem, or returns why there is none. It
// has logged that then.
func (o *owner) find(ctx context.Context) error {
	for {
		var s Start
		var err error
		o.await(func() { s, err = o.l.o.Kind.Plan(ctx) })
		if err != nil {
			var refusal *Refusal
			radio := ""
			if errors.As(err, &refusal) {
				radio = refusal.Radio
			}
			if ctx.Err() != nil {
				err = errGivenUp
			}
			o.l.o.Log(radio, "Pat connected for %s; %v: refused", o.l.o.Name, err)
			return err
		}
		m := o.modem
		if m == nil || m.start.Key != s.Key {
			return o.launch(ctx, s)
		}
		// The same start as that of the modem of a moment ago: s is dropped.
		if ctx.Err() != nil {
			return errGivenUp
		}
		if !m.exited() {
			m.log("Pat connected for %s; %s still runs and is used", o.l.o.Name, m.start.Label)
			return nil
		}
		// It ended while the kind was asked. What its After undoes may be what the
		// kind has just found in place, so the kind is asked again after it.
		o.exited()
		o.phase(starting)
	}
}

// launch takes up the start: from here its After runs, whatever comes of it.
func (o *owner) launch(ctx context.Context, s Start) error {
	if o.modem != nil {
		o.end("Pat's next connect needs another start")
		o.phase(starting)
	}
	log := func(format string, args ...any) { o.l.o.Log(s.Radio, format, args...) }
	fail := func(err error) error {
		log("Pat connected for %s; %v", o.l.o.Name, err)
		if s.After != nil {
			o.await(s.After)
		}
		return err
	}
	if ctx.Err() != nil {
		return fail(errGivenUp)
	}
	if !o.waiting() {
		return fail(errPatLeft)
	}

	o.l.board.taken(s)
	p, err := proc.Start(s.Spec, o.l.o.KeepLines)
	if err != nil {
		return fail(fmt.Errorf("%s could not be started: %w", s.Label, err))
	}
	m := &modem{l: o.l, start: s, proc: p, traffic: &traffic{
		follower: o.l.o.Kind.NewFollower(), board: &o.l.board, log: log,
	}}
	o.modem = m
	o.l.board.started(m)
	o.l.o.Started(s.Radio, p)
	page := ""
	if s.Page != "" {
		page = ", page " + s.Page
	}
	log("Pat connected for %s; %s started on %s%s", o.l.o.Name, s.Label, s.Addr, page)

	o.await(func() { err = m.waitReady(ctx) })
	if err != nil {
		log("%v; Pat's connections closed", err)
		return err
	}
	m.ready = true
	return nil
}

// exited deals with a modem that ended by itself. Nothing starts it again but
// Pat's next connect.
func (o *owner) exited() {
	m := o.modem
	text := m.start.Label + " ended" + m.lastLines()
	o.problem(text)
	m.log("%s", text)
	o.end("")
}

// end stops the modem if it still runs, and does what follows when it is gone.
// The connections joined to it are closed first; those that wait stay. why is for
// the log, and "" when the log says already that the modem ended by itself.
func (o *owner) end(why string) {
	m := o.modem
	o.phase(stopping)
	o.drop(func(k *link) bool { return k.modem == m })
	m.traffic.end()
	o.await(func() {
		if !m.exited() {
			m.stop()
			m.log("%s stopped (%s)", m.start.Label, why)
		} else if why != "" {
			m.log("%s ended%s", m.start.Label, m.lastLines())
		}
		o.l.o.Ended(m.proc.PID())
		if m.start.After != nil {
			m.start.After()
		}
	})
	o.modem = nil
	o.l.board.gone()
	o.settle()
}

// inWords writes a time for the log: "5 minutes" and not "5m0s".
func inWords(d time.Duration) string {
	if d > time.Minute && d%time.Minute == 0 {
		return strconv.Itoa(int(d/time.Minute)) + " minutes"
	}
	return d.String()
}
