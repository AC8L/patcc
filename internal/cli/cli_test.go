package cli

import (
	"bytes"
	"strings"
	"testing"
)

// run calls Main with no input and returns what it printed.
func run(args ...string) (code int, out, errOut string) {
	var o, e bytes.Buffer
	code = Main(args, strings.NewReader(""), &o, &e)
	return code, o.String(), e.String()
}

func TestVersion(t *testing.T) {
	c, out, errOut := run("version")
	if c != 0 || out != "patcc "+Version+"\n" || errOut != "" {
		t.Errorf("version: code %d, out %q, err %q", c, out, errOut)
	}
}

func TestHelpListsCommands(t *testing.T) {
	c, out, _ := run("help")
	if c != 0 {
		t.Errorf("help: code %d", c)
	}
	for _, want := range []string{"http", "status", "models", "ports", "add", "edit", "remove",
		"on", "off", "restart", "move", "output", "log", "pat", "version", "help", "install", "uninstall"} {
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
