package modem

import (
	"slices"
	"sync"
	"time"

	"github.com/AC8L/patcc/internal/proc"
)

// The values of State.Phase.
const (
	idle     = "idle"
	starting = "starting" // from the first connection until the modem answers
	running  = "running"
	stopping = "stopping"
)

// State is what a launcher does at one moment.
type State struct {
	Listening    bool
	ListenError  string    // why the port cannot be had; "" when listening
	Phase        string    // "idle", "starting", "running", "stopping"
	Radio        string    // of the modem that runs or ran last
	Session      bool      // a link to another station is under way
	Peer         string    // the other station
	Since        time.Time // of the session
	PatListening bool      // Pat has the modem listening for calls
	Connections  int       // Pat's, those that wait for the modem included
	Page         string    // the address of the running modem's own page, or ""
	Command      []string  // of the last start: the program and its arguments
	Output       []string  // of the last modem
	Problem      string    // why the last connect was refused or the modem ended; "" from the next start on
}

// board holds the launcher's state for readers in other goroutines. Its lock is
// held only to read or write the fields, never during a call to anything else.
type board struct {
	mu       sync.Mutex
	state    State      // without PatListening and Output
	proc     *proc.Proc // the last modem, for its output; nil if it did not start
	follower Follower   // of the client of the first port, or nil
}

func (b *board) set(change func(*State)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change(&b.state)
}

// taken notes a start that is about to be made. What the one before it came to
// may have been for another radio.
func (b *board) taken(s Start) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.Radio, b.state.Problem = s.Radio, ""
	b.state.Command = append([]string{s.Spec.Path}, s.Spec.Args...)
	b.proc = nil
}

// started notes the modem that came of the start.
func (b *board) started(m *modem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.Page = m.start.Page
	b.proc = m.proc
}

func (b *board) follow(f Follower) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.follower = f
}

// gone notes that no modem runs. What the last one printed stays.
func (b *board) gone() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.Page = ""
}

func (b *board) read() State {
	b.mu.Lock()
	s, p, f := b.state, b.proc, b.follower
	b.mu.Unlock()
	s.Command = slices.Clone(s.Command)
	if p != nil {
		s.Output = p.Output()
	}
	if f != nil {
		s.PatListening = f.Listening()
	}
	return s
}
