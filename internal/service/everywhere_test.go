package service

import (
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const everywhereLine = "Pat listens on every network interface"

// Pat's address may stand for every interface of this machine. Pat is started
// with it as it is, and patcc itself talks to the loopback address.
func TestPatOnEveryInterface(t *testing.T) {
	for _, c := range []struct{ all, loopback string }{{"0.0.0.0", "127.0.0.1"}, {"::", "::1"}} {
		t.Run(c.all, func(t *testing.T) {
			o, _ := patOptions(t, "")
			port := strconv.Itoa(testPort(t))
			if l, err := net.Listen("tcp", net.JoinHostPort(c.loopback, port)); err != nil {
				t.Skip("no such address here:", err)
			} else {
				l.Close()
			}
			stored := "http://" + net.JoinHostPort(c.all, port)
			o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_ADDR": stored})
			s := startSvc(t, o)
			pid := startPat(t, s)
			if got := patStarts(t); !slices.Equal(got, []string{"http -a " + net.JoinHostPort(c.all, port)}) {
				t.Errorf("starts %q", got)
			}
			if got := s.Pat().Addr; got != stored {
				t.Errorf("the address shown is %q, want %q", got, stored)
			}
			if logged(s, "", everywhereLine) != 1 || logged(s, "", "password") != 1 {
				t.Error("the log does not have the line once")
			}

			askedAt := func() {
				t.Helper()
				var asked []string
				for _, line := range s.Pat().Output {
					if host, ok := strings.CutPrefix(line, "stub: asked as "); ok {
						asked = append(asked, host)
					}
				}
				if want := []string{net.JoinHostPort(c.loopback, port)}; !slices.Equal(asked, want) {
					t.Errorf("Pat was asked as %q, want %q", asked, want)
				}
			}
			// A radio's rig goes there too, with the reload and the wait after it.
			addInPat(t, s, "QMX")
			askedAt()

			// Each start says it again.
			kill(t, pid)
			eventually(t, 10*time.Second, func() bool { return patPID(s) != pid })
			waitOwnPat(t, s)
			if logged(s, "", everywhereLine) != 2 {
				t.Error("the second start is not in the log with the line")
			}
			if err := s.PatStop(false); err != nil { // asks about a session
				t.Error(err)
			}
			askedAt()
			if t.Failed() {
				dumpPat(t, s)
			}
		})
	}
}

// What listens on the loopback address without answering counts here too.
func TestSilentPatOnEveryInterface(t *testing.T) {
	o, addr := patOptions(t, "")
	silent(t, addr)
	_, port, _ := net.SplitHostPort(addr)
	o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_ADDR": "http://0.0.0.0:" + port})
	s := startSvc(t, o)
	wantCode(t, s.PatStart(), "pat_unreachable")
	if len(patStarts(t)) != 0 || logged(s, "", everywhereLine) != 0 {
		dumpPat(t, s)
		t.Error("pat was started")
	}
}

func TestLoopbackPatHasNoSuchLine(t *testing.T) {
	o, _ := patOptions(t, "")
	s := startSvc(t, o)
	startPat(t, s)
	if logged(s, "", everywhereLine) != 0 {
		t.Errorf("log: %v", s.Log("", 0))
	}
}

func TestPatReach(t *testing.T) {
	for stored, want := range map[string]string{
		"http://0.0.0.0:9":    "http://127.0.0.1:9",
		"http://0.0.0.0":      "http://127.0.0.1",
		"https://0.0.0.0:9":   "https://127.0.0.1:9",
		"http://[::]:9":       "http://[::1]:9",
		"http://[::]":         "http://[::1]",
		"http://localhost:9":  "http://localhost:9",
		"http://192.0.2.1:9":  "http://192.0.2.1:9",
		"http://[2001:db8::]": "http://[2001:db8::]",
		"ftp://x":             "ftp://x", // each request says what is wrong
	} {
		if got := patReach(stored); got != want {
			t.Errorf("patReach(%q) = %q, want %q", stored, got, want)
		}
	}
}
