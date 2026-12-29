// Package vara follows the command connection between Pat and a modem that
// speaks VARA's protocol. It only reads a copy of what passed, to tell whether
// the modem is still needed: where it is unsure, it takes the answer that leaves
// the modem running.
package vara

import (
	"strings"
	"sync"
	"time"
)

// maxLine is the longest line that is read. Whatever connects may send bytes
// with no line end, and they must not fill the memory.
const maxLine = 4096

// lines puts together the lines of one direction, which may arrive in pieces.
type lines struct {
	buf     [maxLine]byte
	n       int
	tooLong bool // the rest of the line is dropped
}

// feed calls line for each line that p completes, and once for a line that is
// too long, with an empty string, as soon as it is seen to be.
func (l *lines) feed(p []byte, line func(string)) {
	for _, b := range p {
		switch {
		case b == '\r':
			if !l.tooLong {
				line(string(l.buf[:l.n]))
			}
			l.n, l.tooLong = 0, false
		case l.tooLong:
		case l.n == maxLine:
			l.tooLong = true
			line("")
		default:
			l.buf[l.n] = b
			l.n++
		}
	}
}

// Follower knows what the lines of one command connection have said so far. It
// is safe for use by more than one goroutine.
type Follower struct {
	now func() time.Time

	mu            sync.Mutex
	client, modem lines
	session       bool
	peer          string
	listening     bool
	lastActivity  time.Time
}

// New returns a Follower that has seen nothing. The time of its making counts as
// the last activity.
func New(now func() time.Time) *Follower {
	return &Follower{now: now, lastActivity: now()}
}

// FromClient takes bytes that Pat sent on the command connection.
func (f *Follower) FromClient(p []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.client.feed(p, f.clientLine)
}

// FromModem takes bytes that the modem sent on the command connection.
func (f *Follower) FromModem(p []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modem.feed(p, f.modemLine)
}

// Session says whether a link to another station is under way, and with whom.
func (f *Follower) Session() (on bool, peer string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.session, f.peer
}

// Listening says whether Pat has the modem listening for calls.
func (f *Follower) Listening() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listening
}

// LastActivity is when the last line that was not a keep-alive went by.
func (f *Follower) LastActivity() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastActivity
}

func (f *Follower) clientLine(line string) {
	f.lastActivity = f.now()
	words := strings.Fields(line)
	if len(words) == 0 {
		return
	}
	switch strings.ToUpper(words[0]) {
	case "CONNECT": // CONNECT MYCALL TARGET
		if len(words) >= 3 {
			f.session, f.peer = true, words[2]
		}
	case "LISTEN":
		if len(words) < 2 {
			return
		}
		switch strings.ToUpper(words[1]) {
		case "ON":
			f.listening = true
		case "OFF":
			f.listening = false
		}
	}
}

func (f *Follower) modemLine(line string) {
	switch line {
	case "IAMALIVE", "BUSY ON", "BUSY OFF", "BUFFER 0":
		return
	}
	f.lastActivity = f.now()
	words := strings.Fields(line)
	if len(words) == 0 {
		return
	}
	switch strings.ToUpper(words[0]) {
	case "CONNECTED": // CONNECTED CALLER CALLED
		f.session = true
		// No CONNECT came before: the other station called, and is named first.
		if f.peer == "" && len(words) >= 2 {
			f.peer = words[1]
		}
	case "DISCONNECTED":
		f.session, f.peer = false, ""
	}
}
