package modem

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"time"
)

const (
	// chunk is how much is read from a connection at once.
	chunk = 32 << 10
	// maxHeld bounds what is read from a client that waits for the modem. What
	// it sends beyond that stays in the system's buffers until the modem is there.
	maxHeld = 64 << 10
)

// link is one connection of Pat's, joined to the modem once that is ready. The
// goroutine that owns the modem makes it and calls serve; the link has a
// goroutine of its own, run.
type link struct {
	index  int // of the listener's ports, and so of the modem's
	client net.Conn

	// The link lives as long as ctx: ending it closes both connections.
	ctx   context.Context
	close context.CancelFunc

	// These are set before served is closed; only the owner reads them earlier.
	modem *modem
	conn  net.Conn // to the modem if there is one already, or nil to make one

	served chan struct{} // closed when the client is to be joined to modem
}

func newLink(index int, client net.Conn) *link {
	k := &link{index: index, client: client, served: make(chan struct{})}
	k.ctx, k.close = context.WithCancel(context.Background())
	context.AfterFunc(k.ctx, func() { client.Close() })
	return k
}

// closing reports whether the link has ended or is about to.
func (k *link) closing() bool { return k.ctx.Err() != nil }

// serve joins the client to the modem, which must be ready, over conn if that is
// not nil. The owner closes conn once the link has left, for a client that went
// away before it was used.
func (k *link) serve(m *modem, conn net.Conn) {
	k.modem, k.conn = m, conn
	// The deadline ends the read that hold waits in. It comes before the close of
	// served, since hold takes the deadline away again after that.
	k.client.SetReadDeadline(time.Unix(1, 0))
	close(k.served)
}

// run holds the client until it is served and then passes bytes until one side
// is done. When it returns, both connections are closed.
func (k *link) run() {
	defer k.client.Close()
	defer k.close()
	if held, ok := k.hold(); ok {
		k.pass(held)
	}
}

// hold reads what the client sends before there is a modem to send it to, which
// is also how a client that goes away is noticed. It returns false for one that
// did, or that was closed here.
func (k *link) hold() (held []byte, ok bool) {
	buf := make([]byte, chunk)
	for len(held) < maxHeld {
		n, err := k.client.Read(buf)
		held = append(held, buf[:n]...)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			break // only serve sets a deadline
		}
		if err != nil {
			return nil, false
		}
	}
	select {
	case <-k.served:
	case <-k.ctx.Done():
		return nil, false
	}
	return held, k.client.SetReadDeadline(time.Time{}) == nil
}

// pass copies bytes both ways, first those that were held.
func (k *link) pass(held []byte) {
	m := k.modem
	conn := k.conn
	if conn == nil {
		var err error
		if conn, err = m.dialPort(k.ctx, k.index); err != nil {
			if !k.closing() {
				m.log("%s does not answer on its port %d: %v; Pat's connection closed", m.start.Label, k.index+1, err)
			}
			return
		}
	}
	defer conn.Close()
	stop := context.AfterFunc(k.ctx, func() { conn.Close() })
	defer stop()

	var both sync.WaitGroup
	both.Go(func() {
		defer k.close()
		if len(held) > 0 {
			m.traffic.fromClient(k.index, held)
			if _, err := conn.Write(held); err != nil {
				return
			}
		}
		carry(conn, k.client, func(p []byte) { m.traffic.fromClient(k.index, p) })
	})
	both.Go(func() {
		defer k.close()
		carry(k.client, conn, func(p []byte) { m.traffic.fromModem(k.index, p) })
	})
	both.Wait()
}

// carry copies from one connection to the other until either fails or ends.
// Each piece is shown to see before it goes on, so that what the state says is
// never behind what the other side knows.
func carry(to, from net.Conn, see func([]byte)) {
	buf := make([]byte, chunk)
	for {
		n, err := from.Read(buf)
		if n > 0 {
			see(buf[:n])
			if _, err := to.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// dial tries the address until it answers or ctx is done, with a pause between
// two tries.
func dial(ctx context.Context, addr string, pause time.Duration) (net.Conn, error) {
	var d net.Dialer
	for {
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			return conn, nil
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(pause):
		}
	}
}

// traffic is what is known of the bytes that passed to and from one modem, over
// all of its connections.
type traffic struct {
	board *board
	log   func(format string, args ...any)

	// mu puts the lines about sessions in the log in the order in which the
	// sessions began and ended. It is not the board's lock, so log may read the
	// launcher's state.
	mu       sync.Mutex
	follower Follower // nil while Pat has no connection to the first port
	session  bool
	last     time.Time // of a connection's begin or end, or of bytes that the follower does not see
}

func (t *traffic) fromClient(index int, p []byte) { t.see(index, p, Follower.FromClient) }

func (t *traffic) fromModem(index int, p []byte) { t.see(index, p, Follower.FromModem) }

func (t *traffic) see(index int, p []byte, follow func(Follower, []byte)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if index != 0 {
		t.last = time.Now()
		return
	}
	follow(t.follower, p)
	on, peer := t.follower.Session()
	t.note(on, peer, "")
}

// follow gives a client of the first port a follower, unless one is there that
// has the port already.
func (t *traffic) follow(kind Kind) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.follower == nil {
		t.follower = kind.NewFollower()
		t.board.follow(t.follower)
	}
}

// unfollow forgets what was known, once the last client of the first port has
// left. Nobody reads any more what the modem says of a session, so it counts as
// over, and the next client begins anew.
func (t *traffic) unfollow() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.follower = nil
	t.board.follow(nil)
	t.note(false, "", ": Pat's connection is closed")
}

// touch counts a new connection, or the end of one, as activity.
func (t *traffic) touch() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = time.Now()
}

// inSession reports whether a session is under way.
func (t *traffic) inSession() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.session
}

// note takes what is known of the session now. why is for the log, if it ended.
func (t *traffic) note(on bool, peer, why string) {
	changed := on != t.session
	t.session = on
	t.board.set(func(s *State) {
		s.Session, s.Peer = on, peer
		if changed && on {
			s.Since = time.Now()
		} else if !on {
			s.Since = time.Time{}
		}
	})
	switch {
	case !changed:
	case !on:
		t.log("session ended%s", why)
	case peer == "":
		t.log("session began")
	default:
		t.log("session with %s began", peer)
	}
}

// idleSince returns when something last happened, and false while the modem is
// needed whatever the time: in a session, or when Pat listens for calls.
func (t *traffic) idleSince() (time.Time, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	last := t.last
	if f := t.follower; f != nil {
		if on, _ := f.Session(); on || f.Listening() {
			return time.Time{}, false
		}
		if a := f.LastActivity(); a.After(last) {
			last = a
		}
	}
	return last, true
}
