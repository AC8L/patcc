package cli

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

// sharedBuffer takes what a command prints. "patcc http" writes its own lines and
// those of its log from two goroutines, as it may to a terminal or a file.
type sharedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *sharedBuffer) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *sharedBuffer) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// run calls Main with no input and returns what it printed.
func run(args ...string) (code int, out, errOut string) {
	var o, e sharedBuffer
	code = Main(args, strings.NewReader(""), &o, &e)
	return code, o.String(), e.String()
}

func TestVersion(t *testing.T) {
	c, out, errOut := run("version")
	if c != 0 || out != "patcc 0.0.0-dev\n" || errOut != "" {
		t.Errorf("version: code %d, out %q, err %q", c, out, errOut)
	}
}

func TestHelpListsCommands(t *testing.T) {
	c, out, _ := run("help")
	if c != 0 {
		t.Errorf("help: code %d", c)
	}
	for _, want := range []string{"http", "status", "models", "ports", "add", "edit", "remove",
		"on", "off", "restart", "move", "output", "log", "pat", "version", "help", "install", "uninstall", "stop",
		"audio", "bind", "unbind", "modem", "use"} {
		if !strings.Contains(out, "\n  "+want+" ") {
			t.Errorf("help: %q has no line for %q", out, want)
		}
	}
}

func TestNoArgsPrintsHelp(t *testing.T) {
	_, help, _ := run("help")
	c, out, _ := run()
	if c != 0 || out != help {
		t.Errorf("no arguments: code %d, out %q, want %q", c, out, help)
	}
}

func TestUnknownCommand(t *testing.T) {
	for _, args := range [][]string{{"nope"}, {"help", "nope"}} {
		c, out, errOut := run(args...)
		if c != 2 || out != "" || !strings.Contains(errOut, `unknown command "nope"`) {
			t.Errorf("%v: code %d, out %q, err %q", args, c, out, errOut)
		}
	}
}

func TestHelpForCommand(t *testing.T) {
	c, out, _ := run("help", "version")
	if c != 0 || !strings.Contains(out, "patcc version") {
		t.Errorf("help version: code %d, out %q", c, out)
	}
}

func TestExtraArguments(t *testing.T) {
	for _, args := range [][]string{{"version", "extra"}, {"help", "version", "extra"}} {
		c, out, errOut := run(args...)
		if c != 2 || out != "" || !strings.Contains(errOut, "usage: patcc") {
			t.Errorf("%v: code %d, out %q, err %q", args, c, out, errOut)
		}
	}
}

// "patcc help COMMAND" says more than the one line of the list, in lines that
// fit a terminal, and where the options are.
func TestHelpTellsMore(t *testing.T) {
	for name := range commands {
		c, out, _ := run("help", name)
		if c != 0 || more[name] == "" || !strings.Contains(out, more[name]) {
			t.Errorf("help %s: code %d, out %q, wants the text of more[%q]", name, c, out, name)
		}
		for _, line := range strings.Split(more[name], "\n") {
			if len(line) > 80 {
				t.Errorf("help %s: a line of %d characters: %q", name, len(line), line)
			}
		}
		if hasOptions := name != "help" && name != "version" && name != "uninstall"; hasOptions != strings.Contains(out, `"patcc `+name+` --help" lists the options.`) {
			t.Errorf("help %s: %q names the options: want %v", name, out, hasOptions)
		}
	}
	for name := range more {
		if _, ok := commands[name]; !ok {
			t.Errorf("more[%q] is for no command", name)
		}
	}
	_, out, _ := run("help", "http")
	for _, want := range []string{"--with-pat", "PATCC_WITH_PAT", "Ctrl-C", "127.0.0.1:8090"} {
		if !strings.Contains(out, want) {
			t.Errorf("help http: %q lacks %q", out, want)
		}
	}
	_, out, _ = run("help")
	for _, want := range []string{"patcc help COMMAND", "man ./man/patcc.1", "github.com/AC8L/patcc"} {
		if !strings.Contains(out, want) {
			t.Errorf("help: %q lacks %q", out, want)
		}
	}
	// With --help the options follow, so they are not pointed to.
	_, out, _ = run("status", "--help")
	if !strings.Contains(out, more["status"]) || strings.Contains(out, "lists the options") || !strings.Contains(out, "--json") {
		t.Errorf("status --help: %q", out)
	}
}
