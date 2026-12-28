package service

import (
	"bufio"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testport"
)

// Two kinds of modem can be bound to one radio, and it serves one at a time.
func TestClaims(t *testing.T) {
	var c claims
	take := func(radio, listener, holder string, ok bool) {
		t.Helper()
		if h, got := c.take(radio, listener); h != holder || got != ok {
			t.Errorf("take(%q, %q) = %q, %v; want %q, %v", radio, listener, h, got, holder, ok)
		}
	}
	take("QMX+", "a", "a", true)
	take("QMX+", "b", "a", false)
	take("QMX+", "a", "a", true)
	take("other", "b", "b", true)
	c.give("QMX+", "b") // it does not have it
	if h := c.holder("QMX+"); h != "a" {
		t.Errorf("holder %q after b gave what it does not have", h)
	}
	c.give("QMX+", "a")
	if h := c.holder("QMX+"); h != "" {
		t.Errorf("holder %q after a gave it back", h)
	}
	take("QMX+", "b", "b", true)
}

func TestModemPortsAreFirstFree(t *testing.T) {
	base := testport.Block(t)
	l, err := net.Listen("tcp", address(base+2)) // so base+1 has no room for the data port after it
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var g portsGiven
	skip := map[int]bool{base: true}
	first, err := g.take(base, skip)
	if want := (modemPorts{base + 3, base + 4, base + 5}); err != nil || first != want {
		t.Errorf("first %v, %v; want %v", first, err, want)
	}
	// They are given although nothing listens there yet.
	second, err := g.take(base, skip)
	if want := (modemPorts{base + 6, base + 7, base + 8}); err != nil || second != want {
		t.Errorf("second %v, %v; want %v", second, err, want)
	}
	g.give(first)
	if again, err := g.take(base, skip); err != nil || again != first {
		t.Errorf("after they were given back: %v, %v", again, err)
	}
	if len(skip) != 1 {
		t.Errorf("the caller's ports are now %v", skip)
	}
}

func TestPortsNotForModems(t *testing.T) {
	env := map[string]string{"PATCC_XARA_FM_ADDR": "127.0.0.1:9100"}
	s := &Service{o: Options{Env: func(name string) string { return env[name] }}}
	s.file.Settings.XaraHFAddr = "127.0.0.1:9000"
	s.file.Radios = []store.Radio{{Name: "A", TCPPort: 4532}, {Name: "B", TCPPort: 4540}}
	skip := s.portsNotForModems()
	for _, port := range []int{8300, 8301, 9000, 9001, 9100, 9101, 4532, 4540} {
		if !skip[port] {
			t.Errorf("a modem could get port %d", port)
		}
	}
	if len(skip) != 8 {
		t.Errorf("skipped: %v", skip)
	}
}

func TestFirstModemPort(t *testing.T) {
	var env string
	s := &Service{o: Options{Env: func(string) string { return env }}}
	for _, c := range []struct {
		env     string
		setting int
		want    int // 0 = refused
	}{
		{"", 0, 8320}, {"", 9000, 9000}, {"9100", 9000, 9100}, {"x", 9000, 0}, {"80", 0, 0}, {"65535", 0, 0},
	} {
		env, s.file.Settings.FirstModemPort = c.env, c.setting
		if got, err := s.firstModemPort(); got != c.want || (err != nil) != (c.want == 0) {
			t.Errorf("%+v: %d, %v", c, got, err)
		}
	}
}

// Addresses of variables were checked by nobody before patcc listens at them.
func TestModemAddrsOfVariables(t *testing.T) {
	hf, fm := modemMode{"xara", "varahf"}, modemMode{"xara", "varafm"}
	for name, c := range map[string]struct {
		hf, fm string // the variables
		set    store.Settings
		bad    []modemMode
	}{
		"none":                  {bad: nil},
		"good":                  {hf: "127.0.0.1:9000", fm: "127.0.0.1:9002"},
		"8300":                  {hf: "127.0.0.1:8300", bad: []modemMode{hf}},
		"data port 8300":        {fm: "127.0.0.1:8299", bad: []modemMode{fm}},
		"no port":               {fm: "127.0.0.1", bad: []modemMode{fm}},
		"65535":                 {hf: "127.0.0.1:65535", bad: []modemMode{hf}},
		"both beside":           {hf: "127.0.0.1:9000", fm: "127.0.0.1:9001", bad: []modemMode{hf, fm}},
		"one beside a setting":  {hf: "127.0.0.1:9000", set: store.Settings{XaraFMAddr: "127.0.0.1:9001"}, bad: []modemMode{hf}},
		"one beside the usual":  {fm: "127.0.0.1:8401", bad: []modemMode{fm}},
		"goes before a setting": {hf: "127.0.0.1:9000", set: store.Settings{XaraHFAddr: "127.0.0.1:8500"}},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"PATCC_XARA_HF_ADDR": c.hf, "PATCC_XARA_FM_ADDR": c.fm}
			s := &Service{o: Options{Env: func(name string) string { return env[name] }}}
			_, unusable := s.modemAddrs(c.set)
			for m, variable := range map[modemMode]string{hf: "PATCC_XARA_HF_ADDR", fm: "PATCC_XARA_FM_ADDR"} {
				why := unusable[m]
				if slices.Contains(c.bad, m) != (why != "") {
					t.Errorf("%s: %q", m, why)
				}
				if why != "" && !slices.Contains([]string{variable}, why[:len(variable)]) {
					t.Errorf("%q does not begin with %s", why, variable)
				}
			}
		})
	}
}

func TestModemPageHost(t *testing.T) {
	for listen, want := range map[string]string{
		"": "127.0.0.1", "localhost:8090": "127.0.0.1", "127.0.0.1:8090": "127.0.0.1",
		"0.0.0.0:8090": "0.0.0.0", ":8090": "0.0.0.0", "[::1]:8090": "::1", "192.168.1.5:80": "192.168.1.5",
	} {
		s := &Service{o: Options{ListenAddr: listen}}
		if got := s.modemPageHost(); got != want {
			t.Errorf("%q gives %q, want %q", listen, got, want)
		}
	}
}

func TestHostNames(t *testing.T) {
	for machine, want := range map[string][]string{
		"":                 {"localhost"},
		"Shack-Pi":         {"localhost", "shack-pi", "shack-pi.local", "Shack-Pi", "Shack-Pi.local"},
		"shack-pi.example": {"localhost", "shack-pi.example", "shack-pi.example.local", "shack-pi", "shack-pi.local"},
	} {
		if got := HostNames(machine); !slices.Equal(got, want) {
			t.Errorf("HostNames(%q) = %q, want %q", machine, got, want)
		}
	}
}

func TestIsOurModem(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("only the name is known there")
	}
	port := 21000
	for line, want := range map[string]bool{
		"":     false,
		"xara": false,
		"/opt/x/xara --call N0CALL --capture a b --port " + strconv.Itoa(port) + " --kiss-port off": true,
		"/opt/x/xara --port 210001":    false,
		"/opt/x/xara --ui-port 21000":  false,
		"/usr/bin/other --port 21000":  false,
		"/opt/x/xara --port 1 --x 210": false,
	} {
		if got := isOurModem(line, "/opt/x/xara", port); got != want {
			t.Errorf("isOurModem(%q) = %v", line, got)
		}
	}
	if isOurModem("anything --port 21000", "", port) {
		t.Error("an entry without a program is a modem's")
	}
}

// A rigctld that answers says no more than that it runs: the radio behind it may
// not have taken the command. It is told once more, and only once, as some of
// Hamlib's models cannot do that at all.
func TestRefusedCommandIsTriedOnceMore(t *testing.T) {
	for name, answers := range map[string][]string{
		"taken then":    {"RPRT -5", "RPRT 0"},
		"refused again": {"RPRT -11", "RPRT -11"},
	} {
		t.Run(name, func(t *testing.T) {
			port := testport.Block(t)
			l, err := net.Listen("tcp", address(port))
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			got := make(chan string, 8)
			go func() {
				for i := 0; ; i++ {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					if line, err := bufio.NewReader(conn).ReadString('\n'); err == nil {
						got <- strings.TrimSpace(line)
						io.WriteString(conn, answers[min(i, len(answers)-1)]+"\n")
					}
					conn.Close()
				}
			}()
			log, err := eventlog.Open(eventlog.Options{})
			if err != nil {
				t.Fatal(err)
			}
			s := &Service{log: log, untold: map[string]bool{}}
			s.o.Timings.RigTimeout = 5 * time.Second
			r := store.Radio{Name: "QMX+", TCPPort: port}

			s.tellToReceive(r)
			for range 3 { // as at each answer about the frequency
				s.tellUntold(r, "")
			}
			if len(got) != 2 || <-got != "T 0" || <-got != "T 0" {
				t.Errorf("told %d times, want 2", len(got))
			}
			if s.untold[r.Name] {
				t.Error("it is still to be told")
			}
		})
	}
}

// A radio still to be told to receive is left alone while another listener has
// it: the command would cut off that modem's transmission.
func TestUntoldRadioThatAnotherModemHasIsLeft(t *testing.T) {
	port := testport.Block(t)
	l, err := net.Listen("tcp", address(port))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 4)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			if line, err := bufio.NewReader(conn).ReadString('\n'); err == nil {
				got <- strings.TrimSpace(line)
				io.WriteString(conn, "RPRT 0\n")
			}
			conn.Close()
		}
	}()
	log, err := eventlog.Open(eventlog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{log: log, untold: map[string]bool{"QMX+": true}}
	s.o.Timings.RigTimeout = 5 * time.Second
	r := store.Radio{Name: "QMX+", TCPPort: port}

	s.claims.take(r.Name, "XARA for VARA FM")
	s.tellUntold(r, "") // as when its rigctld answers again
	s.tellUntold(r, "XARA for VARA HF")
	if len(got) != 0 || !s.untold[r.Name] {
		t.Fatalf("told %d times while another modem had the radio", len(got))
	}
	s.tellUntold(r, "XARA for VARA FM") // before its own modem is started
	if len(got) != 1 || <-got != "T 0" || s.untold[r.Name] {
		t.Error("the listener that has the radio did not tell it")
	}
}

// The entry of a modem that is gone may stay for long. By then the system may
// have given its process id to another program of patcc's.
func TestRunFileTellsAGoneModemFromItsProcessID(t *testing.T) {
	dir := t.TempDir()
	r := runFile{path: filepath.Join(dir, runFileName)}
	modem := runEntry{Radio: "QMX+", PID: 500, TCPPort: 8320, Program: "/opt/xara", Modem: "xara"}
	rigctld := runEntry{Radio: "QMX+", PID: 500, TCPPort: 4532, Program: "/opt/rigctld"}
	newer := runEntry{Radio: "QMX+", PID: 501, TCPPort: 8323, Program: "/opt/xara", Modem: "xara"}
	add := func(e runEntry) {
		t.Helper()
		if err := r.add(e); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, err error, want ...runEntry) {
		t.Helper()
		if got := runEntries(t, dir); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %+v, %v; want %+v", what, got, err, want)
		}
	}
	add(modem)
	r.ended(modem)
	add(rigctld)
	check("the rigctld ended", r.remove(500), modem)
	add(rigctld)
	add(newer)
	check("another radio was told", r.told("other"), modem, rigctld, newer)
	check("the radio was told", r.told("QMX+"), rigctld, newer)
	check("the radio was renamed", r.rename("QMX+", "QMX"), rigctld,
		runEntry{Radio: "QMX", PID: 501, TCPPort: 8323, Program: "/opt/xara", Modem: "xara"})
}
