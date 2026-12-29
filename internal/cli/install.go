package cli

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/AC8L/patcc/internal/dirs"
	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/install"
	"github.com/spf13/pflag"
)

// execRunner runs the system's commands.
type execRunner struct{}

func (execRunner) Run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

// What install, uninstall and http --no-window take from the machine. Tests replace all of it, so
// that they cannot change this machine's services.
var (
	newRunner      = func() install.Runner { return execRunner{} }
	loginEntries   = install.SystemLoginEntries
	currentUser    = user.Current
	lookupUser     = user.Lookup
	isRoot         = func() bool { return os.Geteuid() == 0 }
	goos           = runtime.GOOS
	executable     = os.Executable
	homeDir        = os.UserHomeDir
	environ        = os.Environ
	passingFolders = defaultPassingFolders
)

// defaultPassingFolders are where a program does not stay: the temporary
// folders, and Go's build cache, from which "go run" also runs.
func defaultPassingFolders() []string {
	folders := []string{os.TempDir()}
	if runtime.GOOS != "windows" {
		folders = append(folders, "/tmp")
	}
	if cache := os.Getenv("GOCACHE"); cache != "" {
		folders = append(folders, cache)
	}
	if cache, err := os.UserCacheDir(); err == nil {
		folders = append(folders, filepath.Join(cache, "go-build"))
	}
	return folders
}

// machine is this system as the operator's patcc sees it. With a name, an
// administrator acts for that user.
func machine(name string) (install.Machine, error) {
	m := install.Machine{GOOS: goos, Admin: name != "", Runner: newRunner()}
	var u *user.User
	var err error
	if m.Admin {
		if u, err = lookupUser(name); err != nil {
			return m, fmt.Errorf("cannot find the user %q: %w", name, err)
		}
		m.Home = u.HomeDir
	} else {
		if u, err = currentUser(); err != nil {
			return m, fmt.Errorf("cannot tell which user you are: %w", err)
		}
		if m.Home, err = homeDir(); err != nil {
			return m, err
		}
	}
	// Without a name loginctl would act for its caller, and without a home folder
	// the service file would land in the folder patcc is run from.
	if u.Username == "" || m.Home == "" {
		return m, errors.New("the system does not give the user's name or home folder, and patcc needs both")
	}
	m.User = install.User{Name: u.Username, ID: u.Uid, Group: u.Gid}
	if goos == "windows" {
		m.Entries = loginEntries()
	}
	return m, nil
}

// givenVariables are those of --env, by name; of one given twice the last counts,
// as with "patcc http". Its errors do not quote what was given, which may be a
// value.
func givenVariables(given []string) (map[string]string, error) {
	variables := map[string]string{}
	for _, v := range given {
		name, value, ok := strings.Cut(v, "=")
		switch {
		case !ok:
			return nil, errors.New("--env takes PATCC_NAME=VALUE or PATH=VALUE")
		case name != "PATH" && !strings.HasPrefix(name, "PATCC_"):
			return nil, fmt.Errorf("--env takes PATCC_ variables and PATH, not %q", name)
		}
		variables[name] = value
	}
	return variables, nil
}

// unseenVariables is what to say of the PATCC_ variables that were not given
// with --env, or "". It names them and never their values.
func unseenVariables(environment []string, given map[string]string) string {
	var names []string
	for _, v := range environment {
		name, _, _ := strings.Cut(v, "=")
		if _, ok := given[name]; !ok && strings.HasPrefix(name, "PATCC_") {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	return "Note: the service will not see these variables set here: " + strings.Join(names, ", ") +
		". Use the settings on the page, or \"patcc settings\", instead."
}

// checkAddr says what is wrong with the page's address, on which the service
// would fail at every start. what is how to name the address.
func checkAddr(addr, what string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("the address %s is not HOST:PORT", what)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return fmt.Errorf("the port of %s is not a number from 1 to 65535", what)
	}
	return nil
}

// forUser are the checks of --user, which name gives: "" without it. When it
// returns false the command ends with code.
func (c *cmdline) forUser(name string) (code int, ok bool) {
	switch {
	case !c.flags.Changed("user"):
		return exitDone, true
	case name == "":
		return c.usage("--user needs the name of a user"), false
	case goos == "windows" || isRoot(): // Windows itself refuses who may not
		return exitDone, true
	}
	return c.end(fmt.Errorf("only an administrator can do this for another user. The command for that:\n  %s",
		c.withSudo())), false
}

// withSudo is this command line for root. Of a variable only the name is in it.
func (c *cmdline) withSudo() string {
	exe, err := ownFile()
	if err != nil {
		exe = "patcc"
	}
	words := []string{"sudo", install.ShellWord(exe), c.name}
	c.flags.Visit(func(f *pflag.Flag) {
		option, value := "--"+f.Name, f.Value.String()
		switch f.Value.Type() {
		case "bool":
			if value != "true" {
				option += "=" + value
			}
			words = append(words, option)
		case "stringArray":
			all, _ := c.flags.GetStringArray(f.Name)
			for _, v := range all {
				name, _, _ := strings.Cut(v, "=")
				words = append(words, option, install.ShellWord(name+"=VALUE"))
			}
		default:
			words = append(words, option, install.ShellWord(value))
		}
	})
	return strings.Join(words, " ")
}

// report prints what was done, and ends the command.
func (c *cmdline) report(messages []string, err error) int {
	for _, m := range messages {
		fmt.Fprintln(c.env.Stdout, m)
	}
	return c.end(err)
}

func runInstall(env *Env, args []string) int {
	c := newCmdline(env, "install")
	withPat := c.flags.Bool("with-pat", false, "start Pat too")
	boot := c.flags.Bool("boot", false, "Linux: start when the machine starts, before anyone logs in; "+
		"--boot=false: only at login")
	c.flags.StringVarP(&c.addr, "addr", "a", "", "address of the page (default "+defaultAddr+")")
	variables := c.flags.StringArray("env", nil, "a PATCC_ variable or PATH for the service, as NAME=VALUE")
	noStart := c.flags.Bool("no-start", false, "set up the next start only, and start nothing now")
	name := c.flags.String("user", "", "as an administrator: set it up for the user NAME")
	show := c.flags.Bool("show", false, "show what is set up, and change nothing")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	if c.flags.Changed("show") && c.flags.NFlag() > 1 {
		return c.usage("--show goes alone")
	}
	if *show {
		return c.showInstalled()
	}
	given, err := givenVariables(*variables)
	if err != nil {
		return c.usage("%v", err)
	}
	addr, what := c.addr, strconv.Quote(c.addr)
	if addr == "" {
		addr, what = given["PATCC_ADDR"], "in PATCC_ADDR"
	}
	if addr != "" {
		if err := checkAddr(addr, what); err != nil {
			return c.usage("%v", err)
		}
	}
	// The administrator only turns lingering on: the rest is in a unit that the
	// user has set up.
	lingerOnly := goos == "linux" && *name != ""
	if lingerOnly && (!*boot || c.flags.NFlag() > 2) {
		return c.usage("on Linux --user goes with --boot alone")
	}

	exe, err := ownFile()
	if err == nil {
		err = lasting(exe)
	}
	if err != nil {
		return c.end(err)
	}
	if code, ok := c.forUser(*name); !ok {
		return code
	}
	var environment []string
	for name, value := range given {
		if name != "PATH" {
			environment = append(environment, name+"="+value)
		}
	}
	p := runParams(exe, addr, *withPat, environment, cmp.Or(given["PATH"], env.Getenv("PATH")))
	p.Addr = addr // the default one too, if it was given

	endLinger := goos == "linux" && c.flags.Changed("boot") && !*boot
	armOnly := *noStart || *name != "" || goos == "windows"
	var m install.Machine
	if armOnly || endLinger {
		if m, err = machine(*name); err != nil {
			return c.end(err)
		}
		m.EndLinger = endLinger
	}
	if note := unseenVariables(environ(), given); note != "" && !lingerOnly {
		fmt.Fprintln(env.Stdout, note)
	}
	if goos == "windows" && given["PATH"] != "" {
		fmt.Fprintln(env.Stdout, "Note: the PATH given with --env is not used. Windows gives patcc the user's own at login.")
	}

	var messages []string
	if armOnly {
		messages, err = armed(m, p, *boot)
	} else {
		var home string
		if home, err = homeDir(); err != nil {
			return c.end(err)
		}
		messages, err = install.Install(goos, p, home, newRunner(), *boot)
		if err == nil && endLinger {
			var more []string
			more, err = m.EndLingering()
			messages = append(messages, more...)
		}
	}
	if !m.Admin {
		c.logChange(messages, p.Env)
	}
	return c.report(messages, err)
}

// armed has the system start p from the next time on, at boot where that is
// asked for and offered.
func armed(m install.Machine, p install.Params, boot bool) ([]string, error) {
	level := install.Login
	var refusal []string
	if boot {
		if text := m.BootRefusal(); text != "" {
			refusal = []string{text}
		} else {
			level = install.Boot
		}
	}
	messages, err := m.Arm(p, level)
	messages = append(refusal, messages...)
	if err == nil && m.GOOS == "windows" {
		if m.Admin {
			messages = append(messages, "patcc starts when "+m.User.Name+" logs in next.")
		} else {
			messages = append(messages, "patcc starts when you log in next. To start it now: patcc http")
		}
	}
	return messages, err
}

// showInstalled is "patcc install --show".
func (c *cmdline) showInstalled() int {
	m, err := machine("")
	if err != nil {
		return c.end(err)
	}
	status, err := m.Read()
	if err != nil {
		return c.end(err)
	}
	lines := []string{"Start with the computer: " + levelWords(status.Level)}
	switch {
	case status.SetUp != nil:
		lines = append(lines, "Set up: "+status.SetUp.Words())
	case status.Level != install.Off:
		lines = append(lines, "Set up: in a way that patcc does not write, so it cannot say more")
	}
	for _, text := range []string{status.Note, m.BootRefusal()} {
		if text != "" {
			lines = append(lines, text)
		}
	}
	return c.report(lines, nil)
}

func levelWords(level install.Level) string {
	if level == install.Off {
		return "off"
	}
	return "at " + string(level)
}

func runUninstall(env *Env, args []string) int {
	c := newCmdline(env, "uninstall")
	noStop := c.flags.Bool("no-stop", false, "take back the next start only, and stop nothing now")
	name := c.flags.String("user", "", "as an administrator: take it back for the user NAME")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	if code, ok := c.forUser(*name); !ok {
		return code
	}
	var messages []string
	var m install.Machine
	var err error
	if *noStop || *name != "" || goos == "windows" {
		if m, err = machine(*name); err != nil {
			return c.end(err)
		}
		messages, err = m.Disarm()
		// Lingering stays on, since others may rely on it, and that is said.
		if err == nil && goos == "linux" {
			if status, err := m.Read(); err == nil && status.Note != "" {
				messages = append(messages, status.Note)
			}
		}
	} else {
		var home string
		if home, err = homeDir(); err != nil {
			return c.end(err)
		}
		messages, err = install.Uninstall(goos, home, newRunner())
	}
	if !m.Admin {
		c.logChange(messages, nil)
	}
	return c.report(messages, err)
}

// logChange writes what the command changed to patcc.log in the state folder,
// that of the patcc with these variables. It makes no file: without one, no
// patcc has run here.
func (c *cmdline) logChange(messages, variables []string) {
	changes := changed(messages)
	if len(changes) == 0 {
		return
	}
	state, err := dirs.State(func(name string) string {
		for _, v := range variables {
			if value, ok := strings.CutPrefix(v, name+"="); ok {
				return value
			}
		}
		return c.env.Getenv(name)
	})
	if err != nil {
		return
	}
	file := filepath.Join(state, eventlog.FileName)
	if _, err := os.Stat(file); err != nil {
		return
	}
	// The system knows better than the options: lingering may have been on before.
	level := "not known"
	if m, err := machine(""); err == nil {
		if status, err := m.Read(); err == nil {
			level = levelWords(status.Level)
		}
	}
	// A log that is full is left for the running patcc to put aside: this
	// command makes no file.
	log, _ := eventlog.Open(eventlog.Options{Path: file, MaxBytes: math.MaxInt64})
	log.Add("", "start with the computer: now %s, by \"patcc %s\"; %s", level, c.name, strings.Join(changes, "; "))
	if err := log.Close(); err != nil {
		fmt.Fprintln(c.env.Stderr, "the change could not be written to the log:", err)
	}
}

// changed is what these messages say was written, removed and run, or nothing
// when none of it changed anything. What a command answered is left out.
func changed(messages []string) []string {
	var all []string
	some := false
	for _, m := range messages {
		if strings.HasPrefix(m, "wrote ") || strings.HasPrefix(m, "removed ") {
			all = append(all, m)
			some = true
		}
		if !strings.HasPrefix(m, "ran: ") || strings.HasPrefix(m, "ran: launchctl print ") {
			continue // the second only asks
		}
		command, _, failed := strings.Cut(m, " (it failed")
		if !failed {
			command, failed = strings.CutSuffix(m, " (failed)")
		}
		if failed {
			command += " (failed)"
		} else if !strings.HasSuffix(command, " daemon-reload") { // alone, it changes nothing
			some = true
		}
		all = append(all, command)
	}
	if !some {
		return nil
	}
	return all
}
