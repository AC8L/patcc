package fakepat_test

import (
	"bufio"
	"errors"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/testport"
)

const wait = 10 * time.Second // no test should come near it

// recorder is a modem of the test: it keeps what it is sent and says what the
// test tells it to.
type recorder struct {
	addr     string // of the command port
	commands net.Listener
	data     net.Listener
}

func newRecorder(t *testing.T) recorder {
	t.Helper()
	port := testport.Block(t)
	listen := func(p int) net.Listener {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		return l
	}
	m := recorder{commands: listen(port), data: listen(port + 1)}
	m.addr = m.commands.Addr().String()
	return m
}

func accept(t *testing.T, l net.Listener) net.Conn {
	t.Helper()
	l.(*net.TCPListener).SetDeadline(time.Now().Add(wait))
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(wait))
	return conn
}

func expect(t *testing.T, r *bufio.Reader, lines ...string) {
	t.Helper()
	for _, want := range lines {
		got, err := r.ReadString('\r')
		if err != nil || got != want+"\r" {
			t.Fatalf("got %q, %v; want %q", got, err, want+"\r")
		}
	}
}

type dialled struct {
	client *fakepat.VaraClient
	err    error
}

func dial(m recorder, section string, limit time.Duration) <-chan dialled {
	done := make(chan dialled, 1)
	go func() {
		c, err := fakepat.DialVara(m.addr, section, "N0CALL", limit)
		done <- dialled{c, err}
	}()
	return done
}

// session is a client of a recorder that has answered VERSION.
func session(t *testing.T, section string, before ...string) (*fakepat.VaraClient, net.Conn, *bufio.Reader, net.Conn) {
	t.Helper()
	m := newRecorder(t)
	done := dial(m, section, 0)
	commands := accept(t, m.commands)
	data := accept(t, m.data)
	r := bufio.NewReader(commands)
	expect(t, r, before...)
	commands.Write([]byte("VERSION,1.3.0\r"))
	d := <-done
	if d.err != nil {
		t.Fatal(d.err)
	}
	t.Cleanup(d.client.Close)
	return d.client, commands, r, data
}

var (
	hf = []string{"PUBLIC ON", "CWID ON", "COMPRESSION TEXT", "MYCALL N0CALL", "LISTEN OFF", "VERSION"}
	fm = []string{"PUBLIC ON", "COMPRESSION TEXT", "MYCALL N0CALL", "LISTEN OFF", "VERSION"}
)

func TestDialVaraOpeningLines(t *testing.T) {
	for _, test := range []struct {
		section     string
		lines, then []string
	}{
		{"varahf", hf, []string{"BW2300"}},
		{"varafm", fm, nil},
	} {
		c, _, r, _ := session(t, test.section, test.lines...)
		expect(t, r, test.then...)
		c.Close()
		if rest, err := r.ReadString('\r'); err == nil || rest != "" {
			t.Errorf("%s: also sent %q, %v", test.section, rest, err)
		}
	}
}

func TestVaraClientCommandsAndData(t *testing.T) {
	c, commands, r, data := session(t, "varafm", fm...)

	for on, line := range map[bool]string{true: "LISTEN ON", false: "LISTEN OFF"} {
		if err := c.Listen(on); err != nil {
			t.Fatal(err)
		}
		expect(t, r, line)
	}

	connected := make(chan error, 1)
	go func() { connected <- c.Connect("W1AW") }()
	expect(t, r, "WINLINK SESSION", "CONNECT N0CALL W1AW")
	commands.Write([]byte("IAMALIVE\rCONNEC"))
	select {
	case err := <-connected:
		t.Fatalf("Connect returned before CONNECTED: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	commands.Write([]byte("TED N0CALL W1AW 2300\r"))
	if err := <-connected; err != nil {
		t.Fatal(err)
	}
	want := []string{"VERSION,1.3.0", "IAMALIVE", "CONNECTED N0CALL W1AW 2300"}
	if got := c.Lines(); !slices.Equal(got, want) {
		t.Errorf("Lines: %q, want %q", got, want)
	}

	if err := c.Send([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := data.Read(buf); err != nil || string(buf) != "hello" {
		t.Errorf("data: %q, %v", buf, err)
	}

	select {
	case <-c.Closed():
		t.Fatal("Closed before the modem closed")
	default:
	}
	go func() { connected <- c.Connect("W1AW") }()
	expect(t, r, "WINLINK SESSION", "CONNECT N0CALL W1AW")
	commands.Close()
	if err := <-connected; err == nil {
		t.Error("Connect: no error when the modem closed")
	}
	select {
	case <-c.Closed():
	case <-time.After(wait):
		t.Fatal("Closed is not closed")
	}
	c.Close()
	c.Close()
}

// ended reports whether the other side has closed the connection.
func ended(conn net.Conn) bool {
	_, err := conn.Read(make([]byte, 1024))
	for err == nil {
		_, err = conn.Read(make([]byte, 1024))
	}
	netErr, ok := err.(net.Error)
	return !ok || !netErr.Timeout()
}

func TestDialVaraWithoutAnAnswer(t *testing.T) {
	m := newRecorder(t)
	done := dial(m, "varahf", 200*time.Millisecond)
	commands, data := accept(t, m.commands), accept(t, m.data)
	d := <-done
	if d.err == nil || !strings.Contains(d.err.Error(), "did not answer in time") {
		t.Fatalf("got %v", d.err)
	}
	if !ended(commands) || !ended(data) {
		t.Error("a connection stayed open")
	}

	m = newRecorder(t)
	done = dial(m, "varahf", 0)
	commands, data = accept(t, m.commands), accept(t, m.data)
	select {
	case d := <-done:
		t.Fatalf("wait 0 gave up: %v", d.err)
	case <-time.After(300 * time.Millisecond):
	}
	commands.Close()
	d = <-done
	if d.err == nil || !strings.Contains(d.err.Error(), "the modem closed the connection") {
		t.Fatalf("got %v", d.err)
	}
	if !ended(data) {
		t.Error("the data connection stayed open")
	}
}

// A modem turns Pat away by closing both connections, and it may take up the
// data connection only after it has closed the command connection. RefusedVara
// returns when the modem is done with both.
func TestRefusedVara(t *testing.T) {
	t.Run("the data connection is closed later", func(t *testing.T) {
		m := newRecorder(t)
		closed := make(chan struct{})
		go func() {
			commands, data := accept(t, m.commands), accept(t, m.data)
			commands.Close()
			time.Sleep(300 * time.Millisecond)
			close(closed)
			data.Close()
		}()
		if err := fakepat.RefusedVara(m.addr, "varahf", "N0CALL", wait); err != nil {
			t.Fatal(err)
		}
		select {
		case <-closed:
		default:
			t.Error("it returned while the modem still held the data connection")
		}
	})
	t.Run("both are closed at once", func(t *testing.T) {
		m := newRecorder(t)
		go func() {
			commands, data := accept(t, m.commands), accept(t, m.data)
			data.Close()
			commands.Close()
		}()
		if err := fakepat.RefusedVara(m.addr, "varafm", "N0CALL", wait); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the data connection stays open", func(t *testing.T) {
		m := newRecorder(t)
		held := make(chan net.Conn, 1)
		go func() {
			commands, data := accept(t, m.commands), accept(t, m.data)
			commands.Close()
			held <- data
		}()
		err := fakepat.RefusedVara(m.addr, "varahf", "N0CALL", 300*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "left the data connection open") {
			t.Fatalf("got %v", err)
		}
		if !ended(<-held) {
			t.Error("the data connection stayed open on Pat's side")
		}
	})
	t.Run("the modem serves", func(t *testing.T) {
		m := newRecorder(t)
		conns := make(chan net.Conn, 2)
		go func() {
			commands, data := accept(t, m.commands), accept(t, m.data)
			commands.Write([]byte("VERSION,1.3.0\r"))
			conns <- commands
			conns <- data
		}()
		err := fakepat.RefusedVara(m.addr, "varahf", "N0CALL", wait)
		if err == nil || !strings.Contains(err.Error(), "the modem served the connect") {
			t.Fatalf("got %v", err)
		}
		if !ended(<-conns) || !ended(<-conns) {
			t.Error("a connection stayed open")
		}
	})
	t.Run("nothing listens", func(t *testing.T) {
		port := testport.Block(t)
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		err := fakepat.RefusedVara(addr, "varahf", "N0CALL", wait)
		// Windows has a number of its own for it, which errors.Is may not know.
		if err == nil || runtime.GOOS != "windows" && !errors.Is(err, syscall.ECONNREFUSED) {
			t.Fatalf("got %v", err)
		}
	})
}
