package testkit

import (
	"os/exec"
	"testing"

	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
)

// A Service of a test must reach neither a real program nor a real Pat, nor
// listen where a VARA of the machine does.
func TestUnsafeOptions(t *testing.T) {
	noProgram := func(string) (string, error) { return "", exec.ErrNotFound }
	env := func(pat, hf, fm string) func(string) string {
		return func(name string) string {
			return map[string]string{"PATCC_PAT_ADDR": pat, "PATCC_XARA_HF_ADDR": hf, "PATCC_XARA_FM_ADDR": fm}[name]
		}
	}
	const hf, fm = "127.0.0.1:9000", "127.0.0.1:9100"
	stored := t.TempDir()
	if err := store.Save(stored, store.File{Settings: store.Settings{XaraHFAddr: hf, XaraFMAddr: fm}}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		o    service.Options
		safe bool
	}{
		"as Options makes them": {Options(t, t.TempDir(), ""), true},
		"given by hand":         {service.Options{LookPath: noProgram, Env: env(NoPat, hf, fm)}, true},
		"no LookPath":           {service.Options{Env: env(NoPat, hf, fm)}, false},
		"no Env":                {service.Options{LookPath: noProgram}, false},
		"no Pat address":        {service.Options{LookPath: noProgram, Env: env("", hf, fm)}, false},
		"no VARA HF address":    {service.Options{LookPath: noProgram, Env: env(NoPat, "", fm)}, false},
		"no VARA FM address":    {service.Options{LookPath: noProgram, Env: env(NoPat, hf, "")}, false},
		"port 8400":             {service.Options{LookPath: noProgram, Env: env(NoPat, "localhost:8400", fm)}, false},
		"port 8500":             {service.Options{LookPath: noProgram, Env: env(NoPat, hf, "127.0.0.1:8500")}, false},
		"port 8500 for VARA HF": {service.Options{LookPath: noProgram, Env: env(NoPat, "127.0.0.1:8500", fm)}, false},
		"addresses in the file": {service.Options{ConfigDir: stored, LookPath: noProgram, Env: env(NoPat, "", "")}, true},
	} {
		if got := unsafeOptions(c.o); (got == "") != c.safe {
			t.Errorf("%s: %q, want safe %v", name, got, c.safe)
		}
	}
}
