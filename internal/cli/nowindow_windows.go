package cli

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// startWithoutWindow starts a program that goes on when this one has ended, with
// its output in a file that is written anew. It gets a console that has no
// window, not none at all: rigctld and Pat share that console, and patcc can
// interrupt them only through it. Tests replace it.
var startWithoutWindow = func(exe string, args []string, output string) error {
	file, err := os.Create(output)
	if err != nil {
		return err
	}
	defer file.Close()
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = file, file
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
