package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/AC8L/patcc/internal/dirs"
	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/lockfile"
	"github.com/AC8L/patcc/internal/service"
)

// headerTimeout is how long a request's header may take. There is no limit on
// the answer: an action may have to stop a program, wait for Pat to return after
// a reload, and wait for another action before that.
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

// The files that the running patcc holds in its folders. The two folders may be
// one, so the names differ.
const (
	stateLockName  = "patcc.lock"
	configLockName = "patcc-config.lock"
)

// addressFileName is the file in the state folder that holds the address of the
// running patcc's page. One that a crash left over does no harm: whoever reads
// it asks whether a patcc answers there.
const addressFileName = "patcc.address"

// errWindowsAddrInUse is Windows' WSAEADDRINUSE, which syscall.EADDRINUSE does
// not match there.
const errWindowsAddrInUse = syscall.Errno(10048)

// lockFolder takes the lock on the file called name in the folder, which is
// patcc's state or config folder, as what says.
func lockFolder(what, folder, name string) (release func(), err error) {
	release, err = lockfile.Acquire(filepath.Join(folder, name))
	if errors.Is(err, lockfile.ErrLocked) {
		err = fmt.Errorf("patcc is already running with the %s folder %s", what, folder)
	}
	return release, err
}

// stopSignals are the signals that end patcc. A hangup that was ignored when
// patcc started, as under nohup, stays ignored.
func stopSignals(ignored func(os.Signal) bool) []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if runtime.GOOS != "windows" && !ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signals
}

// ordinaryEnd says whether err only tells that the page's listener or its server
// was closed, as at every stop.
func ordinaryEnd(err error) bool {
	return errors.Is(err, net.ErrClosed) || errors.Is(err, http.ErrServerClosed)
}

// startCommand is what to type to start this patcc again: the program, its
// arguments, and the PATCC_ variables it was started with, since those change
// what it does. For a shell on macOS and Linux it is one line that can be
// pasted. Windows has no such line for variables, so they are named after it.
func startCommand(goos, exe string, args, environment []string) string {
	var vars []string
	for _, v := range environment {
		if name, value, _ := strings.Cut(v, "="); strings.HasPrefix(name, "PATCC_") && value != "" {
			vars = append(vars, v)
		}
	}
	slices.Sort(vars)

	if goos == "windows" {
		words := []string{`"` + exe + `"`}
		for _, arg := range args {
			if arg == "" || strings.ContainsAny(arg, " \t") {
				arg = `"` + arg + `"`
			}
			words = append(words, arg)
		}
		line := strings.Join(words, " ")
		if len(vars) > 0 {
			line += " (with these variables set: " + strings.Join(vars, ", ") + ")"
		}
		return line
	}

	var words []string
	for _, v := range vars {
		name, value, _ := strings.Cut(v, "=")
		words = append(words, name+"="+install.ShellWord(value))
	}
	words = append(words, install.ShellWord(exe))
	for _, arg := range args {
		words = append(words, install.ShellWord(arg))
	}
	return strings.Join(words, " ")
}

// setVariables sets what --env gives, for a system that has no other place for
// a service's variables. Nothing is set unless every one is a PATCC_ variable.
func setVariables(variables []string) error {
	for _, v := range variables {
		if name, _, ok := strings.Cut(v, "="); !ok || !strings.HasPrefix(name, "PATCC_") {
			return fmt.Errorf("--env takes PATCC_NAME=VALUE, not %q", v)
		}
	}
	for _, v := range variables {
		name, value, _ := strings.Cut(v, "=")
		if err := os.Setenv(name, value); err != nil {
			return fmt.Errorf("--env %s: %w", name, err)
		}
	}
	return nil
}

// withoutWindow starts this patcc again without a console window, for a start at
// login on Windows, and ends. args are those of this one.
func (c *cmdline) withoutWindow(args []string) int {
	exe, err := ownFile()
	if err != nil {
		return c.end(err)
	}
	state, err := dirs.State(c.env.Getenv)
	if err != nil {
		return c.end(err)
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return c.end(err)
	}
	again := []string{"http"}
	for _, arg := range args {
		if name, _, _ := strings.Cut(arg, "="); name != "--no-window" {
			again = append(again, arg)
		}
	}
	output := filepath.Join(state, "output.log")
	if err := startWithoutWindow(exe, again, output); err != nil {
		return c.end(fmt.Errorf("patcc cannot start itself without a window: %w", err))
	}
	fmt.Fprintf(c.env.Stdout, "patcc was started without a window. What it prints is in %s\n", output)
	return exitDone
}

func runHTTP(env *Env, args []string) int { return serve(env, args, nil) }

// serve is "patcc http" with these arguments. served, unless it is nil, is
// called once the page is served, and must return at once.
func serve(env *Env, args []string, served func(addr net.Addr)) int {
	c := newCmdline(env, "http")
	c.flags.StringVarP(&c.addr, "addr", "a", "", "address of the page (default "+defaultAddr+")")
	withPat := c.flags.Bool("with-pat", false, "start Pat too")
	variables := c.flags.StringArray("env", nil, "set a PATCC_ variable, as NAME=VALUE")
	noWindow := c.flags.Bool("no-window", false, "Windows: run without a console window")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	if *noWindow && goos != "windows" {
		return c.usage("--no-window is for Windows")
	}
	// Before anything reads a variable: these count as the terminal's own do.
	if err := setVariables(*variables); err != nil {
		return c.usage("%v", err)
	}
	addr := address(c.addr, env.Getenv)
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return c.usage("the address %q is not HOST:PORT", addr)
	}
	// Before any lock: the patcc that this one starts takes them.
	if *noWindow {
		return c.withoutWindow(args)
	}

	set, err := env.Carried()
	if err != nil {
		return c.end(err)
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
	// first one's rigctld for left over and stop it, and one on this config
	// folder would overwrite its radios. The locks are given up last, when the
	// service is closed.
	releaseState, err := lockFolder("state", state, stateLockName)
	if err != nil {
		return c.end(err)
	}
	defer releaseState()
	releaseConfig, err := lockFolder("config", config, configLockName)
	if err != nil {
		return c.end(err)
	}
	defer releaseConfig()
	exe, err := ownFile()
	image, inside, _ := ownAppImage()
	if err != nil {
		// Of an AppImage that is gone, where it was: patcc's own name may be a
		// path in the mount.
		exe = cmp.Or(image.File, os.Args[0])
	}
	// Not the words as typed: what --env gave is among the variables.
	words := install.Params{Addr: c.addr, WithPat: *withPat}.Arguments()
	if inside && !image.Mounted { // it would not start here without
		words = append([]string{"--appimage-extract-and-run"}, words...)
	}
	again := startCommand(runtime.GOOS, exe, words, environ())
	svc, err := service.New(service.Options{
		ConfigDir:    config,
		StateDir:     state,
		ListenAddr:   addr,
		Env:          env.Getenv,
		LogOut:       env.Stdout,
		WithPat:      *withPat,
		Carried:      set,
		StartCommand: again,
		Startup:      func() install.Running { return running(addr, *withPat) },
	})
	if err != nil {
		return c.end(err)
	}
	// The address comes before the start: a patcc whose address is taken ends
	// here, before it has run anything.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		svc.Close()
		if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, errWindowsAddrInUse) {
			err = fmt.Errorf("patcc is already running at %s, or another program uses that address\n(%w)", addr, err)
		}
		return c.end(err)
	}

	// Written and removed while the state folder is locked, so it is always this
	// patcc's own. Without the file patcc serves all the same.
	addressFile := filepath.Join(state, addressFileName)
	if err := os.WriteFile(addressFile, []byte(listener.Addr().String()+"\n"), 0o600); err != nil {
		fmt.Fprintf(env.Stderr, "patcc cannot note the address of its page: %v\n", err)
	}
	defer os.Remove(addressFile)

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
	server := &http.Server{Handler: httpapi.New(svc, VersionText(Version, Build)), ReadHeaderTimeout: headerTimeout}
	ended := make(chan error, 1)
	// Starting may take long, and a signal is acted on meanwhile: Close cuts
	// the start short.
	started := make(chan struct{})
	go func() {
		defer close(started)
		svc.Start(context.Background())
	}()

	code := exitDone
	stopped := false
	select {
	case <-stop:
		stopped = true
	case <-started:
		go func() { ended <- server.Serve(listener) }()
		fmt.Fprintf(env.Stdout, "patcc serves its page at http://%s/\n", listener.Addr())
		if served != nil {
			served(listener.Addr())
		}
		select {
		case <-stop:
			stopped = true
		case <-svc.StopRequested(): // "Stop patcc" on the page, or "patcc stop"
			stopped = true
		case err := <-ended:
			if !ordinaryEnd(err) {
				code = c.end(fmt.Errorf("the page cannot be served: %w", err))
			}
		}
	}
	listener.Close() // the server does not know of it if it never served
	if stopped {
		fmt.Fprintln(env.Stderr, "patcc is stopping its programs; this can take up to half a minute")
	}

	// No new requests, while the service stops its programs.
	ctx, cancel := context.WithCancel(context.Background())
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		if err := server.Shutdown(ctx); err != nil && !errors.Is(err, context.Canceled) && !ordinaryEnd(err) {
			fmt.Fprintln(env.Stderr, err)
		}
	}()
	svc.Close()
	<-started // Close need not have waited for a start that had yet to begin
	select {  // let a request under way have its answer
	case <-answered:
	case <-time.After(time.Second):
	}
	cancel()
	server.Close()
	return code
}

// runStop asks the running service to stop, and says how to start it again.
func runStop(env *Env, args []string) int {
	c := askingCmdline(env, "stop")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	data, err := c.confirmed(cl, http.MethodPost, "/api/stop", "Stop patcc?", nil)
	var answer struct{ Start string }
	return c.show(cl, data, err, &answer, func() {
		fmt.Fprintf(env.Stdout, "patcc is stopping. To start it again:\n  %s\n", answer.Start)
	})
}
