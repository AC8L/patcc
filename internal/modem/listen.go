package modem

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"
)

// listen takes all ports or none, and tries until it has them. It returns nil
// when ctx ends first.
func (l *Launcher) listen(ctx context.Context) []net.Listener {
	for ctx.Err() == nil {
		listeners, err := listenAll(l.o.Addr, l.o.Ports)
		before := l.State().ListenError
		if err == nil {
			l.board.set(func(s *State) { s.Listening, s.ListenError = true, "" })
			if before != "" {
				l.o.Log("", "listening for %s on %s now", l.o.Name, l.o.Addr)
			}
			return listeners
		}
		l.board.set(func(s *State) { s.ListenError = err.Error() })
		if before == "" {
			l.o.Log("", "cannot listen for %s: %v; trying again every %s", l.o.Name, err, inWords(l.o.Timings.ListenRetry))
		}
		select {
		case <-ctx.Done():
		case <-time.After(l.o.Timings.ListenRetry):
		}
	}
	return nil
}

func listenAll(addr string, ports int) (listeners []net.Listener, err error) {
	for i := range ports {
		var ln net.Listener
		a, err := portAfter(addr, i)
		if err == nil {
			ln, err = net.Listen("tcp", a)
		}
		if err != nil {
			closeAll(listeners)
			return nil, err
		}
		listeners = append(listeners, ln)
	}
	return listeners, nil
}

func closeAll(listeners []net.Listener) {
	for _, ln := range listeners {
		ln.Close()
	}
}

// portAfter is addr with its port raised by i.
func portAfter(addr string, i int) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", fmt.Errorf("the port of %q is not a number", addr)
	}
	return net.JoinHostPort(host, strconv.Itoa(n+i)), nil
}

func (l *Launcher) accept(ctx context.Context, index int, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				conn.Close()
			}
			return
		}
		if err != nil { // as when too many files are open, which passes
			select {
			case <-ctx.Done():
			case <-time.After(l.o.Timings.Retry):
			}
			continue
		}
		k := newLink(index, conn)
		select {
		case l.arrived <- k:
		case <-ctx.Done():
			k.close()
		}
	}
}
