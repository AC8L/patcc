package store

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func sample() File {
	return File{
		Version: 1,
		Settings: Settings{
			PatAddr:   "http://127.0.0.1:1",
			PatBin:    "/opt/pat/bin/pat",
			HamlibDir: "/opt/hamlib/bin",
			WithPat:   true,
			FirstPort: 45900,
		},
		Radios: []Radio{
			{Name: "TX-500 (shack)", Kind: "serial", Port: "/dev/ttyUSB0", Model: 2050, Speed: 9600,
				Keying: "rts", Extra: "--set-conf=x=1", LeaveLines: true, On: true, TCPPort: 45900, InPat: true},
			{Name: "Радио", Kind: "serial", Model: 1, Keying: "none", TCPPort: 45901},
		},
		PatReloadOwed: true,
	}
}

func writeFile(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestLoadMissingGivesEmpty(t *testing.T) {
	got, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := (File{Version: 1}); !reflect.DeepEqual(got, want) {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	// Twice, so that the second save replaces an existing file.
	for _, want := range []File{{Version: 1}, sample()} {
		if err := Save(dir, want); err != nil {
			t.Fatal(err)
		}
		got, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Load = %+v, want %+v", got, want)
		}
	}
}

func TestPatReloadOwed(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, `{"version":1,"radios":[]}`) // from before there was such a field
	f, err := Load(dir)
	if err != nil || f.PatReloadOwed {
		t.Fatalf("Load = %+v, %v", f, err)
	}
	for _, owed := range []bool{true, false} {
		f.PatReloadOwed = owed
		if err := Save(dir, f); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), `"pat_reload_owed": true`) != owed {
			t.Errorf("file %s, %v; want %v", data, err, owed)
		}
		if f, err = Load(dir); err != nil || f.PatReloadOwed != owed {
			t.Errorf("Load = %+v, %v; want %v", f, err, owed)
		}
	}
}

// The name of a radio's model is in the file only for a radio that has one, so
// that a file without it stays as an older patcc wrote it.
func TestModelName(t *testing.T) {
	dir := t.TempDir()
	const older = `{
  "version": 1,
  "settings": {
    "pat_addr": "",
    "pat_bin": "",
    "hamlib_dir": "",
    "with_pat": false,
    "first_port": 0
  },
  "radios": [
    {
      "name": "MP",
      "kind": "serial",
      "port": "",
      "model": 2060,
      "speed": 0,
      "keying": "cat",
      "extra": "",
      "leave_lines": false,
      "on": true,
      "tcp_port": 45900,
      "vfo": "",
      "in_pat": false
    }
  ],
  "pat_reload_owed": false
}
`
	path := writeFile(t, dir, older)
	f, err := Load(dir)
	if err != nil || len(f.Radios) != 1 || f.Radios[0].ModelIs != "" {
		t.Fatalf("Load = %+v, %v", f, err)
	}
	if err := Save(dir, f); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != older {
		t.Errorf("file %s, %v; want %s", data, err, older)
	}
	f.Radios[0].ModelIs = "Lab599 TX-500MP"
	if err := Save(dir, f); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"model_is": "Lab599 TX-500MP"`) {
		t.Errorf("file %s, %v", data, err)
	}
	if got, err := Load(dir); err != nil || !reflect.DeepEqual(got, f) {
		t.Errorf("Load = %+v, %v; want %+v", got, err, f)
	}
}

// bound is sample with one binding of each mode, as a file that holds modems
// is read back.
func bound() File {
	f := sample()
	f.Version = 2
	f.Bindings = []Binding{
		{Modem: "xara", Mode: "varahf", Radio: "TX-500 (shack)", Capture: "AppleUSBAudioEngine:C-Media: USB, Audio:1,2",
			CaptureName: "USB Audio", Playback: "out-1", PlaybackName: "Speaker", Drive: "4.5", Registered: true, Extra: "--x=1"},
		{Modem: "xara", Mode: "varafm", Radio: "Радио", Capture: "in-2", Playback: "out-2", FMWidth: "narrow"},
	}
	return f
}

func TestBindingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := bound()
	want.Settings.XaraBin = "/opt/xara/bin/xara"
	want.Settings.XaraHFAddr = "127.0.0.1:45910"
	want.Settings.XaraFMAddr = "127.0.0.1:45920"
	want.Settings.FirstModemPort = 45930
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

// A file that holds nothing of modems keeps version 1, so that an operator can
// go back to an older patcc.
func TestVersionRisesOnlyWithModems(t *testing.T) {
	for name, c := range map[string]struct {
		change  func(*File)
		version int
	}{
		"no modems":        {func(*File) {}, 1},
		"empty bindings":   {func(f *File) { f.Bindings = []Binding{} }, 1},
		"a binding":        {func(f *File) { f.Bindings = []Binding{{Modem: "xara", Mode: "varahf"}} }, 2},
		"xara_bin":         {func(f *File) { f.Settings.XaraBin = "/opt/xara" }, 2},
		"xara_hf_addr":     {func(f *File) { f.Settings.XaraHFAddr = "127.0.0.1:45910" }, 2},
		"xara_fm_addr":     {func(f *File) { f.Settings.XaraFMAddr = "127.0.0.1:45920" }, 2},
		"first_modem_port": {func(f *File) { f.Settings.FirstModemPort = 45930 }, 2},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			f := sample()
			f.Version = 3 - c.version // Save decides, not what f holds
			c.change(&f)
			if err := Save(dir, f); err != nil {
				t.Fatal(err)
			}
			got, err := Load(dir)
			if err != nil || got.Version != c.version {
				t.Errorf("Load = %+v, %v; want version %d", got, err, c.version)
			}
		})
	}
}

func TestLoadsBothVersions(t *testing.T) {
	for _, v := range []int{1, 2} {
		dir := t.TempDir()
		writeFile(t, dir, fmt.Sprintf(`{"version":%d,"radios":[]}`, v))
		if f, err := Load(dir); err != nil || f.Version != v {
			t.Errorf("Load of version %d = %+v, %v", v, f, err)
		}
	}
}

func TestSaveSetsVersion(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, File{}); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil || got.Version != 1 {
		t.Errorf("Load = %+v, %v; want version 1", got, err)
	}
}

func TestLoadDamagedFails(t *testing.T) {
	for _, content := range []string{`{"version":1,"radios":[`, "", `{}`, `null`} {
		dir := t.TempDir()
		path := writeFile(t, dir, content)
		_, err := Load(dir)
		if err == nil {
			t.Errorf("Load of %q succeeded, want an error", content)
			continue
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error %q does not name %s", err, path)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != content {
			t.Errorf("file is now %q, %v; want %q", after, err, content)
		}
	}
}

func TestLoadNewerVersionFails(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, `{"version":3}`)
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "version 3") || !strings.Contains(err.Error(), path) {
		t.Errorf("Load error = %v, want one naming %s and version 3", err, path)
	}
}

func TestSaveLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, sample()); err != nil {
		t.Fatal(err)
	}
	if got, want := names(t, dir), []string{FileName}; !reflect.DeepEqual(got, want) {
		t.Errorf("folder holds %q, want %q", got, want)
	}
}

func TestSaveKeepsOldFileWhenRenameFails(t *testing.T) {
	// A folder in the place of the file makes the final rename fail.
	dir := t.TempDir()
	target := filepath.Join(dir, FileName)
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(target, "old")
	if err := os.WriteFile(old, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, sample()); err == nil {
		t.Fatal("Save succeeded, want an error")
	}
	if got, err := os.ReadFile(old); err != nil || string(got) != "keep me" {
		t.Errorf("old content = %q, %v", got, err)
	}
	if got, want := names(t, dir), []string{FileName}; !reflect.DeepEqual(got, want) {
		t.Errorf("folder holds %q, want %q", got, want)
	}
}

func TestSaveCreatesPrivateFolderAndFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "patcc")
	if err := Save(dir, sample()); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file modes")
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, FileName): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", path, got, want)
		}
	}
}

// The refusal of a newer file says what this patcc does read.
func TestRefusalNamesTheVersionsRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"version": 3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil || !strings.HasSuffix(err.Error(), "is version 3; this patcc reads versions 1 and 2") {
		t.Errorf("error %v", err)
	}
}
