package cli

import (
	"cmp"
	"context"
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
	"time"

	"github.com/AC8L/patcc/internal/dirs"
	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/install"
)

// execRunner runs the system's commands.
type execRunner struct{}

func (execRunner) Run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

// limitedRunner runs the system's commands and ends one that takes longer than
// limit.
type limitedRunner struct{ limit time.Duration }

func (r limitedRunner) Run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), r.limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second // a child of the command may hold its output open
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("no answer within %v", r.limit)
	}
	return string(out), err
}

// What install, uninstall and http take from the machine. Tests replace all of it, so
// that they cannot change this machine's services.
var (
	newRunner      = func() install.Runner { return execRunner{} }
	newPageRunner  = func() install.Runner { return limitedRunner{20 * time.Second} } // for the running service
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
func machine(name string, runner install.Runner) (install.Machine, error) {
	_, inside, _ := ownAppImage()
	m := install.Machine{GOOS: goos, AppImage: inside, Admin: name != "", Runner: runner}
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

// forUser are the checks of --user, which name gives, for a command that leads
// to this level. When it returns false the command ends with code.
func (c *cmdline) forUser(name string, to install.Level) (code int, ok bool) {
	if !c.flags.Changed("user") {
		return exitDone, true
	}
	if name == "" {
		return c.usage("--user needs the name of a user"), false
	}
	_, inside, _ := ownAppImage()
	if refusal := (install.Machine{GOOS: goos, AppImage: inside}).AdminRefusal(to); refusal != "" {
		return c.end(errors.New(refusal)), false
	}
	return exitDone, true
}

// errAsRoot refuses root what is about the start of the patcc of whoever runs the
// command. Under sudo that is root's: it would look like a success, and could
// leave a file of root's in the operator's home folder.
var errAsRoot = errors.New("Run this as yourself, without sudo. It sets up, takes back or shows the start of patcc\n" +
	"for the user who runs it, and patcc does not run with administrator rights. Nothing was done.")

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
	if c.flags.Changed("show") && !*show { // it would install
		return c.usage("--show cannot be false; leave it out to install")
	}
	if *show {
		if isRoot() {
			return c.end(errAsRoot)
		}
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
	if code, ok := c.forUser(*name, install.Login); !ok {
		return code
	}
	notBoot := c.flags.Changed("boot") && !*boot
	if *name == "" && (*noStart || notBoot) && isRoot() {
		return c.end(errAsRoot)
	}

	exe, err := ownFile()
	image, inside, _ := ownAppImage() // that its file is gone is in err
	if err == nil {
		err = unpackedRefusal(image)
	}
	if err == nil {
		err = lasting(exe, "Build or copy patcc to a lasting place first, and run install from there.")
	}
	if err != nil {
		return c.end(err)
	}
	if lingerOnly && !isRoot() {
		return c.end(fmt.Errorf("only root can do this for another user. The command for that:\n  sudo %s install --boot --user %s",
			install.ShellWord(exe), install.ShellWord(*name)))
	}
	var environment []string
	for name, value := range given {
		if name != "PATH" {
			environment = append(environment, name+"="+value)
		}
	}
	p := runParams(exe, addr, *withPat, environment, cmp.Or(given["PATH"], env.Getenv("PATH")))
	p.Addr = addr // the default one too, if it was given
	p.AppImage = inside

	endLinger := goos == "linux" && notBoot
	armOnly := *noStart || *name != "" || goos == "windows"
	var m install.Machine
	if armOnly || endLinger {
		if m, err = machine(*name, newRunner()); err != nil {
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

	// An administrator's command would leave a file of root's.
	var log *changeLog
	if *name == "" {
		log = c.changeLog(p.Env)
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
	log.add(messages)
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
	m, err := machine("", newRunner())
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
	if code, ok := c.forUser(*name, install.Off); !ok {
		return code
	}
	if *name == "" && *noStop && isRoot() {
		return c.end(errAsRoot)
	}
	var log *changeLog
	if *name == "" {
		log = c.changeLog(nil)
	}
	var messages []string
	var err error
	if *noStop || *name != "" || goos == "windows" {
		var m install.Machine
		if m, err = machine(*name, newRunner()); err != nil {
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
	log.add(messages)
	return c.report(messages, err)
}

// changeLog is patcc.log for the line about what a command changed.
type changeLog struct {
	c      *cmdline
	file   string
	before install.Level // "" when it cannot be read
}

// changeLog is asked for before the change. It is that of the state folder of
// the patcc with these variables, and nil without a patcc.log there: the
// command makes no file.
func (c *cmdline) changeLog(variables []string) *changeLog {
	state, err := dirs.State(func(name string) string {
		for _, v := range variables {
			if value, ok := strings.CutPrefix(v, name+"="); ok {
				return value
			}
		}
		return c.env.Getenv(name)
	})
	if err != nil {
		return nil
	}
	file := filepath.Join(state, eventlog.FileName)
	if _, err := os.Stat(file); err != nil {
		return nil
	}
	return &changeLog{c: c, file: file, before: levelNow()}
}

// levelNow is the level that the system has, or "" when it cannot be read.
func levelNow() install.Level {
	if m, err := machine("", newRunner()); err == nil {
		if status, err := m.Read(); err == nil {
			return status.Level
		}
	}
	return ""
}

// add writes what these messages say was changed. What was off and stays off is
// no change of when patcc starts.
func (l *changeLog) add(messages []string) {
	changes := changed(messages)
	if l == nil || len(changes) == 0 {
		return
	}
	// The system knows better than the options: lingering may have been on before.
	now := levelNow()
	if l.before == install.Off && now == install.Off {
		return
	}
	level := "not known"
	if now != "" {
		level = levelWords(now)
	}
	// A log that is full is left for the running patcc to put aside.
	log, _ := eventlog.Open(eventlog.Options{Path: l.file, MaxBytes: math.MaxInt64})
	log.Add("", "start with the computer: now %s, by \"patcc %s\"; %s", level, l.c.name, strings.Join(changes, "; "))
	if err := log.Close(); err != nil {
		fmt.Fprintln(l.c.env.Stderr, "the change could not be written to the log:", err)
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
