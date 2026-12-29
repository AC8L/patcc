package fakepat

import (
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errModemClosed = errors.New("the modem closed the connection")
	errModemSilent = errors.New("the modem did not answer in time")
	errDataLeft    = errors.New("it left the data connection open")
)

// VaraClient is the side of Pat that speaks to a modem with VARA's protocol: a
// command connection, whose lines end in a carriage return, and a data
// connection to the next port.
type VaraClient struct {
	mycall        string
	command, data net.Conn
	closed        chan struct{} // the modem side ended the command connection
	done          chan struct{} // no more lines come, whoever ended it

	mu      sync.Mutex
	lines   []string
	more    chan struct{} // closed and replaced at each line
	closing bool          // Close was called
}

// DialVara connects to the modem whose command port is at addr as Pat does for
// its section, "varahf" or "varafm", and returns once the modem has answered
// VERSION. A wait of 0 waits without limit, as Pat 1.1.0 does; after any other
// wait without that answer it closes both connections, as the coming Pat does.
func DialVara(addr, section, mycall string, wait time.Duration) (*VaraClient, error) {
	return dialVara(addr, section, mycall, wait, false)
}

// RefusedVara connects as DialVara does to a modem that is to turn Pat away, and
// returns nil once the modem has closed both connections without an answer. The
// modem's side may take up the data connection only after it has closed the
// command connection, and deals with it then as with a connect of its own; who
// went on at the first close would act while that is still under way. A wait of
// 0 waits without limit.
func RefusedVara(addr, section, mycall string, wait time.Duration) error {
	c, err := dialVara(addr, section, mycall, wait, true)
	switch {
	case err == nil:
		c.Close()
		return errors.New("the modem served the connect")
	case errors.Is(err, errDataLeft), !errors.Is(err, errModemClosed):
		return err
	}
	return nil
}

// dialVara is DialVara. With settle, when the modem closes the command
// connection it waits until the modem has closed the data connection too.
func dialVara(addr, section, mycall string, wait time.Duration, settle bool) (*VaraClient, error) {
	if section != "varahf" && section != "varafm" {
		return nil, fmt.Errorf("Pat has no VARA section %q", section)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("address %q: %w", addr, err)
	}

	dialer := net.Dialer{Timeout: wait}
	command, err := dialer.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	data, err := dialer.Dial("tcp", net.JoinHostPort(host, strconv.FormatUint(number+1, 10)))
	if err != nil {
		command.Close()
		return nil, err
	}
	c := &VaraClient{
		mycall:  mycall,
		command: command,
		data:    data,
		closed:  make(chan struct{}),
		done:    make(chan struct{}),
		more:    make(chan struct{}),
	}
	go c.read()

	var limit <-chan time.Time
	if wait > 0 {
		limit = time.After(wait)
	}
	opening := []string{"PUBLIC ON"}
	if section == "varahf" {
		opening = append(opening, "CWID ON")
	}
	opening = append(opening, "COMPRESSION TEXT", "MYCALL "+mycall, "LISTEN OFF", "VERSION")
	err = c.send(opening...)
	if err == nil {
		err = c.await("VERSION", 0, limit)
	}
	// Pat sets the bandwidth of VARA HF once the modem has answered.
	if err == nil && section == "varahf" {
		err = c.send("BW2300")
	}
	if err != nil {
		if settle && errors.Is(err, errModemClosed) && !c.dataEnded(limit) {
			err = fmt.Errorf("%w: %w", errModemClosed, errDataLeft)
		}
		c.Close()
		return nil, err
	}
	return c, nil
}

// dataEnded waits until the modem has closed the data connection, and reports
// whether it did before the limit.
func (c *VaraClient) dataEnded(limit <-chan time.Time) bool {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		io.Copy(io.Discard, c.data) // until the modem closes it, or Close does
	}()
	select {
	case <-ended:
		return true
	case <-limit:
		return false
	}
}

// read keeps the lines that the modem sends on the command connection.
func (c *VaraClient) read() {
	var line []byte
	buf := make([]byte, 4096)
	for {
		n, err := c.command.Read(buf)
		c.mu.Lock()
		for _, b := range buf[:n] {
			if b != '\r' {
				line = append(line, b)
				continue
			}
			c.lines = append(c.lines, string(line))
			line = line[:0]
			close(c.more)
			c.more = make(chan struct{})
		}
		closing := c.closing
		c.mu.Unlock()
		if err != nil {
			if !closing {
				close(c.closed)
			}
			close(c.done)
			return
		}
	}
}

// await returns when a line that begins with prefix has come, after the first
// seen ones.
func (c *VaraClient) await(prefix string, seen int, limit <-chan time.Time) error {
	for {
		// Looked at first: once it is closed, the lines below are all there are.
		over := false
		select {
		case <-c.done:
			over = true
		default:
		}
		c.mu.Lock()
		found := slices.ContainsFunc(c.lines[seen:], func(line string) bool { return strings.HasPrefix(line, prefix) })
		seen = len(c.lines)
		more := c.more
		c.mu.Unlock()
		switch {
		case found:
			return nil
		case over:
			return errModemClosed
		}
		select {
		case <-more:
		case <-c.done:
		case <-limit:
			return errModemSilent
		}
	}
}

func (c *VaraClient) send(lines ...string) error {
	for _, line := range lines {
		if _, err := io.WriteString(c.command, line+"\r"); err != nil {
			return fmt.Errorf("%w: %w", errModemClosed, err)
		}
	}
	return nil
}

// Connect calls target, and returns when the modem says that it is connected.
func (c *VaraClient) Connect(target string) error {
	seen := len(c.Lines())
	if err := c.send("WINLINK SESSION", "CONNECT "+c.mycall+" "+target); err != nil {
		return err
	}
	return c.await("CONNECTED", seen, nil)
}

// Listen has the modem listen for calls, or stop.
func (c *VaraClient) Listen(on bool) error {
	if on {
		return c.send("LISTEN ON")
	}
	return c.send("LISTEN OFF")
}

// Send writes to the data connection.
func (c *VaraClient) Send(data []byte) error {
	_, err := c.data.Write(data)
	return err
}

// Closed is closed when the command connection has ended from the modem's side.
func (c *VaraClient) Closed() <-chan struct{} { return c.closed }

// Lines are the lines that the modem has sent on the command connection so far,
// without their carriage returns.
func (c *VaraClient) Lines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.lines)
}

// Close closes both connections.
func (c *VaraClient) Close() {
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	c.command.Close()
	c.data.Close()
}
