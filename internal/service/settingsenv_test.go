package service

import (
	"maps"
	"testing"
)

func TestSettingsEnv(t *testing.T) {
	o := testOptions(t, "")
	env := map[string]string{
		"PATCC_PAT_ADDR":   "http://127.0.0.1:1",
		"PATCC_PAT_BIN":    "/opt/pat",
		"PATCC_WITH_PAT":   "false",
		"PATCC_CONFIG_DIR": "/elsewhere", // goes before no setting
	}
	o.Env = func(name string) string { return env[name] }
	s := startSvc(t, o)

	want := map[string]string{
		"PATCC_PAT_ADDR": "http://127.0.0.1:1",
		"PATCC_PAT_BIN":  "/opt/pat",
		"PATCC_WITH_PAT": "false",
	}
	if got := s.SettingsEnv(); !maps.Equal(got, want) {
		t.Errorf("SettingsEnv = %v, want %v", got, want)
	}
}

func TestWithPatOption(t *testing.T) {
	o := testOptions(t, "")
	if s := startSvc(t, o); s.WithPatOption() {
		t.Error("WithPatOption without the option")
	}
	o = testOptions(t, "")
	o.WithPat = true
	o.Env = func(name string) string { // an address where no Pat can be started
		if name == "PATCC_PAT_ADDR" {
			return "http://192.0.2.1:1"
		}
		return ""
	}
	if s := startSvc(t, o); !s.WithPatOption() {
		t.Error("no WithPatOption with the option")
	}
}
