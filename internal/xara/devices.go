package xara

import "strings"

// Device is one sound device: the id xara takes, and the name a person knows.
type Device struct{ ID, Name string }

// Devices are the sound devices of one computer.
type Devices struct{ Capture, Playback []Device }

// ParseDevices reads what "xara --list-devices" prints: a heading for capture
// or playback, then a line for each device with two spaces, the id, two spaces
// and the name in round brackets. An id may hold spaces, colons and commas, and
// is kept as it is. Other lines are passed over.
func ParseDevices(output string) Devices {
	var devices Devices
	var list *[]Device // where the lines below the last heading go
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimRight(line, " \t\r")
		switch {
		case strings.HasSuffix(line, "capture:"):
			list = &devices.Capture
		case strings.HasSuffix(line, "playback:"):
			list = &devices.Playback
		case list != nil && strings.HasPrefix(line, "  ") && strings.HasSuffix(line, ")"):
			// The last two spaces with a bracket: a name may hold brackets
			// after a single space.
			at := strings.LastIndex(line, "  (")
			if at < 0 {
				continue
			}
			id, name := strings.TrimSpace(line[:at]), line[at+len("  ("):len(line)-1]
			if id != "" {
				*list = append(*list, Device{ID: id, Name: name})
			}
		}
	}
	return devices
}
