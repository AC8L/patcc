package xara

import (
	"slices"
	"strings"
	"testing"
)

// Sound device ids of macOS, with spaces, colons and a comma.
const (
	qmxCapture    = "AppleUSBAudioEngine:QRP Labs:QMX Transceiver:2110000:3"
	cmediaPlaying = "AppleUSBAudioEngine:C-Media Electronics Inc.:USB PnP Sound Device:2112000:2,1"
)

func hfRun() Run {
	return Run{
		Call: "N0CALL", Mode: "varahf", Bandwidth: 2300,
		Audio: "coreaudio", Capture: qmxCapture, Playback: cmediaPlaying,
		RigAddr: "127.0.0.1:4750", Port: 8320,
		PageAddr: "127.0.0.1", PagePort: 8322, PageHosts: []string{"localhost"},
		Drive: "4", DriveMost: 12, KnowsDriveMax: true,
		Registered: true,
	}
}

func mustArgs(t *testing.T, r Run) []string {
	t.Helper()
	args, err := Args(r)
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	return args
}

// follows says whether value is the argument after option.
func follows(args []string, option, value string) bool {
	i := slices.Index(args, option)
	return i >= 0 && i+1 < len(args) && args[i+1] == value
}

func TestArgsHF(t *testing.T) {
	want := []string{
		"--call", "N0CALL",
		"--hf", "2300",
		"--audio", "coreaudio",
		"--capture", qmxCapture,
		"--playback", cmediaPlaying,
		"--radio",
		"--ptt", "rigctld:127.0.0.1:4750",
		"--addr", "127.0.0.1",
		"--port", "8320",
		"--kiss-port", "off",
		"--ui-addr", "127.0.0.1",
		"--ui-port", "8322",
		"--ui-host", "localhost",
		"--waveform", "legacy",
		"--drive-max-db", "12", "--drive-db", "4",
		"--registered",
	}
	if got := mustArgs(t, hfRun()); !slices.Equal(got, want) {
		t.Errorf("Args:\n got %q\nwant %q", got, want)
	}
}

func TestArgsFM(t *testing.T) {
	r := hfRun()
	r.Mode, r.FMWidth = "varafm", "wide"
	args := mustArgs(t, r)
	if !follows(args, "--fm", "wide") || slices.Contains(args, "--hf") {
		t.Errorf("Args for VARA FM: %q", args)
	}
	r.FMWidth = "narrow"
	if args := mustArgs(t, r); !follows(args, "--fm", "narrow") {
		t.Errorf("Args for narrow VARA FM: %q", args)
	}
}

func TestArgsDefaults(t *testing.T) {
	r := hfRun()
	r.Bandwidth, r.Drive, r.Registered = 0, "", false
	args := mustArgs(t, r)
	if !follows(args, "--hf", "2300") {
		t.Errorf("no default bandwidth: %q", args)
	}
	for _, option := range []string{"--drive-db", "--drive-max-db", "--registered"} {
		if slices.Contains(args, option) {
			t.Errorf("%s given: %q", option, args)
		}
	}
	r.Mode = "varafm"
	if args := mustArgs(t, r); !follows(args, "--fm", "wide") {
		t.Errorf("no default width: %q", args)
	}
}

func TestArgsDriveNotAboveZero(t *testing.T) {
	for _, drive := range []string{"-10", "0", "0.0", "-0"} {
		r := hfRun()
		r.Drive, r.DriveMost, r.KnowsDriveMax = drive, 0, false
		args := mustArgs(t, r)
		if !follows(args, "--drive-db", drive) || slices.Contains(args, "--drive-max-db") {
			t.Errorf("Args with drive %s: %q", drive, args)
		}
	}
	r := hfRun()
	r.Drive = "0.5"
	if args := mustArgs(t, r); !follows(args, "--drive-max-db", "12") || !follows(args, "--drive-db", "0.5") {
		t.Errorf("Args with drive 0.5: %q", args)
	}
}

func TestArgsKeepIDsWhole(t *testing.T) {
	r := hfRun()
	r.Capture, r.Playback = cmediaPlaying, qmxCapture
	args := mustArgs(t, r)
	if !follows(args, "--capture", cmediaPlaying) || !follows(args, "--playback", qmxCapture) {
		t.Errorf("ids changed: %q", args)
	}
}

func TestArgsExtraLast(t *testing.T) {
	r := hfRun()
	r.Extra = "  --tx-buffer-ms   60\t--quiet "
	args := mustArgs(t, r)
	want := []string{"--registered", "--tx-buffer-ms", "60", "--quiet"}
	if got := args[len(args)-len(want):]; !slices.Equal(got, want) {
		t.Errorf("end of Args: got %q, want %q", got, want)
	}
}

func TestArgsChecksDriveAndExtra(t *testing.T) {
	r := hfRun()
	r.DriveMost = 0
	_, err := Args(r)
	if want := CheckDrive(r.Drive, 0, true); err == nil || want == nil || err.Error() != want.Error() {
		t.Errorf("drive: got %v, want %v", err, want)
	}
	r = hfRun()
	r.Extra = "--ui-control"
	_, err = Args(r)
	if want := CheckExtra(r.Extra); err == nil || want == nil || err.Error() != want.Error() {
		t.Errorf("extra: got %v, want %v", err, want)
	}
}

func TestArgsRefuses(t *testing.T) {
	cases := map[string]func(*Run){
		"callsign":     func(r *Run) { r.Call = "" },
		"mode":         func(r *Run) { r.Mode = "ardop" },
		"bandwidth":    func(r *Run) { r.Bandwidth = 2000 },
		"FM width":     func(r *Run) { r.Mode, r.FMWidth = "varafm", "medium" },
		"sound system": func(r *Run) { r.Audio = "" },
		"capture":      func(r *Run) { r.Capture = "" },
		"playback":     func(r *Run) { r.Playback = "" },
		"rigctld":      func(r *Run) { r.RigAddr = "" },
		"command port": func(r *Run) { r.Port = 0 },
		"page port":    func(r *Run) { r.PagePort = -1 },
	}
	for name, spoil := range cases {
		r := hfRun()
		spoil(&r)
		args, err := Args(r)
		if err == nil || args != nil {
			t.Errorf("%s: got %q, %v; want an error", name, args, err)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("%s: empty error", name)
		}
	}
}

func TestAudioSystem(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "coreaudio", "linux": "alsa", "windows": "", "freebsd": ""} {
		got, ok := AudioSystem(goos)
		if got != want || ok != (want != "") {
			t.Errorf("AudioSystem(%q) = %q, %v", goos, got, ok)
		}
	}
}
