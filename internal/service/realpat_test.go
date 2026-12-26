package service

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/netport"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/proc"
)

// realPat is a real Pat that a test has started, with every file in a folder of
// the test.
type realPat struct {
	child      *proc.Proc
	client     patapi.Client
	configFile string
}

// startRealPat runs "pat http" from bin until the test ends. Without radios,
// listeners and reports of its version it contacts nothing by itself.
func startRealPat(t *testing.T, bin string) *realPat {
	t.Helper()
	port := freePort(t)
	const live = 8000 + 80 // Pat's default, where the operator's own may be
	if port == live {
		t.Fatal("the free port is the one a real Pat uses")
	}
	dir := t.TempDir()
	in := func(name string) string { return filepath.Join(dir, name) }
	p := &realPat{client: patapi.Client{Base: "http://" + address(port)}, configFile: in("config.json")}
	config := `{"mycall":"N0CALL","secure_login_password":"hunter2","locator":"JO59jw","http_addr":"` + address(port) +
		`","listen":[],"hamlib_rigs":{},"version_reporting_disabled":true}`
	if err := os.WriteFile(p.configFile, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	// A PAT_ variable would override the config, and an XDG_ one the folders.
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "PAT_") && !strings.HasPrefix(v, "XDG_") {
			env = append(env, v)
		}
	}
	env = append(env, "XDG_CONFIG_HOME="+in("xdg-config"), "XDG_DATA_HOME="+in("xdg-data"), "XDG_STATE_HOME="+in("xdg-state"))
	child, err := proc.Start(proc.Spec{Path: bin, Env: env, Dir: dir, Args: []string{
		"--config", p.configFile, "--mbox", in("mbox"), "--forms", in("forms"),
		"--log", in("pat.log"), "--event-log", in("events.log"),
		"http", "-a", address(port),
	}}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	p.child = child
	t.Cleanup(func() {
		child.Interrupt()
		if !exited(child, 15*time.Second) {
			child.Stop(0)
			t.Error("Pat did not end when interrupted and was killed")
		}
		if !exited(child, 5*time.Second) || !netport.Free(port) {
			t.Errorf("Pat, process %d, is not gone", child.PID())
		}
		if t.Failed() {
			t.Log("Pat printed:\n" + strings.Join(child.Output(), "\n"))
		}
	})
	p.waitStarts(t, 1)
	// Pat makes its folders at the start: here, and so not the operator's.
	for _, folder := range []string{"xdg-config", "xdg-data", "xdg-state"} {
		if _, err := os.Stat(in(folder)); err != nil {
			t.Fatalf("Pat does not use the folders of the test: %v", err)
		}
	}
	return p
}

// freePort returns a TCP port that the system chose.
func freePort(t *testing.T) int {
	t.Helper()
	l := hold(t, 0)
	defer l.Close()
	_, port, _ := strings.Cut(l.Addr().String(), ":")
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// waitStarts waits until Pat has started its page n times, the first start and
// each reload, and answers. While it reloads it does not answer.
func (p *realPat) waitStarts(t *testing.T, n int) {
	t.Helper()
	began := time.Now()
	eventually(t, 30*time.Second, func() bool {
		starts := strings.Count(strings.Join(p.child.Output(), "\n"), "Starting HTTP service")
		if starts > n {
			t.Fatalf("Pat has started %d times, want %d", starts, n)
		}
		if starts < n {
			return false
		}
		_, err := p.client.Status(context.Background())
		return err == nil
	})
	t.Logf("start %d of Pat: it answers after %v", n, time.Since(began).Round(time.Millisecond))
}

func (p *realPat) config(t *testing.T) patapi.Config {
	t.Helper()
	config, err := p.client.Config(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return config
}

// stored is the config as Pat has written it to its file.
func (p *realPat) stored(t *testing.T) patapi.Config {
	t.Helper()
	data, err := os.ReadFile(p.configFile)
	if err != nil {
		t.Fatal(err)
	}
	var config patapi.Config
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	return config
}

// TestRealPat runs the service against the Pat program that PATCC_TEST_PAT_BIN
// names. It never looks for one on the PATH.
func TestRealPat(t *testing.T) {
	bin := os.Getenv("PATCC_TEST_PAT_BIN")
	if bin == "" {
		t.Skip("PATCC_TEST_PAT_BIN does not name a pat program")
	}
	p := startRealPat(t, bin)
	before := p.config(t)

	hamlib, _ := stubHamlib(t, "ok")
	o := testOptions(t, hamlib)
	o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_ADDR": p.client.Base})
	o.Timings.ReloadPoll = DefaultTimings().ReloadPoll // Pat needs a moment to close its page
	s := startSvc(t, o)
	t.Cleanup(func() {
		if t.Failed() {
			dumpPat(t, s)
		}
	})
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })

	// check compares Pat's file with what it should hold: this rig, chosen for
	// VARA HF, or none if name is "", the second radio's rig, and otherwise what
	// was there before.
	var second RadioView
	check := func(name, addr string) {
		t.Helper()
		config := p.stored(t)
		rigs := map[string]any{"Second": map[string]any{"network": "tcp", "address": second.Address, "VFO": ""}}
		chosen := ""
		if name != "" {
			rigs[name] = map[string]any{"network": "tcp", "address": addr, "VFO": ""}
			chosen = name
		}
		if got, want := asJSON(t, config["hamlib_rigs"]), asJSON(t, rigs); got != want {
			t.Errorf("rigs %s, want %s", got, want)
		}
		if got := config["varahf"].(map[string]any)["rig"]; got != chosen {
			t.Errorf("rig of VARA HF %q, want %q", got, chosen)
		}
		if config["mycall"] != "N0CALL" || config["secure_login_password"] != "hunter2" {
			t.Errorf("call sign %v, password %v", config["mycall"], config["secure_login_password"])
		}
		now, was := maps.Clone(p.config(t)), maps.Clone(before)
		for _, key := range []string{"hamlib_rigs", "varahf"} {
			delete(now, key)
			delete(was, key)
		}
		if got, want := asJSON(t, now), asJSON(t, was); got != want {
			t.Errorf("the rest of the config changed from\n%s\nto\n%s", want, got)
		}
	}

	if _, err := s.AddRadio(dummy("QMX+")); err != nil {
		t.Fatal(err)
	}
	// Directly after the first, which has Pat reload.
	if _, err := s.AddRadio(dummy("Second")); err != nil {
		t.Fatal(err)
	}
	v := waitPat(t, s, "QMX+", "in_pat")
	second = waitPat(t, s, "Second", "in_pat")
	p.waitStarts(t, 3)
	// The operator chooses the rig in Pat.
	config := p.config(t)
	config["varahf"].(map[string]any)["rig"] = "QMX+"
	if err := p.client.PutConfig(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	check("QMX+", v.Address)

	if _, err := s.EditRadio("QMX+", dummy("QMX"), false); err != nil {
		t.Fatal(err)
	}
	waitPat(t, s, "QMX", "in_pat")
	p.waitStarts(t, 4)
	check("QMX", v.Address)

	moved, err := s.Move("QMX", testPort(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Address == v.Address {
		t.Errorf("still at %s", v.Address)
	}
	waitPat(t, s, "QMX", "in_pat")
	p.waitStarts(t, 5)
	check("QMX", moved.Address)

	if err := s.RemoveRadio("QMX", true); err != nil {
		t.Fatal(err)
	}
	p.waitStarts(t, 6)
	check("", "")
	if pat := s.Pat(); pat.NeedsApply || pat.Started {
		t.Errorf("Pat at the end: %+v", pat)
	}
}
