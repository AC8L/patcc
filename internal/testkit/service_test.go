package testkit

import (
	"os/exec"
	"testing"

	"github.com/AC8L/patcc/internal/service"
)

// A Service of a test must reach neither a real program nor a real Pat.
func TestUnsafeOptions(t *testing.T) {
	noProgram := func(string) (string, error) { return "", exec.ErrNotFound }
	env := func(addr string) func(string) string {
		return func(name string) string {
			if name == "PATCC_PAT_ADDR" {
				return addr
			}
			return ""
		}
	}
	for name, c := range map[string]struct {
		o    service.Options
		safe bool
	}{
		"as Options makes them": {Options(t, t.TempDir(), ""), true},
		"given by hand":         {service.Options{LookPath: noProgram, Env: env(NoPat)}, true},
		"no LookPath":           {service.Options{Env: env(NoPat)}, false},
		"no Env":                {service.Options{LookPath: noProgram}, false},
		"no Pat address":        {service.Options{LookPath: noProgram, Env: env("")}, false},
	} {
		if got := unsafeOptions(c.o); (got == "") != c.safe {
			t.Errorf("%s: %q, want safe %v", name, got, c.safe)
		}
	}
}
