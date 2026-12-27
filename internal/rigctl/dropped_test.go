package rigctl

import (
	"bufio"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// dropper is a pretend rigctld that closes its first drops connections without
// an answer, as Hamlib 4.6.5 does to a client that connects while another one
// leaves, and answers "RPRT 0" to every command after that. It counts the
// connections it took.
func dropper(t *testing.T, drops int32) (Client, *atomic.Int32) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var taken atomic.Int32
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			if taken.Add(1) <= drops {
				conn.Close()
				continue
			}
			go func() {
				defer conn.Close()
				if _, err := bufio.NewReader(conn).ReadString('\n'); err == nil {
					conn.Write([]byte("RPRT 0\n"))
				}
			}()
		}
	}()
	return Client{Addr: l.Addr().String(), Timeout: 2 * time.Second}, &taken
}

func TestDroppedConnectionIsAskedAgain(t *testing.T) {
	for drops := int32(1); drops <= 2; drops++ {
		c, taken := dropper(t, drops)
		if err := c.SetPTT(false); err != nil {
			t.Errorf("%d dropped: %v", drops, err)
		}
		if got := taken.Load(); got != drops+1 {
			t.Errorf("%d dropped: %d connections, want %d", drops, got, drops+1)
		}
	}
}

func TestAlwaysDroppedGivesUp(t *testing.T) {
	c, taken := dropper(t, 1000)
	began := time.Now()
	if err := c.SetPTT(false); err == nil {
		t.Fatal("no error")
	}
	if got := taken.Load(); got != 3 {
		t.Errorf("%d connections, want 3", got)
	}
	if took := time.Since(began); took >= time.Second {
		t.Errorf("took %v", took)
	}
}

// A rigctld that takes the command and says nothing is not asked again: the
// command may be at work, and the wait is the caller's whole time already.
func TestSilentServerIsNotAskedAgain(t *testing.T) {
	c, got := fake(t, nil)
	c.Timeout = 300 * time.Millisecond
	if _, err := c.Freq(); err == nil {
		t.Fatal("no error")
	}
	if n := len(got); n != 1 {
		t.Errorf("the command arrived %d times, want 1", n)
	}
}
