package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/AC8L/patcc/internal/dirs"
	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/lockfile"
	"github.com/AC8L/patcc/internal/service"
)

// headerTimeout is how long a request's header may take. There is no limit on
// the answer: an action may take half a minute.
const headerTimeout = 10 * time.Second

// openWarning is what to say at start when the page can be reached from other
// machines, or "".
func openWarning(addr net.Addr) string {
	if tcp, ok := addr.(*net.TCPAddr); ok && tcp.IP.IsLoopback() {
		return ""
	}
	return "Warning: the page is open to the network. It has no password, and anyone " +
		"who can reach it can start programs and key radios."
}

// lockName is the file in the state folder that the running patcc holds.
const lockName = "patcc.lock"

// stopSignals are the signals that end patcc. A hangup that was ignored when
// patcc started, as under nohup, stays ignored.
func stopSignals(ignored func(os.Signal) bool) []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if runtime.GOOS != "windows" && !ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signals
}

func runHTTP(env *Env, args []string) int {
	c := newCmdline(env, "http")
	c.flags.StringVarP(&c.addr, "addr", "a", "", "address of the page (default "+defaultAddr+")")
	withPat := c.flags.Bool("with-pat", false, "start Pat too")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	addr := address(c.addr, env.Getenv)
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return c.usage("the address %q is not HOST:PORT", addr)
	}

	config, err := dirs.Config(env.Getenv)
	if err != nil {
		return c.end(err)
	}
	state, err := dirs.State(env.Getenv)
	if err != nil {
		return c.end(err)
	}
	// Before anything else: a second patcc on this state folder would take the
	// first one's rigctld for left over, and stop it. The lock is given up last,
	// when the service is closed.
	release, err := lockfile.Acquire(filepath.Join(state, lockName))
	switch {
	case errors.Is(err, lockfile.ErrLocked):
		return c.end(fmt.Errorf("patcc is already running with the state folder %s", state))
	case err != nil:
		return c.end(err)
	}
	defer release()
	svc, err := service.New(service.Options{
		ConfigDir:  config,
		StateDir:   state,
		ListenAddr: addr,
		Env:        env.Getenv,
		LogOut:     env.Stdout,
		WithPat:    *withPat,
	})
	if err != nil {
		return c.end(err)
	}
	// The address comes before the start: a patcc whose address is taken ends
	// here, before it has run anything.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		svc.Close()
		return c.end(fmt.Errorf("patcc is already running at %s, or another program uses that address\n(%w)", addr, err))
	}

	// Every rigctld, and Pat, has a process group of its own: a Ctrl-C in the
	// terminal reaches patcc alone, which must stop them. The channel stays
	// registered to the end, so that further signals do nothing.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, stopSignals(signal.Ignored)...)
	defer signal.Stop(stop)
	// When what reads patcc's output is gone, a write must fail and not end it.
	broken := make(chan os.Signal, 1)
	signal.Notify(broken, syscall.SIGPIPE)
	defer signal.Stop(broken)

	if warning := openWarning(listener.Addr()); warning != "" {
		fmt.Fprintln(env.Stderr, warning)
	}
	svc.Start(context.Background())
	server := &http.Server{Handler: httpapi.New(svc, Version), ReadHeaderTimeout: headerTimeout}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	fmt.Fprintf(env.Stdout, "patcc serves its page at http://%s/\n", listener.Addr())

	code := exitDone
	select {
	case <-stop:
		fmt.Fprintln(env.Stderr, "patcc is stopping its programs; this can take up to half a minute")
	case err := <-served:
		code = c.end(fmt.Errorf("the page cannot be served: %w", err))
	}

	// No new requests, while the service stops its programs.
	ctx, cancel := context.WithCancel(context.Background())
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		if err := server.Shutdown(ctx); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(env.Stderr, err)
		}
	}()
	svc.Close()
	select { // let a request under way have its answer
	case <-answered:
	case <-time.After(time.Second):
	}
	cancel()
	server.Close()
	return code
}
