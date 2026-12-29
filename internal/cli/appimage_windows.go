package cli

import "os/exec"

// keepOpenFiles does nothing: there is no AppImage on Windows.
func keepOpenFiles() error {
	return nil
}

// ownGroup does nothing: there is no AppImage on Windows, and only one opens
// the browser.
func ownGroup(*exec.Cmd) {}
