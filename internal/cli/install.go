package cli

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/AC8L/patcc/internal/install"
)

// execRunner runs the system's commands.
type execRunner struct{}

func (execRunner) Run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

// What install and uninstall take from the machine. Tests replace all of it, so
// that they cannot change this machine's services.
var (
	newRunner      = func() install.Runner { return execRunner{} }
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

// lastingExecutable is the path of the running program, with symlinks resolved.
// A program that will not stay there is an error.
func lastingExecutable() (string, error) {
	exe, err := executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", fmt.Errorf("cannot tell where patcc is: %w", err)
	}
	for _, folder := range passingFolders() {
		if resolved, err := filepath.EvalSymlinks(folder); err == nil {
			folder = resolved
		}
		if rel, err := filepath.Rel(folder, exe); err == nil && filepath.IsLocal(rel) {
			return "", fmt.Errorf("%s is in a temporary folder or in Go's build cache, as with \"go run\".\n"+
				"Build or copy patcc to a lasting place first, and run install from there.", exe)
		}
	}
	return exe, nil
}

// unseenVariables is what to say of the PATCC_ variables, or "". It names them
// and never their values.
func unseenVariables(environment []string) string {
	var names []string
	for _, v := range environment {
		if name, _, _ := strings.Cut(v, "="); strings.HasPrefix(name, "PATCC_") {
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
	boot := c.flags.Bool("boot", false, "Linux: start when the machine starts, before anyone logs in")
	c.flags.StringVarP(&c.addr, "addr", "a", "", "address of the page (default "+defaultAddr+")")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	if c.addr != "" {
		_, port, err := net.SplitHostPort(c.addr)
		if err != nil {
			return c.usage("the address %q is not HOST:PORT", c.addr)
		}
		// The service would fail on it at every start.
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return c.usage("the port of %q is not a number from 1 to 65535", c.addr)
		}
	}
	exe, err := lastingExecutable()
	if err != nil {
		return c.end(err)
	}
	home, err := homeDir()
	if err != nil {
		return c.end(err)
	}
	if note := unseenVariables(environ()); note != "" {
		fmt.Fprintln(env.Stdout, note)
	}
	p := install.Params{Exe: exe, WithPat: *withPat, Addr: c.addr, Path: env.Getenv("PATH")}
	return c.report(install.Install(goos, p, home, newRunner(), *boot))
}

func runUninstall(env *Env, args []string) int {
	c := newCmdline(env, "uninstall")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	home, err := homeDir()
	if err != nil {
		return c.end(err)
	}
	return c.report(install.Uninstall(goos, home, newRunner()))
}
