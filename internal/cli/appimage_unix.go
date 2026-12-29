//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
)

// keepOpenFiles marks every file from number 3 up as not to be passed to the
// programs that patcc starts. They stay open in patcc. An AppImage's runtime
// hands patcc files that hold its mount, and a program that outlives patcc
// would hold it too.
func keepOpenFiles() error {
	folder := "/proc/self/fd"
	if runtime.GOOS != "linux" {
		folder = "/dev/fd"
	}
	dir, err := os.Open(folder)
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		number, err := strconv.Atoi(name)
		if err != nil || number < 3 {
			continue
		}
		// It reports no error. A number that cannot be marked is one that is
		// closed, as one that reading the folder used may be by now, and a
		// closed file is passed to no program.
		syscall.CloseOnExec(number)
	}
	return nil
}

// ownGroup gives a program a process group of its own, so that a Ctrl-C in
// patcc's terminal does not reach it.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
