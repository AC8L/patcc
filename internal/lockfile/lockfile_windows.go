package lockfile

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

// errSharingViolation is Windows' ERROR_SHARING_VIOLATION, which the syscall
// package does not name.
const errSharingViolation = syscall.Errno(32)

// lock opens the file and shares it with nobody, so that no one else can open
// it until it is closed.
func lock(path string) (func(), error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, nil, // no sharing, and programs started later do not get the handle
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	switch {
	case errors.Is(err, errSharingViolation):
		return nil, ErrLocked
	case err != nil:
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return sync.OnceFunc(func() { syscall.CloseHandle(handle) }), nil
}
