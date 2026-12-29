package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOwnFileResolvesLinks(t *testing.T) {
	m := pretend(t, "linux")
	target := m.exe
	link := target + "-link"
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	m.exe = link
	if got, err := ownFile(); err != nil || got != target {
		t.Errorf("got %q, %v, want %q", got, err, target)
	}
}

// An update may move or delete the program while patcc runs.
func TestOwnFileGone(t *testing.T) {
	m := pretend(t, "linux")
	if err := os.Remove(m.exe); err != nil {
		t.Fatal(err)
	}
	if got, err := ownFile(); err == nil || got != "" || !strings.Contains(err.Error(), "cannot tell where patcc is") {
		t.Errorf("got %q, %v", got, err)
	}
}

// A program that will not stay where it is makes no service file.
func TestLastingRefusesPassingPlace(t *testing.T) {
	for _, linked := range []bool{false, true} {
		m := pretend(t, "darwin")
		inTemp := filepath.Join(m.temp, "go-build1", "patcc")
		if err := os.MkdirAll(filepath.Dir(inTemp), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(inTemp, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if linked {
			link := m.exe + "-link"
			if err := os.Symlink(inTemp, link); err != nil {
				t.Skipf("no symlinks here: %v", err)
			}
			m.exe = link
		} else {
			m.exe = inTemp
		}
		c, out, errOut := run("install")
		if c != 1 || out != "" || !strings.Contains(errOut, "lasting place") {
			t.Errorf("linked %v: code %d, out %q, err %q", linked, c, out, errOut)
		}
		m.nothingDone(t)
	}
}

func TestRunParams(t *testing.T) {
	p := runParams("/opt/patcc", "127.0.0.1:8090", true,
		[]string{"PATCC_PAT_ADDR=http://127.0.0.1:1", "PATCC_ADDR=:9", "PATCC_WITH_PAT=", "HOME=/x"}, "/usr/bin")
	if p.Exe != "/opt/patcc" || p.Addr != "" || !p.WithPat || p.Path != "/usr/bin" {
		t.Errorf("got %+v", p)
	}
	if want := []string{"PATCC_PAT_ADDR=http://127.0.0.1:1"}; !slices.Equal(p.Env, want) {
		t.Errorf("Env %q, want %q", p.Env, want)
	}
	p = runParams("/opt/patcc", "0.0.0.0:8090", false, []string{"PATCC_WITH_PAT=true", "PATCC_FIRST_PORT=1"}, "")
	if p.Addr != "0.0.0.0:8090" || p.WithPat {
		t.Errorf("got %+v", p)
	}
	if want := []string{"PATCC_FIRST_PORT=1", "PATCC_WITH_PAT=true"}; !slices.Equal(p.Env, want) {
		t.Errorf("Env %q, want %q", p.Env, want)
	}
}

// A service starts in another folder than the one patcc was started in.
func TestRunParamsMakesFoldersAbsolute(t *testing.T) {
	t.Chdir(t.TempDir())
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	in := func(name string) string { return filepath.Join(here, name) }
	p := runParams("/opt/patcc", "127.0.0.1:8090", false, []string{
		"PATCC_CONFIG_DIR=data", "PATCC_STATE_DIR=./state", "PATCC_HAMLIB_DIR=ham",
		"PATCC_PAT_BIN=pat", "PATCC_XARA_BIN=./xara", "PATCC_PAT_ADDR=a/b",
	}, "")
	want := []string{
		"PATCC_CONFIG_DIR=" + in("data"), "PATCC_HAMLIB_DIR=" + in("ham"), "PATCC_PAT_ADDR=a/b",
		"PATCC_PAT_BIN=pat", "PATCC_STATE_DIR=" + in("state"), "PATCC_XARA_BIN=" + in("xara"),
	}
	if !slices.Equal(p.Env, want) {
		t.Errorf("Env %q, want %q", p.Env, want)
	}
}
