package cli

import "testing"

func TestVersionText(t *testing.T) {
	for _, c := range []struct{ version, build, want string }{
		{"0.1.0", "", "0.1.0-dev"}, // a source build
		{"0.1.0", "draft.57", "0.1.0-draft.57"},
		{"0.1.0", "release", "0.1.0"},
		{"1.0.0-rc.1", "release", "1.0.0-rc.1"},
	} {
		if got := VersionText(c.version, c.build); got != c.want {
			t.Errorf("VersionText(%q, %q) = %q, want %q", c.version, c.build, got, c.want)
		}
	}
}
