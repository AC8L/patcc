//go:build !windows

// The start without words is for an AppImage, which only Linux runs. These
// tests pretend one, and need a system with signals and process groups.

package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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
	needsPS(t)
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
	// After every patcc of the test has ended, as start sees to, and before the
	// folders and variables above are gone.
	t.Cleanup(d.noChildren)
	return d
}

// noChildren ends the xdg-open that are left, which go on after patcc by design.
// Any other stand-in that is left is one that patcc did not stop.
func (d *aDesktop) noChildren() {
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		left, err := children()
		if err != nil {
			d.t.Errorf("cannot tell what is left running: %v", err)
			return
		}
		if len(left) == 0 {
			return
		}
		for pid, command := range left {
			if !strings.Contains(command, "xdg-open") && !strings.Contains(command, "defunct") {
				d.t.Errorf("patcc left process %d behind: %s", pid, command)
			}
			kill(pid)
		}
		if time.Now().After(end) {
			d.t.Errorf("still running: %v", left)
			return
		}
	}
}

// ps is looked for before any test puts a PATH of stand-ins in place.
var ps, errPS = exec.LookPath("ps")

// needsPS skips a test where nothing can tell what it leaves running.
func needsPS(t *testing.T) {
	t.Helper()
	if errPS != nil {
		t.Skipf("no ps here, to see whether a test leaves a program running: %v", errPS)
	}
}

// children are the stand-ins that run as children of this test process, with
// their command lines.
func children() (map[int]string, error) {
	out, err := exec.Command(ps, "-ww", "-A", "-o", "pid=,ppid=,args=").Output()
	if err != nil {
		return nil, err
	}
	found := map[int]string{}
	for line := range strings.Lines(string(out)) {
		words := strings.Fields(line)
		if len(words) < 3 || words[1] != strconv.Itoa(os.Getpid()) {
			continue
		}
		switch strings.Trim(filepath.Base(words[2]), "()[]") {
		case "xdg-open", "pat", "rigctl", "rigctld":
			if pid, err := strconv.Atoi(words[0]); err == nil {
				found[pid] = strings.Join(words[2:], " ")
			}
		}
	}
	return found, nil
}

func kill(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill() // an error if it has ended
	}
}

// unsafeStart says why a patcc that is started now with these variables could
// start a program of the machine that the test runs on, or "". Programs are
// looked for on the PATH of the test process, whatever getenv says.
func unsafeStart(getenv func(string) string) string {
	pat := getenv("PATCC_PAT_BIN")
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
	if getenv("PATCC_PAT_ADDR") == "" {
		return "no PATCC_PAT_ADDR: patcc would talk to the Pat at the default address"
	}
	return ""
}

// The guard of these tests must itself see what is not safe.
func TestDesktopGuard(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	if why := unsafeStart(os.Getenv); why != "" {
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
		if why := unsafeStart(os.Getenv); (why == "") != c.safe {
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

// start runs a command line, which is without words for a double-click. It
// keeps the variables that it is started with, and has ended when the test is
// over.
func (d *aDesktop) start(args ...string) *aRun {
	d.t.Helper()
	variables := map[string]string{}
	for _, v := range os.Environ() {
		name, value, _ := strings.Cut(v, "=")
		variables[name] = value
	}
	getenv := func(name string) string { return variables[name] }
	if why := unsafeStart(getenv); why != "" {
		d.t.Fatal(why)
	}
	r := &aRun{t: d.t, ended: make(chan struct{})}
	go func() {
		defer close(r.ended)
		r.code = dispatch(&Env{Stdin: strings.NewReader(""), Stdout: &r.out, Stderr: &r.errOut,
			Getenv: getenv, Carried: func() (carried.Set, error) { return carried.Set{}, nil }}, args)
	}()
	d.t.Cleanup(func() { d.quit(r) })
	return r
}

// quit ends a patcc that still runs, by the signal that a system stops it with:
// it is heard while patcc is starting too, and needs nothing that patcc said.
// If patcc does not end, neither may the test, which would give it back the
// variables and the PATH of this machine: then the whole test process ends.
func (d *aDesktop) quit(r *aRun) {
	// Until patcc listens for the signal, the test does, or it would end the test
	// process. Each one is awaited, so that none arrives after signal.Stop.
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, syscall.SIGTERM)
	defer signal.Stop(caught)
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		d.t.Error(err)
	}
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); {
		select {
		case <-r.ended:
			return
		default:
		}
		if err := self.Signal(syscall.SIGTERM); err != nil {
			d.t.Error(err)
		} else {
			<-caught
		}
		select {
		case <-r.ended:
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	page, _ := os.ReadFile(d.addressFile())
	left, err := children()
	fmt.Fprintf(os.Stderr, "FAIL: %s: patcc does not end; its page is at %q, its programs are %v (%v), which are killed.\nout %q\nerr %q\n",
		d.t.Name(), page, left, err, r.out.String(), r.errOut.String())
	for pid := range left {
		kill(pid)
	}
	os.Exit(1)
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
				openLimit = 100 * time.Millisecond
			}
			s, _ := serveWith(t, nil)
			t.Setenv("PATCC_ADDR", s.addr)
			page := "http://" + s.addr + "/"
			r := d.start()
			r.end(0)
			// patcc does not wait for an xdg-open that stays, so it may end before
			// that has written its note.
			eventually(t, func() bool { return len(d.browser.Opened(t)) > 0 })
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

// patcc writes an IP address with a port, and one newline after it. Nothing else
// in the file is asked, even where a patcc would answer.
func TestDesktopAsksOnlyWhatPatccWrites(t *testing.T) {
	asked := make(chan string, 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.Host + r.URL.Path
		io.WriteString(w, `{"pat_entries":[]}`)
	}))
	defer server.Close()
	addr := strings.TrimPrefix(server.URL, "http://")
	_, port, _ := strings.Cut(addr, ":")
	for name, content := range map[string]string{
		"a host name":            "localhost:" + port,
		"no host":                ":" + port,
		"a path after it":        addr + "/page",
		"text after it":          addr + " and more",
		"another line":           addr + "\n" + addr,
		"a name before it":       "user@" + addr,
		"a port by its name":     "127.0.0.1:http",
		"a port out of range":    "127.0.0.1:65536",
		"the port 0":             "127.0.0.1:0",
		"an address of no kind":  "127.0.0.1.1:" + port,
		"an address and no port": "127.0.0.1",
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesktop(t, testkit.BrowserOpens)
			if err := os.MkdirAll(d.state, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(d.addressFile(), []byte(content+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATCC_ADDR", nowhere)
			if got := answeringPage(&Env{Getenv: os.Getenv}); got != "" {
				t.Errorf("%q: found %s", content, got)
			}
			select {
			case url := <-asked:
				t.Errorf("%q: %s was asked", content, url)
			default:
			}
		})
	}

	for text, want := range map[string]string{
		"127.0.0.1:8090\n":    "127.0.0.1:8090",
		"127.0.0.1:8090":      "127.0.0.1:8090",
		"[::]:8090\n":         "[::]:8090",
		"[fe80::1%en0]:81\n":  "[fe80::1%en0]:81",
		"192.168.1.5:65535\n": "192.168.1.5:65535",
	} {
		if got := notedAddress([]byte(text)); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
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

// silentPat takes requests and answers none before answer is closed. A patcc
// that asks it is still starting until then.
func silentPat(t *testing.T) (url string, asked, answer chan struct{}) {
	t.Helper()
	asked, answer = make(chan struct{}, 100), make(chan struct{})
	pat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		select {
		case <-answer:
		case <-r.Context().Done():
		}
		http.Error(w, "no Pat", http.StatusNotFound)
	}))
	t.Cleanup(pat.Close)
	return pat.URL, asked, answer
}

// A patcc of these tests keeps the variables that it was started with. With
// the test process's own, one that a test leaves running would see those of the
// machine once the test is over, and so its Pat.
func TestDesktopKeepsItsEnvironment(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	r := d.start()
	page := r.page()
	eventually(t, func() bool { return len(d.pat.Starts(t)) == 1 })

	other := testkit.NewPatProgram(t, "1.1.0") // a stand-in too, in case it is started
	t.Setenv("PATCC_PAT_BIN", other.Path())
	t.Setenv("PATCC_PAT_ADDR", "http://127.0.0.1:"+strconv.Itoa(testkit.FreePort(t)))
	for _, action := range []string{"stop?confirm=1", "start"} {
		resp, err := http.Post(page+"api/pat/"+action, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Errorf("%s: %s", action, resp.Status)
		}
	}
	eventually(t, func() bool { return len(d.pat.Starts(t))+len(other.Starts(t)) == 2 })
	if starts := d.pat.Starts(t); len(starts) != 2 || starts[0] != starts[1] {
		t.Errorf("starts of the Pat that patcc was started with: %q", starts)
	}
	if starts := other.Starts(t); len(starts) != 0 {
		t.Errorf("starts of the Pat that the process names now: %q", starts)
	}
}

// Whatever a test sees of its patcc, the end of the test ends it: here nobody
// reads where the page is, and in one case it is never served.
func TestDesktopLeavesNoPatccRunning(t *testing.T) {
	needsPS(t)
	url, asked, _ := silentPat(t)
	for name, wait := range map[string]func(*aRun){
		"at once":        func(*aRun) {},
		"while starting": func(r *aRun) { eventually(r.t, func() bool { return len(asked) > 0 }) },
		"serving":        func(r *aRun) { r.page() },
	} {
		var r *aRun
		t.Run(name, func(t *testing.T) {
			d := newDesktop(t, testkit.BrowserOpens)
			if name == "while starting" {
				t.Setenv("PATCC_PAT_ADDR", url)
			}
			r = d.start()
			wait(r)
		})
		if r == nil { // the subtest ended before it had started one, and says why
			continue
		}
		select {
		case <-r.ended:
		default:
			t.Errorf("%s: patcc still runs", name)
		}
	}
}

// A second double-click while the first patcc is still starting, here because
// Pat's address does not answer yet: it ends, and the page is opened once, when
// the first serves it.
func TestDesktopSecondStartWhileStarting(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	askLimit = 300 * time.Millisecond
	url, asked, answer := silentPat(t)
	t.Setenv("PATCC_PAT_ADDR", url)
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
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	r := d.start()
	page := r.page()
	eventually(t, func() bool { return len(d.browser.Opened(t)) > 0 })
	answers(t, page)
	pid, err := strconv.Atoi(d.browser.PIDs(t)[0])
	if err != nil {
		t.Fatal(err)
	}
	if group, err := syscall.Getpgid(pid); err != nil || group != pid {
		t.Errorf("xdg-open is process %d in the group %d, %v", pid, group, err)
	}
	time.Sleep(3 * openLimit)
	r.stop()
	d.opened(page)
	if err := r.errOut.String(); strings.Contains(err, "browser") {
		t.Errorf("err %q", err)
	}
	if !proc.Alive(pid) {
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

// With words an AppImage is the patcc command.
func TestDesktopWithWords(t *testing.T) {
	d := newDesktop(t, testkit.BrowserOpens)
	r := d.start("version")
	r.end(0)
	if r.out.String() != "patcc 0.0.0-dev\n" {
		t.Errorf("version: %q", r.out.String())
	}
	d.opened()
}
