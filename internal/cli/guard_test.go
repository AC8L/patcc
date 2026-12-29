package cli

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// moduleRoot walks up from the test's folder to the one holding go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test folder")
		}
		dir = parent
	}
}

// A live Pat may be listening on its default port, so no test and no script
// may name it. This file is the one exception.
func TestNothingNamesTheLivePat(t *testing.T) {
	const port = "8080"
	root := moduleRoot(t)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "internal/cli/guard_test.go" {
			return nil
		}
		if !strings.HasSuffix(rel, "_test.go") && !strings.HasPrefix(rel, "scripts/") &&
			!strings.HasPrefix(rel, "internal/testkit/") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(port)) {
			t.Errorf("%s contains %q", rel, port)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Which file this patcc is has one answer, ownFile's: another one could name a
// link, a file that is gone or an AppImage's mount. ownFile has ownAppImage look
// first whether there is an AppImage. The helpers of the tests are no part of
// patcc.
func TestOnlyOwnFileAsksForTheProgram(t *testing.T) {
	root := moduleRoot(t)
	found := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "internal/testkit" || path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, call := range []string{"os.Executable", "executable()"} {
			if n := bytes.Count(data, []byte(call)); n > 0 {
				found[rel+": "+call] = n
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The variable that tests replace, and the two calls of it.
	want := map[string]int{"internal/cli/install.go: os.Executable": 1,
		"internal/cli/ownfile.go: executable()": 1, "internal/cli/appimage.go: executable()": 1}
	if !maps.Equal(found, want) {
		t.Errorf("found %v, want %v", found, want)
	}
}
