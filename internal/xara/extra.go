package xara

import (
	"fmt"
	"slices"
	"strings"
)

// The options patcc sets itself, and those that would undo what it sets or
// open xara to control from elsewhere. Extra arguments may give none of them.
var ownOptions = []string{
	"--call", "--hf", "--fm", "--audio", "--capture", "--playback", "--radio", "--ptt",
	"--addr", "--port", "--kiss-port", "--ui-port", "--ui-addr", "--ui-host", "--ui-token",
	"--ui-control", "--state-dir", "--waveform", "--drive-db", "--drive-max-db", "--config",
	"--registered", "--hf-keying-dir", "--fm-keying-dir",
}

// CheckExtra reports the first word of extra arguments that gives one of
// those options.
func CheckExtra(extra string) error {
	for _, word := range strings.Fields(extra) {
		name, _, _ := strings.Cut(word, "=")
		if slices.Contains(ownOptions, name) {
			return fmt.Errorf("extra argument %q is not allowed: patcc decides %s itself", word, name)
		}
	}
	return nil
}
