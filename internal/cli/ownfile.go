package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/AC8L/patcc/internal/install"
)

// ownFile is the file that this patcc is: what a service file names and what a
// person starts. Symlinks are resolved. It is the only caller of executable.
func ownFile() (string, error) {
	exe, err := executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", fmt.Errorf("cannot tell where patcc is: %w", err)
	}
	return exe, nil
}

// lasting says why a program at this file will not stay there, or nil.
func lasting(exe string) error {
	for _, folder := range passingFolders() {
		if resolved, err := filepath.EvalSymlinks(folder); err == nil {
			folder = resolved
		}
		if rel, err := filepath.Rel(folder, exe); err == nil && filepath.IsLocal(rel) {
			return fmt.Errorf("%s is in a temporary folder or in Go's build cache, as with \"go run\".\n"+
				"Build or copy patcc to a lasting place first, and run install from there.", exe)
		}
	}
	return nil
}

// running is this patcc, for the service. It was started with this address, in
// effect, and this option.
func running(addr string, withPat bool) install.Running {
	exe, exeErr := ownFile()
	run := install.Running{Params: runParams(exe, addr, withPat, environ(), os.Getenv("PATH"))}
	if run.Refusal = install.Supported(goos); run.Refusal != nil {
		return run
	}
	m, err := machine("", newPageRunner())
	if err == nil {
		run.Machine = m
	}
	switch {
	case isRoot():
		run.Refusal = errors.New("patcc runs with administrator rights. Start it as an ordinary user to set this.")
	case err != nil:
		run.Refusal = err
	case exeErr != nil:
		run.Refusal = exeErr
	default:
		if run.Refusal = lasting(exe); run.Refusal == nil {
			run.Refusal = checkAddr(addr, strconv.Quote(addr)) // with port 0 each start has another
		}
	}
	return run
}

// runParams are those of a patcc with this address, in effect, and this option.
// A folder or program that the variables give as a relative path is made a full
// one, because a service starts in another folder.
func runParams(exe, addr string, withPat bool, environment []string, path string) install.Params {
	if addr == defaultAddr {
		addr = ""
	}
	p := install.Params{Exe: exe, Addr: addr, WithPat: withPat, Path: path}
	for _, v := range environment {
		name, value, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(name, "PATCC_") || name == "PATCC_ADDR" || value == "" {
			continue
		}
		var isPath bool
		switch name {
		case "PATCC_CONFIG_DIR", "PATCC_STATE_DIR", "PATCC_HAMLIB_DIR":
			isPath = true
		case "PATCC_PAT_BIN", "PATCC_XARA_BIN":
			// A bare name is looked for on the PATH.
			isPath = strings.Contains(filepath.ToSlash(value), "/")
		}
		if isPath {
			// This fails only when the working folder is gone; then the value
			// stays as it is.
			if full, err := filepath.Abs(value); err == nil {
				value = full
			}
		}
		p.Env = append(p.Env, name+"="+value)
	}
	slices.Sort(p.Env)
	return p
}
