package install

import (
	"slices"
	"testing"
)

func TestEnvArguments(t *testing.T) {
	p := Params{Env: []string{"PATCC_A=1", "PATCC_B=two words"}}
	want := []string{"--env", "PATCC_A=1", "--env", "PATCC_B=two words"}
	if got := p.EnvArguments(); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := (Params{}).EnvArguments(); len(got) != 0 {
		t.Errorf("without variables: %q", got)
	}
}
