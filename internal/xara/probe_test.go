package xara

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// script writes a shell script that stands for a program file. It records the
// options it was run with in the file beside it.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "xara")
	text := "#!/bin/sh\necho \"$*\" >>\"$0.args\"\n" + body
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func probe(t *testing.T, path string) (Program, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return Probe(ctx, path)
}

func TestProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the program here is a shell script")
	}

	for help, driveMax := range map[string]bool{
		"--drive-db D  TX drive":                         false,
		"--drive-db D  TX drive\n  --drive-max-db M  up": true,
	} {
		path := script(t, "case $1 in --version) echo 'xara 1.3.0';; --help) echo '"+help+"';; esac\n")
		got, err := probe(t, path)
		if want := (Program{Path: path, Version: "1.3.0", DriveMax: driveMax}); err != nil || got != want {
			t.Errorf("Probe = %+v, %v; want %+v", got, err, want)
		}
		ran, err := os.ReadFile(path + ".args")
		if err != nil || string(ran) != "--version\n--help\n" {
			t.Errorf("ran with %q, %v", ran, err)
		}
	}

	t.Run("another program", func(t *testing.T) {
		_, err := probe(t, script(t, "echo 'rigctld 4.7'\n"))
		if err == nil || !strings.Contains(err.Error(), "rigctld 4.7") {
			t.Errorf("error %v does not quote what was printed", err)
		}
	})
	t.Run("fails", func(t *testing.T) {
		path := script(t, "echo 'broken' >&2; exit 1\n")
		_, err := probe(t, path)
		if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "broken") {
			t.Errorf("error %v", err)
		}
	})
	t.Run("fails silently", func(t *testing.T) {
		path := script(t, "exit 1\n")
		if _, err := probe(t, path); err == nil || !strings.HasSuffix(err.Error(), "--version: exit status 1") {
			t.Errorf("error %q", err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "xara")
		if _, err := probe(t, path); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("error %v does not name the file", err)
		}
	})
	t.Run("time limit", func(t *testing.T) {
		path := script(t, "exec sleep 30\n")
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, err := Probe(ctx, path); err == nil || !strings.HasSuffix(err.Error(), path+" --version: it did not end in time") {
			t.Errorf("error %v", err)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("took %v", took)
		}
	})
}
