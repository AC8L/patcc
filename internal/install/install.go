// Package install makes "patcc http" start at login: a launchd agent on macOS,
// a systemd user unit on Linux.
package install

import (
	"cmp"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// Params is what the service file is made of.
type Params struct {
	Exe     string // the program, at a lasting place
	WithPat bool
	Addr    string // the address of the page, or "" for the default
	Path    string // PATH at the moment of install
	Home    string // the home folder, for launchd's log; Install sets it
}

// arguments are those of the program in the service file.
func (p Params) arguments() []string {
	args := []string{"http"}
	if p.Addr != "" {
		args = append(args, "-a", p.Addr)
	}
	if p.WithPat {
		args = append(args, "--with-pat")
	}
	return args
}

// stopSeconds is how long patcc has to end before it is killed: it unkeys the
// radios and stops its programs, which can take half a minute.
const stopSeconds = 45

// Runner runs a command and returns what it printed.
type Runner interface {
	Run(name string, args ...string) (string, error)
}

// The user's number and name. They are replaced in tests.
var (
	userID   = os.Getuid
	userName = func() string {
		if u, err := user.Current(); err == nil && u.Username != "" {
			return u.Username
		}
		return os.Getenv("USER")
	}
)

// done collects what was done, one message for each file and command.
type done struct {
	runner   Runner
	messages []string
}

func (d *done) say(format string, args ...any) {
	d.messages = append(d.messages, fmt.Sprintf(format, args...))
}

// run runs a command that must succeed.
func (d *done) run(name string, args ...string) error {
	line := strings.Join(append([]string{name}, args...), " ")
	out, err := d.runner.Run(name, args...)
	if err != nil {
		d.say("ran: %s (failed)", line)
		return fmt.Errorf("%s: %w\n%s", line, err, strings.TrimSpace(out))
	}
	d.say("ran: %s", line)
	return nil
}

// try runs a command whose failure is no error, and says how it failed.
func (d *done) try(name string, args ...string) {
	line := strings.Join(append([]string{name}, args...), " ")
	out, err := d.runner.Run(name, args...)
	if err != nil {
		d.say("ran: %s (it failed, and this goes on: %s)", line,
			cmp.Or(strings.TrimSpace(out), err.Error()))
		return
	}
	d.say("ran: %s", line)
}

func (d *done) write(file, content string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		return err
	}
	d.say("wrote %s", file)
	return nil
}

func (d *done) remove(file string) error {
	if err := os.Remove(file); err != nil {
		return err
	}
	d.say("removed %s", file)
	return nil
}

func exists(file string) bool {
	_, err := os.Lstat(file)
	return err == nil
}

func unsupported(goos string) error {
	return fmt.Errorf("patcc cannot set up starting at login on %s", goos)
}

// Install writes the service file under home and has the system start it. With
// boot, on Linux, it also starts when nobody is logged in. The messages say
// what was done, also when there is an error.
func Install(goos string, p Params, home string, r Runner, boot bool) (messages []string, err error) {
	d := &done{runner: r}
	p.Home = home
	switch goos {
	case "darwin":
		err = d.installLaunchd(p, boot)
	case "linux":
		err = d.installSystemd(p, boot)
	case "windows":
		d.say("Nothing was installed. To start patcc when you log in, press Win+R, enter shell:startup, "+
			"and in the folder that opens make a shortcut with this target:\n  %s", windowsTarget(p))
		err = unsupported("Windows")
	default:
		err = unsupported(goos)
	}
	return d.messages, err
}

// Uninstall undoes Install. That nothing is installed is no error; that what is
// installed cannot be stopped is one.
func Uninstall(goos string, home string, r Runner) (messages []string, err error) {
	d := &done{runner: r}
	switch goos {
	case "darwin":
		err = d.uninstallLaunchd(home)
	case "linux":
		err = d.uninstallSystemd(home)
		// --boot may have turned it on, and others may rely on it.
		d.say("If patcc was installed with --boot, lingering is still on for your user. " +
			"If nothing else needs it: loginctl disable-linger")
	case "windows":
		d.say("Nothing was removed. If you added patcc to Startup, press Win+R, enter shell:startup, " +
			"and delete the shortcut.")
		err = unsupported("Windows")
	default:
		err = unsupported(goos)
	}
	return d.messages, err
}

func windowsTarget(p Params) string {
	return strings.Join(append([]string{`"` + p.Exe + `"`}, p.arguments()...), " ")
}
