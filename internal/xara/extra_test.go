package xara

import (
	"strings"
	"testing"
)

func TestCheckExtra(t *testing.T) {
	for _, extra := range []string{"", "  ", "--tx-buffer-ms 60", "--quiet --tx-buffer-ms=60", "--portable"} {
		if err := CheckExtra(extra); err != nil {
			t.Errorf("CheckExtra(%q): %v", extra, err)
		}
	}
	for extra, named := range map[string]string{
		"--ui-control":                    "--ui-control",
		"--drive-db 3":                    "--drive-db",
		"--port=1":                        "--port",
		"--tx-buffer-ms 60\t--state-dir=": "--state-dir",
	} {
		if err := CheckExtra(extra); err == nil || !strings.Contains(err.Error(), named) {
			t.Errorf("CheckExtra(%q) = %v, want an error that names %s", extra, err, named)
		}
	}
	all := "--call --hf --fm --audio --capture --playback --radio --ptt --addr --port --kiss-port --ui-port " +
		"--ui-addr --ui-host --ui-token --ui-control --state-dir --waveform --drive-db --drive-max-db --config " +
		"--registered --hf-keying-dir --fm-keying-dir"
	for _, option := range strings.Fields(all) {
		for _, extra := range []string{option, option + "=x"} {
			if err := CheckExtra(extra); err == nil || !strings.Contains(err.Error(), option) {
				t.Errorf("CheckExtra(%q) = %v, want an error that names %s", extra, err, option)
			}
		}
	}
}
