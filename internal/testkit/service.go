package testkit

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/modem"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testport"
)

// NoPat is an address for Pat where nothing answers.
const NoPat = "http://127.0.0.1:1"

// NewPat serves a pretend Pat with this config until the test ends, and returns
// it with its address.
func NewPat(t testing.TB, config string) (*fakepat.Server, string) {
	t.Helper()
	pat := fakepat.New(config)
	server := httptest.NewServer(pat.Handler())
	t.Cleanup(server.Close)
	return pat, server.URL
}

// FreePort returns a free TCP port of 127.0.0.1 with room for a few more after
// it, which nothing else gets while the test runs.
func FreePort(t testing.TB) int {
	t.Helper()
	return testport.Block(t)
}

// Options are the options of a Service that keeps its files in folders of the
// test, uses the Hamlib in hamlibDir and the Pat at patAddr, and finds no
// program on the PATH. Its Env holds what a run of patcc needs for the same.
func Options(t testing.TB, hamlibDir, patAddr string) service.Options {
	t.Helper()
	config := filepath.Join(t.TempDir(), "config")
	state := filepath.Join(t.TempDir(), "state")
	env := map[string]string{
		"PATCC_PAT_ADDR":   patAddr,
		"PATCC_CONFIG_DIR": config,
		"PATCC_STATE_DIR":  state,
		"PATCC_HAMLIB_DIR": hamlibDir,
		"PATCC_FIRST_PORT": strconv.Itoa(FreePort(t)),
	}
	// Never the default addresses of the modems: something may listen there.
	modems := FreePort(t)
	env["PATCC_XARA_HF_ADDR"] = "127.0.0.1:" + strconv.Itoa(modems)
	env["PATCC_XARA_FM_ADDR"] = "127.0.0.1:" + strconv.Itoa(modems+2)
	env["PATCC_FIRST_MODEM_PORT"] = strconv.Itoa(FreePort(t))
	if patAddr == "" { // never the default address
		env["PATCC_PAT_ADDR"] = NoPat
	}
	return service.Options{
		ConfigDir: config,
		StateDir:  state,
		Env:       func(name string) string { return env[name] },
		LookPath:  func(string) (string, error) { return "", exec.ErrNotFound },
		Timings: service.Timings{
			PortPoll:     50 * time.Millisecond,
			FreqPoll:     50 * time.Millisecond,
			StopGrace:    3 * time.Second,
			BackoffMin:   100 * time.Millisecond,
			BackoffMax:   400 * time.Millisecond,
			RigTimeout:   500 * time.Millisecond,
			PatPoll:      50 * time.Millisecond,
			PatStopGrace: time.Second,
			ReloadPoll:   10 * time.Millisecond,
			ReloadWait:   10 * time.Second,
			RigctldWait:  5 * time.Second,
			ModemPatWait: 2 * time.Second,
			ModemRigWait: 2 * time.Second,
			ModemReady:   10 * time.Second,
			Modem: modem.Timings{
				Retry:       20 * time.Millisecond,
				Grace:       500 * time.Millisecond,
				IdleRelease: 30 * time.Second,
				StopGrace:   3 * time.Second,
				ListenRetry: 50 * time.Millisecond,
			},
		},
	}
}

// unsafeOptions says why a Service with these options could reach a program or
// a Pat of the machine the test runs on, or listen where a VARA of it does, or
// "".
func unsafeOptions(o service.Options) string {
	switch {
	case o.LookPath == nil:
		return "no LookPath: the Service would run the programs on the PATH"
	case o.Env == nil || o.Env("PATCC_PAT_ADDR") == "":
		return "no PATCC_PAT_ADDR in Env: the Service would talk to the Pat at the default address"
	}
	// Without a variable the address is that of the stored setting. A file that
	// cannot be read makes no Service.
	file, _ := store.Load(o.ConfigDir)
	for variable, setting := range map[string]string{
		"PATCC_XARA_HF_ADDR": file.Settings.XaraHFAddr, "PATCC_XARA_FM_ADDR": file.Settings.XaraFMAddr,
	} {
		addr := cmp.Or(o.Env(variable), setting)
		if addr == "" {
			return "no " + variable + " in Env, and no setting: with a binding the Service would listen at the default address"
		}
		if _, port, err := net.SplitHostPort(addr); err == nil && (port == "8400" || port == "8500") {
			return variable + " or its setting is " + addr + ": a VARA of this machine may listen there"
		}
	}
	return ""
}

// Start makes a Service, starts it and closes it when the test ends, after
// which no child of it may be recorded as running. Options that could reach a
// real program or Pat fail the test.
func Start(t testing.TB, o service.Options) *service.Service {
	t.Helper()
	if why := unsafeOptions(o); why != "" {
		t.Fatal(why)
	}
	s, err := service.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		data, err := os.ReadFile(filepath.Join(o.StateDir, "run.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
		}
		if left := strings.TrimSpace(string(data)); left != "" && left != "[]" && left != "null" {
			t.Errorf("still recorded as running after Close: %s", left)
		}
	})
	s.Start(context.Background())
	return s
}
