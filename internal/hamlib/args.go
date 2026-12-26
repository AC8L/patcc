package hamlib

import (
	"strconv"
	"strings"
)

// RigArgs is what one rigctld is started with.
type RigArgs struct {
	Model      int
	Device     string // serial device; empty for a model that needs none
	Speed      int    // 0 leaves Hamlib's default
	Keying     string // "cat", "rts", "dtr" or "none"
	Extra      string // further rigctld arguments, separated by spaces
	LeaveLines bool   // do not force RTS and DTR off
	TCPPort    int
}

// Args builds rigctld's arguments. rigctld listens on 127.0.0.1 only. Unless
// LeaveLines is set, RTS and DTR are held off so that starting rigctld cannot
// key the radio; the keying line, on the same device as CAT, is left to Hamlib.
func Args(a RigArgs) []string {
	args := []string{"-m", strconv.Itoa(a.Model)}
	if a.Device != "" {
		args = append(args, "-r", a.Device)
	}
	if a.Speed != 0 {
		args = append(args, "-s", strconv.Itoa(a.Speed))
	}
	args = append(args, "-T", "127.0.0.1", "-t", strconv.Itoa(a.TCPPort))

	off := []string{"rts_state=OFF", "dtr_state=OFF"}
	switch a.Keying {
	case "rts", "dtr":
		args = append(args, "-P", strings.ToUpper(a.Keying))
		if a.Device != "" {
			args = append(args, "-p", a.Device)
		}
		if a.Keying == "rts" {
			off = []string{"dtr_state=OFF"}
		} else {
			off = []string{"rts_state=OFF"}
		}
	case "none":
		args = append(args, "-P", "NONE")
	}
	if !a.LeaveLines {
		args = append(args, "--set-conf="+strings.Join(off, ","))
	}
	return append(args, strings.Fields(a.Extra)...)
}
