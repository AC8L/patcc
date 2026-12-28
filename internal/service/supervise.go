package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/netport"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/rigctl"
	"github.com/AC8L/patcc/internal/serialports"
	"github.com/AC8L/patcc/internal/store"
)

const (
	keepLines  = 200         // of each rigctld's output
	steadyRun  = time.Minute // after running this long the pause is short again
	maxSilence = 3           // failed frequency questions in a row that make "not answering"
)

// backoff is the pause before the next start of a program that has exited or
// could not be started. It doubles each time, up to a limit.
type backoff struct{ first, most, pause time.Duration }

func (t Timings) backoff() backoff { return backoff{t.BackoffMin, t.BackoffMax, t.BackoffMin} }

func (b *backoff) reset() { b.pause = b.first }

func (b *backoff) next() time.Duration {
	pause := b.pause
	b.pause = min(2*pause, b.most)
	return pause
}

// after is next for a program that ran since began: a long run resets the pause.
func (b *backoff) after(began time.Time) time.Duration {
	if time.Since(began) >= steadyRun {
		b.reset()
	}
	return b.next()
}

// supervisor keeps the rigctld of one radio running. Only its own goroutine
// starts and stops that rigctld.
type supervisor struct {
	s          *Service
	radio      store.Radio // as it was when the supervisor was started
	command    []string
	hamlibName string                  // its Hamlib's name, as the radio's view gives it
	carried    string                  // the carried component the rigctld is of, "" for one that is not carried
	cancel     context.CancelCauseFunc // the cause is the reason given in the log
	done       chan struct{}           // closed when the rigctld is gone

	tried     chan struct{} // closed once the first try to start has its line in the log
	triedOnce sync.Once

	mu      sync.Mutex // held only to read or write what follows
	running bool       // child has been started and not yet seen to be gone
	gaveUp  bool       // it starts no more, as its Hamlib was no longer in use
	state   string
	detail  string
	freq    int64
	child   *proc.Proc // the newest rigctld; nil before the first
}

func address(tcpPort int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(tcpPort))
}

// command is what a radio's rigctld is started with.
func command(inst hamlib.Install, r store.Radio) []string {
	path := inst.Rigctld
	if path == "" {
		path = "rigctld"
	}
	return append([]string{path}, hamlib.Args(hamlib.RigArgs{
		Model:      r.Model,
		Device:     r.Port,
		Speed:      r.Speed,
		Keying:     r.Keying,
		Extra:      r.Extra,
		LeaveLines: r.LeaveLines,
		TCPPort:    r.TCPPort,
		VFOMode:    r.VFO != "",
	})...)
}

// startIdle starts every radio that is switched on and has no supervisor.
func (s *Service) startIdle(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.file.Radios {
		if s.sups[r.Name] == nil {
			s.startRadio(r, why)
		}
	}
}

// startRadio starts the supervisor of a radio that is switched on. The caller
// holds op and mu, and has stopped the radio's supervisor before.
func (s *Service) startRadio(r store.Radio, why string) {
	if !r.On || s.ctx == nil || s.closed {
		return
	}
	if _, err := s.hamlibFor(r.Model); err != nil {
		return // the log has had why since Hamlib was looked for
	}
	inst, err := s.runnable(r)
	if err != nil {
		if !s.saidLacking[r.Name] {
			s.saidLacking[r.Name] = true
			s.log.Add(r.Name, "rigctld not started: %v", err)
		}
		return
	}
	r = s.recordName(r)
	u := s.use(r.Model)
	ctx, cancel := context.WithCancelCause(s.ctx)
	v := &supervisor{
		s:          s,
		radio:      r,
		command:    command(inst, r),
		hamlibName: u.name(),
		carried:    u.view.Component,
		cancel:     cancel,
		done:       make(chan struct{}),
		tried:      make(chan struct{}),
		state:      stateStarting,
	}
	s.sups[r.Name] = v
	go v.run(ctx, why)
}

// inUse reports whether v would start the Hamlib that now runs its radio's
// model, and that Hamlib can still run the radio.
func (s *Service) inUse(v *supervisor) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	inst, err := s.runnable(v.radio)
	return err == nil && inst.Rigctld == v.command[0] && s.use(v.radio.Model).view.Component == v.carried
}

// moveStale starts again each radio that has no rigctld running and whose
// supervisor would start one from a Hamlib that is no longer in use, or has
// given up as it was not. A radio that the Hamlib now in use cannot run is only
// stopped, and shows why. A running rigctld is left to its supervisor, which
// comes here when it is gone. The caller holds op, so that the Hamlibs in use
// stay the same meanwhile, and not mu.
func (s *Service) moveStale() {
	s.mu.Lock()
	sups := slices.Collect(maps.Values(s.sups))
	s.mu.Unlock()
	slices.SortFunc(sups, func(a, b *supervisor) int { return strings.Compare(a.radio.Name, b.radio.Name) })
	for _, v := range sups {
		v.mu.Lock()
		running, gaveUp := v.running, v.gaveUp
		v.mu.Unlock()
		if running || !gaveUp && s.inUse(v) {
			continue
		}
		why := "another Hamlib is in use"
		if s.inUse(v) { // it gave up, and by now its Hamlib has been found again
			why = "its Hamlib is in use again"
		}
		if err := s.usable(v.radio); err != nil {
			why = err.Error()
		} else {
			s.log.Add(v.radio.Name, "rigctld is to be started again, as %s", why)
		}
		s.stopRadio(v.radio.Name, why)
		s.start(v.radio.Name, why) // when it cannot be, this logs why
	}
}

// giveUp ends the work of a supervisor whose Hamlib is no longer in use. Its
// radio is started again as an operator's action would, under op, which the
// supervisor cannot take itself: whoever holds it may be waiting for it.
func (v *supervisor) giveUp() {
	v.mu.Lock()
	v.gaveUp = true
	v.state, v.detail, v.freq = stateStarting, "", 0
	v.mu.Unlock()
	v.triedOnce.Do(func() { close(v.tried) })

	s := v.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		end, err := s.begin()
		if err != nil {
			return
		}
		defer end()
		s.moveStale() // it stops this supervisor, unless an action has by now
	}()
}

func (v *supervisor) setRunning(running bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.running = running
}

// stopRadio stops the supervisor of a radio, if it has one, and returns when
// the rigctld is gone. The caller holds op and not mu.
func (s *Service) stopRadio(name, why string) {
	s.mu.Lock()
	v := s.sups[name]
	s.mu.Unlock()
	if v == nil {
		return
	}
	v.cancel(errors.New(why))
	<-v.done
	// Until here Close must find it.
	s.mu.Lock()
	delete(s.sups, name)
	s.mu.Unlock()
}

func (v *supervisor) publish(state, detail string, freq int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.state, v.detail, v.freq = state, detail, freq
}

func (v *supervisor) output() []string {
	v.mu.Lock()
	child := v.child
	v.mu.Unlock()
	if child == nil {
		return nil
	}
	return child.Output()
}

func (v *supervisor) log(format string, args ...any) {
	v.s.log.Add(v.radio.Name, format, args...)
	// Every outcome of the first try is logged: started, unplugged, a port
	// conflict or a failure.
	v.triedOnce.Do(func() { close(v.tried) })
}

// unplugged reports whether the radio's serial port is missing.
func (v *supervisor) unplugged() bool {
	return v.radio.Port != "" && !serialports.Exists(v.radio.Port)
}

// run starts the rigctld whenever the serial port is there and the TCP port is
// free, until ctx ends. why says in the log what the first start is due to.
func (v *supervisor) run(ctx context.Context, why string) {
	defer close(v.done)
	defer v.publish(stateStopped, "", 0)

	t := v.s.o.Timings
	wait := t.backoff()
	var missing, conflict bool // what the log said last
	var failure string

	for ctx.Err() == nil {
		if !v.s.inUse(v) {
			v.giveUp()
			<-ctx.Done() // until its radio is started again, or stopped
			return
		}
		if v.unplugged() {
			if !missing {
				missing = true
				v.log("radio unplugged: serial port %s is not there; rigctld not started", v.radio.Port)
			}
			v.publish(stateUnplugged, "radio unplugged", 0)
			sleep(ctx, t.PortPoll)
			continue
		}
		if missing {
			missing = false
			v.log("radio plugged in again: serial port %s is back", v.radio.Port)
			why = "radio plugged in"
			wait.reset()
		}

		// rigctld itself may not complain about a port that is in use.
		if !netport.Free(v.radio.TCPPort) {
			if !conflict {
				conflict = true
				v.log("port conflict: port %d is in use by another program; rigctld not started", v.radio.TCPPort)
			}
			v.publish(statePortConflict, fmt.Sprintf("port %d is in use", v.radio.TCPPort), 0)
			sleep(ctx, t.PortPoll)
			continue
		}
		if conflict {
			conflict = false
			v.log("port conflict ended: port %d is free again", v.radio.TCPPort)
			why = "port is free again"
		}
		if ctx.Err() != nil {
			return
		}

		v.publish(stateStarting, "", 0)
		child, err := v.start(ctx)
		if errors.Is(err, errNotInUse) || ctx.Err() != nil && child == nil {
			continue // Hamlib was looked for again, or stopped during the check
		}
		if err != nil {
			pause := wait.next()
			detail := fmt.Sprintf("rigctld could not be started: %v", err)
			if detail != failure {
				failure = detail
				v.log("%s; trying again in %v or later", detail, pause)
			}
			v.publish(stateStopped, detail, 0)
			v.sleepPlugged(ctx, pause)
			continue
		}
		failure = ""
		began := time.Now()
		v.s.recorded(v.s.run.add(runEntry{Radio: v.radio.Name, PID: child.PID(), TCPPort: v.radio.TCPPort, VFOMode: v.radio.VFO != "", Program: v.command[0]}))
		v.log("rigctld started on %s (%s)", address(v.radio.TCPPort), why)

		ended := v.watch(ctx, child)
		v.setRunning(false)
		if ended == stoppedByPatcc {
			return
		}
		if ended == portGone {
			missing = true // watch has logged it
			continue
		}

		// It exited by itself.
		v.s.recorded(v.s.run.remove(child.PID()))
		exited := "rigctld exited, " + exitText(child.ExitCode())
		if v.unplugged() || ctx.Err() != nil || !v.s.inUse(v) {
			v.log("%s", exited)
			continue
		}
		pause := wait.after(began)
		v.log("%s; starting again in %v", exited, pause)
		v.publish(stateStopped, join(exited, v.hint(child)), 0)
		why = "it had exited"
		v.sleepPlugged(ctx, pause)
	}
}

// errNotInUse is why start starts nothing when the supervisor's Hamlib is no
// longer the one in use.
var errNotInUse = errors.New("its Hamlib is no longer in use")

// start starts the rigctld, after checking the files of a carried one. It
// starts nothing when ctx has ended by then, or its Hamlib is no longer in use.
func (v *supervisor) start(ctx context.Context) (*proc.Proc, error) {
	if v.carried != "" {
		if err := v.s.checkCarried(v.radio.Name, v.carried); err != nil {
			return nil, err
		}
	}
	v.s.starting.RLock()
	defer v.s.starting.RUnlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !v.s.inUse(v) {
		return nil, errNotInUse
	}
	child, err := proc.Start(proc.Spec{Path: v.command[0], Args: v.command[1:]}, keepLines)
	if err == nil {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.child, v.running = child, true
	}
	return child, err
}

// stopReason says why a supervisor's context has ended.
func stopReason(ctx context.Context) error {
	why := context.Cause(ctx)
	if errors.Is(why, context.Canceled) { // the context given to Start, or Close
		return errClosed
	}
	return why
}

func exitText(code int) string {
	if code < 0 {
		return "ended by a signal"
	}
	return fmt.Sprintf("status %d", code)
}

// sleep waits for d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// sleepPlugged is sleep that also ends when the serial port disappears, so that
// the radio is shown as unplugged and started as soon as it is back.
func (v *supervisor) sleepPlugged(ctx context.Context, d time.Duration) {
	for end := time.Now().Add(d); ctx.Err() == nil && !v.unplugged(); {
		left := time.Until(end)
		if left <= 0 {
			return
		}
		sleep(ctx, min(left, v.s.o.Timings.PortPoll))
	}
}

// ending is how a rigctld came to its end.
type ending int

const (
	exitedItself ending = iota
	stoppedByPatcc
	portGone
)

// watch follows a running rigctld until it exits or is stopped, and publishes
// whether it answers. Only the frequency question decides that: a radio that
// cannot report its transmit state is still ready.
func (v *supervisor) watch(ctx context.Context, child *proc.Proc) ending {
	t := v.s.o.Timings
	ports := time.NewTicker(t.PortPoll)
	defer ports.Stop()
	// The first question comes early: most rigctld are up within that time.
	ask := time.NewTimer(t.FreqPoll / 6)
	defer ask.Stop()

	failed := 0
	for {
		select {
		case <-ctx.Done():
			why := stopReason(ctx)
			if errors.Is(why, errClosed) { // patcc ends: the modems come first
				v.s.modemsGone()
			}
			v.end(child, why.Error())
			return stoppedByPatcc

		case <-child.Done():
			return exitedItself

		case <-ports.C:
			if v.unplugged() {
				v.end(child, fmt.Sprintf("radio unplugged: serial port %s is gone", v.radio.Port))
				return portGone
			}

		case <-ask.C:
			freq, err := v.s.client(v.radio).Freq()
			if err != nil {
				failed++
				if failed == maxSilence {
					v.log("rigctld runs but does not answer: %v", err)
				}
				if failed >= maxSilence {
					v.publish(stateNotAnswering, join(err.Error(), v.hint(child)), 0)
				}
			} else {
				if failed >= maxSilence {
					v.log("rigctld answers again")
				}
				failed = 0
				v.publish(stateReady, "", freq)
				v.s.tellUntold(v.radio, "")
				v.s.ready(v.radio.Name)
			}
			ask.Reset(t.FreqPoll)
		}
	}
}

// hint is what the operator can do about a rigctld that does not work, or "".
func (v *supervisor) hint(child *proc.Proc) string {
	if v.radio.LeaveLines || !hamlib.LinesRefused(child.Output()) {
		return ""
	}
	return "Hamlib refused to hold RTS and DTR off for this model; " +
		`tick "Leave RTS and DTR as Hamlib sets them" for this radio to let it start`
}

// end stops a rigctld, first ending a transmission.
func (v *supervisor) end(child *proc.Proc, why string) {
	select {
	case <-child.Done(): // whatever answers on the port now is not ours
	default:
		v.s.unkey(v.radio)
		child.Stop(v.s.o.Timings.StopGrace)
	}
	v.s.recorded(v.s.run.remove(child.PID()))
	v.log("rigctld stopped (%s)", why)
}

// client talks to the rigctld of a radio as it was started for it.
func (s *Service) client(r store.Radio) rigctl.Client {
	return rigctl.Client{Addr: address(r.TCPPort), Timeout: s.o.Timings.RigTimeout, VFOMode: r.VFO != ""}
}

// unkey makes sure that a radio does not transmit when its rigctld is stopped.
// Some Hamlib versions cannot say whether a radio transmits although they can
// key it, so a question that fails is followed by the command too. Failures are
// logged, but not that a radio without keying cannot say whether it transmits.
// The rigctld is stopped in any case.
func (s *Service) unkey(r store.Radio) {
	radio, keying := r.Name, r.Keying
	c := s.client(r)
	on, askErr := c.PTT()
	if askErr == nil && !on {
		return
	}
	setErr := c.SetPTT(false)
	switch {
	case askErr != nil && keying == "none":
	case askErr != nil && setErr != nil:
		s.log.Add(radio, "before the stop: cannot tell whether the radio is keyed (%v), and the command to unkey it failed (%v)", askErr, setErr)
	case askErr != nil:
		s.log.Add(radio, "before the stop: cannot tell whether the radio is keyed (%v); sent the command to unkey it to be safe", askErr)
	case setErr != nil:
		s.log.Add(radio, "before the stop: the radio was transmitting and the command to end that failed: %v", setErr)
	default:
		s.log.Add(radio, "before the stop: the radio was transmitting; transmit ended")
	}
}
