package cli

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/testkit"
)

func TestOrdinaryEnd(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&net.OpError{Op: "close", Net: "tcp", Err: net.ErrClosed}, true},
		{fmt.Errorf("serve: %w", http.ErrServerClosed), true},
		{errors.New("something else"), false},
	} {
		if got := ordinaryEnd(c.err); got != c.want {
			t.Errorf("ordinaryEnd(%v) = %v", c.err, got)
		}
	}
}

// All that an ordinary stop says is that patcc is stopping.
func TestQuietStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a signal cannot be sent to a child on Windows")
	}
	p := startProgram(t, nil, standInEnv(testkit.NewHamlib(t, testkit.RigOK))...)
	p.signal(os.Interrupt)
	var said []string
	for ended := false; !ended; {
		select {
		case line := <-p.stderr:
			said = append(said, line)
		case <-func() chan struct{} { p.reap(); return p.done }():
			ended = true
		}
	}
	for len(p.stderr) > 0 {
		said = append(said, <-p.stderr)
	}
	if len(said) != 1 || !strings.Contains(said[0], "stopping its programs") {
		t.Errorf("said %q", said)
	}
	p.ends(nil)
}
