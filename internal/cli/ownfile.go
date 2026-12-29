package cli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/AC8L/patcc/internal/dirs"
	"github.com/AC8L/patcc/internal/install"
)

// ownFile is the file that this patcc is: what a service file names and what a
// person starts. Inside an AppImage that is the .AppImage: its mount is another
// one at every start. Symlinks are resolved. Whoever needs patcc's file asks
// ownFile. Only it and ownAppImage, which tells whether there is an AppImage,
// call executable.
func ownFile() (string, error) {
	image, inside, err := ownAppImage()
	exe := image.File
	if !inside {
		exe, err = executable()
	}
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", fmt.Errorf("cannot tell where patcc is: %w", err)
	}
	return exe, nil
}

// lasting says why a program at this file will not stay there, or nil. advice is
// what to do about it.
func lasting(exe, advice string) error {
	for _, folder := range passingFolders() {
		if resolved, err := filepath.EvalSymlinks(folder); err == nil {
			folder = resolved
		}
		if rel, err := filepath.Rel(folder, exe); err == nil && filepath.IsLocal(rel) {
			return fmt.Errorf("%s is in a temporary folder or in Go's build cache, as with \"go run\".\n%s",
				exe, advice)
		}
	}
	return nil
}

// unpackedRefusal says why a patcc in this AppImage cannot be set up, or nil.
// Unpacked, the AppImage's runtime is the service's main process and patcc its
// child, and at a stop only the main process is signalled.
func unpackedRefusal(image appImage) error {
	if image.File == "" || image.Mounted {
		return nil
	}
	return errors.New("This AppImage runs unpacked, because this system cannot mount it. patcc could not be stopped " +
		"properly as a service. Install the package fuse3, or take the archive for Linux.")
}

// running is this patcc, for the service. It was started with this address, in
// effect, and this option.
func running(addr string, withPat bool) install.Running {
	exe, exeErr := ownFile()
	image, inside, _ := ownAppImage() // that its file is gone is in exeErr
	environment := slices.Concat(environ(), dirs.Moved(os.Getenv))
	run := install.Running{Params: runParams(exe, addr, withPat, environment, os.Getenv("PATH"))}
	run.Params.AppImage = inside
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
		if run.Refusal = unpackedRefusal(image); run.Refusal == nil {
			run.Refusal = pageRefusal(m, exe, addr)
		}
	}
	return run
}

// pageRefusal says why a patcc at this file and address cannot be set up from
// its page, or nil. It is read there, by someone who runs no install.
func pageRefusal(m install.Machine, exe, addr string) error {
	if err := lasting(exe, "Put patcc in a lasting folder and start it from there."); err != nil {
		return err
	}
	if text := m.ProgramRefusal(exe); text != "" {
		return errors.New(text + "\nPut patcc in another folder and start it from there.")
	}
	if _, port, err := net.SplitHostPort(addr); err == nil {
		if n, err := strconv.Atoi(port); err == nil && n == 0 {
			return fmt.Errorf("The address %q has the system choose another port at each start, so patcc cannot be "+
				"started at the same address again.\nStart patcc with a port from 1 to 65535 to set this.", addr)
		}
	}
	return checkAddr(addr, strconv.Quote(addr))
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
