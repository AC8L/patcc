package vara

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

// clock is a time that moves only when a test moves it.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func (c *clock) pass() time.Time {
	c.t = c.t.Add(time.Minute)
	return c.t
}

func newFollower() (*Follower, *clock) {
	c := &clock{t: time.Date(2026, 12, 28, 21, 0, 0, 0, time.UTC)}
	return New(c.now), c
}

func checkSession(t *testing.T, f *Follower, on bool, peer string) {
	t.Helper()
	if gotOn, gotPeer := f.Session(); gotOn != on || gotPeer != peer {
		t.Errorf("Session() = %v, %q, want %v, %q", gotOn, gotPeer, on, peer)
	}
}

func TestSessionFromConnect(t *testing.T) {
	for _, tt := range []struct {
		line string
		on   bool
		peer string
	}{
		{"CONNECT N0CALL W3XYZ\r", true, "W3XYZ"},
		{"connect N0CALL W3XYZ\r", true, "W3XYZ"},
		{"CONNECT N0CALL W3XYZ VIA K1AAA K2BBB\r", true, "W3XYZ"},
		{"CONNECT N0CALL\r", false, ""},
		{"CONNECT\r", false, ""},
	} {
		f, _ := newFollower()
		checkSession(t, f, false, "")
		f.FromClient([]byte(tt.line))
		if on, peer := f.Session(); on != tt.on || peer != tt.peer {
			t.Errorf("after %q: Session() = %v, %q, want %v, %q", tt.line, on, peer, tt.on, tt.peer)
		}
	}
}

func TestSessionFromConnected(t *testing.T) {
	f, _ := newFollower()
	// The other station calls: the modem names the caller first.
	f.FromModem([]byte("CONNECTED W3XYZ N0CALL 2300\r"))
	checkSession(t, f, true, "W3XYZ")
}

func TestConnectedKeepsThePeerOfConnect(t *testing.T) {
	f, _ := newFollower()
	f.FromClient([]byte("CONNECT N0CALL W3XYZ\r"))
	// On a call of our own the first station named is our own.
	f.FromModem([]byte("CONNECTED N0CALL W3XYZ 2300\r"))
	checkSession(t, f, true, "W3XYZ")
}

func TestDisconnectedEnds(t *testing.T) {
	f, _ := newFollower()
	f.FromClient([]byte("CONNECT N0CALL W3XYZ\r"))
	f.FromModem([]byte("DISCONNECTED\r"))
	checkSession(t, f, false, "")
}

func TestListening(t *testing.T) {
	f, _ := newFollower()
	for _, tt := range []struct {
		line string
		want bool
	}{
		{"LISTEN ON\r", true},
		{"LISTEN\r", true},
		{"LISTEN CQ\r", true},
		{"LISTEN OFF\r", false},
		{"listen on\r", true},
	} {
		f.FromClient([]byte(tt.line))
		if got := f.Listening(); got != tt.want {
			t.Errorf("after %q: Listening() = %v, want %v", tt.line, got, tt.want)
		}
	}
}

func TestKeepAlivesAreNoActivity(t *testing.T) {
	f, c := newFollower()
	start := c.t
	if got := f.LastActivity(); !got.Equal(start) {
		t.Fatalf("LastActivity() of a new follower = %v, want %v", got, start)
	}
	for _, line := range []string{"IAMALIVE\r", "BUSY ON\r", "BUSY OFF\r", "BUFFER 0\r"} {
		c.pass()
		f.FromModem([]byte(line))
		if got := f.LastActivity(); !got.Equal(start) {
			t.Errorf("%q from the modem moved LastActivity to %v", line, got)
		}
	}
	for _, line := range []string{"PTT ON\r", "BUFFER 12\r", "IAMALIVE \r", "iamalive\r", "\x00\xff\r"} {
		want := c.pass()
		f.FromModem([]byte(line))
		if got := f.LastActivity(); !got.Equal(want) {
			t.Errorf("%q from the modem: LastActivity() = %v, want %v", line, got, want)
		}
	}
	// Only the modem sends keep-alives: every line of Pat's is activity.
	want := c.pass()
	f.FromClient([]byte("IAMALIVE\r"))
	if got := f.LastActivity(); !got.Equal(want) {
		t.Errorf("a line from Pat: LastActivity() = %v, want %v", got, want)
	}
}

func TestLineSplitAcrossWrites(t *testing.T) {
	f, _ := newFollower()
	f.FromClient([]byte("CONN"))
	// A line of the modem's in between does not get into Pat's.
	f.FromModem([]byte("IAMA"))
	f.FromClient([]byte("ECT A B\rLIS"))
	f.FromModem([]byte("LIVE\r"))
	checkSession(t, f, true, "B")
	if f.Listening() {
		t.Error("Listening() before the line has ended")
	}
	f.FromClient([]byte("TEN ON\r"))
	if !f.Listening() {
		t.Error("Listening() = false after a LISTEN ON in two pieces")
	}
}

// The bytes go on to the other side after they are read here.
func TestLeavesTheBytesAsTheyAre(t *testing.T) {
	f, _ := newFollower()
	const sent = "connect n0call w3xyz\rListen On\r\x00\xff\nIAMALIVE\rdisconnected\r"
	for _, read := range []func([]byte){f.FromClient, f.FromModem} {
		p := []byte(sent)
		read(p)
		if string(p) != sent {
			t.Errorf("the bytes are %q now", p)
		}
	}
}

func TestGarbage(t *testing.T) {
	f, c := newFollower()
	want := c.pass()
	garbage := bytes.Repeat([]byte("x"), 64<<10)
	f.FromClient(garbage)
	if got := f.LastActivity(); !got.Equal(want) {
		t.Errorf("a line too long: LastActivity() = %v, want %v", got, want)
	}
	if f.client.n > maxLine {
		t.Errorf("the follower holds %d bytes, want at most %d", f.client.n, maxLine)
	}

	// More of the same line, and its end, are not activity again.
	c.pass()
	f.FromClient(garbage)
	f.FromClient([]byte("LISTEN ON\r"))
	if f.Listening() {
		t.Error("the end of a line too long was read as a line of its own")
	}
	if got := f.LastActivity(); !got.Equal(want) {
		t.Errorf("the rest of a line too long moved LastActivity to %v", got)
	}

	f.FromClient([]byte("LISTEN ON\r"))
	if !f.Listening() {
		t.Error("Listening() = false for the line after a line too long")
	}
}

func TestLongestLine(t *testing.T) {
	f, _ := newFollower()
	line := append([]byte("LISTEN ON "), bytes.Repeat([]byte("x"), maxLine-len("LISTEN ON "))...)
	f.FromClient(append(line, '\r'))
	if !f.Listening() {
		t.Errorf("a line of %d bytes was not read", maxLine)
	}
}

func TestOpeningLinesOfPat(t *testing.T) {
	f, _ := newFollower()
	f.FromClient([]byte("PUBLIC ON\rCWID ON\rCOMPRESSION TEXT\rMYCALL N0CALL\rLISTEN OFF\rVERSION\rBW2300\r"))
	checkSession(t, f, false, "")
	if f.Listening() {
		t.Error("Listening() = true")
	}
}

// Run with -race: each direction and the readers have a goroutine of their own.
func TestUsedByTwoGoroutines(t *testing.T) {
	f := New(time.Now)
	var wg sync.WaitGroup
	for _, do := range []func(){
		func() { f.FromClient([]byte("CONNECT N0CALL W3XYZ\rLISTEN ON\r")) },
		func() { f.FromModem([]byte("CONNECTED N0CALL W3XYZ\rDISCONNECTED\r")) },
		func() { f.Session(); f.Listening(); f.LastActivity() },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				do()
			}
		}()
	}
	wg.Wait()
}
