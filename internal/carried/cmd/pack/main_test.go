package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	from, out := filepath.Join(dir, "built"), filepath.Join(dir, "payload")
	if err := os.MkdirAll(filepath.Join(from, "pat"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		manifest:                          `{"components":[{"id":"pat"}],"files":[{"path":"pat/pat"}]}`,
		filepath.Join(from, "pat", "pat"): "the program",
	} {
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var said strings.Builder
	if err := run([]string{"-manifest", manifest, "-from", from, "-out", out}, &said); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{12}: 1 files\n$`).MatchString(said.String()) {
		t.Errorf("it says %q", said.String())
	}
	if err := run([]string{"-manifest", manifest, "-out", out}, &said); err == nil {
		t.Error("no error without -from")
	}
}
