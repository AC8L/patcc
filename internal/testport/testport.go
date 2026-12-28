// Package testport gives tests TCP ports of 127.0.0.1 by their number.
//
// A test that starts a program on a port, or stores a port in a setting, needs
// the number before anything listens there. Asking the system for a free port
// and closing it again does not do: the system takes the local port of every
// outgoing connection, and of every listener that asks for port 0, from one
// range, and may give the same number to something else a moment later. On
// Linux that range begins at 32768, and a test run makes thousands of
// connections.
//
// So the ports here lie below the ranges that Linux, macOS and Windows take
// local ports from, and each test process keeps a part of them to itself for
// as long as it runs. Looking whether a port is free connects to it, so the
// ports also keep away from those of radio control programs: Hamlib's 4532,
// flrig's 12345 and the like are all below.
package testport

import (
	"errors"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"

	"github.com/AC8L/patcc/internal/netport"
)

const (
	first    = 20000 // above the ports that radio control programs listen on by default
	parts    = 12    // as many test processes can run at once
	partSize = 1000
	size     = 10                // ports of a block
	blocks   = partSize/size - 1 // the first block of a part holds its keeper
	limit    = first + parts*partSize
)

var (
	mu     sync.Mutex
	keeper net.Listener // listens on the first port of this process's part
	next   int
)

// Block returns the first of ten ports in a row that nothing uses now and that
// no other test process is given. A later test of the same process gets them
// again only after all other blocks of the process have been given out.
func Block(t testing.TB) int {
	t.Helper()
	port, err := block()
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func block() (int, error) {
	mu.Lock()
	defer mu.Unlock()
	if keeper == nil {
		l, err := takePart()
		if err != nil {
			return 0, err
		}
		keeper = l
	}
	base := keeper.Addr().(*net.TCPAddr).Port
	for range blocks {
		port := base + size*(1+next)
		next = (next + 1) % blocks
		if netport.Free(port) {
			return port, nil
		}
	}
	return 0, errors.New("no free port for the test from " + strconv.Itoa(base) + " on")
}

// takePart listens on the first port of a part that no other process has. The
// listener is never closed: the part is free again when the process ends.
func takePart() (net.Listener, error) {
	for i := range parts {
		port := first + partSize*((os.Getpid()+i)%parts)
		if !netport.Free(port) {
			continue
		}
		if l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			return l, nil
		}
	}
	return nil, errors.New("no ports left for this test process between " + strconv.Itoa(first) + " and " + strconv.Itoa(limit-1))
}
