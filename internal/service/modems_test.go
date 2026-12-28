package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/modem"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
	"github.com/AC8L/patcc/internal/xara"
)

// patience is how long a test waits for what must happen.
const patience = 15 * time.Second

// station is a service with radios, bindings, a pretend Pat and a stand-in xara.
// A test changes what is there before start.
type station struct {
	t      *testing.T
	o      service.Options
	env    map[string]string // goes before what o.Env had
	file   store.File
	config map[string]any // Pat's
	xara   testkit.Xara
	hamlib testkit.Hamlib
	hf, fm string // where patcc listens

	s      *service.Service
	pat    *fakepat.Server
	patURL string
}

// newStation has the radio "Test", bound for VARA HF, which is the rig of Pat's
// VARA HF.
func newStation(t *testing.T, opts testkit.XaraOptions) *station {
	t.Helper()
	if _, has := xara.AudioSystem(runtime.GOOS); !has {
		t.Skip("XARA has no sound system here")
	}
	st := &station{t: t, env: map[string]string{}, hamlib: testkit.NewHamlib(t, testkit.RigOK), xara: testkit.NewXara(t, opts)}
	st.o = testkit.Options(t, st.hamlib.Dir, "")
	st.o.Hostname = "shack"
	before := st.o.Env
	st.o.Env = func(name string) string {
		if value, ok := st.env[name]; ok {
			return value
		}
		return before(name)
	}
	st.hf, st.fm = before("PATCC_XARA_HF_ADDR"), before("PATCC_XARA_FM_ADDR")
	st.file.Settings.XaraBin = st.xara.Path
	st.config = map[string]any{
		"mycall":      "N0CALL",
		"hamlib_rigs": map[string]any{},
		"varahf":      map[string]any{"addr": st.hf, "rig": "Test", "bandwidth": 2300},
		"varafm":      map[string]any{"addr": st.fm, "rig": ""},
	}
	st.radio("Test")
	st.bind("varahf", "Test")
	return st
}

// radio adds a Dummy radio that is a rig in Pat.
func (st *station) radio(name string) {
	st.t.Helper()
	r := radioOf(st.t, name, 1)
	r.InPat = true
	st.file.Radios = append(st.file.Radios, r)
	st.config["hamlib_rigs"].(map[string]any)[name] = map[string]any{
		"network": "tcp", "address": fmt.Sprintf("127.0.0.1:%d", r.TCPPort), "VFO": "",
	}
}

func (st *station) bind(mode, radio string) {
	b := store.Binding{Modem: "xara", Mode: mode, Radio: radio, Capture: qmxIn, Playback: usbOut}
	if mode == "varafm" {
		b.FMWidth = "wide"
	}
	st.file.Bindings = append(st.file.Bindings, b)
}

func (st *station) section(name string) map[string]any { return st.config[name].(map[string]any) }

// useSettings has the addresses of the listeners in the settings, and not in the
// variables that go before them.
func (st *station) useSettings() {
	st.env["PATCC_XARA_HF_ADDR"], st.env["PATCC_XARA_FM_ADDR"] = "", ""
	st.file.Settings.XaraHFAddr, st.file.Settings.XaraFMAddr = st.hf, st.fm
}

// prepare serves Pat and writes the stored file.
func (st *station) prepare() {
	st.t.Helper()
	data, err := json.Marshal(st.config)
	if err != nil {
		st.t.Fatal(err)
	}
	st.pat, st.patURL = testkit.NewPat(st.t, string(data))
	if _, set := st.env["PATCC_PAT_ADDR"]; !set {
		st.env["PATCC_PAT_ADDR"] = st.patURL
	}
	saveStore(st.t, st.o, st.file)
}

// start starts the service and waits until its radios are ready.
func (st *station) start() {
	st.t.Helper()
	st.prepare()
	st.s = testkit.Start(st.t, st.o)
	st.ready()
}

func (st *station) ready() {
	st.t.Helper()
	for _, r := range st.file.Radios {
		if r.On {
			waitFor(st.t, st.s, r.Name, "ready")
		}
	}
}

// accepts says whether something takes a connection there. It makes one.
func accepts(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (st *station) until(what string, ok func() bool) {
	st.t.Helper()
	for end := time.Now().Add(patience); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			st.t.Fatalf("not %s in time\nbindings %+v\nlog:\n%s", what, st.s.Bindings(), strings.Join(lines(st.t, st.o, ""), "\n"))
		}
	}
}

func (st *station) view(mode, radio string) service.BindingView {
	st.t.Helper()
	v, err := st.s.BindingDetails("xara", mode, radio)
	if err != nil {
		st.t.Fatal(err)
	}
	return v
}

func (st *station) untilState(mode, radio, state string) service.BindingView {
	st.t.Helper()
	st.until(radio+" "+state, func() bool { return st.view(mode, radio).State == state })
	return st.view(mode, radio)
}

// dial connects as Pat does. A modem may turn a client away until it has seen
// the end of the one before, so this tries again.
func (st *station) dial(mode string) *fakepat.VaraClient {
	st.t.Helper()
	addr := st.hf
	if mode == "varafm" {
		addr = st.fm
	}
	for end := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
		c, err := fakepat.DialVara(addr, mode, "N0CALL", patience)
		if err == nil {
			st.t.Cleanup(c.Close)
			return c
		}
		if time.Now().After(end) {
			st.t.Fatalf("%s: %v\nbindings %+v\nlog:\n%s", mode, err, st.s.Bindings(), strings.Join(lines(st.t, st.o, ""), "\n"))
		}
	}
}

// refused connects once and must be turned away.
func (st *station) refused(mode string) {
	st.t.Helper()
	addr := st.hf
	if mode == "varafm" {
		addr = st.fm
	}
	var c *fakepat.VaraClient
	var err error
	st.until("listening", func() bool { // it does so a moment after the start
		c, err = fakepat.DialVara(addr, mode, "N0CALL", patience)
		return !errors.Is(err, syscall.ECONNREFUSED)
	})
	if err == nil {
		c.Close()
		st.t.Fatalf("a connect for %s was served", mode)
	}
	if !strings.Contains(err.Error(), "closed the connection") {
		st.t.Fatalf("a connect for %s: %v, want it closed", mode, err)
	}
}

// edit changes Pat's config as its Configure page does.
func (st *station) edit(change func(patapi.Config)) {
	st.t.Helper()
	c := patapi.Client{Base: st.patURL}
	config, err := c.Config(context.Background())
	if err != nil {
		st.t.Fatal(err)
	}
	change(config)
	if err := c.PutConfig(context.Background(), config); err != nil {
		st.t.Fatal(err)
	}
}

func (st *station) port(radio string) int {
	st.t.Helper()
	return view(st.t, st.s, radio).TCPPort
}

// option is the value after an option in the arguments of a run.
func option(args []string, name string) string {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

// unkeyed is how often a rigctld was told to stop transmitting.
func (st *station) unkeyed() (n int) {
	st.t.Helper()
	for _, command := range st.hamlib.Commands(st.t) {
		if command == "T 0" {
			n++
		}
	}
	return n
}

func (st *station) logged(fragment string) int { return len(lines(st.t, st.o, fragment)) }

func closed(t *testing.T, c *fakepat.VaraClient) {
	t.Helper()
	select {
	case <-c.Closed():
	case <-time.After(patience):
		t.Fatal("Pat's connection was not closed")
	}
}

func open(t *testing.T, c *fakepat.VaraClient, d time.Duration) {
	t.Helper()
	select {
	case <-c.Closed():
		t.Fatal("Pat's connection was closed")
	case <-time.After(d):
	}
}

func TestConnectStartsXara(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	before := len(st.xara.Runs(t))
	st.dial("varahf")

	runs := st.xara.Runs(t)
	if len(runs) != before+1 {
		t.Fatalf("%d runs, want %d", len(runs), before+1)
	}
	args := runs[before]
	for name, want := range map[string]string{
		"--call": "N0CALL", "--hf": "2300", "--ptt": "rigctld:127.0.0.1:" + strconv.Itoa(st.port("Test")),
		"--capture": qmxIn, "--playback": usbOut, "--addr": "127.0.0.1", "--ui-addr": "127.0.0.1",
		"--waveform": "legacy", "--kiss-port": "off",
	} {
		if got := option(args, name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"--ui-control", "--ui-token", "--state-dir", "--fm"} {
		if slices.Contains(args, name) {
			t.Errorf("started with %s", name)
		}
	}
	var hosts []string
	for i, a := range args {
		if a == "--ui-host" {
			hosts = append(hosts, args[i+1])
		}
	}
	if !slices.Equal(hosts, []string{"localhost", "shack", "shack.local"}) {
		t.Errorf("host names %q", hosts)
	}

	v := st.view("varahf", "Test")
	if v.State != "running" || v.Page != ":"+option(args, "--ui-port") || v.Session {
		t.Errorf("view %+v", v)
	}
	if len(v.Command) != len(args)+1 || v.Command[0] != st.xara.Path || !slices.Contains(v.Output, "stub: serving") {
		t.Errorf("command %q, output %q", v.Command, v.Output)
	}
	if v := st.s.Bindings()[0]; v.Command != nil || v.Output != nil {
		t.Errorf("the list has command %q, output %q", v.Command, v.Output)
	}
	if st.logged("XARA started on 127.0.0.1:"+option(args, "--port")+", page :"+option(args, "--ui-port")) != 1 {
		t.Errorf("log: %q", lines(t, st.o, "started on"))
	}
}

func TestFMStartsWithWidth(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.section("varafm")["rig"] = "Test"
	st.bind("varafm", "Test")
	st.start()
	st.dial("varafm")
	runs := st.xara.Runs(t)
	if args := runs[len(runs)-1]; option(args, "--fm") != "wide" || slices.Contains(args, "--hf") {
		t.Errorf("arguments %q", args)
	}
}

func TestRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		change func(st *station)
		words  []string
	}{
		"Pat not reachable": {func(st *station) { st.env["PATCC_PAT_ADDR"] = testkit.NoPat },
			[]string{"Pat does not answer", "config cannot be read"}},
		"two entries": {func(st *station) { st.section("varafm")["addr"] = strings.Replace(st.hf, "127.0.0.1", "localhost", 1) },
			[]string{"more than one entry", "VARA FM", "VARA HF"}},
		"another entry": {func(st *station) {
			st.section("varafm")["addr"], st.section("varahf")["addr"] = st.hf, st.fm
		}, []string{"Pat's VARA FM points at", "for VARA HF"}},
		"no rig": {func(st *station) { st.section("varahf")["rig"] = "" },
			[]string{"no rig", "Configure"}},
		"other rig in Pat": {func(st *station) {
			st.config["hamlib_rigs"].(map[string]any)["Flex"] = map[string]any{"network": "tcp", "address": "192.168.1.20:4532", "VFO": ""}
			st.section("varahf")["rig"] = "Flex"
		}, []string{`"Flex"`, "not a radio of patcc"}},
		"no binding of the mode": {func(st *station) {
			st.radio("Second")
			st.bind("varafm", "Second")
			st.section("varahf")["rig"] = "Second"
		}, []string{"Second has no binding of XARA for VARA HF"}},
		"switched off": {func(st *station) { st.file.Radios[0].On = false },
			[]string{"Test is switched off"}},
		"no callsign": {func(st *station) { st.config["mycall"] = "" },
			[]string{"no callsign"}},
		"xara gone": {func(st *station) { st.file.Settings.XaraBin += "-gone" },
			[]string{"xara_bin", "-gone"}},
		"drive": {func(st *station) { st.file.Bindings[0].Drive = "3" },
			[]string{"3 dB", "above 0 dB"}},
		"fails": {func(st *station) {
			st.xara = testkit.NewXara(t, testkit.XaraOptions{Fail: "no such device"})
			st.file.Settings.XaraBin = st.xara.Path
		},
			[]string{"ended before it was ready", "no such device"}},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStation(t, testkit.XaraOptions{})
			c.change(st)
			st.start()
			before := st.logged("Pat connected for XARA for VARA HF")
			st.refused("varahf")
			v := st.untilState("varahf", "Test", "cannot start")
			if st.logged("Pat connected for XARA for VARA HF") <= before {
				t.Error("nothing in the log")
			}
			for _, w := range c.words {
				if !strings.Contains(v.Detail, w) {
					t.Errorf("the view says %q, not %q", v.Detail, w)
				}
				if st.logged(w) == 0 {
					t.Errorf("%q is not in the log", w)
				}
			}
			if name != "fails" && len(st.xara.Runs(t)) != 0 {
				t.Errorf("started %q", st.xara.Runs(t))
			}
		})
	}
}

// Pat's config of this moment counts, and not what patcc saw of it before: Pat
// would tune one radio while XARA keys another.
func TestRefusedWhenPatHasAnotherRigOfThatName(t *testing.T) {
	for name, c := range map[string]struct {
		change func(patapi.Config)
		words  []string
	}{
		"removed": {func(c patapi.Config) { c.RemoveRig("Test"); c.SetVara("varahf", "", "Test") },
			[]string{`rig "Test" is no longer in Pat`}},
		"made anew": {func(c patapi.Config) { c.SetRig("Test", "192.168.1.20:4532") },
			[]string{`rig "Test"`, "edited in Pat", "192.168.1.20:4532"}},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStation(t, testkit.XaraOptions{})
			st.o.Timings.PatPoll = time.Hour // patcc has not seen it
			st.start()
			st.until("read Pat", func() bool { return st.view("varahf", "Test").UsedByPat })
			st.edit(c.change)
			st.refused("varahf")
			v := st.untilState("varahf", "Test", "cannot start")
			for _, w := range c.words {
				if !strings.Contains(v.Detail, w) || st.logged(w) == 0 {
					t.Errorf("the view says %q, the log %q, not %q", v.Detail, lines(t, st.o, "refused"), w)
				}
			}
			if n := len(st.xara.Runs(t)); n != 0 {
				t.Errorf("started %d times", n)
			}
			refused(t, st.s.Use("varahf", "xara", "Test"), "invalid", c.words...)
		})
	}
}

// A rig that Pat has yet to take at the radio's new port is still the radio's.
func TestServedWhilePatIsBehind(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.file.Radios[0].PatSeen = "127.0.0.1:4999"
	st.config["hamlib_rigs"].(map[string]any)["Test"].(map[string]any)["address"] = "127.0.0.1:4999"
	st.start()
	st.dial("varahf")
}

// What answers at the port of a radio that patcc does not run is not the radio.
func TestRefusedWhileRadioDoesNotAnswer(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.ModemRigWait = 200 * time.Millisecond
	port := st.file.Radios[0].TCPPort
	other := exec.Command(filepath.Join(st.hamlib.Dir, "rigctld"), "-t", strconv.Itoa(port))
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer other.Wait()
	defer other.Process.Kill()
	for end := time.Now().Add(patience); !accepts("127.0.0.1:" + strconv.Itoa(port)); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the other rigctld does not listen")
		}
	}
	st.prepare()
	st.s = testkit.Start(t, st.o)
	waitFor(t, st.s, "Test", "port_conflict")
	st.refused("varahf")
	v := st.untilState("varahf", "Test", "cannot start")
	if want := fmt.Sprintf("Test does not answer: port %d is in use", port); v.Detail != want {
		t.Errorf("the view says %q, want %q", v.Detail, want)
	}
}

// The program can also go after it was asked what it can do.
func TestXaraGoneAfterProbe(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	if v := settled(t, st.s); v.Error != "" {
		t.Fatal(v.Error)
	}
	if err := os.Remove(st.xara.Path); err != nil {
		t.Fatal(err)
	}
	st.refused("varahf")
	if v := st.untilState("varahf", "Test", "cannot start"); !strings.Contains(v.Detail, "XARA could not be started") {
		t.Errorf("the view says %q", v.Detail)
	}
}

// A refusal is shown at the radio it is for, not at that of the last modem, and
// gives back what the plan has taken.
func TestRefusalIsOnItsRow(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.radio("Second")
	st.bind("varahf", "Second")
	st.bind("varafm", "Second")
	st.file.Radios[1].On = false
	st.section("varafm")["rig"] = "Second"
	st.start()
	st.dial("varahf").Close()
	st.untilState("varahf", "Test", "idle")
	st.edit(func(c patapi.Config) { c.SetVara("varahf", "", "Second") })
	st.refused("varahf")
	st.untilState("varahf", "Second", "cannot start")
	if v := st.view("varahf", "Test"); v.State != "idle" || v.Detail != "" {
		t.Errorf("the other radio: %q, %q", v.State, v.Detail)
	}
	if err := st.s.SetOn("Second", true, false); err != nil {
		t.Fatal(err)
	}
	st.dial("varafm") // the refused one has not kept the radio
}

func TestOneModemPerRadio(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.section("varafm")["rig"] = "Test"
	st.bind("varafm", "Test")
	st.start()
	c := st.dial("varahf")
	st.refused("varafm")
	if v := st.untilState("varafm", "Test", "cannot start"); !strings.Contains(v.Detail, "in use by XARA for VARA HF") {
		t.Errorf("the view says %q", v.Detail)
	}
	if v := st.view("varahf", "Test"); v.State != "running" {
		t.Errorf("VARA HF is %q", v.State)
	}
	c.Close()
	st.untilState("varahf", "Test", "idle")
	st.dial("varafm")
	st.untilState("varafm", "Test", "running")
}

// Pat's next connect within the grace has the XARA that still runs, or another
// one if the binding was changed; the radio stays taken either way.
func TestRadioStaysTakenWithinGrace(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.Modem.Grace = time.Minute
	st.section("varafm")["rig"] = "Test"
	st.bind("varafm", "Test")
	st.start()
	st.dial("varahf").Close()
	runs := len(st.xara.Runs(t))
	st.dial("varahf").Close()
	if n := len(st.xara.Runs(t)); n != runs {
		t.Errorf("started %d times more for the same values", n-runs)
	}
	st.refused("varafm")

	st.edit(func(c patapi.Config) { c["varahf"].(map[string]any)["bandwidth"] = 500 })
	st.dial("varahf")
	all := st.xara.Runs(t)
	if len(all) != runs+1 || option(all[len(all)-1], "--hf") != "500" {
		t.Errorf("runs %q", all)
	}
	st.refused("varafm")
	if v := st.view("varafm", "Test"); !strings.Contains(v.Detail, "in use by XARA for VARA HF") {
		t.Errorf("the view says %q", v.Detail)
	}
}

func TestAddressSettingMovesListener(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.useSettings()
	st.start()
	old := st.hf
	set := st.s.Settings()
	st.hf = "127.0.0.1:" + strconv.Itoa(testkit.FreePort(t))
	set.XaraHFAddr = st.hf
	if err := st.s.UpdateSettings(set); err != nil {
		t.Fatal(err)
	}
	if accepts(old) {
		t.Error("the old address still takes connections")
	}
	st.edit(func(c patapi.Config) { c.SetVara("varahf", st.hf, "Test") })
	st.until("listening at the new address", func() bool { return accepts(st.hf) })
	st.dial("varahf")
}

func TestAddressSettingRefusedWhileRunning(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.useSettings()
	st.start()
	c := st.dial("varahf")
	set := st.s.Settings()
	set.XaraHFAddr = "127.0.0.1:" + strconv.Itoa(testkit.FreePort(t))
	refused(t, st.s.UpdateSettings(set), "invalid", "XARA for VARA HF", "Test", "stop it")
	if got := st.s.Settings().XaraHFAddr; got != st.hf {
		t.Errorf("the setting is %q", got)
	}
	// Any other setting can be changed.
	set = st.s.Settings()
	set.FirstModemPort = testkit.FreePort(t)
	if err := st.s.UpdateSettings(set); err != nil {
		t.Error(err)
	}
	open(t, c, 0)
}

func TestTwoRadiosBothModes(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.radio("Second")
	st.bind("varafm", "Second")
	st.section("varafm")["rig"] = "Second"
	st.start()
	before := len(st.xara.Runs(t))
	st.dial("varahf")
	st.dial("varafm")
	hf, fm := st.view("varahf", "Test"), st.view("varafm", "Second")
	if hf.State != "running" || fm.State != "running" {
		t.Errorf("VARA HF %q, VARA FM %q", hf.State, fm.State)
	}
	seen := map[int]bool{}
	for _, args := range st.xara.Runs(t)[before:] {
		port, _ := strconv.Atoi(option(args, "--port"))
		page, _ := strconv.Atoi(option(args, "--ui-port"))
		for _, p := range []int{port, port + 1, page} {
			if seen[p] {
				t.Errorf("port %d is used twice", p)
			}
			seen[p] = true
		}
	}
	if len(seen) != 6 {
		t.Errorf("ports %v", seen)
	}
}

func TestRadioToldToReceive(t *testing.T) {
	t.Run("stopped", func(t *testing.T) {
		st := newStation(t, testkit.XaraOptions{})
		st.start()
		st.dial("varahf")
		before := st.unkeyed()
		if err := st.s.ModemStop("xara", "varahf", false); err != nil {
			t.Fatal(err)
		}
		if n := st.unkeyed(); n != before+1 {
			t.Errorf("told %d times", n-before)
		}
		if st.logged("radio told to receive") == 0 {
			t.Error("not in the log")
		}
	})
	t.Run("died", func(t *testing.T) {
		st := newStation(t, testkit.XaraOptions{DieAfter: time.Second})
		st.start()
		c := st.dial("varahf")
		if err := c.Connect("W1AW"); err != nil {
			t.Fatal(err)
		}
		before := st.unkeyed()
		closed(t, c)
		v := st.untilState("varahf", "Test", "cannot start")
		if n := st.unkeyed(); n != before+1 {
			t.Errorf("told %d times", n-before)
		}
		if !strings.Contains(v.Detail, "XARA ended") || !strings.Contains(v.Detail, "stub: serving") || v.Session {
			t.Errorf("view %+v", v)
		}
		runs := len(st.xara.Runs(t))
		time.Sleep(200 * time.Millisecond)
		if n := len(st.xara.Runs(t)); n != runs {
			t.Error("it was started again")
		}
	})
}

func TestSessionShown(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	c := st.dial("varahf")
	if err := c.Connect("W1AW"); err != nil {
		t.Fatal(err)
	}
	v := st.view("varahf", "Test")
	if !v.Session || v.Peer != "W1AW" || time.Since(v.Since) > time.Minute {
		t.Errorf("view %+v", v)
	}
	st.until("disconnected", func() bool {
		if err := c.Send([]byte("bye\r")); err != nil {
			t.Fatal(err)
		}
		return !st.view("varahf", "Test").Session
	})
	if st.logged("session with W1AW began") != 1 || st.logged("session ended") != 1 {
		t.Errorf("log: %q", lines(t, st.o, "session"))
	}
}

func TestStopsAfterPatLetsGo(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	before := st.logged("XARA stopped (Pat let go")
	st.dial("varahf").Close()
	st.untilState("varahf", "Test", "idle")
	if st.logged("XARA stopped (Pat let go") != before+1 {
		t.Errorf("log: %q", lines(t, st.o, "XARA"))
	}
}

// Pat 1.1.0 keeps its connections after a session.
func TestIdleCloseForOldPat(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.Modem.IdleRelease = 500 * time.Millisecond
	st.start()
	c := st.dial("varahf")
	if err := c.Connect("W1AW"); err != nil {
		t.Fatal(err)
	}
	open(t, c, 2*st.o.Timings.Modem.IdleRelease) // in a session
	ended := time.Now()
	st.until("disconnected", func() bool {
		if err := c.Send([]byte("bye\r")); err != nil {
			t.Fatal(err)
		}
		return !st.view("varahf", "Test").Session
	})
	closed(t, c)
	if took := time.Since(ended); took < st.o.Timings.Modem.IdleRelease {
		t.Errorf("closed %v after the session", took)
	}
	st.untilState("varahf", "Test", "idle")
	if st.logged("no session for") != 1 {
		t.Errorf("log: %q", lines(t, st.o, "XARA"))
	}
	st.dial("varahf") // Pat's next connect starts it again
}

func TestNotIdleClosedWhileListening(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.Modem.IdleRelease = 300 * time.Millisecond
	st.start()
	c := st.dial("varahf")
	if err := c.Listen(true); err != nil {
		t.Fatal(err)
	}
	st.until("listening for calls", func() bool { return st.view("varahf", "Test").PatListening })
	open(t, c, 3*st.o.Timings.Modem.IdleRelease)
	if err := c.Listen(false); err != nil {
		t.Fatal(err)
	}
	closed(t, c)
}

func TestRigChangedWithinGrace(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.o.Timings.Modem.Grace = time.Minute
	st.radio("Second")
	st.bind("varahf", "Second")
	st.start()
	st.dial("varahf").Close()
	if v := st.view("varahf", "Test"); v.State != "running" {
		t.Fatalf("the first XARA is %q", v.State)
	}
	st.edit(func(c patapi.Config) { c.SetVara("varahf", "", "Second") })
	st.dial("varahf")
	if v := st.view("varahf", "Second"); v.State != "running" {
		t.Errorf("the second is %q", v.State)
	}
	if v := st.view("varahf", "Test"); v.State != "idle" {
		t.Errorf("the first is %q", v.State)
	}
	runs := st.xara.Runs(t)
	if got, want := option(runs[len(runs)-1], "--ptt"), "rigctld:127.0.0.1:"+strconv.Itoa(st.port("Second")); got != want {
		t.Errorf("it keys through %q, want %q", got, want)
	}
	if n := len(st.modemEntries()); n != 1 {
		t.Errorf("%d modems are recorded as running", n)
	}
}

// runEntry is a program in the run file.
type runEntry struct {
	Radio   string `json:"radio"`
	PID     int    `json:"pid"`
	TCPPort int    `json:"tcp_port"`
	Program string `json:"program"`
	Modem   string `json:"modem,omitempty"`
}

func (st *station) modemEntries() []runEntry {
	st.t.Helper()
	data, err := os.ReadFile(filepath.Join(st.o.StateDir, "run.json"))
	if err != nil {
		st.t.Fatal(err)
	}
	var entries []runEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		st.t.Fatal(err)
	}
	return slices.DeleteFunc(entries, func(e runEntry) bool { return e.Modem == "" })
}

func TestRunFileHasXara(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	st.dial("varahf")
	runs := st.xara.Runs(t)
	port, _ := strconv.Atoi(option(runs[len(runs)-1], "--port"))
	entries := st.modemEntries()
	if len(entries) != 1 || entries[0].PID == 0 {
		t.Fatalf("entries %+v", entries)
	}
	if want := (runEntry{"Test", entries[0].PID, port, st.xara.Path, "xara"}); entries[0] != want {
		t.Errorf("entry %+v, want %+v", entries[0], want)
	}
}

func TestRadioOffAsksWhileModemRuns(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	c := st.dial("varahf")
	refused(t, st.s.SetOn("Test", false, false), "needs_confirm", "XARA for VARA HF is running on Test", "switch off Test")
	if err := c.Connect("W1AW"); err != nil {
		t.Fatal(err)
	}
	// Every action that would take the radio from under the modem asks.
	in := service.RadioInput{Name: "Other", Model: 1, Keying: "cat"}
	_, edited := st.s.EditRadio("Test", in, false)
	_, moved := st.s.Move("Test", 0, false)
	for what, err := range map[string]error{
		"off": st.s.SetOn("Test", false, false), "restart": st.s.Restart("Test", false), "edit": edited, "move": moved,
		"remove": st.s.RemoveRadio("Test", false), "unbind": st.s.Unbind("xara", "varahf", "Test", false),
		"bind": st.s.Bind(service.BindingInput{Modem: "xara", Mode: "varahf", Radio: "Test", Drive: text("-7")}),
	} {
		t.Log(what)
		refused(t, err, "needs_confirm", "XARA for VARA HF", "session with W1AW", "confirm to")
	}
	open(t, c, 0)

	if err := st.s.SetOn("Test", false, true); err != nil {
		t.Fatal(err)
	}
	closed(t, c)
	if n := len(st.modemEntries()); n != 0 {
		t.Errorf("%d modems still recorded", n)
	}
	log := lines(t, st.o, "")
	stopped := slices.IndexFunc(log, func(l string) bool { return strings.Contains(l, "rigctld stopped (switched off)") })
	told := lastIndex(log, "radio told to receive")
	if told < 0 || stopped < told {
		t.Errorf("the radio was not told to receive before its rigctld ended:\n%s", strings.Join(log, "\n"))
	}
}

func lastIndex(log []string, fragment string) int {
	for i, l := range slices.Backward(log) {
		if strings.Contains(l, fragment) {
			return i
		}
	}
	return -1
}

// With the operator's word each of these stops the modem and goes on.
func TestActionsStopTheModem(t *testing.T) {
	for name, act := range map[string]func(s *service.Service) error{
		"restart": func(s *service.Service) error { return s.Restart("Test", true) },
		"move":    func(s *service.Service) error { _, err := s.Move("Test", 0, true); return err },
		"rename": func(s *service.Service) error {
			_, err := s.EditRadio("Test", service.RadioInput{Name: "Other", Model: 1, Keying: "cat"}, true)
			return err
		},
		"remove": func(s *service.Service) error { return s.RemoveRadio("Test", true) },
		"unbind": func(s *service.Service) error { return s.Unbind("xara", "varahf", "Test", true) },
		"bind": func(s *service.Service) error {
			return s.Bind(service.BindingInput{Modem: "xara", Mode: "varahf", Radio: "Test", Drive: text("-7"), Confirm: true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStation(t, testkit.XaraOptions{})
			st.start()
			c := st.dial("varahf")
			if err := act(st.s); err != nil {
				t.Fatal(err)
			}
			closed(t, c)
			if n := len(st.modemEntries()); n != 0 {
				t.Errorf("%d modems still recorded", n)
			}
			if name == "unbind" || name == "remove" {
				if accepts(st.hf) {
					t.Error("patcc still listens without a binding")
				}
				return
			}
			radio := "Test"
			if name == "rename" {
				radio = "Other" // Pat's entry goes with the rig
			}
			waitFor(t, st.s, radio, "ready")
			st.dial("varahf")
			st.untilState("varahf", radio, "running")
		})
	}
}

func TestModemStop(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	refused(t, st.s.ModemStop("ardop", "varahf", true), "not_found", "ardop")
	refused(t, st.s.ModemStop("xara", "varahf", true), "invalid", "XARA for VARA HF is not running")
	refused(t, st.s.ModemStop("xara", "varafm", true), "invalid", "XARA for VARA FM is not running")
	c := st.dial("varahf")
	if err := c.Connect("W1AW"); err != nil {
		t.Fatal(err)
	}
	refused(t, st.s.ModemStop("xara", "varahf", false), "needs_confirm", "session with W1AW", "confirm to")
	open(t, c, 0)
	if err := st.s.ModemStop("xara", "varahf", true); err != nil {
		t.Fatal(err)
	}
	closed(t, c)
	if v := st.view("varahf", "Test"); v.State != "idle" || v.Session {
		t.Errorf("view %+v", v)
	}
	if st.logged("XARA for VARA HF stopped by the operator") != 1 {
		t.Errorf("log: %q", lines(t, st.o, "stopped"))
	}
}

// The question before patcc is stopped names what ends with it.
func TestStopNamesTheModem(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.radio("Second")
	st.bind("varafm", "Second")
	st.section("varafm")["rig"] = "Second"
	st.start()
	_, err := st.s.Stop(false)
	if refused(t, err, "needs_confirm", "patcc will stop the rigctld of every radio, "); strings.Contains(err.Error(), "XARA") {
		t.Errorf("%q names a modem while none runs", err)
	}
	c := st.dial("varahf")
	_, err = st.s.Stop(false)
	refused(t, err, "needs_confirm", "XARA for VARA HF is running on Test; patcc will stop it and the rigctld of every radio, ")
	if err := c.Connect("W1AW"); err != nil {
		t.Fatal(err)
	}
	st.dial("varafm")
	_, err = st.s.Stop(false)
	refused(t, err, "needs_confirm", "XARA for VARA HF on Test is in a session with W1AW; XARA for VARA FM is running on Second; "+
		"patcc will stop them and the rigctld of every radio, ")
}

// A patcc whose operator has radios and no binding leaves the program xara
// alone and keeps its file in the version that an older patcc reads.
func TestNoBindingAsksXaraNothing(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.file.Bindings, st.file.Settings.XaraBin = nil, ""
	st.env["PATCC_XARA_BIN"] = st.xara.Path // there is one to be found
	st.start()
	if err := st.s.SetOn("Test", false, true); err != nil {
		t.Fatal(err)
	}
	st.s.Close() // waits for what runs in the background
	if asked, runs := st.xara.Asked(t), st.xara.Runs(t); len(asked) != 0 || len(runs) != 0 {
		t.Errorf("xara was asked %q and started %q", asked, runs)
	}
	f, err := store.Load(st.o.ConfigDir)
	if err != nil || f.Version != 1 || f.Radios[0].On {
		t.Errorf("stored version %d, radios %+v, %v", f.Version, f.Radios, err)
	}
}

func TestNoBindingNoListener(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.file.Bindings = nil
	st.start()
	for _, addr := range []string{st.hf, st.fm} {
		if accepts(addr) {
			t.Errorf("something listens at %s", addr)
		}
	}
	// The first binding of a mode opens its listener, and no other.
	bind(t, st.s, newBinding("Test", "varahf"))
	st.until("listening", func() bool { return accepts(st.hf) })
	if accepts(st.fm) {
		t.Error("patcc listens for VARA FM too")
	}
}

func TestListenerPortTaken(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	l, err := net.Listen("tcp", st.hf)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	st.prepare()
	st.s = testkit.Start(t, st.o)
	v := st.untilState("varahf", "Test", "unusable")
	if !strings.Contains(v.Detail, "cannot listen") || !strings.Contains(v.Detail, st.hf) {
		t.Errorf("the view says %q", v.Detail)
	}
	l.Close()
	st.untilState("varahf", "Test", "idle")
	st.ready()
	st.dial("varahf")
	if st.logged("cannot listen for XARA for VARA HF") != 1 {
		t.Errorf("log: %q", lines(t, st.o, "listen"))
	}
}

func TestUnusableVariable(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.env["PATCC_XARA_HF_ADDR"] = "127.0.0.1:65535"
	st.prepare()
	st.s = testkit.Start(t, st.o)
	if v := st.view("varahf", "Test"); v.State != "unusable" || !strings.Contains(v.Detail, "PATCC_XARA_HF_ADDR") {
		t.Errorf("view %q, %q", v.State, v.Detail)
	}
	if st.logged("does not listen for XARA for VARA HF: PATCC_XARA_HF_ADDR") != 1 {
		t.Errorf("log: %q", lines(t, st.o, "listen"))
	}
}

// The rig of the radio was edited in Pat: it is another's now.
func TestUntrackedRadioIsUnusable(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	st.edit(func(c patapi.Config) { c.SetRig("Test", "192.168.1.20:4532") })
	v := st.untilState("varahf", "Test", "unusable")
	if !strings.Contains(v.Detail, "edited in Pat") || v.UsedByPat {
		t.Errorf("view %+v", v)
	}
	st.refused("varahf")
}

func TestUsedByPatAndHint(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.radio("Second")
	st.start()
	st.until("in use by Pat", func() bool { return st.view("varahf", "Test").UsedByPat })
	if st.view("varahf", "Test").FirstHint {
		t.Error("a hint for a binding of an earlier run")
	}
	bind(t, st.s, newBinding("Second", "varahf"))
	if v := st.view("varahf", "Second"); v.UsedByPat || !v.FirstHint || v.DriveMost != 0 {
		t.Errorf("view %+v", v)
	}
	st.edit(func(c patapi.Config) {
		c.SetVara("varahf", strings.Replace(st.hf, "127.0.0.1", "localhost", 1), "Second")
	})
	st.until("in use by Pat", func() bool { return st.view("varahf", "Second").UsedByPat })
	st.edit(func(c patapi.Config) { c.SetVara("varahf", "", "Test") })
	st.until("not in use by Pat", func() bool { return !st.view("varahf", "Second").UsedByPat })
	if st.view("varahf", "Second").FirstHint {
		t.Error("the hint came back")
	}
	_, err := st.s.BindingDetails("xara", "varafm", "Second")
	refused(t, err, "not_found", "Second", "VARA FM")
}

// byHand starts a program as an earlier run of patcc did, and waits until it
// listens.
func byHand(t *testing.T, path string, port int, args ...string) (pid int, gone <-chan struct{}) {
	t.Helper()
	cmd := exec.Command(path, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-done })
	for end := time.Now().Add(patience); !accepts("127.0.0.1:" + strconv.Itoa(port)); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s does not listen", path)
		}
	}
	return cmd.Process.Pid, done
}

func (st *station) leaveRunFile(entries ...runEntry) {
	st.t.Helper()
	data, err := json.Marshal(entries)
	if err == nil {
		err = os.MkdirAll(st.o.StateDir, 0o700)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(st.o.StateDir, "run.json"), data, 0o600)
	}
	if err != nil {
		st.t.Fatal(err)
	}
}

func TestLeftoverXaraStopped(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	port, rigPort := testkit.FreePort(t), st.file.Radios[0].TCPPort
	rigctld := filepath.Join(st.hamlib.Dir, "rigctld")
	modemPID, gone := byHand(t, st.xara.Path, port, "--call", "N0CALL", "--port", strconv.Itoa(port))
	rigPID, _ := byHand(t, rigctld, rigPort, "-m", "1", "-t", strconv.Itoa(rigPort))

	st.leaveRunFile(
		runEntry{Radio: "Test", PID: rigPID, TCPPort: rigPort, Program: rigctld},
		runEntry{Radio: "Test", PID: modemPID, TCPPort: port, Program: st.xara.Path, Modem: "xara"},
	)
	st.prepare()
	st.s = testkit.Start(t, st.o)
	select {
	case <-gone:
	default:
		t.Error("the XARA of the earlier run still runs")
	}
	if st.logged("leftover XARA of an earlier run") != 1 || st.unkeyed() != 1 {
		t.Errorf("told to receive %d times, log: %q", st.unkeyed(), lines(t, st.o, ""))
	}
	if n := len(st.modemEntries()); n != 0 {
		t.Errorf("%d modems still recorded", n)
	}
}

// The modem ends first, while its radio's rigctld can still tell the radio to
// receive.
func TestCloseStopsXara(t *testing.T) {
	for _, how := range []string{"Close", "context"} {
		t.Run(how, func(t *testing.T) {
			st := newStation(t, testkit.XaraOptions{})
			st.prepare()
			s, err := service.New(st.o)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.Start(ctx)
			st.s = s
			st.ready()
			c := st.dial("varahf")
			before := st.unkeyed()
			if how == "Close" {
				s.Close()
			} else {
				cancel()
				st.until("ended", func() bool { return st.logged("rigctld stopped") == 1 })
			}
			closed(t, c)
			if n := st.unkeyed(); n != before+1 {
				t.Errorf("told to receive %d times", n-before)
			}
			log := lines(t, st.o, "")
			if a, b := lastIndex(log, "radio told to receive"), lastIndex(log, "rigctld stopped"); a < 0 || b < a {
				t.Errorf("log:\n%s", strings.Join(log, "\n"))
			}
			s.Close()
			if n := len(st.modemEntries()); n != 0 {
				t.Errorf("%d modems still recorded", n)
			}
		})
	}
}

func TestDefaultModemTimings(t *testing.T) {
	d := service.DefaultTimings()
	if d.ModemPatWait != time.Second || d.ModemRigWait != 3*time.Second || d.ModemReady != 10*time.Second || d.Modem != modem.DefaultTimings() {
		t.Errorf("timings %+v", d)
	}
}
