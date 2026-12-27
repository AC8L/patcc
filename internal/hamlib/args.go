package hamlib

import (
	"fmt"
	"regexp"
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
	VFOMode    bool // every command names a VFO; Pat needs this to use VFO A or B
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
	if a.VFOMode {
		args = append(args, "--vfo")
	}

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

// What rigctld prints when a model, or the way it is keyed, needs a line that
// Args holds off. It then does not open the radio, and goes on running.
var refusals = []string{
	"cannot set RTS with hardware handshake",
	"cannot set RTS with PTT by RTS",
	"cannot set DTR with PTT by DTR",
}

// LinesRefused says whether the output of a rigctld tells that Hamlib refused
// to hold RTS or DTR off. RigArgs.LeaveLines is the way out.
func LinesRefused(output []string) bool {
	return slices.ContainsFunc(output, func(line string) bool {
		return slices.ContainsFunc(refusals, func(refusal string) bool { return strings.Contains(line, refusal) })
	})
}

// The options patcc sets itself, which extra arguments may therefore not give.
// --bind-all is one of them: it has rigctld listen elsewhere.
const ownShort = "mrsTtPpdDbo"

var ownLong = []string{
	"--model", "--rig-file", "--serial-speed", "--listen-addr", "--port",
	"--ptt-type", "--ptt-file", "--dcd-type", "--dcd-file", "--bind-all", "--vfo",
}

// The same settings, and the rest of the keying and carrier detect ones, under
// the names --set-conf takes.
var ownConf = []string{
	"rig_pathname", "ptt_pathname", "dcd_pathname", "ptt_type", "dcd_type",
	"ptt_bitnum", "ptt_share", "serial_speed",
}

// What opens rigctld to the network, or names a program for it to start.
var openConf = []string{
	"multicast_data_addr", "multicast_data_port", "multicast_cmd_addr", "multicast_cmd_port",
	"tuner_control_pathname",
}

// What moves RTS or DTR, which extra arguments may set only if LeaveLines is
// set. Hardware handshake drives the RTS line.
var lineConf = []string{"rts_state", "dtr_state", "serial_handshake"}

// Hamlib also takes a setting's number, in any base, where it takes its name.
var confName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// confRefusal says why a --set-conf value, a comma-separated list of
// name=value, is not allowed. It returns "" if it is.
func confRefusal(conf string, leaveLines bool) string {
	for setting := range strings.SplitSeq(conf, ",") {
		name, _, found := strings.Cut(setting, "=")
		name = strings.TrimSpace(name)
		switch {
		case !found || !confName.MatchString(name):
			return "each setting must be name=value, with conf names written as names, not numbers"
		case slices.Contains(ownConf, name):
			return "patcc sets the device, the speed and the keying and carrier detect lines itself"
		case slices.Contains(openConf, name):
			return "rigctld is not to use the network beyond its own port, or to start a program"
		case !leaveLines && slices.Contains(lineConf, name):
			return "patcc keeps RTS and DTR off unless the radio is set to leave the lines alone"
		}
	}
	return ""
}

// CheckExtra reports the first word of extra arguments that would set what
// patcc sets itself: the radio, its device and speed, the keying and carrier
// detect lines, where rigctld listens and, unless leaveLines is set, the state
// of RTS and DTR. It also reports what would open rigctld to the network or have
// it start a program.
// Args does not call it; check when a radio is saved.
func CheckExtra(extra string, leaveLines bool) error {
	words := strings.Fields(extra)
	for i, word := range words {
		var conf string // what the word hands to --set-conf
		var setsConf bool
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
				setsConf, conf = true, value
				if !attached && i+1 < len(words) {
					conf = words[i+1]
				}
			}

		case strings.HasPrefix(word, "-"):
			// Several options may share one word, so every letter counts.
			if strings.ContainsAny(word[1:], ownShort) {
				return fmt.Errorf("extra argument %q is not allowed: patcc sets -m, -r, -s, -T, -t, -P, -p, -d, -D and -o itself, and -b is not for use "+
					"(write an option and its value as separate words)", word)
			}
			if _, value, found := strings.Cut(word[1:], "C"); found {
				setsConf, conf = true, value
				if conf == "" && i+1 < len(words) {
					conf = words[i+1]
				}
			}
		}

		if !setsConf {
			continue
		}
		why := confRefusal(conf, leaveLines)
		if why == "" {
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
