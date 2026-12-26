// Package netport tells whether a local TCP port is free.
package netport

import (
	"errors"
	"net"
	"strconv"
	"time"
)

const last = 65535

// Free reports whether nothing uses the port on 127.0.0.1. It connects before
// it listens, because on some systems a second listener on a port that is in
// use gets no error.
func Free(port int) bool {
	if port < 1 || port > last {
		return false
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		c.Close()
		return false
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// NextFree returns the first free port from from on that is not in skip.
func NextFree(from int, skip map[int]bool) (int, error) {
	for port := max(from, 1); port <= last; port++ {
		if !skip[port] && Free(port) {
			return port, nil
		}
	}
	return 0, errors.New("no free port from " + strconv.Itoa(from) + " on")
}
