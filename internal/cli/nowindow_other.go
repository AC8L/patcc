//go:build !windows

package cli

import "errors"

// startWithoutWindow is for Windows. Tests replace it.
var startWithoutWindow = func(exe string, args []string, output string) error {
	return errors.New("only Windows starts a program without a window")
}
