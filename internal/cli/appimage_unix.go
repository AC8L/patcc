//go:build !windows

package cli

import (
	"errors"
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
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
		// A number that reading the folder used may be closed again by now,
		// and a closed file is passed to no program.
		if _, err := unix.FcntlInt(uintptr(number), unix.F_SETFD, unix.FD_CLOEXEC); err != nil && !errors.Is(err, unix.EBADF) {
			return os.NewSyscallError("fcntl", err)
		}
	}
	return nil
}
