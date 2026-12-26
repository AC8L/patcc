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
		{"extra", with(func(a *RigArgs) { a.Extra = "  --vfo    -v " }), head + bothOff + " --vfo -v"},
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
