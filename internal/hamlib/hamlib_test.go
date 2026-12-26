package hamlib

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func writeStub(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// stubHamlib makes a folder holding pretend rigctl and rigctld programs.
func stubHamlib(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stubs are shell scripts")
	}
	dir := t.TempDir()
	writeStub(t, dir, "rigctld", `echo "rigctld Hamlib 4.7.2 2026-06-21T13:07:37Z SHA=0 64-bit"`)
	writeStub(t, dir, "rigctl", `echo "     1  Hamlib                 Dummy                   1.0      Stable      RIG_MODEL_DUMMY"
echo "  2057  QRPLabs                QMX                     1.0      Beta        RIG_MODEL_QRPLABS_QMX" >&2`)
	return dir
}

func noLookPath(t *testing.T) func(string) (string, error) {
	return func(name string) (string, error) {
		t.Errorf("looked %q up on the PATH", name)
		return "", errors.New("not used")
	}
}

func checkStubInstall(t *testing.T, got Install, dir string) {
	t.Helper()
	want := Install{dir, filepath.Join(dir, "rigctl"), filepath.Join(dir, "rigctld"), "4.7.2"}
	if got != want {
		t.Errorf("Install = %+v, want %+v", got, want)
	}
}

func TestFindInDir(t *testing.T) {
	dir := stubHamlib(t)
	got, err := Find(dir, noLookPath(t))
	if err != nil {
		t.Fatal(err)
	}
	checkStubInstall(t, got, dir)
}

// A bare program name would be searched for on the PATH when run.
func TestFindInCurrentDir(t *testing.T) {
	dir := stubHamlib(t)
	t.Chdir(dir)
	got, err := Find(".", noLookPath(t))
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got.Rigctl) || !filepath.IsAbs(got.Rigctld) {
		t.Errorf("paths are not absolute: %+v", got)
	}
}

func TestFindOnPath(t *testing.T) {
	dir := stubHamlib(t)
	got, err := Find("", func(name string) (string, error) {
		if name != "rigctld" {
			t.Errorf("looked up %q, want rigctld", name)
		}
		return filepath.Join(dir, name), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	checkStubInstall(t, got, dir)
}

func wantErrorNaming(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not name %q", err, part)
		}
	}
}

func TestFindMissing(t *testing.T) {
	dir := t.TempDir()
	_, err := Find(dir, noLookPath(t))
	wantErrorNaming(t, err, "rigctld", dir)
}

func TestFindMissingRigctl(t *testing.T) {
	dir := stubHamlib(t)
	if err := os.Remove(filepath.Join(dir, "rigctl")); err != nil {
		t.Fatal(err)
	}
	_, err := Find(dir, noLookPath(t))
	wantErrorNaming(t, err, "rigctl not found", dir)

	_, err = Find("", func(name string) (string, error) { return filepath.Join(dir, name), nil })
	wantErrorNaming(t, err, "rigctl not found", dir)
}

func TestFindNotOnPath(t *testing.T) {
	_, err := Find("", func(string) (string, error) { return "", exec.ErrNotFound })
	wantErrorNaming(t, err, "rigctld", "PATH")
}

func TestFindUnknownVersion(t *testing.T) {
	dir := stubHamlib(t)
	writeStub(t, dir, "rigctld", `echo "something else"`)
	_, err := Find(dir, noLookPath(t))
	wantErrorNaming(t, err, "version", "something else")
}

func TestModelsReadsBothStreams(t *testing.T) {
	dir := stubHamlib(t)
	inst, err := Find(dir, noLookPath(t))
	if err != nil {
		t.Fatal(err)
	}
	ms, err := inst.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || byID(ms, 1).Name != "Dummy" || byID(ms, 2057).Name != "QMX" {
		t.Errorf("Models = %+v", ms)
	}
}

func TestModelsFailure(t *testing.T) {
	dir := stubHamlib(t)
	inst, err := Find(dir, noLookPath(t))
	if err != nil {
		t.Fatal(err)
	}
	writeStub(t, dir, "rigctl", "echo broken library >&2\nexit 2")
	_, err = inst.Models(context.Background())
	wantErrorNaming(t, err, "rigctl", "broken library")
}

func TestRealHamlib(t *testing.T) {
	dir := os.Getenv("PATCC_HAMLIB_DIR")
	inst, err := Find(dir, exec.LookPath)
	if err != nil {
		if dir == "" {
			t.Skipf("no Hamlib here: %v", err)
		}
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d+\.\d+`).MatchString(inst.Version) {
		t.Errorf("Version = %q", inst.Version)
	}
	ms, err := inst.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if byID(ms, 1).ID != 1 {
		t.Errorf("model 1 missing from %d models", len(ms))
	}
}
