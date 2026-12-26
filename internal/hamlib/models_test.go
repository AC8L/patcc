package hamlib

import (
	"os"
	"path/filepath"
	"testing"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func byID(ms []Model, id int) Model {
	for _, m := range ms {
		if m.ID == id {
			return m
		}
	}
	return Model{}
}

func TestParseModels(t *testing.T) {
	ms := ParseModels(readTestdata(t, "rigctl-l-4.7.2.txt"))
	if len(ms) < 250 {
		t.Fatalf("got %d models, want at least 250", len(ms))
	}
	for _, want := range []Model{
		{1, "Hamlib", "Dummy", "Stable"},
		{2, "Hamlib", "NET rigctl", "Stable"},
		{2057, "QRPLabs", "QMX", "Beta"},
		// The maker fills its column, so only one space precedes the name.
		{23003, "DTTS Microwave Society", "DttSP IPC", "Stable"},
	} {
		if got := byID(ms, want.ID); got != want {
			t.Errorf("model %d = %+v, want %+v", want.ID, got, want)
		}
	}
	for id, name := range map[int]string{3085: "IC-705", 1036: "FT-891"} {
		if got := byID(ms, id).Name; got != name {
			t.Errorf("model %d name = %q, want %q", id, got, name)
		}
	}
	seen := map[int]bool{}
	for i, m := range ms {
		if seen[m.ID] {
			t.Errorf("model %d listed twice", m.ID)
		}
		seen[m.ID] = true
		if m.ID == 0 || m.Mfg == "Mfg" {
			t.Errorf("header taken for a model: %+v", m)
		}
		if i > 0 {
			prev := ms[i-1]
			if prev.Mfg > m.Mfg || (prev.Mfg == m.Mfg && prev.Name > m.Name) {
				t.Errorf("out of order: %+v before %+v", prev, m)
			}
		}
	}
}

func TestParseModelsWindowsLineEnds(t *testing.T) {
	in := "     1  Hamlib                 Dummy                   20240709.0      Stable      RIG_MODEL_DUMMY\r\n"
	ms := ParseModels([]byte(in + in))
	if len(ms) != 1 || ms[0] != (Model{1, "Hamlib", "Dummy", "Stable"}) {
		t.Errorf("got %+v", ms)
	}
}

func TestParseModelsGarbage(t *testing.T) {
	for _, in := range [][]byte{nil, []byte(""), []byte("\n\n"), []byte("no models here"), []byte("7\n8 x\n  9  only")} {
		if ms := ParseModels(in); len(ms) != 0 {
			t.Errorf("ParseModels(%q) = %+v, want none", in, ms)
		}
	}
}

func TestIsTest(t *testing.T) {
	if !IsTest(Model{ID: 1, Mfg: "Hamlib", Name: "Dummy"}) {
		t.Error("Dummy is a test model")
	}
	if IsTest(Model{ID: 2057, Mfg: "QRPLabs", Name: "QMX"}) {
		t.Error("QMX is not a test model")
	}
}
