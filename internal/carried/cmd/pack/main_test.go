package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/carried"
)

// write makes the named files, and the folders they are in.
func write(t *testing.T, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadManifest(t *testing.T) {
	cases := []struct {
		name, content, says string // says "": it is accepted
	}{
		{"good", `{"platform":"linux/arm64","components":[{"id":"pat","models":[1]}]}` + "\n", ""},
		{"unknown field", `{"components":[{"id":"pat","model":[2060]}]}`, `"model"`},
		{"a second value", `{"components":[]} {}`, "follows"},
		{"rubbish after it", `{"components":[]} x`, "follows"},
		{"files", `{"files":[{"path":"pat/pat"}]}`, `"files"`},
		{"no files, but the field", `{"files":[]}`, `"files"`},
		{"not JSON", `{`, "manifest.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "manifest.json")
			write(t, map[string]string{name: c.content})
			_, err := readManifest(name)
			switch {
			case c.says == "" && err != nil:
				t.Error(err)
			case c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)):
				t.Errorf("error %v, want one naming %s", err, c.says)
			}
		})
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	from, out := filepath.Join(dir, "built"), filepath.Join(dir, "payload")
	write(t, map[string]string{
		manifest:                                `{"components":[{"id":"pat"},{"id":"libax25","inside":"pat"}]}`,
		filepath.Join(from, "pat", "pat"):       "the program",
		filepath.Join(from, "pat", "a.dll"):     "a library",
		filepath.Join(from, "manifest.in.json"): "not a carried file",
	})
	args := []string{"-manifest", manifest, "-from", from, "-out", out}

	var said strings.Builder
	if err := run(args, &said); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{12}: 2 files\n$`).MatchString(said.String()) {
		t.Errorf("it says %q", said.String())
	}
	set, err := carried.Open(os.DirFS(out))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range set.Manifest().Files {
		paths = append(paths, f.Path)
	}
	if got := strings.Join(paths, " "); got != "pat/a.dll pat/pat" {
		t.Errorf("files %q", got)
	}

	if err := run([]string{"-manifest", manifest, "-out", out}, &said); err == nil {
		t.Error("no error without -from")
	}

	// A folder below a component's is not a carried file.
	write(t, map[string]string{filepath.Join(from, "pat", "lib", "x"): "x"})
	if err := run(args, &said); err == nil || !strings.Contains(err.Error(), "pat/lib") {
		t.Errorf("error %v, want one naming pat/lib", err)
	}

	// A program whose folder is not there must not be left out unnoticed.
	if err := os.RemoveAll(filepath.Join(from, "pat")); err != nil {
		t.Fatal(err)
	}
	if err := run(args, &said); err == nil || !strings.Contains(err.Error(), `"pat"`) {
		t.Errorf("error %v, want one naming pat", err)
	}
}
