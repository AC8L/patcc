//go:build !windows

package proc

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// setup gives the child its own process group, so that Ctrl-C in a terminal
// reaches only patcc, which can then stop transmitting before it stops the
// child.
func setup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func interrupt(p *os.Process) error { return p.Signal(os.Interrupt) }

func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

// Alive reports whether there is a process with this id.
func Alive(pid int) bool {
	if pid <= 0 { // 0 and below name groups of processes
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// CommandLine is the command line of a running process, or "" if there is none.
func CommandLine(pid int) string {
	if pid <= 0 {
		return ""
	}
	// -ww: never cut the line, whatever COLUMNS or the terminal says.
	out, err := exec.Command("ps", "-ww", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
