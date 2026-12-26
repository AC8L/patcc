package proc

import (
	"encoding/csv"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// setup gives the child its own process group, so that CTRL_BREAK_EVENT reaches
// only it.
func setup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

func interrupt(p *os.Process) error {
	// An event for a group that is gone must not be sent.
	if !Alive(p.Pid) {
		return os.ErrProcessDone
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.Pid))
}

// Windows has no SIGTERM.
func terminate(p *os.Process) error { return p.Kill() }

// Alive reports whether there is a process with this id.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	const stillActive = 259
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == stillActive
}

// CommandLine is the image name of a running process, or "" if there is none.
// Windows has no simple way to the whole command line.
func CommandLine(pid int) string {
	if pid <= 0 {
		return ""
	}
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output()
	// With no such process tasklist prints a sentence, not a quoted record.
	if err != nil || !strings.HasPrefix(string(out), `"`) {
		return ""
	}
	record, err := csv.NewReader(strings.NewReader(string(out))).Read()
	if err != nil {
		return ""
	}
	return record[0]
}
