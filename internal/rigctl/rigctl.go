// Package rigctl talks to a running rigctld in its text protocol, over one short
// connection per call.
package rigctl

import (
	"bufio"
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

// ask sends one command and returns the first line of the answer. An answer
// reporting a failure is an error.
func (c Client) ask(cmd string) (string, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	conn, err := (&net.Dialer{Deadline: deadline}).Dial("tcp", c.Addr)
	if err != nil {
		return "", fmt.Errorf("rigctld: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return "", fmt.Errorf("rigctld: %w", err)
	}
	if _, err := io.WriteString(conn, cmd+"\n"); err != nil {
		return "", fmt.Errorf("rigctld: %w", err)
	}
	// The limit is far above any answer to these commands.
	line, err := bufio.NewReader(io.LimitReader(conn, 256)).ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("rigctld: no answer to %q: %w", cmd, err)
	}
	answer := strings.TrimSpace(line)
	if strings.HasPrefix(answer, "RPRT") && answer != "RPRT 0" {
		return "", unexpected(cmd, answer)
	}
	return answer, nil
}

func unexpected(cmd, answer string) error {
	return fmt.Errorf("rigctld answered %q to %q", answer, cmd)
}
