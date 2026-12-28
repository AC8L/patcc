// Package xara knows what is XARA's own: the command line of the modem program
// xara, the rules for its transmit drive, the list of sound devices it prints
// and what a program file can do. It starts no modem.
package xara

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Run is what one xara is started with.
type Run struct {
	Call      string
	Mode      string // "varahf" or "varafm"
	Bandwidth int    // varahf: 500, 2300 or 2750; 0 is 2300
	FMWidth   string // varafm: "narrow" or "wide"; "" is "wide"
	Audio     string // "coreaudio" or "alsa"
	Capture   string // the id of a sound device
	Playback  string // the id of a sound device
	RigAddr   string // of the radio's rigctld, host:port
	Port      int    // command port; data is the next
	PageAddr  string // host for --ui-addr
	PagePort  int
	PageHosts []string // each a --ui-host
	Drive     string   // "" gives no drive option
	DriveMost int      // from Limit; 0 allows none above 0
	// KnowsDriveMax says that the program in use knows --drive-max-db.
	KnowsDriveMax bool
	Registered    bool
	Extra         string // further arguments, separated by spaces; see CheckExtra
}

// Args builds xara's arguments, without the program name. The command ports
// listen on 127.0.0.1 only. The error is that of CheckDrive or CheckExtra, or
// says what Run lacks.
func Args(r Run) ([]string, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if err := CheckDrive(r.Drive, r.DriveMost, r.KnowsDriveMax); err != nil {
		return nil, err
	}
	if err := CheckExtra(r.Extra); err != nil {
		return nil, err
	}

	args := []string{"--call", r.Call}
	if r.Mode == "varahf" {
		bandwidth := r.Bandwidth
		if bandwidth == 0 {
			bandwidth = 2300
		}
		args = append(args, "--hf", strconv.Itoa(bandwidth))
	} else {
		width := r.FMWidth
		if width == "" {
			width = "wide"
		}
		args = append(args, "--fm", width)
	}
	args = append(args,
		"--audio", r.Audio,
		"--capture", r.Capture,
		"--playback", r.Playback,
		"--radio",
		"--ptt", "rigctld:"+r.RigAddr,
		"--addr", "127.0.0.1",
		"--port", strconv.Itoa(r.Port),
		"--kiss-port", "off",
		"--ui-addr", r.PageAddr,
		"--ui-port", strconv.Itoa(r.PagePort),
	)
	for _, host := range r.PageHosts {
		args = append(args, "--ui-host", host)
	}
	args = append(args, "--waveform", "legacy")
	if r.Drive != "" {
		// xara takes no drive above 0 unless it is told how far it may go.
		if aboveZero(r.Drive) {
			args = append(args, "--drive-max-db", strconv.Itoa(r.DriveMost))
		}
		args = append(args, "--drive-db", r.Drive)
	}
	if r.Registered {
		args = append(args, "--registered")
	}
	return append(args, strings.Fields(r.Extra)...), nil
}

// check reports the first value that would give a command line xara cannot use.
func (r Run) check() error {
	switch {
	case r.Call == "":
		return errors.New("XARA needs a callsign")
	case r.Mode != "varahf" && r.Mode != "varafm":
		return fmt.Errorf("XARA has no mode %q", r.Mode)
	case r.Bandwidth != 0 && r.Bandwidth != 500 && r.Bandwidth != 2300 && r.Bandwidth != 2750:
		return fmt.Errorf("a VARA HF bandwidth is 500, 2300 or 2750, not %d", r.Bandwidth)
	case r.FMWidth != "" && r.FMWidth != "narrow" && r.FMWidth != "wide":
		return fmt.Errorf("a VARA FM width is narrow or wide, not %q", r.FMWidth)
	case r.Audio == "":
		return errors.New("XARA needs a sound system")
	case r.Capture == "":
		return errors.New("XARA needs a sound device to receive from")
	case r.Playback == "":
		return errors.New("XARA needs a sound device to transmit to")
	case r.RigAddr == "":
		return errors.New("XARA needs the address of the radio's rigctld")
	case r.Port < 1:
		return fmt.Errorf("XARA needs a command port, not %d", r.Port)
	case r.PagePort < 1:
		return fmt.Errorf("XARA needs a port for its page, not %d", r.PagePort)
	}
	return nil
}

// AudioSystem is the sound system xara uses on the given GOOS. It says false
// for a system that has none.
func AudioSystem(goos string) (string, bool) {
	switch goos {
	case "darwin":
		return "coreaudio", true
	case "linux":
		return "alsa", true
	}
	return "", false
}
