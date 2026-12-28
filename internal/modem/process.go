package modem

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/AC8L/patcc/internal/proc"
)

// modem is a program that was started.
type modem struct {
	l       *Launcher
	start   Start
	proc    *proc.Proc
	traffic *traffic

	// For the owner only.
	ready bool     // it has answered
	first net.Conn // the connection it answered on, until a client is joined to it
}

func (m *modem) log(format string, args ...any) { m.l.o.Log(m.start.Radio, format, args...) }

func (m *modem) exited() bool {
	select {
	case <-m.proc.Done():
		return true
	default:
		return false
	}
}

// waitReady returns a connection to the modem's first port once the modem
// answers there. That connection is for the first client: a modem may take one
// client at a time and need a moment after it has left, so one made only to look
// would stand in the client's way.
func (m *modem) waitReady(ctx context.Context) (net.Conn, error) {
	t := m.l.o.Timings
	waiting, cancel := context.WithTimeout(ctx, m.start.Ready)
	defer cancel()
	go func() { // no more tries once the program has exited
		select {
		case <-m.proc.Done():
			cancel()
		case <-waiting.Done():
		}
	}()
	// No program listens at once, so the first try comes after a pause as well. It
	// gives one that fails at once the time to, before another program at the same
	// address could be taken for it.
	select {
	case <-waiting.Done():
	case <-time.After(t.Retry):
	}
	conn, err := dial(waiting, m.start.Addr, t.Retry)
	switch {
	case ctx.Err() != nil:
		err = errGivenUp
	case m.exited():
		err = errors.New(m.start.Label + " ended before it was ready" + m.lastLines())
	case err != nil:
		err = fmt.Errorf("%s did not answer on %s within %s", m.start.Label, m.start.Addr, inWords(m.start.Ready))
	}
	if err != nil && conn != nil {
		conn.Close()
		conn = nil
	}
	return conn, err
}

// dialPort connects to one of the modem's ports. The first has answered before,
// but the others may open a little later.
func (m *modem) dialPort(ctx context.Context, index int) (net.Conn, error) {
	addr, err := portAfter(m.start.Addr, index)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, m.start.Ready)
	defer cancel()
	return dial(ctx, addr, m.l.o.Timings.Retry)
}

// stop ends the program, and returns when it is gone.
func (m *modem) stop() {
	grace := m.l.o.Timings.StopGrace
	if m.start.Stop != nil {
		command, err := proc.Start(*m.start.Stop, m.l.o.KeepLines)
		if err != nil {
			m.log("the stop command of %s could not be started: %v", m.start.Label, err)
		} else {
			select {
			case <-command.Done():
			case <-time.After(grace):
				command.Stop(0)
			}
		}
	}
	m.proc.Stop(grace)
}

// lastLines are the last lines that the program printed, to put after a reason.
func (m *modem) lastLines() string {
	lines := m.proc.Output()
	lines = lines[max(len(lines)-3, 0):]
	if len(lines) == 0 {
		return ""
	}
	return ": " + strings.Join(lines, " / ")
}
