package service

import (
	"maps"
	"testing"

	"github.com/AC8L/patcc/internal/store"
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

func TestXaraModemAddr(t *testing.T) {
	o := testOptions(t, "")
	env := map[string]string{"PATCC_PAT_ADDR": "http://127.0.0.1:1"}
	o.Env = func(name string) string { return env[name] }
	s := startSvc(t, o)
	check := func(hf, fm string) {
		t.Helper()
		if got := s.modemAddr("xara", "varahf"); got != hf {
			t.Errorf("VARA HF at %q, want %q", got, hf)
		}
		if got := s.modemAddr("xara", "varafm"); got != fm {
			t.Errorf("VARA FM at %q, want %q", got, fm)
		}
	}
	check("127.0.0.1:8400", "127.0.0.1:8500")
	if err := s.UpdateSettings(store.Settings{XaraHFAddr: "127.0.0.1:9000", XaraFMAddr: "127.0.0.1:9100"}); err != nil {
		t.Fatal(err)
	}
	check("127.0.0.1:9000", "127.0.0.1:9100")
	env["PATCC_XARA_HF_ADDR"], env["PATCC_XARA_FM_ADDR"] = "127.0.0.1:9200", "127.0.0.1:9300"
	check("127.0.0.1:9200", "127.0.0.1:9300")
}
