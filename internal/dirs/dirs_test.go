package dirs

import (
	"os"
	"path/filepath"
	"runtime"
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
