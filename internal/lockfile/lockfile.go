// Package lockfile keeps two programs from working on the same files: each
// takes a lock on one file first. The lock goes with the process that holds it,
// so a crash leaves none behind; the file itself stays.
package lockfile

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrLocked means that the lock is held already.
var ErrLocked = errors.New("locked by another program")

// Acquire takes the lock on the file at path, which it creates if need be,
// without waiting for it. The lock is held until release is called or the
// process ends; programs that the process starts do not get it. A second call
// of release does nothing.
func Acquire(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return lock(path)
}
