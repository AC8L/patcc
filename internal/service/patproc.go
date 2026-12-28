package service

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/proc"
)

// secondInterrupt is when a Pat that is still there is interrupted again: the
// first interrupt only ends its session if it has one.
const secondInterrupt = 3 * time.Second

// dialLimit is how long patcc tries to connect to an address where no Pat
// answered, to see whether something is there all the same.
const dialLimit = time.Second

// patRun keeps the Pat that patcc started running. Only its own goroutine
// starts and stops that Pat.
type patRun struct {
	s       *Service
	cancel  context.CancelCauseFunc // the cause is the reason given in the log
	done    chan struct{}           // closed when Pat is gone and is not started again
	stopped bool                    // because its context ended; read it after done

	base string // where patcc finds the Pat it started, "" before that; guarded by Service.mu
}

// errPatRuns means that a Pat answers which this patRun did not start.
var errPatRuns = errors.New("Pat is already running")

// isSilent says whether launch started nothing because something listens at
// Pat's address without answering.
func isSilent(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "pat_unreachable"
}

// PatStart starts Pat, unless one answers at Pat's address already. It fails if
// something listens there that does not answer.
func (s *Service) PatStart() error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()
	return s.startPat("started by the operator")
}

// startPat starts Pat and returns once that is done or has failed. Before that
// it waits for the rigctld that are starting, see awaitRigctlds. The caller
// holds op.
func (s *Service) startPat(why string) error {
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return errClosed
	case s.ctx == nil:
		s.mu.Unlock()
		return errors.New("patcc has not started yet")
	case s.patRun != nil:
		s.mu.Unlock()
		s.log.Add("", "Pat was started by patcc before; nothing to start")
		return nil
	}
	ctx, cancel := context.WithCancelCause(s.bg)
	r := &patRun{s: s, cancel: cancel, done: make(chan struct{})}
	s.patRun = r
	s.mu.Unlock()

	// Pat connects to its rigs when it starts.
	unreached := s.awaitRigctlds(ctx)

	first := make(chan error, 1)
	go r.run(ctx, why, first)
	err := <-first
	if err != nil {
		<-r.done
	}
	if errors.Is(err, errPatRuns) {
		return nil
	}
	if err == nil {
		s.oweLoad(unreached)
	}
	return err
}

// PatStop stops the Pat that patcc started, and no other. While Pat reports a
// session, or does not say whether it has one, it needs confirm.
func (s *Service) PatStop(confirm bool) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	notOurs := refuse("invalid", "patcc did not start Pat, so it does not stop it")
	s.mu.Lock()
	r := s.patRun
	var c patapi.Client // where that Pat is, which the settings may no longer say
	var child *proc.Proc
	if r != nil {
		c.Base, child = r.base, s.patChild
	}
	s.mu.Unlock()
	if r == nil {
		return notOurs
	}
	// Once it has exited, whatever answers there is another Pat.
	if !exited(child, 0) {
		if err := s.askFirstAt(c, confirm, "stop Pat"); err != nil {
			return err
		}
	}
	r.cancel(errors.New("stopped by the operator"))
	<-r.done
	if !r.stopped { // it had exited, and another Pat has taken its place
		return notOurs
	}
	s.mu.Lock()
	s.pat.forget()
	s.mu.Unlock()
	return nil
}

// run starts Pat, and starts it again whenever it exits by itself, until ctx
// ends or something else is at Pat's address. The outcome of the first start
// goes to first; if that is an error, run ends.
func (r *patRun) run(ctx context.Context, why string, first chan<- error) {
	s := r.s
	defer close(r.done)
	defer func() {
		r.cancel(nil)
		s.mu.Lock()
		s.patRun = nil
		s.mu.Unlock()
	}()

	child, err := r.launch(ctx, why)
	first <- err
	wait := s.o.Timings.backoff()
	for child != nil {
		began := time.Now()
		select {
		case <-ctx.Done():
			if s.bg.Err() != nil { // patcc ends: the radios come first
				s.radiosGone()
			}
			s.endPat(child, stopReason(ctx).Error())
			r.stopped = true
			return
		case <-child.Done():
		}
		s.recorded(s.run.remove(child.PID()))
		pause := wait.after(began)
		s.log.Add("", "Pat exited, %s; starting again in %v", exitText(child.ExitCode()), pause)
		child = r.again(ctx, pause, &wait)
	}
}

// again starts Pat after a pause, and tries until that works. It returns nil
// when Pat is not to be started any more.
func (r *patRun) again(ctx context.Context, pause time.Duration, wait *backoff) *proc.Proc {
	for failure := ""; ; pause = wait.next() {
		sleep(ctx, pause)
		var child *proc.Proc
		var err error
		if ctx.Err() == nil {
			child, err = r.launch(ctx, "it had exited")
		}
		switch {
		case child != nil:
			return child
		case ctx.Err() != nil:
			r.stopped = true
			r.s.log.Add("", "Pat is not started again (%v)", stopReason(ctx))
			return nil
		case errors.Is(err, errPatRuns) || isSilent(err):
			return nil // launch has logged it
		case err.Error() != failure:
			failure = err.Error()
			r.s.log.Add("", "Pat not started again: %v; trying again in %v or later", err, wait.pause)
		}
	}
}

// launch starts Pat as the settings say now, unless a Pat answers there or
// something listens there without answering, which may be a slow Pat: a second
// one would empty its log. Both are logged; see errPatRuns and isSilent.
func (r *patRun) launch(ctx context.Context, why string) (*proc.Proc, error) {
	s := r.s
	addr := s.patAddress()
	if err := patLocal(addr); err != nil {
		return nil, err
	}
	c := patapi.Client{Base: patReach(addr)}
	_, err := c.Status(ctx)
	switch {
	case ctx.Err() != nil:
		return nil, stopReason(ctx)
	case err == nil || isAnswer(err):
		s.log.Add("", "Pat is already running at %s, not started by patcc; nothing started", c.Base)
		return nil, errPatRuns
	}
	listen, err := patListen(addr)
	if err != nil {
		return nil, err
	}
	silent := listens(ctx, c.Base)
	switch {
	case ctx.Err() != nil:
		return nil, stopReason(ctx)
	case silent:
		err := refuse("pat_unreachable", "something is listening at Pat's address %s but does not answer as Pat; nothing started", c.Base)
		s.log.Add("", "%v", err)
		return nil, err
	}
	bin, fromCarried, err := patBin(s.o.Env("PATCC_PAT_BIN"), s.Settings().PatBin, s.carriedPat(), s.o.LookPath)
	if err != nil {
		return nil, err
	}
	if fromCarried {
		err := s.checkPat()
		switch {
		case ctx.Err() != nil: // the check takes a moment
			return nil, stopReason(ctx)
		case err != nil: // there is no falling back to another pat
			return nil, refuse("invalid", "the program pat could not be started: %v", err)
		}
	}
	args := []string{"http", "-a", listen}
	child, err := proc.Start(proc.Spec{Path: bin, Args: args}, keepLines)
	if err != nil {
		return nil, refuse("invalid", "the program pat could not be started: %v", err)
	}
	// The log has the start before anything else can see the new program.
	s.log.Add("", "Pat started: %s %s (%s)", bin, strings.Join(args, " "), why)
	if everywhere(addr) {
		s.log.Add("", "Pat listens on every network interface, so other machines can open its page; patcc gives it no password")
	}
	s.mu.Lock()
	r.base, s.patChild, s.patCarried = c.Base, child, fromCarried
	s.mu.Unlock()
	s.recorded(s.run.add(runEntry{PID: child.PID(), Program: bin}))
	return child, nil
}

// patURL takes Pat's address apart.
func patURL(base string) (*url.URL, error) {
	base, err := patapi.Normalize(base)
	if err != nil {
		return nil, refuse("invalid", "%v", err)
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, refuse("invalid", "%v", err)
	}
	return u, nil
}

// hostPort is the host and port of u, with the usual port of its scheme if it
// names none.
func hostPort(u *url.URL) string {
	port := u.Port()
	switch {
	case port != "":
	case u.Scheme == "https":
		port = "443"
	default:
		port = "80"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// everywhere says whether Pat's address stands for every network interface of
// this machine, as 0.0.0.0 and [::] do.
func everywhere(base string) bool {
	u, err := patURL(base)
	return err == nil && net.ParseIP(u.Hostname()).IsUnspecified()
}

// patReach is where patcc itself finds the Pat at base: the loopback address if
// base stands for every interface, and else base. Every request and connection
// to Pat goes there.
func patReach(base string) string {
	if !everywhere(base) {
		return base
	}
	u, err := patURL(base)
	if err != nil {
		return base
	}
	host := "127.0.0.1"
	if strings.Contains(u.Hostname(), ":") {
		host = "[::1]"
	}
	if port := u.Port(); port != "" {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}

// patLocal refuses an address that is not on this machine by its text; no name
// is looked up. Elsewhere a Pat started here could not listen, and would empty
// its log at every try.
func patLocal(base string) error {
	u, err := patURL(base)
	if err != nil {
		return err
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback() || everywhere(base) {
		return nil
	}
	return refuse("invalid", "patcc can start only a Pat on this machine, at localhost, a loopback address or 0.0.0.0, not at %s", base)
}

// patListen is the address for "pat http -a" that makes Pat answer at base.
func patListen(base string) (string, error) {
	u, err := patURL(base)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" {
		return "", refuse("invalid", "patcc cannot start Pat at %s: Pat itself serves only http", base)
	}
	return hostPort(u), nil
}

// listens says whether something accepts a connection at Pat's address, be it
// silent afterwards.
func listens(ctx context.Context, base string) bool {
	u, err := patURL(base)
	if err != nil {
		return false
	}
	dialer := net.Dialer{Timeout: dialLimit}
	conn, err := dialer.DialContext(ctx, "tcp", hostPort(u))
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// patBin is the program for Pat: the first of env, setting and carried that is
// given, or the pat that lookPath finds. fromCarried says that it is the one
// patcc carries, which has to be checked before it is started.
func patBin(env, setting, carried string, lookPath func(string) (string, error)) (bin string, fromCarried bool, err error) {
	switch {
	case env != "":
		return env, false, nil
	case setting != "":
		return setting, false, nil
	case carried != "":
		return carried, true, nil
	}
	path, err := lookPath("pat")
	if err != nil {
		return "", false, refuse("invalid", "the program pat was not found: %v", err)
	}
	return path, false, nil
}

// endPat stops a Pat that patcc started: an interrupt, another one if it is
// still there, and a kill only when PatStopGrace is over.
func (s *Service) endPat(child *proc.Proc, why string) {
	grace := s.o.Timings.PatStopGrace
	again := min(secondInterrupt, grace)
	// An interrupt that fails has the same remedy as one that does not help.
	child.Interrupt()
	if !exited(child, again) {
		child.Interrupt()
		if !exited(child, grace-again) {
			child.Stop(0)
			s.log.Add("", "Pat did not end within %v of being interrupted and was killed", grace)
		}
	}
	s.recorded(s.run.remove(child.PID()))
	s.log.Add("", "Pat stopped (%s)", why)
}

// exited waits up to limit for a child to exit.
func exited(child *proc.Proc, limit time.Duration) bool {
	select {
	case <-child.Done():
		return true
	case <-time.After(limit):
	}
	select { // both may have been ready
	case <-child.Done():
		return true
	default:
		return false
	}
}

// withPat says whether Pat is to be started together with patcc.
func (s *Service) withPat() bool {
	if s.o.WithPat {
		return true
	}
	env := s.o.Env("PATCC_WITH_PAT")
	if env == "" {
		return s.Settings().WithPat
	}
	on, err := strconv.ParseBool(env)
	if err != nil {
		s.log.Add("", "Pat not started: PATCC_WITH_PAT must be true or false, not %q", env)
	}
	return on
}

func (s *Service) supervisors() []*supervisor {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []*supervisor
	for _, v := range s.sups {
		all = append(all, v)
	}
	return all
}

// radiosTried waits until each radio's rigctld was started, or could not be.
func (s *Service) radiosTried() {
	for _, v := range s.supervisors() {
		select {
		case <-v.tried:
		case <-v.done:
		}
	}
}

// radiosGone waits until every rigctld is stopped.
func (s *Service) radiosGone() {
	for _, v := range s.supervisors() {
		<-v.done
	}
}
