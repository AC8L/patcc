package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AC8L/patcc/internal/dirs"
)

// Tests shorten these.
var (
	// askLimit is how long a patcc may take to answer before it counts as not
	// there.
	askLimit = 3 * time.Second

	// openLimit is how long xdg-open has to fail. One that goes on for longer has
	// become the browser, and what it ends with later says nothing.
	openLimit = 5 * time.Second
)

// runDesktop is patcc started from an AppImage without words, as by a
// double-click: it opens the page of the patcc that runs, or else serves one
// with Pat and opens that.
func runDesktop(env *Env) int {
	if url := answeringPage(env); url != "" {
		sayUnlessOpened(env, url, openPage(env, url))
		return exitDone
	}
	return serve(env, []string{"--with-pat"}, func(addr net.Addr) {
		url, err := pageURL(addr.String())
		if err != nil { // the page is served at it, so this does not happen
			fmt.Fprintln(env.Stderr, err)
			return
		}
		opened := startBrowser(env, url)
		go func() { sayUnlessOpened(env, url, opened()) }()
	})
}

// answeringPage is the page of a patcc that answers at the usual address, or
// that of PATCC_ADDR, or at the one that the running patcc has noted in the
// state folder. It is "" if none answers.
func answeringPage(env *Env) string {
	addresses := []string{address("", env.Getenv)}
	if state, err := dirs.State(env.Getenv); err == nil {
		if data, err := os.ReadFile(filepath.Join(state, addressFileName)); err == nil {
			addresses = append(addresses, notedAddress(data))
		}
	}
	asked := ""
	for _, addr := range addresses {
		url, err := pageURL(addr)
		if err != nil || url == asked {
			continue
		}
		asked = url
		if isPatcc(addr, url) {
			return url
		}
	}
	return ""
}

// notedAddress is the address in patcc.address, or "" if it is not one that
// patcc writes: an IP address with a port. A name could lead to any computer.
func notedAddress(data []byte) string {
	addr := strings.TrimSpace(string(data))
	// Unlike net.ParseIP this knows the zone of an address, as in fe80::1%eth0.
	if at, err := netip.ParseAddrPort(addr); err != nil || at.Port() == 0 {
		return ""
	}
	return addr
}

// isPatcc says whether a patcc answers at url, the page of addr. Another program
// may answer there with JSON of its own.
func isPatcc(addr, url string) bool {
	var state struct {
		PatEntries json.RawMessage `json:"pat_entries"`
	}
	_, err := newClient(addr, strings.TrimSuffix(url, "/"), askLimit).get("/api/state", &state)
	return err == nil && state.PatEntries != nil
}

// pageURL is the address of the page for a browser on this machine. An address
// that stands for every network interface is no place to go to.
func pageURL(addr string) (string, error) {
	if host, port, err := net.SplitHostPort(addr); err == nil && net.ParseIP(host).IsUnspecified() {
		addr = net.JoinHostPort("127.0.0.1", port)
	}
	base, err := baseURL(addr)
	if err != nil {
		return "", err
	}
	return base + "/", nil
}

// sayUnlessOpened says where the page is if err is why it was not opened.
func sayUnlessOpened(env *Env, url string, err error) {
	if err != nil {
		fmt.Fprintf(env.Stderr, "The page could not be opened in a browser. Open it yourself: %s\n", url)
	}
}

// openPage opens url in the browser of the desktop, and waits no longer than
// openLimit to see whether that works.
func openPage(env *Env, url string) error { return startBrowser(env, url)() }

// startBrowser starts xdg-open with url and returns at once. opened waits, no
// longer than openLimit, and tells whether it worked. xdg-open may go on after
// that, and after patcc's end.
func startBrowser(env *Env, url string) (opened func() error) {
	// Without a desktop xdg-open might start a text browser in the terminal.
	if env.Getenv("DISPLAY") == "" && env.Getenv("WAYLAND_DISPLAY") == "" {
		return func() error { return errors.New("there is no desktop") }
	}
	cmd := exec.Command("xdg-open", url) // its output goes nowhere
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return func() error { return err }
	}
	limit := time.After(openLimit)
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	return func() error {
		select {
		case err := <-ended:
			return err
		case <-limit:
			return nil
		}
	}
}
