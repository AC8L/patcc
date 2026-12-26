package hamlib

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// RigArgs is what one rigctld is started with.
type RigArgs struct {
	Model      int
	Device     string // serial device; empty for a model that needs none
	Speed      int    // 0 leaves Hamlib's default
	Keying     string // "cat", "rts", "dtr" or "none"
	Extra      string // further rigctld arguments, separated by spaces; see CheckExtra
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

// The options patcc sets itself, which extra arguments may therefore not give.
const ownShort = "mrsTtPp"

var ownLong = []string{
	"--model", "--rig-file", "--serial-speed", "--listen-addr", "--port",
	"--ptt-type", "--ptt-file",
}

// The same settings under the names --set-conf takes.
var ownConf = []string{"ptt_type", "ptt_pathname", "rig_pathname", "serial_speed"}

// namesOwnConf reports whether a --set-conf value, a comma-separated list of
// name=value, sets one of ownConf.
func namesOwnConf(conf string) bool {
	for setting := range strings.SplitSeq(conf, ",") {
		name, _, _ := strings.Cut(setting, "=")
		if slices.Contains(ownConf, strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

// CheckExtra reports the first word of extra arguments that would set what
// patcc sets itself: the radio, its device and speed, the keying line, where
// rigctld listens and, unless leaveLines is set, the state of RTS and DTR.
// Args does not call it; check when a radio is saved.
func CheckExtra(extra string, leaveLines bool) error {
	words := strings.Fields(extra)
	for i, word := range words {
		var conf string // what the word hands to --set-conf
		switch {
		case word == "--":
			return fmt.Errorf("extra argument %q is not allowed: it ends the options", word)

		case strings.HasPrefix(word, "--"):
			name, value, attached := strings.Cut(word, "=")
			// rigctld also takes a long option cut short.
			short := func(full string) bool { return strings.HasPrefix(full, name) }
			if slices.ContainsFunc(ownLong, short) {
				return fmt.Errorf("extra argument %q is not allowed: patcc sets that option itself", word)
			}
			if short("--set-conf") {
				conf = value
				if !attached && i+1 < len(words) {
					conf = words[i+1]
				}
			}

		case strings.HasPrefix(word, "-"):
			// Several options may share one word, so every letter counts.
			if strings.ContainsAny(word[1:], ownShort) {
				return fmt.Errorf("extra argument %q is not allowed: patcc sets -m, -r, -s, -T, -t, -P and -p itself "+
					"(write an option and its value as separate words)", word)
			}
			if _, value, found := strings.Cut(word[1:], "C"); found {
				conf = value
				if conf == "" && i+1 < len(words) {
					conf = words[i+1]
				}
			}
		}

		var why string
		switch {
		case namesOwnConf(conf):
			why = "patcc sets the keying line, the device and the speed itself"
		case !leaveLines && (strings.Contains(conf, "rts_state") || strings.Contains(conf, "dtr_state")):
			why = "patcc holds RTS and DTR off unless the radio is set to leave the lines alone"
		default:
			continue
		}
		given := word
		if !strings.Contains(word, conf) {
			given += " " + conf
		}
		return fmt.Errorf("extra argument %q is not allowed: %s", given, why)
	}
	return nil
}
