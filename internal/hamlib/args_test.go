package hamlib

import (
	"slices"
	"strings"
	"testing"
)

func TestArgs(t *testing.T) {
	base := RigArgs{Model: 2057, Device: "/dev/cu.x", Keying: "cat", TCPPort: 4532}
	with := func(change func(*RigArgs)) RigArgs {
		a := base
		change(&a)
		return a
	}
	const head = "-m 2057 -r /dev/cu.x -T 127.0.0.1 -t 4532"
	const bothOff = " --set-conf=rts_state=OFF,dtr_state=OFF"

	for _, c := range []struct {
		name string
		in   RigArgs
		want string
	}{
		{"cat", base, head + bothOff},
		{"speed", with(func(a *RigArgs) { a.Speed = 38400 }),
			"-m 2057 -r /dev/cu.x -s 38400 -T 127.0.0.1 -t 4532" + bothOff},
		{"rts", with(func(a *RigArgs) { a.Keying = "rts" }),
			head + " -P RTS -p /dev/cu.x --set-conf=dtr_state=OFF"},
		{"dtr", with(func(a *RigArgs) { a.Keying = "dtr" }),
			head + " -P DTR -p /dev/cu.x --set-conf=rts_state=OFF"},
		{"none", with(func(a *RigArgs) { a.Keying = "none" }),
			head + " -P NONE" + bothOff},
		{"unset keying", with(func(a *RigArgs) { a.Keying = "" }), head + bothOff},
		{"leave lines", with(func(a *RigArgs) { a.LeaveLines = true }), head},
		{"no device", RigArgs{Model: 1, Keying: "cat", TCPPort: 4532},
			"-m 1 -T 127.0.0.1 -t 4532" + bothOff},
		{"no device, keying line", RigArgs{Model: 1, Keying: "rts", TCPPort: 4532},
			"-m 1 -T 127.0.0.1 -t 4532 -P RTS --set-conf=dtr_state=OFF"},
		{"extra", with(func(a *RigArgs) { a.Extra = "  --twiddle    -v " }), head + bothOff + " --twiddle -v"},
		{"VFO mode", with(func(a *RigArgs) { a.VFOMode = true }), head + " --vfo" + bothOff},
	} {
		if got, want := Args(c.in), strings.Fields(c.want); !slices.Equal(got, want) {
			t.Errorf("%s: Args = %q, want %q", c.name, got, want)
		}
	}
}

func TestArgsKeepsDeviceWithSpaces(t *testing.T) {
	got := Args(RigArgs{Model: 1, Device: "/tmp/a b", Keying: "rts", TCPPort: 4532})
	if !slices.Contains(got, "/tmp/a b") {
		t.Errorf("device split apart: %q", got)
	}
}

func TestCheckExtraAllowed(t *testing.T) {
	for _, extra := range []string{
		"", "--twiddle", "-v -v", "-vvv", "--set-conf=timeout=500", "-C timeout=500",
		"--civaddr=0x94", "-c 0x94", "--set-conf=timeout=500,retry=2",
		"--set-conf=post_write_delay=5", "--set-conf=xrts_state=ON",
		"--set-conf=stop_bits=2", "--set-conf=serial_parity=None",
	} {
		for _, leaveLines := range []bool{false, true} {
			if err := CheckExtra(extra, leaveLines); err != nil {
				t.Errorf("CheckExtra(%q, %v) = %v, want nil", extra, leaveLines, err)
			}
		}
	}
}

func TestCheckExtraRejected(t *testing.T) {
	for _, c := range []struct{ extra, word string }{
		{"-T 0.0.0.0", "-T"},
		{"-T0.0.0.0", "-T0.0.0.0"},
		{"--listen-addr=0.0.0.0", "--listen-addr=0.0.0.0"},
		{"--listen-addr 0.0.0.0", "--listen-addr"},
		{"-t 4533", "-t"},
		{"--port=4533", "--port=4533"},
		{"-vT", "-vT"},
		{"-vvt4533", "-vvt4533"},
		{"-P RTS", "-P"},
		{"--ptt-type=DTR", "--ptt-type=DTR"},
		{"-p /dev/x", "-p"},
		{"--ptt-file=/dev/x", "--ptt-file=/dev/x"},
		{"-m 1", "-m"},
		{"--model=1", "--model=1"},
		{"-r /dev/x", "-r"},
		{"--rig-file=/dev/x", "--rig-file=/dev/x"},
		{"-s 9600", "-s"},
		{"--serial-speed=9600", "--serial-speed=9600"},
		{"--", "--"},
		{"--twiddle -- -T 0.0.0.0", "--"},
		// getopt_long also takes a long option cut short.
		{"--listen=0.0.0.0", "--listen=0.0.0.0"},
		{"--po 4533", "--po"},
		{"--ptt-t=DTR", "--ptt-t=DTR"},
	} {
		for _, leaveLines := range []bool{false, true} {
			err := CheckExtra(c.extra, leaveLines)
			if err == nil || !strings.Contains(err.Error(), c.word) {
				t.Errorf("CheckExtra(%q, %v) = %v, want an error naming %q", c.extra, leaveLines, err, c.word)
			}
		}
	}
}

func TestCheckExtraLineStates(t *testing.T) {
	for _, c := range []struct{ extra, word string }{
		{"--set-conf=rts_state=ON", "rts_state=ON"},
		{"-C dtr_state=ON", "dtr_state=ON"},
		{"--set-conf=timeout=500,rts_state=ON", "rts_state=ON"},
		{"--set-conf rts_state=ON", "rts_state=ON"},
		{"-vC dtr_state=ON", "dtr_state=ON"},
		{"--set-c=rts_state=ON", "rts_state=ON"},
	} {
		if err := CheckExtra(c.extra, false); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("CheckExtra(%q, false) = %v, want an error naming %q", c.extra, err, c.word)
		}
		if err := CheckExtra(c.extra, true); err != nil {
			t.Errorf("CheckExtra(%q, true) = %v, want nil", c.extra, err)
		}
	}
}

func TestCheckExtraAttachedValueAdvice(t *testing.T) {
	err := CheckExtra("-Ctimeout=500", false)
	if err == nil || !strings.Contains(err.Error(), "separate words") {
		t.Errorf("error = %v, want advice to use separate words", err)
	}
}

func TestCheckExtraOwnConfNames(t *testing.T) {
	for _, c := range []struct{ extra, word string }{
		{"--set-conf=ptt_type=RTS", "ptt_type=RTS"},
		{"-C ptt_pathname=/dev/x", "ptt_pathname=/dev/x"},
		{"--set-conf=timeout=500,rig_pathname=/dev/x", "rig_pathname=/dev/x"},
		{"--set-c=serial_speed=9600", "serial_speed=9600"},
	} {
		for _, leaveLines := range []bool{false, true} {
			err := CheckExtra(c.extra, leaveLines)
			if err == nil || !strings.Contains(err.Error(), c.word) {
				t.Errorf("CheckExtra(%q, %v) = %v, want an error naming %q", c.extra, leaveLines, err, c.word)
			}
		}
	}
}

func wantRejected(t *testing.T, extra string, leaveLines bool, parts ...string) {
	t.Helper()
	err := CheckExtra(extra, leaveLines)
	if err == nil {
		t.Errorf("CheckExtra(%q, %v) = nil, want an error", extra, leaveLines)
		return
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("CheckExtra(%q, %v) = %v, want it to contain %q", extra, leaveLines, err, part)
		}
	}
}

// Hamlib also takes a setting's number for its name, so only names pass.
func TestCheckExtraConfNamesAreNames(t *testing.T) {
	const advice = "not numbers"
	for _, c := range []struct{ extra, word, why string }{
		{"--set-conf=1073741854=RTS", "1073741854=RTS", advice},
		{"-C 0x4000001f=/dev/x", "0x4000001f=/dev/x", advice},
		{"-C0x4000001e=RTS", "-C0x4000001e=RTS", ""},
		{"-C0x4000001f=/dev/x", "-C0x4000001f=/dev/x", ""},
		{"--set-conf=1073741844=9600", "1073741844=9600", advice},
		{"--set-conf=1073741849=ON", "1073741849=ON", advice},
		{"--set-conf=timeout=500,1073741850=ON", "1073741850=ON", advice},
		{"--set-conf==ON", "--set-conf==ON", advice},
		{"--set-conf=timeout", "--set-conf=timeout", advice},
		{"--set-conf=timeout=500,", "--set-conf=timeout=500,", advice},
		{"--set-conf", "--set-conf", advice},
		{"-C -5=1", "-5=1", advice},
		{"--set-conf=010=1", "010=1", advice},
		{"--set-conf=+5=1", "+5=1", advice},
		{"--set-conf=Timeout=500", "Timeout=500", advice},
	} {
		for _, leaveLines := range []bool{false, true} {
			wantRejected(t, c.extra, leaveLines, c.word, c.why)
		}
	}
}

func TestCheckExtraCarrierDetect(t *testing.T) {
	for _, c := range []struct{ extra, word string }{
		{"-d /dev/x", "-d"},
		{"--dcd-file=/dev/x", "--dcd-file=/dev/x"},
		{"-D RTS", "-D"},
		{"--dcd-type=RTS", "--dcd-type=RTS"},
		{"-vD", "-vD"},
		{"--dcd-f=/dev/x", "--dcd-f=/dev/x"},
	} {
		for _, leaveLines := range []bool{false, true} {
			wantRejected(t, c.extra, leaveLines, c.word)
		}
	}
}

func TestCheckExtraLineNamesAreExact(t *testing.T) {
	const both = "--set-conf=rts_state=ON,dtr_state=OFF"
	wantRejected(t, both, false, both)
	if err := CheckExtra(both, true); err != nil {
		t.Errorf("CheckExtra(%q, true) = %v, want nil", both, err)
	}
}

func TestCheckExtraOtherLines(t *testing.T) {
	for _, c := range []struct{ extra, word string }{
		{"--set-conf=dcd_pathname=/dev/x", "dcd_pathname=/dev/x"},
		{"-C dcd_type=RTS", "dcd_type=RTS"},
		{"--set-conf=ptt_bitnum=2", "ptt_bitnum=2"},
		{"--set-conf=timeout=500,ptt_share=1", "ptt_share=1"},
	} {
		for _, leaveLines := range []bool{false, true} {
			wantRejected(t, c.extra, leaveLines, c.word)
		}
	}
}

// Hardware handshake drives the RTS line.
func TestCheckExtraHandshake(t *testing.T) {
	const extra = "--set-conf=serial_handshake=Hardware"
	wantRejected(t, extra, false, extra)
	if err := CheckExtra(extra, true); err != nil {
		t.Errorf("CheckExtra(%q, true) = %v, want nil", extra, err)
	}
}

// rigctld is to listen where patcc says and nowhere else.
func TestCheckExtraBindAll(t *testing.T) {
	for _, c := range []struct{ extra, word string }{
		{"-b", "-b"},
		{"-vb", "-vb"},
		{"-bv", "-bv"},
		{"--twiddle -b", "-b"},
		{"--bind-all", "--bind-all"},
		{"--bind", "--bind"},
	} {
		for _, leaveLines := range []bool{false, true} {
			wantRejected(t, c.extra, leaveLines, c.word)
		}
	}
}

func TestCheckExtraMulticastAndTuner(t *testing.T) {
	for _, setting := range []string{
		"multicast_data_addr=224.0.0.1", "multicast_data_port=4532",
		"multicast_cmd_addr=224.0.0.1", "multicast_cmd_port=4532",
		"tuner_control_pathname=/tmp/x",
	} {
		for _, extra := range []string{"--set-conf=" + setting, "-C " + setting, "--set-conf=timeout=500," + setting} {
			for _, leaveLines := range []bool{false, true} {
				wantRejected(t, extra, leaveLines, setting, "the network")
			}
		}
	}
}

// rigctld is put into VFO mode by patcc, which then has to ask it otherwise.
func TestCheckExtraVFOMode(t *testing.T) {
	for _, extra := range []string{"--vfo", "--vf", "-o", "-vo"} {
		if err := CheckExtra(extra, false); err == nil || !strings.Contains(err.Error(), "itself") {
			t.Errorf("CheckExtra(%q) = %v", extra, err)
		}
	}
}
