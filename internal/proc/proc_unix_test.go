//go:build !windows

// The file is left out on Windows, which has no process groups of this kind:
// there the child's group is what CTRL_BREAK_EVENT is sent to.

package proc

import (
	"syscall"
	"testing"
)

// Ctrl-C in a terminal signals the whole foreground group. It must reach patcc
// only, which then stops its children in order.
func TestChildHasItsOwnProcessGroup(t *testing.T) {
	p := start(t, "sleep", 10)
	waitLine(t, p, "up")
	group, err := syscall.Getpgid(p.PID())
	if err != nil {
		t.Fatal(err)
	}
	if own := syscall.Getpgrp(); group == own {
		t.Errorf("child is in process group %d, the same as the test", group)
	}
}
