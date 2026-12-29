package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/testkit"
)

// aDesktop is a pretend Linux with a desktop, on which patcc runs from an
// AppImage. Nothing of the machine that the test runs on can be started: the
// PATH holds only a stand-in for xdg-open, and Pat is a stand-in too.
type aDesktop struct {
	t       *testing.T
	browser testkit.Browser
	pat     testkit.PatProgram
	state   string // the state folder
}

// newDesktop makes one whose xdg-open behaves as mode says; "" is none at all.
// The page's address is one that the system chooses.
func newDesktop(t *testing.T, mode string) *aDesktop {
	t.Helper()
	m := answering(t, "linux")
	m.inAppImage(t, filepath.Join(m.home, "patcc-0.3.0-x86_64.AppImage"), ".mount_patccAAAAAA")
	d := &aDesktop{t: t, pat: testkit.NewPatProgram(t, "1.1.0")}
	path := t.TempDir()
	if mode != "" {
		d.browser = testkit.NewBrowser(t, mode)
		path = d.browser.Dir
	}
	pat := "http://127.0.0.1:" + strconv.Itoa(testkit.FreePort(t))
	o := testkit.Options(t, testkit.NewHamlib(t, testkit.RigOK).Dir, pat)
	d.state = o.StateDir
	for _, name := range []string{"PATCC_PAT_ADDR", "PATCC_CONFIG_DIR", "PATCC_STATE_DIR", "PATCC_HAMLIB_DIR",
		"PATCC_FIRST_PORT", "PATCC_XARA_HF_ADDR", "PATCC_XARA_FM_ADDR", "PATCC_FIRST_MODEM_PORT"} {
		t.Setenv(name, o.Env(name))
	}
	t.Setenv("PATCC_ADDR", "127.0.0.1:0")
	t.Setenv("PATCC_PAT_BIN", d.pat.Path())
	t.Setenv("PATH", path)
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "")
	oldAsk, oldOpen := askLimit, openLimit
	t.Cleanup(func() { askLimit, openLimit = oldAsk, oldOpen })
	return d
}

// unsafeStart says why a patcc that is started now could start a program of the
// machine that the test runs on, or "".
func unsafeStart() string {
	pat := os.Getenv("PATCC_PAT_BIN")
	if !filepath.IsAbs(pat) {
		return "PATCC_PAT_BIN is " + strconv.Quote(pat) + ": patcc would look for a pat on the PATH"
	}
	if _, err := os.Lstat(pat); err == nil && !testkit.IsStandIn(pat) {
		return "PATCC_PAT_BIN is " + pat + ", which is no stand-in"
	}
	for _, name := range []string{"pat", "xdg-open", "open"} {
		if path, err := exec.LookPath(name); err == nil && !testkit.IsStandIn(path) {
			return path + " on the PATH is no stand-in"
		}
	}
	if os.Getenv("PATCC_PAT_ADDR") == "" {
		return "no PATCC_PAT_ADDR: patcc would talk to the Pat at the default address"
	}
	return ""
}

// The guard of these tests must itself see what is not safe.
func TestDesktopGuard(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	if why := unsafeStart(); why != "" {
		t.Errorf("with stand-ins only: %s", why)
	}
	programs := t.TempDir()
	for _, name := range []string{"pat", "xdg-open"} {
		if err := os.WriteFile(filepath.Join(programs, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		pat, path, addr string
		safe            bool
	}{
		"no such pat":          {filepath.Join(programs, "none"), d.browser.Dir, testkit.NoPat, true},
		"no PATCC_PAT_BIN":     {"", d.browser.Dir, testkit.NoPat, false},
		"a bare name":          {"pat", d.browser.Dir, testkit.NoPat, false},
		"a real pat":           {filepath.Join(programs, "pat"), d.browser.Dir, testkit.NoPat, false},
		"programs on the PATH": {d.pat.Path(), programs, testkit.NoPat, false},
		"no address of Pat":    {d.pat.Path(), d.browser.Dir, "", false},
	} {
		t.Setenv("PATCC_PAT_BIN", c.pat)
		t.Setenv("PATH", c.path)
		t.Setenv("PATCC_PAT_ADDR", c.addr)
		if why := unsafeStart(); (why == "") != c.safe {
			t.Errorf("%s: %q, want safe %v", name, why, c.safe)
		}
	}
}

// aRun is a patcc that runs in the test's own process.
type aRun struct {
	t           *testing.T
	out, errOut sharedBuffer
	ended       chan struct{}
	code        int // read it after ended
}

// start runs a command line, which is without words for a double-click. What
// still serves when the test ends is stopped.
func (d *aDesktop) start(args ...string) *aRun {
	d.t.Helper()
	if why := unsafeStart(); why != "" {
		d.t.Fatal(why)
	}
	r := &aRun{t: d.t, ended: make(chan struct{})}
	go func() {
		defer close(r.ended)
		r.code = dispatch(&Env{Stdin: strings.NewReader(""), Stdout: &r.out, Stderr: &r.errOut,
			Getenv: os.Getenv, Carried: func() (carried.Set, error) { return carried.Set{}, nil }}, args)
	}()
	d.t.Cleanup(func() {
		select {
		case <-r.ended:
		default:
			r.stop()
		}
	})
	return r
}

// end waits until patcc has ended by itself, with this exit status.
func (r *aRun) end(code int) {
	r.t.Helper()
	select {
	case <-r.ended:
	case <-time.After(30 * time.Second):
		r.t.Fatalf("patcc did not end; out %q, err %q", r.out.String(), r.errOut.String())
	}
	if r.code != code {
		r.t.Errorf("code %d, want %d; out %q, err %q", r.code, code, r.out.String(), r.errOut.String())
	}
}

const saysServed = "patcc serves its page at "

// page waits until patcc serves its page, and is the page's address.
func (r *aRun) page() (url string) {
	r.t.Helper()
	eventually(r.t, func() bool {
		_, rest, found := strings.Cut(r.out.String(), saysServed)
		url, _, _ = strings.Cut(rest, "\n")
		return found
	})
	return url
}

// stop stops a patcc that serves.
func (r *aRun) stop() {
	r.t.Helper()
	resp, err := http.Post(r.page()+"api/stop?confirm=1", "", nil)
	if err != nil {
		r.t.Error(err)
	} else {
		resp.Body.Close()
	}
	r.end(0)
}

// opened checks which pages the browser was given.
func (d *aDesktop) opened(want ...string) {
	d.t.Helper()
	if got := d.browser.Opened(d.t); strings.Join(got, " ") != strings.Join(want, " ") {
		d.t.Errorf("opened %q, want %q", got, want)
	}
}

func (d *aDesktop) addressFile() string { return filepath.Join(d.state, "patcc.address") }

func saysNotOpened(url string) string {
	return "The page could not be opened in a browser. Open it yourself: " + url + "\n"
}

func TestDesktopOpensTheAnsweringPatcc(t *testing.T) {
	for mode, says := range map[string]bool{testkit.BrowserOpens: false, testkit.BrowserFails: true,
		testkit.BrowserStays: false} {
		t.Run(mode, func(t *testing.T) {
			d := newDesktop(t, mode)
			if mode == testkit.BrowserStays {
				openLimit = 2 * time.Second
				d.endBrowsers()
			}
			s, _ := serveWith(t, nil)
			t.Setenv("PATCC_ADDR", s.addr)
			page := "http://" + s.addr + "/"
			r := d.start()
			r.end(0)
			d.opened(page)
			want := ""
			if says {
				want = saysNotOpened(page)
			}
			if r.out.String() != "" || r.errOut.String() != want {
				t.Errorf("out %q, err %q, want only %q", r.out.String(), r.errOut.String(), want)
			}
			if found := files(t, d.state); len(found) != 0 {
				t.Errorf("a patcc that only opens a page left %v", found)
			}
			if starts := d.pat.Starts(t); len(starts) != 0 {
				t.Errorf("Pat was started: %q", starts)
			}
		})
	}
}

// endBrowsers ends, when the test does, each xdg-open that stays.
func (d *aDesktop) endBrowsers() {
	d.t.Cleanup(func() {
		for _, id := range d.browser.PIDs(d.t) {
			if pid, err := strconv.Atoi(id); err == nil {
				if p, err := os.FindProcess(pid); err == nil {
					p.Kill() // an error if it has ended
				}
			}
		}
	})
}

// A patcc that was started with -a is found through the file that it leaves in
// the state folder, which it removes when it ends.
func TestDesktopFindsAnotherAddress(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	first := d.start("http", "-a", "127.0.0.1:0")
	page := first.page()
	data, err := os.ReadFile(d.addressFile())
	if err != nil || "http://"+strings.TrimSpace(string(data))+"/" != page {
		t.Errorf("patcc.address holds %q, %v; the page is %s", data, err, page)
	}
	d.opened() // "patcc http" opens none

	t.Setenv("PATCC_ADDR", nowhere)
	second := d.start()
	second.end(0)
	d.opened(page)
	if out := second.out.String() + second.errOut.String(); out != "" {
		t.Errorf("the second says %q", out)
	}

	first.stop()
	if _, err := os.Stat(d.addressFile()); !os.IsNotExist(err) {
		t.Errorf("patcc.address after the stop: %v", err)
	}
}

func TestDesktopServesWithPat(t *testing.T) {
	// Nobody answers there.
	left := "127.0.0.1:" + strconv.Itoa(testkit.FreePort(t))
	for name, content := range map[string]string{"no file": "", "an address left over": left + "\n",
		"a damaged file": "\x00 no address"} {
		t.Run(name, func(t *testing.T) {
			d := newDesktop(t, testkit.BrowserOpens)
			if content != "" {
				if err := os.MkdirAll(d.state, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(d.addressFile(), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := d.start()
			page := r.page()
			eventually(t, func() bool { return len(d.browser.Opened(t)) > 0 })
			eventually(t, func() bool { return len(d.pat.Starts(t)) > 0 })
			r.stop()
			d.opened(page)
			if err := r.errOut.String(); strings.Contains(err, "browser") {
				t.Errorf("err %q", err)
			}
			if starts := d.pat.Starts(t); len(starts) != 1 || !strings.HasPrefix(starts[0], "http -a ") {
				t.Errorf("starts of Pat: %q", starts)
			}
			if _, err := os.Stat(d.addressFile()); !os.IsNotExist(err) {
				t.Errorf("patcc.address after the stop: %v", err)
			}
		})
	}
}

// What answers there with other JSON is not patcc.
func TestDesktopAnotherProgramAnswers(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"version":"1.0","radios":[]}`)
	}))
	defer server.Close()
	addr := strings.TrimPrefix(server.URL, "http://")
	t.Setenv("PATCC_ADDR", addr)
	r := d.start()
	r.end(1)
	contains(t, r.errOut.String(), "already running at "+addr+", or another program uses that address")
	d.opened()
	if starts := d.pat.Starts(t); len(starts) != 0 {
		t.Errorf("Pat was started: %q", starts)
	}
	if _, err := os.Stat(d.addressFile()); !os.IsNotExist(err) {
		t.Errorf("patcc.address of a patcc that never listened: %v", err)
	}
}

// A second double-click while the first patcc is still starting, here because
// Pat's address does not answer yet: it ends, and the page is opened once, when
// the first serves it.
func TestDesktopSecondStartWhileStarting(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	askLimit = 300 * time.Millisecond
	asked, answer := make(chan struct{}, 100), make(chan struct{})
	pat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		select {
		case <-answer:
		case <-r.Context().Done():
		}
		http.Error(w, "no Pat", http.StatusNotFound)
	}))
	t.Cleanup(pat.Close)
	t.Setenv("PATCC_PAT_ADDR", pat.URL)
	addr := "127.0.0.1:" + strconv.Itoa(testkit.FreePort(t))
	t.Setenv("PATCC_ADDR", addr)

	first := d.start()
	eventually(t, func() bool { return len(asked) > 0 })
	eventually(t, func() bool { _, err := os.Stat(d.addressFile()); return err == nil })
	second := d.start()
	second.end(1)
	contains(t, second.errOut.String(), "patcc is already running with the state folder "+d.state)
	d.opened()
	if out := first.out.String(); strings.Contains(out, saysServed) {
		t.Errorf("the first serves already: %q", out)
	}

	close(answer)
	page := first.page()
	eventually(t, func() bool { return len(d.browser.Opened(t)) > 0 })
	if _, err := os.Stat(d.addressFile()); err != nil {
		t.Errorf("the second took the first one's patcc.address away: %v", err)
	}
	first.stop()
	d.opened(page)
}

func TestDesktopWithoutBrowser(t *testing.T) {
	for name, c := range map[string]struct {
		mode    string
		display bool
	}{
		"no xdg-open":      {"", true},
		"xdg-open fails":   {testkit.BrowserFails, true},
		"no desktop there": {testkit.BrowserOpens, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesktop(t, c.mode)
			if !c.display {
				t.Setenv("DISPLAY", "")
			}
			r := d.start()
			page := r.page()
			eventually(t, func() bool { return strings.Contains(r.errOut.String(), saysNotOpened(page)) })
			if !c.display {
				d.opened()
			}
			answers(t, page)
			r.stop()
		})
	}
}

// answers checks that a patcc serves the page still.
func answers(t *testing.T, page string) {
	t.Helper()
	resp, err := http.Get(page + "api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); !strings.Contains(string(body), `"pat_entries"`) {
		t.Errorf("%s: %s", resp.Status, body)
	}
}

// An xdg-open that becomes the browser goes on for as long as that is open. It
// is not in patcc's process group, so a Ctrl-C does not reach it.
func TestDesktopBrowserStays(t *testing.T) {
	d := newDesktop(t, testkit.BrowserStays)
	openLimit = 100 * time.Millisecond
	d.endBrowsers()
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	r := d.start()
	page := r.page()
	eventually(t, func() bool { return len(d.browser.Opened(t)) > 0 })
	answers(t, page)
	pid := d.browser.PIDs(t)[0]
	out, err := exec.Command("/bin/ps", "-o", "pgid=", "-p", pid).Output()
	if group := strings.TrimSpace(string(out)); err != nil || group != pid {
		t.Errorf("xdg-open is process %s in the group %q, %v", pid, group, err)
	}
	time.Sleep(3 * openLimit)
	r.stop()
	d.opened(page)
	if err := r.errOut.String(); strings.Contains(err, "browser") {
		t.Errorf("err %q", err)
	}
	if n, _ := strconv.Atoi(pid); !proc.Alive(n) {
		t.Error("xdg-open ended with patcc")
	}
}

// A page that is served on every network interface is opened on this machine.
func TestDesktopOpensAnyAddressHere(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	s, _ := serveWith(t, nil)
	_, port, _ := strings.Cut(s.addr, ":")
	t.Setenv("PATCC_ADDR", "0.0.0.0:"+port)
	d.start().end(0)
	d.opened("http://127.0.0.1:" + port + "/")

	for addr, want := range map[string]string{
		"0.0.0.0:9000":       "http://127.0.0.1:9000/",
		"[::]:9000":          "http://127.0.0.1:9000/", // what a listener on every interface says
		":9000":              "http://127.0.0.1:9000/",
		"127.0.0.1:9000":     "http://127.0.0.1:9000/",
		"[::1]:9000":         "http://[::1]:9000/",
		"192.168.1.5:9000":   "http://192.168.1.5:9000/",
		"shack.local:9000":   "http://shack.local:9000/",
		"no address at all":  "",
		"127.0.0.1:9000\x00": "",
	} {
		if got, err := pageURL(addr); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v, want %q", addr, got, err, want)
		}
	}
}

// With words an AppImage is the patcc command, and on another system patcc
// without words prints the help whatever the variables say.
func TestDesktopOnlyWithoutWordsInAnAppImage(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	r := d.start("version")
	r.end(0)
	if r.out.String() != "patcc 0.0.0-dev\n" {
		t.Errorf("version: %q", r.out.String())
	}
	_, help, _ := run("help")
	goos = "darwin"
	r = d.start()
	r.end(0)
	if r.out.String() != help {
		t.Errorf("without words: %q", r.out.String())
	}
	// Nor for the variables of another AppImage, as in a terminal that is one.
	goos = "linux"
	executable = func() (string, error) { return os.Args[0], nil }
	r = d.start()
	r.end(0)
	if r.out.String() != help {
		t.Errorf("in another AppImage's terminal: %q", r.out.String())
	}
	d.opened()
}
