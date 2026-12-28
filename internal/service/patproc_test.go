package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/store"
)

const (
	patStubMode = "PATCC_TEST_PAT_MODE" // how the stand-in for pat behaves
	patStubLog  = "PATCC_TEST_PAT_LOG"  // file to which it adds the arguments of each start
	patStubRigs = "PATCC_TEST_PAT_RIGS" // addresses of rigs it tries to reach when it starts, as Pat does
)

// stubPat stands in for pat: it takes "http -a ADDR" and serves a pretend Pat
// there until it is interrupted. fakepat.CheckAddr keeps it off a real Pat's port.
func stubPat() {
	args := os.Args[1:]
	if f, err := os.OpenFile(os.Getenv(patStubLog), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, strings.Join(args, " "))
		f.Close()
	}
	if len(args) != 3 || args[0] != "http" || args[1] != "-a" {
		fmt.Println("stub: unexpected arguments", args)
		os.Exit(2)
	}
	// Asked to listen on every interface, it still takes only the loopback one,
	// so that no test is open to the network.
	host, port, err := net.SplitHostPort(args[2])
	listen := args[2]
	switch host {
	case "0.0.0.0":
		listen = net.JoinHostPort("127.0.0.1", port)
	case "::":
		listen = net.JoinHostPort("::1", port)
	}
	if err == nil {
		err = fakepat.CheckAddr(net.JoinHostPort("127.0.0.1", port))
	}
	if err == nil && listen == args[2] {
		err = fakepat.CheckAddr(listen)
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
	interrupts := make(chan os.Signal, 4)
	signal.Notify(interrupts, os.Interrupt)
	l, err := net.Listen("tcp", listen)
	if err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
	// Never outlive a test run that was killed.
	time.AfterFunc(time.Minute, func() { os.Exit(4) })

	// Pat connects to a rig with a VFO when it reads its rigs, and is without
	// the rig if that fails.
	for _, rig := range strings.FieldsFunc(os.Getenv(patStubRigs), func(r rune) bool { return r == ',' }) {
		conn, err := net.DialTimeout("tcp", rig, time.Second)
		if err != nil {
			fmt.Println("stub: rig", rig, "refused")
			continue
		}
		conn.Close()
		fmt.Println("stub: rig", rig, "up")
	}

	mode := os.Getenv(patStubMode)
	pat := fakepat.New(patConfig)
	pat.SetSession(false, mode == "session")
	var hung atomic.Bool // set by a request for /hang; then nothing is answered
	var asked sync.Map   // the hosts that requests named, each printed once
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, again := asked.LoadOrStore(r.Host, true); !again {
			fmt.Println("stub: asked as", r.Host)
		}
		if hung.Load() {
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/hang" {
			hung.Store(true)
			return
		}
		pat.Handler().ServeHTTP(w, r)
	}))
	fmt.Println("stub: serving")
	for range interrupts {
		switch mode {
		case "stuck":
			fmt.Println("no")
			continue
		case "session": // as Pat does, the first one ends only the session
			fmt.Println("session ended")
			pat.SetSession(false, false)
			mode = ""
			continue
		}
		fmt.Println("bye")
		return
	}
}

// patOptions are the options of a service whose pat is the stand-in, at an
// address where nothing answers yet.
func patOptions(t *testing.T, mode string) (o Options, addr string) {
	t.Helper()
	dir, _ := stubHamlib(t, "ok")
	o = testOptions(t, dir)
	addr = address(testPort(t))
	bin := standIn(t, t.TempDir(), "pat")
	t.Setenv(patStubMode, mode)
	t.Setenv(patStubLog, filepath.Join(t.TempDir(), "starts"))
	o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_ADDR": "http://" + addr, "PATCC_PAT_BIN": bin})
	return o, addr
}

func withEnv(env func(string) string, more map[string]string) func(string) string {
	return func(name string) string {
		if v, ok := more[name]; ok {
			return v
		}
		return env(name)
	}
}

// patStarts are the arguments of each start of the stand-in so far.
func patStarts(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv(patStubLog))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// patPID is the process id of the newest Pat that the service started, or 0.
func patPID(s *Service) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.patChild == nil {
		return 0
	}
	return s.patChild.PID()
}

func startPat(t *testing.T, s *Service) (pid int) {
	t.Helper()
	if err := s.PatStart(); err != nil {
		t.Fatal(err)
	}
	waitOwnPat(t, s)
	return patPID(s)
}

func waitOwnPat(t *testing.T, s *Service) {
	t.Helper()
	defer func() {
		if t.Failed() {
			dumpPat(t, s)
		}
	}()
	eventually(t, 10*time.Second, func() bool { v := s.Pat(); return v.Reachable && v.Started })
}

func dumpPat(t *testing.T, s *Service) {
	t.Helper()
	for _, e := range s.Log("", 0) {
		t.Log(e.Radio, e.Text)
	}
	t.Logf("%+v", s.Pat())
}

func answers(addr string) bool {
	_, err := patapi.Client{Base: addr}.Status(context.Background())
	return err == nil
}

// servePat serves a pretend Pat of this test at addr.
func servePat(t *testing.T, addr string) *fakepat.Server {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	pat := fakepat.New(patConfig)
	server := &http.Server{Handler: pat.Handler()}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	return pat
}

func TestStartPat(t *testing.T) {
	o, addr := patOptions(t, "")
	s := startSvc(t, o)
	if v := s.Pat(); v.Started || v.Output == nil {
		t.Errorf("before the start: %+v", v)
	}
	pid := startPat(t, s)
	if got := patStarts(t); !slices.Equal(got, []string{"http -a " + addr}) {
		t.Errorf("starts %q", got)
	}
	if out := s.Pat().Output; !slices.Contains(out, "stub: serving") {
		t.Errorf("output %q", out)
	}
	if want := "Pat started: " + o.Env("PATCC_PAT_BIN") + " http -a " + addr; logged(s, "", want) != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
	if got := runEntries(t, o.StateDir); len(got) != 1 || got[0].PID != pid {
		t.Errorf("run.json has %v, Pat is %d", got, pid)
	}
	// A second time there is nothing to do.
	if err := s.PatStart(); err != nil || patPID(s) != pid || len(patStarts(t)) != 1 || !s.Pat().Started {
		t.Errorf("second PatStart: %v, %+v", err, s.Pat())
	}
}

func TestExistingPatIsUsed(t *testing.T) {
	for what, fail := range map[string]string{"answers": "", "answers with an error": "/api/status"} {
		t.Run(what, func(t *testing.T) {
			p := newPat(t, patConfig)
			p.set(func(p *testPat) { p.fail = fail })
			o, _ := patOptions(t, "")
			o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_ADDR": p.url})
			s := startSvc(t, o)
			if err := s.PatStart(); err != nil {
				t.Fatal(err)
			}
			if patPID(s) != 0 || s.Pat().Started {
				t.Errorf("a second Pat was started: %+v", s.Pat())
			}
			if logged(s, "", "Pat is already running") != 1 {
				t.Errorf("log: %v", s.Log("", 0))
			}
			wantCode(t, s.PatStop(true), "invalid")
			p.set(func(p *testPat) { p.fail = "" })
			if !answers(p.url) {
				t.Error("the Pat that was there no longer answers")
			}
		})
	}
}

func TestWithPatStartsRadiosFirst(t *testing.T) {
	for what, set := range map[string]func(*Options, *store.Settings){
		"option":      func(o *Options, _ *store.Settings) { o.WithPat = true },
		"environment": func(o *Options, _ *store.Settings) { o.Env = withEnv(o.Env, map[string]string{"PATCC_WITH_PAT": "1"}) },
		"setting":     func(_ *Options, in *store.Settings) { in.WithPat = true },
	} {
		t.Run(what, func(t *testing.T) {
			o, _ := patOptions(t, "")
			f := store.File{Radios: []store.Radio{
				{Name: "A", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testPort(t)},
				{Name: "B", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testPort(t)},
				{Name: "gone", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testPort(t),
					Port: filepath.Join(t.TempDir(), "missing")},
			}}
			set(&o, &f.Settings)
			if err := store.Save(o.ConfigDir, f); err != nil {
				t.Fatal(err)
			}
			s := startSvc(t, o)
			waitOwnPat(t, s)
			var radios int
			for _, e := range s.Log("", 0) {
				if strings.HasPrefix(e.Text, "rigctld started") {
					radios++
				}
				if strings.HasPrefix(e.Text, "Pat started") {
					break
				}
			}
			if radios != 2 {
				t.Errorf("%d radios were started before Pat", radios)
				dumpPat(t, s)
			}
			if s.Settings().WithPat != f.Settings.WithPat {
				t.Error("the stored setting changed")
			}
		})
	}
}

func TestWithoutPatNothingIsStarted(t *testing.T) {
	for _, env := range []string{"", "0", "perhaps"} {
		o, _ := patOptions(t, "")
		o.Env = withEnv(o.Env, map[string]string{"PATCC_WITH_PAT": env})
		// The environment wins over the setting.
		if err := store.Save(o.ConfigDir, store.File{Settings: store.Settings{WithPat: env != ""}}); err != nil {
			t.Fatal(err)
		}
		s := startSvc(t, o)
		if patPID(s) != 0 || s.Pat().Started {
			t.Errorf("PATCC_WITH_PAT=%q: Pat was started", env)
		}
		if got := logged(s, "", "PATCC_WITH_PAT"); (got == 1) != (env == "perhaps") {
			t.Errorf("PATCC_WITH_PAT=%q: log %v", env, s.Log("", 0))
		}
	}
}

func TestPatRestartedAfterExit(t *testing.T) {
	o, _ := patOptions(t, "")
	s := startSvc(t, o)
	pid := startPat(t, s)
	kill(t, pid)
	eventually(t, 10*time.Second, func() bool { return patPID(s) != pid })
	waitOwnPat(t, s)
	if logged(s, "", "Pat exited") != 1 || logged(s, "", "starting again in 100ms") != 1 || logged(s, "", "Pat started") != 2 {
		dumpPat(t, s)
		t.Error("the restart is not in the log as it should be")
	}
	if got := runEntries(t, o.StateDir); len(got) != 1 || got[0].PID != patPID(s) {
		t.Errorf("run.json has %v", got)
	}
}

// Between the exit and the next try another Pat has been started by hand.
func TestNoRestartBesideAnotherPat(t *testing.T) {
	o, addr := patOptions(t, "")
	o.Timings.BackoffMin = time.Second
	s := startSvc(t, o)
	pid := startPat(t, s)
	kill(t, pid)
	eventually(t, 5*time.Second, func() bool { return logged(s, "", "Pat exited") == 1 })
	servePat(t, addr)
	eventually(t, 10*time.Second, func() bool { return !s.Pat().Started })
	if patPID(s) != pid || logged(s, "", "Pat is already running") != 1 {
		dumpPat(t, s)
		t.Error("patcc did not leave it at the other Pat")
	}
	wantCode(t, s.PatStop(true), "invalid")
	if !answers(addr) {
		t.Error("the other Pat no longer answers")
	}
}

// silent listens at addr, takes every connection and never answers.
func silent(t *testing.T, addr string) {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		<-done
	})
}

const silentLine = "something is listening at Pat's address"

// A Pat that is slow to answer is not an absent one.
func TestSilentPatIsNotAbsent(t *testing.T) {
	for _, withPat := range []bool{false, true} {
		t.Run(fmt.Sprintf("with pat %v", withPat), func(t *testing.T) {
			o, addr := patOptions(t, "")
			silent(t, addr)
			o.WithPat = withPat
			s := startSvc(t, o)
			if !withPat {
				err := s.PatStart()
				wantCode(t, err, "pat_unreachable")
				if err == nil || !strings.Contains(err.Error(), silentLine) {
					t.Errorf("error %v", err)
				}
			}
			if len(patStarts(t)) != 0 || patPID(s) != 0 {
				t.Errorf("pat was started: %q", patStarts(t))
			}
			if s.Pat().Started || logged(s, "", silentLine) != 1 {
				dumpPat(t, s)
				t.Error("Started is set, or the log does not have the line once")
			}
		})
	}
}

// The silent listener takes the address in the pause after patcc's own Pat exits.
func TestNoRestartBesideASilentPat(t *testing.T) {
	o, addr := patOptions(t, "")
	o.Timings.BackoffMin = time.Second
	s := startSvc(t, o)
	pid := startPat(t, s)
	kill(t, pid)
	eventually(t, 5*time.Second, func() bool { return logged(s, "", "Pat exited") == 1 })
	silent(t, addr)
	eventually(t, 15*time.Second, func() bool { return !s.Pat().Started })
	if patPID(s) != pid || len(patStarts(t)) != 1 || logged(s, "", silentLine) != 1 {
		dumpPat(t, s)
		t.Error("patcc did not leave it at the silent listener")
	}
	wantCode(t, s.PatStop(true), "invalid")
}

func TestStopUsesInterrupt(t *testing.T) {
	o, _ := patOptions(t, "")
	o.Timings.PatStopGrace = 10 * time.Second
	s := startSvc(t, o)
	pid := startPat(t, s)
	began := time.Now()
	if err := s.PatStop(true); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 5*time.Second || proc.Alive(pid) {
		t.Errorf("after %v: alive %v", took, proc.Alive(pid))
	}
	v := s.Pat()
	if len(v.Output) == 0 || v.Output[len(v.Output)-1] != "bye" {
		t.Errorf("output %q", v.Output)
	}
	if v.Started || v.Reachable || logged(s, "", "Pat stopped") != 1 || len(runEntries(t, o.StateDir)) != 0 {
		dumpPat(t, s)
		t.Errorf("run.json %v", runEntries(t, o.StateDir))
	}
	// It stays stopped until the operator starts it.
	time.Sleep(3 * o.Timings.BackoffMax)
	if patPID(s) != pid || s.Pat().Started {
		t.Error("the Pat that the operator stopped was started again")
	}
	wantCode(t, s.PatStop(true), "invalid")
	if startPat(t, s) == pid {
		t.Error("no new Pat")
	}
}

// A Pat with a session needs two interrupts, the second 3 s after the first.
func TestStopNeedsConfirmInSession(t *testing.T) {
	o, _ := patOptions(t, "session")
	o.Timings.PatStopGrace = 10 * time.Second
	s := startSvc(t, o)
	pid := startPat(t, s)
	wantCode(t, s.PatStop(false), "needs_confirm")
	if !proc.Alive(pid) || !s.Pat().Started {
		t.Fatal("Pat was stopped without confirm")
	}
	if err := s.PatStop(true); err != nil {
		t.Fatal(err)
	}
	out := s.Pat().Output
	if n := len(out); n < 2 || out[n-2] != "session ended" || out[n-1] != "bye" {
		t.Errorf("output %q", out)
	}
}

// patcc's own Pat has stopped answering: it may be busy in a session.
func TestStopOfAPatThatStoppedAnswering(t *testing.T) {
	o, addr := patOptions(t, "")
	s := startSvc(t, o)
	pid := startPat(t, s)
	resp, err := http.Get("http://" + addr + "/hang")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	err = s.PatStop(false)
	wantCode(t, err, "needs_confirm")
	if err == nil || !strings.Contains(err.Error(), "does not say whether it has a session") {
		t.Errorf("error %v", err)
	}
	if !proc.Alive(pid) || !s.Pat().Started {
		t.Fatal("Pat was stopped without confirm")
	}
	if err := s.PatStop(true); err != nil || proc.Alive(pid) {
		t.Errorf("%v, alive %v", err, proc.Alive(pid))
	}
}

func TestStuckPatIsKilled(t *testing.T) {
	o, _ := patOptions(t, "stuck")
	s := startSvc(t, o)
	pid := startPat(t, s)
	if err := s.PatStop(false); err != nil {
		t.Fatal(err)
	}
	if proc.Alive(pid) || logged(s, "", "killed") != 1 {
		dumpPat(t, s)
		t.Error("Pat was not killed, or not logged")
	}
	if out := s.Pat().Output; !slices.Contains(out, "no") {
		t.Errorf("killed without an interrupt: %q", out)
	}
}

// PatStop while patcc waits to start Pat again.
func TestStopDuringThePause(t *testing.T) {
	o, addr := patOptions(t, "")
	o.Timings.BackoffMin = time.Minute
	s := startSvc(t, o)
	pid := startPat(t, s)
	kill(t, pid)
	eventually(t, 5*time.Second, func() bool { return logged(s, "", "Pat exited") == 1 })
	servePat(t, addr).SetSession(false, true) // the session of another Pat is no matter here
	if err := s.PatStop(false); err != nil {
		t.Fatal(err)
	}
	if s.Pat().Started || patPID(s) != pid || logged(s, "", "Pat is not started again") != 1 {
		dumpPat(t, s)
		t.Error("the restart was not called off")
	}
}

func TestCloseStopsStartedPat(t *testing.T) {
	for what, end := range map[string]func(s *Service, cancel func()){
		"Close": func(s *Service, _ func()) { s.Close(); s.Close() }, // Pat is gone when it returns
		"context": func(s *Service, cancel func()) {
			cancel()
			eventually(t, 10*time.Second, func() bool { return !s.Pat().Started })
		},
	} {
		t.Run(what, func(t *testing.T) {
			o, _ := patOptions(t, "")
			s, err := New(o)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.Start(ctx)
			add(t, s, dummy("QMX"))
			waitState(t, s, "QMX", stateReady)
			pid := startPat(t, s)
			end(s, cancel)
			if s.Pat().Started || proc.Alive(pid) || len(runEntries(t, o.StateDir)) != 0 {
				t.Errorf("Pat alive %v, run.json %v", proc.Alive(pid), runEntries(t, o.StateDir))
			}
			var order []string
			for _, e := range s.Log("", 0) {
				if strings.Contains(e.Text, " stopped (") {
					order = append(order, e.Text[:3])
				}
			}
			if !slices.Equal(order, []string{"rig", "Pat"}) {
				dumpPat(t, s)
				t.Errorf("stopped in the order %q", order)
			}
			s.Close()
			if err := s.PatStart(); err == nil {
				t.Error("Pat could be started after Close")
			}
		})
	}
}

func TestNoPatBinary(t *testing.T) {
	for what, bin := range map[string]string{"not found": "", "wrong path": filepath.Join(t.TempDir(), "pat")} {
		o, _ := patOptions(t, "")
		o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_BIN": bin})
		s := startSvc(t, o)
		before := s.Settings()
		err := s.PatStart()
		wantCode(t, err, "invalid")
		if err == nil || !strings.Contains(err.Error(), "pat") {
			t.Errorf("%s: error %v does not name pat", what, err)
		}
		if v := s.Pat(); v.Started || patPID(s) != 0 || s.Settings() != before || len(runEntries(t, o.StateDir)) != 0 {
			t.Errorf("%s: something changed: %+v", what, v)
		}
	}
}

func TestPatListenAddress(t *testing.T) {
	for base, want := range map[string]string{
		"http://localhost:9": "localhost:9",
		":9":                 "localhost:9",
		"http://[::1]:9":     "[::1]:9",
		"http://pi":          "pi:80",
		"http://[::1]":       "[::1]:80",
		"0.0.0.0:9":          "0.0.0.0:9",
		"http://[::]:9":      "[::]:9",
		"https://pi:9":       "",
		"ftp://pi":           "",
	} {
		got, err := patListen(base)
		if got != want {
			t.Errorf("patListen(%q) = %q, %v; want %q", base, got, err, want)
		}
		if want == "" {
			wantCode(t, err, "invalid")
		}
	}
}

func TestPatIsLocal(t *testing.T) {
	for base, want := range map[string]bool{
		"http://localhost:9":         true,
		"http://LOCALHOST:9":         true,
		"http://127.0.0.1:9":         true,
		"http://127.1.2.3:9":         true,
		"http://[::1]:9":             true,
		"http://192.0.2.1:9":         false,
		"http://0.0.0.0:9":           true, // this machine, every interface
		"http://[::]:9":              true,
		"http://[2001:db8::1]":       false,
		"http://localhost.example:9": false,
		"http://pi:9":                false,
		"localhost:99999":            false,
	} {
		if err := patLocal(base); (err == nil) != want {
			t.Errorf("patLocal(%q) = %v", base, err)
		} else if err != nil {
			wantCode(t, err, "invalid")
		}
	}
}

// The other machine is a documentation address, and nothing is sent to it: the
// reader of Pat has had its one turn before the address changes to it.
func TestPatOnAnotherMachineIsNotStarted(t *testing.T) {
	o, _ := patOptions(t, "")
	o.Timings.PatPoll = time.Hour
	var elsewhere atomic.Bool
	env := o.Env
	o.Env = func(name string) string {
		if name == "PATCC_PAT_ADDR" && elsewhere.Load() {
			return "http://192.0.2.1:45999"
		}
		return env(name)
	}
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return logged(s, "", "cannot be reached") == 1 })
	elsewhere.Store(true)
	began := time.Now()
	err := s.PatStart()
	wantCode(t, err, "invalid")
	if err == nil || !strings.Contains(err.Error(), "on this machine") {
		t.Errorf("error %v", err)
	}
	if took := time.Since(began); took > 500*time.Millisecond {
		t.Errorf("it took %v, as if the address was asked", took)
	}
	if len(patStarts(t)) != 0 || s.Pat().Started {
		t.Errorf("pat was started: %q", patStarts(t))
	}
}

// The address names the other machine only while patcc decides whether to start
// Pat: the reader of Pat has had its one turn before, and nothing asks after.
func TestWithPatOnAnotherMachine(t *testing.T) {
	o, _ := patOptions(t, "")
	o.Timings.PatPoll = time.Hour
	var s *Service
	var elsewhere atomic.Bool
	env := o.Env
	o.Env = func(name string) string {
		switch {
		case name == "PATCC_WITH_PAT": // asked for just before the start of Pat
			for end := time.Now().Add(5 * time.Second); logged(s, "", "cannot be reached") == 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(end) {
					t.Error("Pat was not looked for")
					return ""
				}
			}
			elsewhere.Store(true)
			return "true"
		case name == "PATCC_PAT_ADDR" && elsewhere.Load():
			return "http://192.0.2.1:45999"
		}
		return env(name)
	}
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	began := time.Now()
	s.Start(context.Background())
	elsewhere.Store(false)
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %v, as if the address was asked", took)
	}
	if len(patStarts(t)) != 0 || s.Pat().Started || logged(s, "", "on this machine") != 1 {
		dumpPat(t, s)
		t.Error("pat was started, or the log does not have the line once")
	}
	add(t, s, dummy("QMX"))
	waitState(t, s, "QMX", stateReady)
}

// A Pat of an earlier run is neither stopped nor taken over.
func TestPatOfEarlierRunIsLeft(t *testing.T) {
	o, addr := patOptions(t, "")
	pid, exited := startByHand(t, o.Env("PATCC_PAT_BIN"), "http", "-a", addr)
	eventually(t, 5*time.Second, func() bool { return answers(addr) })
	writeRunFile(t, o.StateDir, runEntry{PID: pid})
	o.WithPat = true
	s := startSvc(t, o)
	if len(runEntries(t, o.StateDir)) != 0 || logged(s, "", "patcc will not stop it") != 1 ||
		logged(s, "", "Pat is already running") != 1 || s.Pat().Started {
		dumpPat(t, s)
		t.Errorf("run.json %v", runEntries(t, o.StateDir))
	}
	wantCode(t, s.PatStop(true), "invalid")
	s.Close()
	select {
	case <-exited:
		t.Error("the Pat of an earlier run was stopped")
	default:
	}
}

func TestPatPidOfAnotherProgramIsLeft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sleep")
	}
	o := testOptions(t, "")
	pid, exited := startByHand(t, "sleep", "60")
	writeRunFile(t, o.StateDir, runEntry{PID: pid})
	s := startSvc(t, o)
	if len(runEntries(t, o.StateDir)) != 0 || logged(s, "", "no longer there") != 1 {
		t.Errorf("run.json %v, log %v", runEntries(t, o.StateDir), s.Log("", 0))
	}
	select {
	case <-exited:
		t.Error("another program was stopped")
	default:
	}
}

func TestIsPat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("only the name is known there")
	}
	for line, want := range map[string]bool{
		"":                                  false,
		"pat":                               false,
		"pat http -a localhost:9":           true,
		"/My Apps/pat http -a localhost:9":  true,
		"/opt/pat-1.1.0 http":               true,
		"/opt/patcc http --with-pat":        false,
		"/usr/bin/other http /usr/bin/pat":  false,
		"/usr/bin/pat connect telnet://any": false,
	} {
		if got := isPat(line); got != want {
			t.Errorf("isPat(%q) = %v", line, got)
		}
	}
}

func TestSettingsValidation(t *testing.T) {
	o := testOptions(t, "")
	s := startSvc(t, o)
	for _, in := range []store.Settings{
		{FirstPort: 80}, {FirstPort: 65536}, {FirstPort: -1},
		{PatAddr: "not a url"}, {PatAddr: "ftp://x"}, {PatAddr: "localhost:99999"},
	} {
		wantCode(t, s.UpdateSettings(in), "invalid")
	}
	if s.Settings() != (store.Settings{}) || logged(s, "", "settings changed") != 0 {
		t.Errorf("a refused change left %+v", s.Settings())
	}

	good := store.Settings{PatAddr: "localhost:45999", HamlibDir: "/opt/hamlib", WithPat: true, FirstPort: 5000}
	if err := s.UpdateSettings(good); err != nil {
		t.Fatal(err)
	}
	f, err := store.Load(o.ConfigDir)
	if err != nil || f.Settings != good || s.Settings() != good {
		t.Errorf("stored %+v, %v", f.Settings, err)
	}
	for _, text := range []string{"settings changed by the operator", "Pat's address", "PATCC_PAT_ADDR", "PATCC_FIRST_PORT", "Hamlib's folder (used when Hamlib is looked for again)"} {
		if logged(s, "", text) != 1 {
			t.Errorf("%q is not in the log once: %v", text, s.Log("", 0))
		}
	}
	if logged(s, "", "program") != 0 {
		t.Error("the log names a setting that did not change")
	}
	// The same again is no change.
	if err := s.UpdateSettings(good); err != nil || logged(s, "", "settings changed") != 1 {
		t.Errorf("%v, log %v", err, s.Log("", 0))
	}
	// A blank value goes back to the default.
	if err := s.UpdateSettings(store.Settings{}); err != nil || s.Settings() != (store.Settings{}) {
		t.Errorf("%v, %+v", err, s.Settings())
	}
	s.Close()
	if err := s.UpdateSettings(good); err == nil {
		t.Error("settings could be changed after Close")
	}
}

// A new address leaves patcc's own Pat running where it is; the next start,
// here after an exit, uses the new one. The session question goes to where Pat is.
func TestNewAddressWhilePatRuns(t *testing.T) {
	o, addr := patOptions(t, "session")
	// The environment follows the stored setting here, so that this test can
	// change the address and yet never reaches the default one.
	o.Env = func(env func(string) string) func(string) string {
		return func(name string) string {
			if name != "PATCC_PAT_ADDR" {
				return env(name)
			}
			f, _ := store.Load(o.ConfigDir)
			return cmp.Or(f.Settings.PatAddr, "http://127.0.0.1:1")
		}
	}(o.Env)
	err := store.Save(o.ConfigDir, store.File{Settings: store.Settings{PatAddr: addr}})
	if err != nil {
		t.Fatal(err)
	}
	s := startSvc(t, o)
	pid := startPat(t, s)

	next := address(testPort(t))
	if err := s.UpdateSettings(store.Settings{PatAddr: next}); err != nil {
		t.Fatal(err)
	}
	if v := s.Pat(); v.Reachable || v.Session || len(v.OtherRigs) != 0 || v.Addr != "http://"+next {
		t.Errorf("what was read at the old address is still shown: %+v", v)
	}
	if !proc.Alive(pid) || !s.Pat().Started {
		dumpPat(t, s)
		t.Error("the running Pat was not left alone")
	}
	wantCode(t, s.PatStop(false), "needs_confirm")

	kill(t, pid)
	eventually(t, 10*time.Second, func() bool { return patPID(s) != pid })
	waitOwnPat(t, s)
	if got := patStarts(t); !slices.Equal(got, []string{"http -a " + addr, "http -a " + next}) {
		t.Errorf("starts %q", got)
	}
}

func TestNewProgramWhilePatRuns(t *testing.T) {
	o, _ := patOptions(t, "")
	first, second := o.Env("PATCC_PAT_BIN"), standIn(t, t.TempDir(), "pat")
	o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_BIN": ""})
	o.LookPath = func(string) (string, error) { return first, nil }
	s := startSvc(t, o)
	pid := startPat(t, s)
	if err := s.UpdateSettings(store.Settings{PatBin: second}); err != nil {
		t.Fatal(err)
	}
	if patPID(s) != pid || !proc.Alive(pid) || logged(s, "", "used at the next start of Pat") != 1 {
		dumpPat(t, s)
		t.Error("the running Pat was not left alone, or the log does not say so")
	}
	if err := s.PatStop(true); err != nil {
		t.Fatal(err)
	}
	startPat(t, s)
	if logged(s, "", "Pat started: "+second+" http") != 1 {
		dumpPat(t, s)
		t.Error("the new program was not used")
	}
}

func TestPatAddrChoice(t *testing.T) {
	usual := "http://localhost:" + "80" + "80"
	for _, c := range []struct{ env, setting, want string }{
		{"", "", usual},
		{"", "localhost:9", "http://localhost:9"},
		{":7", "localhost:9", "http://localhost:7"},
		{"ftp://x", "", "ftp://x"}, // shown as given; every request fails
	} {
		if got := patAddr(c.env, c.setting); got != c.want {
			t.Errorf("patAddr(%q, %q) = %q, want %q", c.env, c.setting, got, c.want)
		}
	}
}

func TestPatBinChoice(t *testing.T) {
	look := func(name string) (string, error) {
		if name != "pat" {
			return "", exec.ErrNotFound
		}
		return "/found/pat", nil
	}
	for _, c := range []struct{ env, setting, want string }{
		{"/env/pat", "/set/pat", "/env/pat"},
		{"", "/set/pat", "/set/pat"},
		{"", "", "/found/pat"},
	} {
		if got, _, err := patBin(c.env, c.setting, "", look); got != c.want || err != nil {
			t.Errorf("patBin(%q, %q) = %q, %v", c.env, c.setting, got, err)
		}
	}
}

// noPATH makes a folder of the test the whole PATH, so that no program of the
// machine can be found there, the real pat above all, and returns it.
func noPATH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	return dir
}

func TestPatBinOrder(t *testing.T) {
	for have := range 16 {
		dir := noPATH(t)
		var env, setting, inside, onPath string
		if have&1 != 0 {
			env = "/env/pat"
		}
		if have&2 != 0 {
			setting = "/set/pat"
		}
		if have&4 != 0 {
			inside = "/carried/pat"
		}
		if have&8 != 0 {
			onPath = standIn(t, dir, "pat")
		}
		want := cmp.Or(env, setting, inside, onPath)
		got, fromCarried, err := patBin(env, setting, inside, exec.LookPath)
		if got != want || fromCarried != (want != "" && want == inside) {
			t.Errorf("patBin(%q, %q, %q), on the PATH %q: %q, carried %v, want %q", env, setting, inside, onPath, got, fromCarried, want)
		}
		switch {
		case want != "" && err != nil:
			t.Errorf("sources %04b: %v", have, err)
		case want == "":
			wantCode(t, err, "invalid")
			if err == nil || !strings.Contains(err.Error(), "the program pat was not found") {
				t.Errorf("with no source: %v", err)
			}
		}
	}
}

// carryingPat carries the stand-in for pat as this version of Pat, with a
// component inside it that has a file of its own.
func carryingPat(t *testing.T, version string) carried.Set {
	t.Helper()
	m := carried.Manifest{
		Components: []carried.Component{{ID: "pat", Name: "Pat", Version: version}, {ID: "lib", Inside: "pat"}},
		Files:      []carried.File{{Path: exeName("pat/pat")}, {Path: "lib/data"}},
	}
	data := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(data, []byte("what Pat needs"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{m.Files[0].Path: standIn(t, t.TempDir(), "pat"), "lib/data": data}
	if err := carried.Pack(dir, m, files); err != nil {
		t.Fatal(err)
	}
	set, err := carried.Open(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// carriedPatOptions are the options of a service that carries the stand-in for
// pat and has no Pat program named. The PATH is a folder of the test, returned
// too, which is empty; the service looks for programs there as patcc does.
func carriedPatOptions(t *testing.T) (o Options, addr, path string) {
	t.Helper()
	o, addr = patOptions(t, "")
	o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_BIN": ""})
	o.Carried = carryingPat(t, "1.2.3")
	path = noPATH(t)
	o.LookPath = exec.LookPath
	return o, addr, path
}

// carriedPatFile is where the carried stand-in is once unpacked.
func carriedPatFile(o Options) string {
	return filepath.Join(o.StateDir, "carried", o.Carried.ID(), "pat", exeName("pat"))
}

func TestCarriedPatIsStarted(t *testing.T) {
	o, addr, path := carriedPatOptions(t)
	standIn(t, path, "pat") // the carried one goes before it
	s := startSvc(t, o)
	// A Hamlib folder is named, so nothing was unpacked at the start.
	if dir := s.CarriedDir(); dir != "" {
		t.Errorf("CarriedDir() before the start of Pat = %q", dir)
	}
	if v := s.Pat(); v.Carried || v.Version != "" {
		t.Errorf("before the start: %+v", v)
	}
	startPat(t, s)
	dir := filepath.Join(o.StateDir, "carried", o.Carried.ID())
	if got := patStarts(t); !slices.Equal(got, []string{"http -a " + addr}) {
		t.Errorf("starts %q", got)
	}
	if logged(s, "", "Pat started: "+carriedPatFile(o)+" http") != 1 {
		dumpPat(t, s)
		t.Error("the carried Pat was not started")
	}
	if want := "unpacked lib/data, " + exeName("pat/pat") + " into " + dir; logged(s, "", want) != 1 {
		t.Errorf("no %q in the log: %v", want, s.Log("", 0))
	}
	if got := s.CarriedDir(); got != dir {
		t.Errorf("CarriedDir() = %q, want %q", got, dir)
	}
	if v := s.Pat(); !v.Carried || v.Version != "1.2.3" {
		t.Errorf("view: carried %v, version %q", v.Carried, v.Version)
	}
	if got := asJSON(t, s.Pat()); !strings.Contains(got, `"version":"1.2.3","carried":true`) {
		t.Errorf("JSON = %s", got)
	}
	if err := s.PatStop(true); err != nil {
		t.Fatal(err)
	}
	if got := asJSON(t, s.Pat()); !strings.Contains(got, `"version":"","carried":false`) {
		t.Errorf("JSON once Pat is stopped = %s", got)
	}
}

func TestSettingGoesBeforeCarriedPat(t *testing.T) {
	o, _, _ := carriedPatOptions(t)
	named := standIn(t, t.TempDir(), "pat")
	if err := store.Save(o.ConfigDir, store.File{Settings: store.Settings{PatBin: named}}); err != nil {
		t.Fatal(err)
	}
	s := startSvc(t, o)
	startPat(t, s)
	if logged(s, "", "Pat started: "+named+" http") != 1 {
		dumpPat(t, s)
		t.Error("the Pat of the setting was not started")
	}
	if v := s.Pat(); v.Carried || v.Version != "" {
		t.Errorf("view: carried %v, version %q", v.Carried, v.Version)
	}
	if dir := s.CarriedDir(); dir != "" {
		t.Errorf("something was unpacked into %q", dir)
	}
}

func TestChangedCarriedPatIsPutBack(t *testing.T) {
	o, _, _ := carriedPatOptions(t)
	s := startSvc(t, o)
	startPat(t, s)
	if err := s.PatStop(true); err != nil {
		t.Fatal(err)
	}
	pat := carriedPatFile(o)
	dir := filepath.Dir(filepath.Dir(pat))
	for _, name := range []string{pat, filepath.Join(dir, "lib", "data")} {
		other := name + ".other"
		if err := os.WriteFile(other, []byte("not what patcc carries"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(other, name); err != nil {
			t.Fatal(err)
		}
	}
	startPat(t, s) // the stand-in that is carried, or it would not answer
	if got := patStarts(t); len(got) != 2 {
		t.Errorf("starts %q", got)
	}
	if want := "put back lib/data, " + exeName("pat/pat") + " in " + dir; logged(s, "", want) != 1 {
		dumpPat(t, s)
		t.Errorf("no %q in the log", want)
	}
	if v := s.Pat(); !v.Carried {
		t.Errorf("view: %+v", v)
	}
}

func TestUnpackFailureRefusesPat(t *testing.T) {
	o, _, path := carriedPatOptions(t)
	standIn(t, path, "pat") // there is no falling back to it
	root := filepath.Join(o.StateDir, "carried")
	if err := os.MkdirAll(o.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startSvc(t, o)
	err := s.PatStart()
	wantCode(t, err, "invalid")
	if err == nil || !strings.Contains(err.Error(), root) {
		t.Errorf("PatStart() = %v, which does not name %s", err, root)
	}
	if v := s.Pat(); v.Started || v.Carried || patPID(s) != 0 || len(patStarts(t)) != 0 {
		t.Errorf("a Pat was started: %+v, %q", v, patStarts(t))
	}
	s.Close()

	named := standIn(t, t.TempDir(), "pat")
	o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_BIN": named})
	s = startSvc(t, o)
	startPat(t, s)
	if logged(s, "", "Pat started: "+named+" http") != 1 {
		dumpPat(t, s)
		t.Error("the Pat of PATCC_PAT_BIN was not started")
	}
}

// olderSet is the folder of a set that another patcc unpacked, with the
// stand-in for pat in it.
func olderSet(t *testing.T, o Options) (dir, pat string) {
	t.Helper()
	dir = filepath.Join(o.StateDir, "carried", "000000000000")
	if err := os.MkdirAll(filepath.Join(dir, "pat"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, standIn(t, filepath.Join(dir, "pat"), "pat")
}

func TestLeftAlonePatKeepsItsSet(t *testing.T) {
	o, addr := patOptions(t, "")
	o.Carried = carryingPat(t, "2.0.0")
	dir, bin := olderSet(t, o)
	pid, exited := startByHand(t, bin, "http", "-a", addr)
	eventually(t, 5*time.Second, func() bool { return answers(addr) })
	writeRunFile(t, o.StateDir, runEntry{PID: pid, Program: bin})

	for start := range 2 {
		s := startSvc(t, o)
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("start %d: %v", start, err)
		}
		if got := runEntries(t, o.StateDir); len(got) != 1 || got[0].PID != pid || got[0].Program != bin {
			t.Errorf("start %d: run.json has %v", start, got)
		}
		data, err := os.ReadFile(filepath.Join(o.StateDir, eventlog.FileName))
		if err != nil {
			t.Fatal(err)
		}
		// The file keeps the lines of the starts before.
		if got := strings.Count(string(data), "patcc will not stop it"); got != start+1 {
			t.Errorf("after start %d the log names the Pat %d times", start, got)
		}
		s.Close()
		select {
		case <-exited:
			t.Fatal("the Pat of an earlier run was stopped")
		default:
		}
	}

	kill(t, pid)
	<-exited
	startSvc(t, o)
	if got := runEntries(t, o.StateDir); len(got) != 0 {
		t.Errorf("run.json still has %v", got)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the older set is still there: %v", err)
	}
}

func TestUnreadableRunFileKeepsOlderSets(t *testing.T) {
	o, _ := patOptions(t, "")
	o.Carried = carryingPat(t, "2.0.0")
	dir, _ := olderSet(t, o)
	runFile := filepath.Join(o.StateDir, runFileName)
	if err := os.WriteFile(runFile, []byte("[{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startSvc(t, o)
	if _, err := os.Stat(dir); err != nil {
		t.Error(err)
	}
	const left = "the carried programs of an older patcc are left, as the list of running programs cannot be read"
	if logged(s, "", left) != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
	// Nothing wrote the file again, and the check at the end reads it.
	if err := os.Remove(runFile); err != nil {
		t.Fatal(err)
	}
}
