package dirs

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func fakeEnv(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func TestConfigEnvOverride(t *testing.T) {
	got, err := Config(fakeEnv(map[string]string{"PATCC_CONFIG_DIR": "/x"}))
	if err != nil || got != "/x" {
		t.Errorf("Config = %q, %v; want %q", got, err, "/x")
	}
}

func TestConfigDefault(t *testing.T) {
	base, err := os.UserConfigDir()
	if err != nil {
		t.Skipf("no user config folder here: %v", err)
	}
	got, err := Config(fakeEnv(nil))
	if want := filepath.Join(base, "patcc"); err != nil || got != want {
		t.Errorf("Config = %q, %v; want %q", got, err, want)
	}
}

func TestStateEnvOverride(t *testing.T) {
	got, err := State(fakeEnv(map[string]string{"PATCC_STATE_DIR": "/x", "XDG_STATE_HOME": "/y"}))
	if err != nil || got != "/x" {
		t.Errorf("State = %q, %v; want %q", got, err, "/x")
	}
}

func TestStateXDG(t *testing.T) {
	got, err := State(fakeEnv(map[string]string{"XDG_STATE_HOME": "/y"}))
	if want := filepath.Join("/y", "patcc"); err != nil || got != want {
		t.Errorf("State = %q, %v; want %q", got, err, want)
	}
}

func TestStateDefault(t *testing.T) {
	var want string
	vars := map[string]string{}
	if runtime.GOOS == "windows" {
		vars["LocalAppData"] = `C:\la`
		want = filepath.Join(`C:\la`, "patcc")
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skipf("no home folder here: %v", err)
		}
		want = filepath.Join(home, ".local", "state", "patcc")
		if runtime.GOOS == "darwin" {
			want = filepath.Join(home, "Library", "Application Support", "patcc")
		}
	}
	got, err := State(fakeEnv(vars))
	if err != nil || got != want {
		t.Errorf("State = %q, %v; want %q", got, err, want)
	}
}

func TestStateWindowsWithoutLocalAppData(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("LocalAppData is used on Windows only")
	}
	if got, err := State(fakeEnv(nil)); err == nil {
		t.Errorf("State = %q, want an error", got)
	}
}

func TestMoved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	usualState := filepath.Join(home, ".local", "state")
	switch runtime.GOOS {
	case "darwin":
		usualState = filepath.Join(home, "Library", "Application Support")
	case "windows":
		usualState = home // as LocalAppData below
	}
	elsewhere := t.TempDir()
	config := []string{"PATCC_CONFIG_DIR=" + filepath.Join(elsewhere, "patcc")}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		config = nil // the variable means nothing there
	}
	for what, c := range map[string]struct {
		vars map[string]string
		want []string
	}{
		"nothing set":           {nil, nil},
		"config elsewhere":      {map[string]string{"XDG_CONFIG_HOME": elsewhere}, config},
		"config as usual":       {map[string]string{"XDG_CONFIG_HOME": filepath.Join(home, ".config")}, nil},
		"config is patcc's own": {map[string]string{"XDG_CONFIG_HOME": elsewhere, "PATCC_CONFIG_DIR": "/x"}, nil},
		"state elsewhere":       {map[string]string{"XDG_STATE_HOME": elsewhere}, []string{"PATCC_STATE_DIR=" + filepath.Join(elsewhere, "patcc")}},
		"state as usual":        {map[string]string{"XDG_STATE_HOME": usualState}, nil},
		"state is patcc's own":  {map[string]string{"XDG_STATE_HOME": elsewhere, "PATCC_STATE_DIR": "/x"}, nil},
	} {
		t.Setenv("XDG_CONFIG_HOME", c.vars["XDG_CONFIG_HOME"]) // os.UserConfigDir looks there itself
		got := Moved(func(name string) string {
			if name == "LocalAppData" {
				return home
			}
			return c.vars[name]
		})
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", what, got, c.want)
		}
	}
}
