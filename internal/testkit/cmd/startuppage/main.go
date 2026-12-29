// Command startuppage serves patcc's page over a pretend system, to look at the
// part about starting patcc with the computer in every state:
//
//	startuppage [-page HOST:PORT] [-system linux|darwin|windows] [-refuse-linger] [-differs] [-temp]
//
// Nothing of the real system is read or changed: a stand-in answers patcc's
// commands, and the home folder is a temporary one. There is no Pat and no
// Hamlib. The commands that the page shows are not for a terminal here. A line
// on the standard input does what they would: off, login or boot. On Linux the
// line unreadable makes the reading of the level fail, until the line readable.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/AC8L/patcc/internal/fakesystem"
	"github.com/AC8L/patcc/internal/httpapi"
	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/service"
)

type options struct {
	page         string
	system       string // named as in runtime.GOOS
	refuseLinger bool   // for the user; an administrator still can
	differs      bool   // another patcc is set up at first
	temp         bool   // the program is in a temporary folder
}

// runner is the pretend system, which cannot be asked for the level while
// unreadable is set.
type runner struct {
	*fakesystem.System
	unreadable atomic.Bool
}

func (r *runner) Run(name string, args ...string) (string, error) {
	if r.unreadable.Load() && name == "systemctl" && slices.Contains(args, "is-enabled") {
		return "Failed to connect to bus: No medium found", errors.New("exit status 1")
	}
	return r.System.Run(name, args...)
}

// trial is a patcc on a pretend system.
type trial struct {
	svc     *service.Service
	runner  *runner
	machine install.Machine // as the operator has it
	params  install.Params  // of the patcc that runs
}

// newTrial keeps all its files in the folder home. The log goes to out too.
func newTrial(o options, home string, out io.Writer) (*trial, error) {
	exe := "/opt/ham/patcc"
	switch o.system {
	case "linux", "darwin":
	case "windows":
		exe = `C:\Program Files\patcc\patcc.exe`
	default:
		return nil, fmt.Errorf("-system is linux, darwin or windows, not %q", o.system)
	}
	system := fakesystem.New(o.system)
	if o.refuseLinger {
		// Only what patcc runs for the page has this option.
		system.Fail("loginctl --no-ask-password", "Could not enable linger: Access denied")
	}
	r := &runner{System: system}
	t := &trial{
		runner: r,
		machine: install.Machine{GOOS: o.system, Home: home, User: install.User{Name: "ham", ID: "1000"},
			Runner: r, Entries: system},
		params: install.Params{Exe: exe, Addr: o.page, Path: "/usr/bin:/bin"},
	}
	if o.differs {
		other := t.params
		other.Addr = "127.0.0.1:18093"
		other.Env = []string{"PATCC_CONFIG_DIR=/srv/patcc"}
		if _, err := t.machine.Arm(other, install.Login); err != nil {
			return nil, err
		}
	}
	var refusal error
	if o.temp {
		t.params.Exe = filepath.Join(home, "go-build", "patcc")
		// In the words of the real one.
		refusal = fmt.Errorf("%s is in a temporary folder or in Go's build cache, as with \"go run\".\n"+
			"Put patcc in a lasting folder and start it from there.", t.params.Exe)
	}

	// Each names something that is not there, so that nothing of this machine is
	// used in its place.
	env := map[string]string{
		"PATCC_PAT_ADDR":         "http://127.0.0.1:1",
		"PATCC_PAT_BIN":          filepath.Join(home, "no-pat"),
		"PATCC_HAMLIB_DIR":       filepath.Join(home, "no-hamlib"),
		"PATCC_XARA_BIN":         filepath.Join(home, "no-xara"),
		"PATCC_XARA_HF_ADDR":     "127.0.0.1:18100",
		"PATCC_XARA_FM_ADDR":     "127.0.0.1:18102",
		"PATCC_FIRST_MODEM_PORT": "18110",
	}
	var err error
	t.svc, err = service.New(service.Options{
		ConfigDir:  filepath.Join(home, "config"),
		StateDir:   filepath.Join(home, "state"),
		ListenAddr: o.page,
		Env:        func(name string) string { return env[name] },
		LookPath:   func(string) (string, error) { return "", exec.ErrNotFound },
		LogOut:     out,
		Startup: func() install.Running {
			return install.Running{Machine: t.machine, Params: t.params, Refusal: refusal}
		},
	})
	return t, err
}

func (t *trial) handler() http.Handler { return httpapi.New(t.svc, "trial") }

// line does what the command for this level would, and says what was done.
func (t *trial) line(text string) []string {
	m, to := t.machine, install.Level(strings.TrimSpace(text))
	var done []string
	var err error
	switch to {
	case "":
		return nil
	case install.Off:
		done, err = m.Disarm()
	case install.Login:
		m.EndLinger = m.GOOS == "linux" // as --boot=false
		done, err = m.Arm(t.params, to)
	case install.Boot:
		if refusal := m.BootRefusal(); refusal != "" {
			return []string{refusal}
		}
		m.Admin = true // as under sudo
		done, err = m.Arm(t.params, to)
	case "unreadable", "readable":
		if m.GOOS != "linux" {
			return []string{"only on Linux"}
		}
		t.runner.unreadable.Store(to == "unreadable")
		return []string{fmt.Sprintf("the level is %s now", to)}
	default:
		return []string{fmt.Sprintf("a line is off, login, boot, unreadable or readable, not %q", to)}
	}
	if err != nil {
		done = append(done, "failed: "+err.Error())
	}
	return done
}

// withHome runs do with a temporary folder and removes it.
func withHome(do func(home string) error) error {
	home, err := os.MkdirTemp("", "startuppage")
	if err != nil {
		return err
	}
	return errors.Join(do(home), os.RemoveAll(home))
}

// serve serves the page until ctx ends or "Stop patcc" is chosen on it.
func serve(ctx context.Context, o options, home string) error {
	t, err := newTrial(o, home, os.Stdout)
	if err != nil {
		return err
	}
	defer t.svc.Close()
	l, err := net.Listen("tcp", o.page)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: t.handler()}
	defer server.Close()
	t.svc.Start(ctx)
	served := make(chan error, 1)
	go func() { served <- server.Serve(l) }()
	fmt.Printf("a page over a pretend %s: http://%s/\n", o.system, l.Addr())

	go func() { // it ends with the program
		for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
			for _, done := range t.line(lines.Text()) {
				fmt.Println(done)
			}
		}
	}()
	select {
	case <-ctx.Done():
	case <-t.svc.StopRequested():
	case err = <-served:
	}
	return err
}

func main() {
	var o options
	flag.StringVar(&o.page, "page", "127.0.0.1:18092", "address of the page")
	flag.StringVar(&o.system, "system", "linux", "the pretend system: linux, darwin or windows")
	flag.BoolVar(&o.refuseLinger, "refuse-linger", false, "Linux: lingering takes an administrator")
	flag.BoolVar(&o.differs, "differs", false, "another patcc is set up at first")
	flag.BoolVar(&o.temp, "temp", false, "patcc's program is in a temporary folder")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := withHome(func(home string) error { return serve(ctx, o, home) }); err != nil {
		log.Fatal(err)
	}
}
