// Package rigctl talks to a running rigctld in its text protocol, over one short
// connection per call, or another one if rigctld drops it.
package rigctl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Client asks the rigctld at Addr.
type Client struct {
	Addr    string
	Timeout time.Duration // for connecting and answering together; 0 means 2 s

	// VFOMode says that the rigctld was started with --vfo. It then takes a VFO
	// with every command, and answers none without. The client names the VFO
	// that the radio is on, so that asking never makes a radio change its VFO.
	VFOMode bool
}

// with puts the VFO into a command for a rigctld in VFO mode.
func (c Client) with(cmd string) string {
	if !c.VFOMode {
		return cmd
	}
	name, rest, _ := strings.Cut(cmd, " ")
	return strings.TrimSpace(name + " currVFO " + rest)
}

// Freq is the radio's frequency in Hz.
func (c Client) Freq() (int64, error) {
	cmd := c.with("f")
	answer, err := c.ask(cmd)
	if err != nil {
		return 0, err
	}
	freq, err := strconv.ParseInt(answer, 10, 64)
	if err != nil {
		return 0, unexpected(cmd, answer)
	}
	return freq, nil
}

// PTT reports whether the radio transmits.
func (c Client) PTT() (bool, error) {
	cmd := c.with("t")
	answer, err := c.ask(cmd)
	if err != nil {
		return false, err
	}
	switch answer {
	case "0":
		return false, nil
	case "1", "2", "3": // on; on from the microphone; on from data
		return true, nil
	}
	return false, unexpected(cmd, answer)
}

// SetPTT starts or stops transmitting.
func (c Client) SetPTT(on bool) error {
	cmd := c.with("T 0")
	if on {
		cmd = c.with("T 1")
	}
	answer, err := c.ask(cmd)
	if err != nil {
		return err
	}
	if answer != "RPRT 0" {
		return unexpected(cmd, answer)
	}
	return nil
}

// tries is how often a command is sent before a rigctld that keeps dropping
// the connection is given up.
const tries = 3

// retryPause is the wait before the second try; the third waits four times
// as long.
const retryPause = 25 * time.Millisecond

// ask sends one command and returns the first line of the answer. An answer
// reporting a failure is an error.
//
// The rigctld of Hamlib 4.6.5 closes the socket of a client that leaves more
// than once, and so now and then closes the connection of another client that
// has just come. That one sees its connection end before any answer. The
// command is then sent again on a new connection, within the same time limit.
func (c Client) ask(cmd string) (string, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var (
		answer  string
		dropped bool
		err     error
	)
	for i := 0; i < tries; i++ {
		// The dropped connection is closed by rigctld in the same faulty way,
		// so a new one made at once can be dropped by that. A pause lets
		// rigctld finish.
		if pause := time.Duration(i*i) * retryPause; pause > 0 {
			if time.Until(deadline) <= pause {
				break
			}
			time.Sleep(pause)
		}
		if answer, dropped, err = c.once(cmd, deadline); !dropped {
			break
		}
	}
	return answer, err
}

// once is one try of ask. dropped says that rigctld took the connection and
// ended it without a byte of an answer, and not because the time ran out.
func (c Client) once(cmd string, deadline time.Time) (answer string, dropped bool, err error) {
	conn, err := (&net.Dialer{Deadline: deadline}).Dial("tcp", c.Addr)
	if err != nil {
		return "", false, fmt.Errorf("rigctld: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return "", false, fmt.Errorf("rigctld: %w", err)
	}
	if _, err := io.WriteString(conn, cmd+"\n"); err != nil {
		return "", !timedOut(err), fmt.Errorf("rigctld: %w", err)
	}
	// The limit is far above any answer to these commands.
	line, err := bufio.NewReader(io.LimitReader(conn, 256)).ReadString('\n')
	if err != nil {
		return "", line == "" && !timedOut(err), fmt.Errorf("rigctld: no answer to %q: %w", cmd, err)
	}
	answer = strings.TrimSpace(line)
	if strings.HasPrefix(answer, "RPRT") && answer != "RPRT 0" {
		return "", false, unexpected(cmd, answer)
	}
	return answer, false, nil
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func unexpected(cmd, answer string) error {
	return fmt.Errorf("rigctld answered %q to %q", answer, cmd)
}
