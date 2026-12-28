package modem

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/testport"
)

// patience is how long a test waits for what must happen.
const patience = 15 * time.Second

// lineFollower knows as much of a protocol as the tests need.
type lineFollower struct {
	mu            sync.Mutex
	client, modem string
	on, listening bool
	peer          string
	last          time.Time
}

func (f *lineFollower) feed(rest *string, p []byte) []string {
	f.last = time.Now()
	parts := strings.Split(*rest+string(p), "\r")
	*rest = parts[len(parts)-1]
	return parts[:len(parts)-1]
}

func (f *lineFollower) FromClient(p []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, line := range f.feed(&f.client, p) {
		switch words := strings.Fields(line); {
		case len(words) == 3 && words[0] == "CONNECT":
			f.on, f.peer = true, words[2]
		case line == "LISTEN ON":
			f.listening = true
		}
	}
}

func (f *lineFollower) FromModem(p []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, line := range f.feed(&f.modem, p) {
		if line == "DISCONNECTED" {
			f.on, f.peer = false, ""
		}
	}
}

func (f *lineFollower) Session() (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on, f.peer
}

func (f *lineFollower) Listening() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listening
}

func (f *lineFollower) LastActivity() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

// rig is a launcher under test with its stand-in kind and what was seen of them.
type rig struct {
	t      *testing.T
	l      *Launcher
	port   int // the launcher's first
	modem  int // the modem's first
	cancel context.CancelFunc
	over   chan struct{} // closed when Run has returned
	// release lets an After go on that holdAfter holds, also in a test that failed.
	release func()

	mu     sync.Mutex
	args   []string // of the modem, before its addresses
	change func(*Start)
	refuse error
	slow   time.Duration    // how long Plan takes
	after  func(key string) // called at the beginning of After, if set
	plans  int
	events []string // "start KEY", "gone KEY", "after KEY"
	afters []int    // by plan, how often its After ran
	procs  map[int]*proc.Proc
	pids   map[int]string // the key of each
	lines  []string
}

func (r *rig) NewFollower() Follower { return &lineFollower{last: time.Now()} }

func (r *rig) Plan(ctx context.Context) (Start, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.plans++
	n := len(r.afters)
	r.afters = append(r.afters, 0)
	if r.slow > 0 {
		slow := r.slow
		r.mu.Unlock()
		select {
		case <-time.After(slow):
		case <-ctx.Done():
		}
		r.mu.Lock()
	}
	if r.refuse != nil {
		return Start{}, r.refuse
	}
	s := Start{
		Radio: "QMX+",
		Label: "Standin",
		Spec:  standinSpec(append(slices.Clone(r.args), addrs(r.modem)...)...),
		Addr:  addrs(r.modem)[0],
		Page:  "http://127.0.0.1/",
		Ready: patience,
		Key:   "one",
	}
	if r.change != nil {
		r.change(&s)
	}
	key := s.Key
	after := r.after
	s.After = func() {
		if after != nil {
			after(key)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.afters[n]++
		r.events = append(r.events, "after "+key)
	}
	// Told here, since the launcher tells Started only the radio.
	r.pids[0] = key
	return s, nil
}

func standinSpec(args ...string) proc.Spec {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return proc.Spec{Path: exe, Args: args, Env: append(os.Environ(), standinVar+"=1")}
}

func addrs(port int) []string {
	return []string{
		net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1)),
	}
}

// newRig makes a launcher that is not running yet, so that a test can change it.
// Its rules act late; a test shortens the time it is about.
func newRig(t *testing.T, args ...string) (*rig, *Options) {
	t.Helper()
	base := testport.Block(t)
	r := &rig{
		t: t, port: base, modem: base + 5, args: args,
		procs: map[int]*proc.Proc{}, pids: map[int]string{}, release: func() {},
	}
	o := &Options{
		Name:  "Standin for tests",
		Addr:  addrs(r.port)[0],
		Ports: 2,
		Kind:  r,
		Timings: Timings{
			Retry:       20 * time.Millisecond,
			Grace:       time.Minute,
			IdleRelease: time.Minute,
			StopGrace:   5 * time.Second,
			ListenRetry: 20 * time.Millisecond,
		},
		Log: func(radio, format string, args ...any) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.lines = append(r.lines, radio+"|"+fmt.Sprintf(format, args...))
		},
		Started: func(radio string, p *proc.Proc) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.procs[p.PID()] = p
			r.pids[p.PID()] = r.pids[0]
			r.events = append(r.events, "start "+r.pids[0])
		},
		Ended: func(pid int) {
			r.mu.Lock()
			defer r.mu.Unlock()
			select {
			case <-r.procs[pid].Done():
			default:
				t.Errorf("Ended(%d) while the process runs", pid)
			}
			r.events = append(r.events, "gone "+r.pids[pid])
		},
	}
	return r, o
}

func (r *rig) run(o *Options) {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.l, r.cancel, r.over = New(*o), cancel, make(chan struct{})
	go func() {
		defer close(r.over)
		r.l.Run(ctx)
	}()
	r.t.Cleanup(func() {
		r.end()
		r.mu.Lock()
		defer r.mu.Unlock()
		for pid, p := range r.procs {
			select {
			case <-p.Done():
			default:
				r.t.Errorf("process %d was left behind", pid)
				p.Stop(0)
			}
		}
		for i, n := range r.afters {
			if n > 1 {
				r.t.Errorf("After of plan %d ran %d times", i+1, n)
			}
		}
		if r.t.Failed() {
			r.t.Logf("events %q\nlog:\n%s", r.events, strings.Join(r.lines, "\n"))
		}
	})
}

// listen runs the launcher and waits until it listens.
func (r *rig) listen(o *Options) {
	r.t.Helper()
	r.run(o)
	r.until("listening", func(s State) bool { return s.Listening })
}

func (r *rig) end() {
	r.t.Helper()
	r.release()
	r.cancel()
	select {
	case <-r.over:
	case <-time.After(patience):
		r.t.Error("Run has not returned")
	}
}

func (r *rig) until(what string, ok func(State) bool) State {
	r.t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(2 * time.Millisecond) {
		s := r.l.State()
		if ok(s) {
			return s
		}
		if time.Now().After(end) {
			r.t.Fatalf("not %s in time: %+v", what, s)
		}
	}
}

func (r *rig) untilIdle() State {
	r.t.Helper()
	return r.until("idle", func(s State) bool { return s.Phase == "idle" && s.Connections == 0 })
}

func (r *rig) untilRunning() State {
	r.t.Helper()
	return r.until("running", func(s State) bool { return s.Phase == "running" })
}

func (r *rig) dial(index int) net.Conn {
	r.t.Helper()
	c, err := net.Dial("tcp", addrs(r.port)[index])
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { c.Close() })
	return c
}

// ready dials the first port and waits until the modem has answered through it.
func (r *rig) ready() net.Conn {
	r.t.Helper()
	c := r.dial(0)
	ask(r.t, c, "VERSION", "VERSION,1")
	return c
}

// untilLeft waits until the modem has seen its client leave, and would take
// another.
func (r *rig) untilLeft() {
	r.t.Helper()
	r.until("free for another client", func(s State) bool {
		return s.Connections == 0 && len(s.Output) > 0 && s.Output[len(s.Output)-1] == freeAgain
	})
}

// holdAfter makes the first After wait until release is called. In it, held is
// closed.
func (r *rig) holdAfter() (held chan struct{}, release func()) {
	held = make(chan struct{})
	free := make(chan struct{})
	release = sync.OnceFunc(func() { close(free) })
	r.release = release
	hold := sync.OnceFunc(func() {
		close(held)
		<-free
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.after = func(string) { hold() }
	return held, release
}

func (r *rig) seen() (plans int, events []string, afters []int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.plans, slices.Clone(r.events), slices.Clone(r.afters)
}

func (r *rig) checkEvents(want ...string) {
	r.t.Helper()
	if _, events, _ := r.seen(); !slices.Equal(events, want) {
		r.t.Errorf("events %q, want %q", events, want)
	}
}

func (r *rig) logged(part string) (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, line := range r.lines {
		if strings.Contains(line, part) {
			n++
		}
	}
	return n
}

func say(t *testing.T, c net.Conn, line string) {
	t.Helper()
	if _, err := io.WriteString(c, line+"\r"); err != nil {
		t.Fatal(err)
	}
}

func ask(t *testing.T, c net.Conn, line, want string) {
	t.Helper()
	say(t, c, line)
	c.SetReadDeadline(time.Now().Add(patience))
	got, err := bufio.NewReader(c).ReadString('\r')
	if err != nil || got != want+"\r" {
		t.Fatalf("%q was answered with %q, %v, want %q", line, got, err, want)
	}
}

// checkClosed waits until the launcher has closed the connection.
func checkClosed(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(patience))
	_, err := io.Copy(io.Discard, c)
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		t.Fatal("the connection was not closed")
	}
}

func checkOpen(t *testing.T, c net.Conn, d time.Duration) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(d))
	_, err := c.Read(make([]byte, 1))
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("the connection did not stay open: %v", err)
	}
}

func TestStartsOnceForConnectionsTogether(t *testing.T) {
	r, o := newRig(t, "--slow", "50ms")
	r.listen(o)
	var conns [2]net.Conn
	var wg sync.WaitGroup
	for index := range conns {
		wg.Go(func() {
			c, err := net.Dial("tcp", addrs(r.port)[index])
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(func() { c.Close() })
			conns[index] = c
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	command, data := conns[0], conns[1]
	ask(t, command, "VERSION", "VERSION,1")
	ask(t, data, "hello", "hello")
	s := r.l.State()
	if s.Phase != "running" || s.Connections != 2 || s.Radio != "QMX+" || s.Page == "" || s.Problem != "" {
		t.Errorf("State() = %+v", s)
	}
	if len(s.Command) < 2 || s.Command[len(s.Command)-1] != addrs(r.modem)[1] {
		t.Errorf("Command = %q", s.Command)
	}
	if plans, _, _ := r.seen(); plans != 1 {
		t.Errorf("planned %d times", plans)
	}
	r.checkEvents("start one")
}

// A modem takes one client for each port, and may still be busy with the last one
// when the next connects. So the launcher connects for a client of Pat's only.
func TestNoConnectionOnlyToLook(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	c := r.ready()
	ask(t, c, "SAY 73", "73")
	if err := r.l.StopNow(false); err != nil {
		t.Fatal(err)
	}
	took := 0
	for _, line := range r.l.State().Output {
		if line == tookClient {
			took++
		}
	}
	if took != 1 {
		t.Errorf("the modem took %d connections, want 1", took)
	}
}

func TestSecondClientOnOnePort(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	first := r.ready()
	say(t, first, "CONNECT A W1AW")
	r.until("in a session", func(s State) bool { return s.Session })
	checkClosed(t, r.dial(0))
	s := r.until("back to one connection", func(s State) bool { return s.Connections == 1 })
	if !s.Session {
		t.Error("the second client ended the session of the first")
	}
	ask(t, first, "VERSION", "VERSION,1")
}

// Nothing waits for the end of a line, or for more bytes, before it goes on.
func TestPassesPartOfALineAtOnce(t *testing.T) {
	r, o := newRig(t, "--echo")
	r.listen(o)
	for index := range 2 {
		c := r.dial(index)
		c.SetReadDeadline(time.Now().Add(patience))
		// The next piece is sent only when this one has come back.
		for _, piece := range []string{"VERS", "ION\rBW23", "\x00\xff\n", "00\r"} {
			if _, err := c.Write([]byte(piece)); err != nil {
				t.Fatalf("port %d: %v", index, err)
			}
			got := make([]byte, len(piece))
			if _, err := io.ReadFull(c, got); err != nil {
				t.Fatalf("port %d, after %q: %v", index, piece, err)
			}
			if string(got) != piece {
				t.Errorf("port %d: got %q, want %q", index, got, piece)
			}
		}
	}
}

func TestPassesBytesUnchanged(t *testing.T) {
	r, o := newRig(t, "--echo")
	r.listen(o)
	var wg sync.WaitGroup
	for index := range 2 {
		c := r.dial(index)
		sent := make([]byte, 1<<20)
		rand.Read(sent)
		// The echo comes back while the rest is still being sent. The first bytes
		// go out before there is a modem.
		wg.Go(func() {
			if _, err := c.Write(sent); err != nil {
				t.Errorf("port %d: %v", index, err)
			}
		})
		wg.Go(func() {
			got := make([]byte, len(sent))
			c.SetReadDeadline(time.Now().Add(patience))
			if _, err := io.ReadFull(c, got); err != nil {
				t.Errorf("port %d: %v", index, err)
			} else if !bytes.Equal(got, sent) {
				t.Errorf("port %d: the bytes were changed", index)
			}
		})
	}
	wg.Wait()
}

func TestRefusalClosesAndSays(t *testing.T) {
	r, o := newRig(t)
	r.refuse = &Refusal{"QMX+", "no binding"}
	r.listen(o)
	checkClosed(t, r.dial(0))
	if s := r.untilIdle(); !strings.Contains(s.Problem, "no binding") {
		t.Errorf("Problem = %q", s.Problem)
	}
	r.mu.Lock()
	if !slices.ContainsFunc(r.lines, func(l string) bool {
		return strings.HasPrefix(l, "QMX+|") && strings.Contains(l, "no binding")
	}) {
		t.Errorf("log %q", r.lines)
	}
	r.mu.Unlock()
	r.checkEvents()
}

func TestOtherErrorOfPlan(t *testing.T) {
	r, o := newRig(t)
	r.refuse = errors.New("cannot read the config")
	r.listen(o)
	checkClosed(t, r.dial(0))
	if s := r.untilIdle(); !strings.Contains(s.Problem, "cannot read the config") {
		t.Errorf("Problem = %q", s.Problem)
	}
}

// What a start says of itself must not be mixed with what the one before it came
// to, which may have been for another radio.
func TestNewStartForgetsTheProblem(t *testing.T) {
	r, o := newRig(t, "--fail")
	r.listen(o)
	checkClosed(t, r.dial(0))
	if s := r.untilIdle(); s.Problem == "" {
		t.Fatal("no problem after a failure")
	}
	r.mu.Lock()
	r.args = []string{"--slow", "1m"}
	r.change = func(s *Start) { s.Radio, s.Key = "Other", "two" }
	r.mu.Unlock()
	r.dial(0)
	r.until("started", func(s State) bool { return s.Radio == "Other" })
	if err := r.l.StopNow(true); err != nil {
		t.Fatal(err)
	}
	if s := r.untilIdle(); s.Problem != "" {
		t.Errorf("the problem of %s is %q", s.Radio, s.Problem)
	}
}

func TestSlowModemWithinReady(t *testing.T) {
	r, o := newRig(t, "--slow", "300ms")
	r.listen(o)
	c := r.dial(0)
	r.until("starting", func(s State) bool { return s.Phase == "starting" })
	ask(t, c, "VERSION", "VERSION,1")
	r.checkEvents("start one")
}

func TestModemNotReadyInTime(t *testing.T) {
	r, o := newRig(t, "--slow", "1m")
	r.change = func(s *Start) { s.Ready = 100 * time.Millisecond }
	r.listen(o)
	checkClosed(t, r.dial(0))
	if s := r.untilIdle(); !strings.Contains(s.Problem, "did not answer") {
		t.Errorf("Problem = %q", s.Problem)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestModemExitsBeforeReady(t *testing.T) {
	r, o := newRig(t, "--fail")
	r.listen(o)
	begun := time.Now()
	checkClosed(t, r.dial(0))
	if took := time.Since(begun); took > patience/2 {
		t.Errorf("given up only after %v", took)
	}
	s := r.untilIdle()
	if !strings.Contains(s.Problem, "no such sound device") {
		t.Errorf("Problem = %q", s.Problem)
	}
	if !slices.Contains(s.Output, "no such sound device") {
		t.Errorf("Output = %q", s.Output)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestProgramCannotBeStarted(t *testing.T) {
	r, o := newRig(t)
	r.change = func(s *Start) { s.Spec.Path = filepath.Join(t.TempDir(), "missing") }
	r.listen(o)
	checkClosed(t, r.dial(0))
	if s := r.untilIdle(); !strings.Contains(s.Problem, "could not be started") {
		t.Errorf("Problem = %q", s.Problem)
	}
	r.checkEvents("after one")
}

func TestStopsAfterGrace(t *testing.T) {
	r, o := newRig(t)
	o.Timings.Grace = 200 * time.Millisecond
	r.listen(o)
	c := r.ready()
	closed := time.Now()
	c.Close()
	s := r.untilIdle()
	if took := time.Since(closed); took < o.Timings.Grace {
		t.Errorf("stopped after %v", took)
	}
	if s.Problem != "" || s.Page != "" || len(s.Command) == 0 || !slices.Contains(s.Output, "standing in") {
		t.Errorf("State() = %+v", s)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestReuseWithinGraceSameKey(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	r.ready().Close()
	r.untilLeft()
	r.ready()
	if err := r.l.StopNow(false); err != nil {
		t.Fatal(err)
	}
	plans, _, afters := r.seen()
	if plans != 2 || !slices.Equal(afters, []int{1, 0}) {
		t.Errorf("planned %d times, After ran %v times", plans, afters)
	}
	r.checkEvents("start one", "gone one", "after one")
}

// checkNewStart checks that a client that came while a start was given up has got
// a modem of its own.
func (r *rig) checkNewStart(c net.Conn) {
	r.t.Helper()
	ask(r.t, c, "VERSION", "VERSION,1")
	if s := r.l.State(); s.Problem != "" || s.Phase != "running" {
		r.t.Errorf("State() = %+v", s)
	}
}

func TestClientComesWhileStartIsDropped(t *testing.T) {
	r, o := newRig(t)
	r.slow = 200 * time.Millisecond
	held, release := r.holdAfter()
	r.listen(o)
	r.dialAndLeave()
	<-held // no client is left, so the start is dropped
	c := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	release()
	r.checkNewStart(c)
	r.checkEvents("after one", "start one")
}

func TestClientComesAfterStopNow(t *testing.T) {
	r, o := newRig(t)
	r.slow = 200 * time.Millisecond
	held, release := r.holdAfter()
	r.listen(o)
	before := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	stopped := make(chan error, 1)
	go func() { stopped <- r.l.StopNow(false) }()
	checkClosed(t, before)
	<-held
	c := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	release()
	if err := <-stopped; err != nil {
		t.Error(err)
	}
	r.checkNewStart(c)
	r.checkEvents("after one", "start one")
}

func TestClientComesWhileOldModemStops(t *testing.T) {
	r, o := newRig(t)
	held, release := r.holdAfter()
	r.listen(o)
	r.ready().Close()
	r.untilLeft()
	r.mu.Lock()
	r.change = func(s *Start) { s.Key = "two" }
	r.mu.Unlock()
	before := r.dial(0)
	<-held // the modem of key one is being stopped for before
	stopped := make(chan error, 1)
	go func() { stopped <- r.l.StopNow(false) }()
	checkClosed(t, before)
	r.until("without connections", func(s State) bool { return s.Connections == 0 })
	c := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	release()
	if err := <-stopped; err != nil {
		t.Error(err)
	}
	r.checkNewStart(c)
	r.checkEvents("start one", "gone one", "after one", "after two", "start two")
}

// dialAndLeave connects and goes away once the launcher has seen it.
func (r *rig) dialAndLeave() {
	r.t.Helper()
	c := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	c.Close()
}

// What one client left behind on the command connection is not the next one's.
func TestSessionEndsWithItsClient(t *testing.T) {
	r, o := newRig(t)
	o.Timings.IdleRelease = time.Second
	r.listen(o)
	c := r.dial(0)
	say(t, c, "LISTEN ON")
	say(t, c, "CONNECT A W1AW")
	r.until("in a session", func(s State) bool { return s.Session && s.PatListening })
	if _, err := io.WriteString(c, "CONNECT A"); err != nil { // a line that will have no end
		t.Fatal(err)
	}
	c.Close()
	s := r.until("without connections", func(s State) bool { return s.Connections == 0 })
	if s.Phase != "running" || s.Session || s.Peer != "" || !s.Since.IsZero() || s.PatListening {
		t.Errorf("State() = %+v after the client left", s)
	}
	if n := r.logged("session ended"); n != 1 {
		t.Errorf("%d lines about the end of the session", n)
	}
	r.untilLeft()

	c = r.dial(0)
	say(t, c, " W1AW")
	ask(t, c, "VERSION", "VERSION,1")
	if s := r.l.State(); s.Session || s.PatListening {
		t.Errorf("State() = %+v for the next client", s)
	}
	checkClosed(t, c) // by the idle release
	r.untilLeft()

	r.ready()
	if err := r.l.StopNow(false); err != nil {
		t.Errorf("StopNow: %v", err)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestStopNowAfterClientLeftSession(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	c := r.dial(0)
	say(t, c, "CONNECT A W1AW")
	r.until("in a session", func(s State) bool { return s.Session })
	c.Close()
	r.until("without connections", func(s State) bool { return s.Connections == 0 })
	if err := r.l.StopNow(false); err != nil {
		t.Error(err)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestOtherKeyWithinGraceRestarts(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	r.ready().Close()
	r.until("without connections", func(s State) bool { return s.Connections == 0 })
	r.mu.Lock()
	r.change = func(s *Start) { s.Key = "two" }
	r.mu.Unlock()
	r.ready()
	r.checkEvents("start one", "gone one", "after one", "start two")
}

// The modem of a moment ago may end while the kind is asked. Its start was the
// same, but the claim that went with it is released, so the kind is asked again.
func TestModemEndsWhilePlanning(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	r.ready().Close()
	r.until("without connections", func(s State) bool { return s.Connections == 0 })
	r.mu.Lock()
	r.slow = 200 * time.Millisecond
	r.mu.Unlock()
	c := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	r.mu.Lock()
	for _, p := range r.procs {
		go p.Stop(0)
	}
	r.mu.Unlock()
	ask(t, c, "VERSION", "VERSION,1")
	plans, _, afters := r.seen()
	if plans != 3 || !slices.Equal(afters, []int{1, 0, 0}) {
		t.Errorf("planned %d times, After ran %v times", plans, afters)
	}
	r.checkEvents("start one", "gone one", "after one", "start one")
}

// A refused connect leaves the modem of a moment ago to its own time.
func TestRefusalWithinGrace(t *testing.T) {
	r, o := newRig(t)
	o.Timings.Grace = time.Second
	r.listen(o)
	r.ready().Close()
	r.until("without connections", func(s State) bool { return s.Connections == 0 })
	r.mu.Lock()
	r.refuse = &Refusal{"", "no rig"}
	r.mu.Unlock()
	checkClosed(t, r.dial(0))
	r.checkEvents("start one")
	if s := r.untilIdle(); s.Problem != "no rig" {
		t.Errorf("Problem = %q", s.Problem)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestIdleReleaseClosesPat(t *testing.T) {
	r, o := newRig(t)
	o.Timings.IdleRelease = 500 * time.Millisecond
	o.Timings.Grace = 50 * time.Millisecond
	r.listen(o)
	checkClosed(t, r.ready())
	r.untilIdle()
	r.checkEvents("start one", "gone one", "after one")
	if n := r.logged("no session for"); n != 1 {
		t.Errorf("%d lines about the idle connection", n)
	}
}

func TestDataIsActivity(t *testing.T) {
	r, o := newRig(t)
	o.Timings.IdleRelease = 400 * time.Millisecond
	r.listen(o)
	c := r.ready()
	data := r.dial(1)
	for range 16 {
		ask(t, data, "more", "more")
		time.Sleep(50 * time.Millisecond)
	}
	checkOpen(t, c, time.Millisecond)
	checkClosed(t, c)
}

// What the follower knew is gone with the client of the first port, but not that
// it was in use until then.
func TestEndOfConnectionIsActivity(t *testing.T) {
	r, o := newRig(t)
	o.Timings.IdleRelease = 600 * time.Millisecond
	r.listen(o)
	c := r.ready()
	data := r.dial(1)
	ask(t, data, "more", "more")
	quiet := time.Now()
	for time.Since(quiet) < 2*o.Timings.IdleRelease {
		say(t, c, "VERSION")
		time.Sleep(20 * time.Millisecond)
	}
	c.Close()
	r.until("without its command connection", func(s State) bool { return s.Connections == 1 })
	checkOpen(t, data, o.Timings.IdleRelease/2)
	checkClosed(t, data)
}

func TestNoIdleReleaseInSession(t *testing.T) {
	r, o := newRig(t)
	o.Timings.IdleRelease = 100 * time.Millisecond
	r.listen(o)
	c := r.dial(0)
	say(t, c, "CONNECT A W1AW")
	r.until("in a session", func(s State) bool { return s.Session })
	checkOpen(t, c, 400*time.Millisecond)
}

func TestNoIdleReleaseWhileListening(t *testing.T) {
	r, o := newRig(t)
	o.Timings.IdleRelease = 100 * time.Millisecond
	r.listen(o)
	c := r.dial(0)
	say(t, c, "LISTEN ON")
	r.until("listening for calls", func(s State) bool { return s.PatListening })
	checkOpen(t, c, 400*time.Millisecond)
}

func TestModemDiesInSession(t *testing.T) {
	r, o := newRig(t, "--die-after", "100ms")
	r.listen(o)
	c := r.dial(0)
	say(t, c, "CONNECT A W1AW")
	checkClosed(t, c)
	s := r.untilIdle()
	if !strings.Contains(s.Problem, "ended") || !strings.Contains(s.Problem, "the sound device is gone") || s.Session {
		t.Errorf("State() = %+v", s)
	}
	time.Sleep(100 * time.Millisecond)
	r.checkEvents("start one", "gone one", "after one")
}

func TestClientGoesWhileStarting(t *testing.T) {
	r, o := newRig(t, "--slow", "200ms")
	o.Timings.Grace = 500 * time.Millisecond
	r.listen(o)
	c := r.dial(0)
	say(t, c, "VERSION") // as Pat, which does not wait
	r.until("started", func(s State) bool { return len(s.Command) > 0 })
	left := time.Now()
	c.Close()
	r.untilIdle()
	if took := time.Since(left); took < o.Timings.Grace {
		t.Errorf("stopped after %v", took)
	}
	r.checkEvents("start one", "gone one", "after one")
}

// A modem that takes longer to start than the grace is not kept for nobody.
func TestClientGoesFromSlowStart(t *testing.T) {
	r, o := newRig(t, "--slow", "1m")
	o.Timings.Grace = 100 * time.Millisecond
	r.listen(o)
	c := r.dial(0)
	r.until("started", func(s State) bool { return len(s.Command) > 0 })
	c.Close()
	r.untilIdle()
	r.checkEvents("start one", "gone one", "after one")
}

func TestClientGoesWhilePlanning(t *testing.T) {
	r, o := newRig(t)
	r.slow = 200 * time.Millisecond
	r.listen(o)
	c := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	c.Close()
	r.untilIdle()
	r.checkEvents("after one")
}

func TestStopNow(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	if err := r.l.StopNow(false); err != nil {
		t.Errorf("with nothing running: %v", err)
	}
	c := r.ready()
	say(t, c, "CONNECT A W1AW")
	r.until("in a session", func(s State) bool { return s.Session })
	if err := r.l.StopNow(false); !errors.Is(err, ErrSession) {
		t.Errorf("in a session: %v", err)
	}
	r.checkEvents("start one")
	if err := r.l.StopNow(true); err != nil {
		t.Errorf("confirmed: %v", err)
	}
	r.checkEvents("start one", "gone one", "after one")
	checkClosed(t, c)

	// The next connect starts a modem again, and without a session no
	// confirmation is needed.
	r.ready()
	if err := r.l.StopNow(false); err != nil {
		t.Errorf("without a session: %v", err)
	}
	r.end()
	if err := r.l.StopNow(false); err != nil {
		t.Errorf("after Run: %v", err)
	}
}

// The session is over once the modem is being stopped, so a second order needs no
// confirmation.
func TestStopNowWhileStopping(t *testing.T) {
	r, o := newRig(t, "--ignore-term")
	o.Timings.StopGrace = 300 * time.Millisecond
	r.listen(o)
	c := r.ready()
	say(t, c, "CONNECT A W1AW")
	r.until("in a session", func(s State) bool { return s.Session })
	first := make(chan error, 1)
	go func() { first <- r.l.StopNow(true) }()
	r.until("out of the session", func(s State) bool { return !s.Session })
	if err := r.l.StopNow(false); err != nil {
		t.Errorf("while stopping: %v", err)
	}
	if err := <-first; err != nil {
		t.Errorf("confirmed: %v", err)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestStopNowWhilePlanning(t *testing.T) {
	r, o := newRig(t)
	r.slow = time.Minute
	r.listen(o)
	c := r.dial(0)
	r.until("connected", func(s State) bool { return s.Connections == 1 })
	if err := r.l.StopNow(false); err != nil {
		t.Error(err)
	}
	checkClosed(t, c)
	r.checkEvents("after one")
}

func TestStopNowWhileStarting(t *testing.T) {
	r, o := newRig(t, "--slow", "1m")
	r.listen(o)
	c := r.dial(0)
	r.until("started", func(s State) bool { return len(s.Command) > 0 })
	if err := r.l.StopNow(false); err != nil {
		t.Error(err)
	}
	checkClosed(t, c)
	r.checkEvents("start one", "gone one", "after one")
}

func TestStopCommandRuns(t *testing.T) {
	r, o := newRig(t)
	mark := filepath.Join(t.TempDir(), "stopped")
	r.change = func(s *Start) {
		stop := standinSpec("--touch", mark)
		s.Stop = &stop
	}
	there := false
	ended := o.Ended
	o.Ended = func(pid int) {
		_, err := os.Stat(mark)
		there = err == nil
		ended(pid)
	}
	o.Timings.StopGrace = patience
	r.listen(o)
	r.ready()
	if err := r.l.StopNow(false); err != nil {
		t.Fatal(err)
	}
	if !there {
		t.Error("the modem ended before its stop command had run")
	}
}

func TestIgnoresTermIsKilled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot be asked to end on Windows")
	}
	r, o := newRig(t, "--ignore-term")
	o.Timings.StopGrace = 200 * time.Millisecond
	r.listen(o)
	r.ready()
	begun := time.Now()
	if err := r.l.StopNow(false); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begun); took < o.Timings.StopGrace {
		t.Errorf("killed after %v", took)
	}
	r.checkEvents("start one", "gone one", "after one")
}

func TestPortTakenThenFreed(t *testing.T) {
	r, o := newRig(t)
	// The second port: the first must not be kept without it.
	ln, err := net.Listen("tcp", addrs(r.port)[1])
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	r.run(o)
	r.until("refused the port", func(s State) bool { return s.ListenError != "" && !s.Listening })
	time.Sleep(5 * o.Timings.ListenRetry)
	if n := r.logged("cannot listen"); n != 1 {
		t.Errorf("%d lines about the taken port", n)
	}
	ln.Close()
	if s := r.until("listening", func(s State) bool { return s.Listening }); s.ListenError != "" {
		t.Errorf("ListenError = %q", s.ListenError)
	}
	r.ready()
}

func TestRunEndStopsModem(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	c := r.ready()
	r.end()
	checkClosed(t, c)
	r.checkEvents("start one", "gone one", "after one")
	if s := r.l.State(); s.Listening || s.Phase != "idle" {
		t.Errorf("State() = %+v", s)
	}
}

func TestRunEndWhileStarting(t *testing.T) {
	r, o := newRig(t, "--slow", "1m")
	r.listen(o)
	r.dial(0)
	r.until("started", func(s State) bool { return len(s.Command) > 0 })
	r.end()
	r.checkEvents("start one", "gone one", "after one")
}

func TestStopsOnlyWhatItStarted(t *testing.T) {
	r, o := newRig(t, "--fail")
	other, err := proc.Start(standinSpec(addrs(r.modem)...), 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Stop(0) })
	checkRuns := func(when string) {
		t.Helper()
		// It may not listen yet, or still count the client before.
		for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if c, err := net.Dial("tcp", addrs(r.modem)[0]); err == nil {
				c.SetDeadline(time.Now().Add(patience))
				io.WriteString(c, "VERSION\r")
				got, _ := bufio.NewReader(c).ReadString('\r')
				c.Close()
				if got == "VERSION,1\r" {
					return
				}
			}
		}
		t.Fatalf("%s: the test's own stand-in does not answer", when)
	}
	checkRuns("before the launcher")
	r.listen(o)
	checkClosed(t, r.dial(0))
	r.untilIdle()
	checkRuns("after the launcher gave up")
	r.end()
	checkRuns("after Run")
	r.checkEvents("start one", "gone one", "after one")
}

func TestSessionLogged(t *testing.T) {
	r, o := newRig(t)
	r.listen(o)
	c := r.ready()
	if s := r.l.State(); !s.Since.IsZero() {
		t.Errorf("Since = %v before a session", s.Since)
	}
	say(t, c, "CONNECT A W1AW")
	s := r.until("in a session", func(s State) bool { return s.Session })
	if s.Peer != "W1AW" || s.Since.IsZero() {
		t.Errorf("State() = %+v", s)
	}
	ask(t, c, "SAY DISCONNECTED", "DISCONNECTED")
	if s := r.l.State(); s.Session || !s.Since.IsZero() {
		t.Errorf("State() = %+v after the session", s)
	}
	if n := r.logged("W1AW"); n != 1 {
		t.Errorf("%d lines name the peer", n)
	}
	if n := r.logged("session ended"); n != 1 {
		t.Errorf("%d lines about the end", n)
	}
}

func TestInWords(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute:            "1 minute",
		5 * time.Minute:        "5 minutes",
		15 * time.Second:       "15s",
		90 * time.Second:       "1m30s",
		500 * time.Millisecond: "500ms",
		0:                      "0s",
	} {
		if got := inWords(d); got != want {
			t.Errorf("inWords(%d) = %q, want %q", d, got, want)
		}
	}
}
