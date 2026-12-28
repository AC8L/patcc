package carried

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// It holds for a source build, whose payload folder is empty, and in a tree
// where the build service has filled it.
func TestEmbeddedMatchesThePayloadFolder(t *testing.T) {
	_, statErr := os.Stat(filepath.Join("payload", "manifest.json"))
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatal(statErr)
	}
	filled := statErr == nil
	s, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if s.Carries() != filled {
		t.Errorf("Carries() = %v, with a manifest in payload/: %v", s.Carries(), filled)
	}
	if !filled && (len(s.Programs()) != 0 || s.ID() != "") {
		t.Errorf("Programs() = %v, ID() = %q, want nothing", s.Programs(), s.ID())
	}
}

// built writes the named contents as files of their own and returns the
// manifest and the map that Pack takes.
func built(t *testing.T) (Manifest, map[string]string, map[string]string) {
	t.Helper()
	contents := map[string]string{
		"hamlib/rigctld.exe":     "the rigctld program",
		"hamlib/libhamlib-4.dll": "the library",
		"libusb/libusb-1.0.so.0": "another library",
	}
	m := Manifest{
		Platform: "linux/arm64",
		Components: []Component{
			{ID: "hamlib", Name: "Hamlib", Version: "4.7.2", Models: []int{2060}},
			{ID: "libusb", Name: "libusb", Version: "1.0.27", Inside: "hamlib"},
		},
		Files: []File{
			{Path: "hamlib/rigctld.exe"},
			{Path: "hamlib/libhamlib-4.dll"},
			{Path: "libusb/libusb-1.0.so.0"},
		},
	}
	from := t.TempDir()
	files := map[string]string{}
	for path, content := range contents {
		name := filepath.Join(from, strings.ReplaceAll(path, "/", "-"))
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		files[path] = name
	}
	return m, files, contents
}

func TestPackAndOpen(t *testing.T) {
	m, files, contents := built(t)
	dir := t.TempDir()
	if err := Pack(dir, m, files); err != nil {
		t.Fatal(err)
	}
	s, err := Open(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Carries() {
		t.Fatal("Carries() = false")
	}

	stored, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(stored)
	if want := hex.EncodeToString(sum[:])[:12]; s.ID() != want {
		t.Errorf("ID() = %q, want %q", s.ID(), want)
	}
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(s.ID()) {
		t.Errorf("ID() = %q, want 12 hex digits", s.ID())
	}
	again, err := Open(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	if again.ID() != s.ID() {
		t.Errorf("a second Open gives ID %q, the first %q", again.ID(), s.ID())
	}
	if !strings.HasSuffix(string(stored), "}\n") || !strings.Contains(string(stored), "\n\t") {
		t.Errorf("manifest.json is not indented with a final newline:\n%s", stored)
	}

	got := s.Manifest().Files
	if len(got) != len(m.Files) {
		t.Fatalf("Files = %v", got)
	}
	for i, f := range got {
		content := contents[m.Files[i].Path]
		sum := sha256.Sum256([]byte(content))
		want := File{Path: m.Files[i].Path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
		if f != want {
			t.Errorf("Files[%d] = %+v, want %+v", i, f, want)
		}
		r, err := s.open(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		unpacked, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if string(unpacked) != content {
			t.Errorf("%s holds %q, want %q", f.Path, unpacked, content)
		}
	}
	if m.Files[0].SHA256 != "" {
		t.Error("Pack changed the caller's manifest")
	}

	if c, ok := s.Component("libusb"); !ok || !reflect.DeepEqual(c, m.Components[1]) {
		t.Errorf("Component(libusb) = %+v, %v", c, ok)
	}
	if _, ok := s.Component("pat"); ok {
		t.Error("Component(pat) is there")
	}
	if p := s.Programs(); len(p) != 1 || p[0].ID != "hamlib" {
		t.Errorf("Programs() = %+v, want hamlib alone", p)
	}
}

func TestPackReplacesWhatWasThere(t *testing.T) {
	m, files, _ := built(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".keep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m.Files = m.Files[:2]
	delete(files, "libusb/libusb-1.0.so.0")
	if err := Pack(dir, m, files); err != nil {
		t.Fatal(err)
	}
	m.Files = m.Files[:1]
	delete(files, "hamlib/libhamlib-4.dll")
	if err := Pack(dir, m, files); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "files", "hamlib", "libhamlib-4.dll.gz")
	if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file of the earlier set is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".keep")); err != nil {
		t.Error(err)
	}
	if _, err := Open(os.DirFS(dir)); err != nil {
		t.Error(err)
	}
}

// payload is a payload holding manifest m and, for each of packed, a file.
func payload(t *testing.T, m Manifest, packed ...string) fstest.MapFS {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"manifest.json": {Data: data}}
	for _, path := range packed {
		fsys["files/"+path+".gz"] = &fstest.MapFile{}
	}
	return fsys
}

func TestOpenRefuses(t *testing.T) {
	hamlib := []Component{{ID: "hamlib"}}
	one := func(path string) Manifest {
		return Manifest{Components: hamlib, Files: []File{{Path: path}}}
	}
	cases := []struct {
		name     string
		manifest Manifest
		packed   []string
		says     string
	}{
		{"file not there", one("hamlib/rigctld"), nil, "hamlib/rigctld"},
		{"above the payload", one("../x"), nil, "../x"},
		{"unknown component", one("pat/pat"), []string{"pat/pat"}, "pat/pat"},
		{"no component", one("rigctld"), []string{"rigctld"}, "rigctld"},
		{"deeper", one("hamlib/bin/rigctld"), []string{"hamlib/bin/rigctld"}, "hamlib/bin/rigctld"},
		{"backslash", one(`hamlib/bin\rigctld`), []string{`hamlib/bin\rigctld`}, `hamlib/bin\rigctld`},
		{"empty name", one("hamlib/"), nil, "hamlib/"},
		{"dot name", one("hamlib/."), nil, "hamlib/."},
		{"dot dot name", one("hamlib/.."), nil, "hamlib/.."},
		{"path twice", Manifest{Components: hamlib, Files: []File{{Path: "hamlib/rigctld"}, {Path: "hamlib/rigctld"}}},
			[]string{"hamlib/rigctld"}, "hamlib/rigctld"},
		{"component twice", Manifest{Components: []Component{{ID: "hamlib"}, {ID: "hamlib"}}}, nil, `"hamlib" twice`},
		{"inside nothing", Manifest{Components: []Component{{ID: "libusb", Inside: "pat"}}}, nil, `"pat"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := Open(payload(t, c.manifest, c.packed...))
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("error %v, want one naming %s", err, c.says)
			}
			if s.Carries() {
				t.Error("a refused payload is carried")
			}
		})
	}
	for _, stray := range []string{"files/hamlib/rigctl.gz", "files/hamlib/rigctld", "files/stray"} {
		t.Run("unlisted "+stray, func(t *testing.T) {
			fsys := payload(t, one("hamlib/rigctld"), "hamlib/rigctld")
			fsys[stray] = &fstest.MapFile{}
			if _, err := Open(fsys); err == nil || !strings.Contains(err.Error(), stray) {
				t.Errorf("error %v, want one naming %s", err, stray)
			}
		})
	}
	t.Run("a .keep at the top is no stray", func(t *testing.T) {
		fsys := payload(t, one("hamlib/rigctld"), "hamlib/rigctld")
		fsys[".keep"] = &fstest.MapFile{}
		if _, err := Open(fsys); err != nil {
			t.Error(err)
		}
	})
	t.Run("not JSON", func(t *testing.T) {
		if _, err := Open(fstest.MapFS{"manifest.json": {Data: []byte("{")}}); err == nil {
			t.Error("no error")
		}
	})
}

func TestOpenWithoutManifest(t *testing.T) {
	s, err := Open(os.DirFS(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if s.Carries() || s.ID() != "" || len(s.Programs()) != 0 {
		t.Errorf("not the zero Set: %+v", s)
	}
}

func TestPackRefuses(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Manifest, map[string]string)
		says   string
	}{
		{"file not given", func(_ *Manifest, f map[string]string) { delete(f, "hamlib/rigctld.exe") }, "hamlib/rigctld.exe"},
		{"file not listed", func(_ *Manifest, f map[string]string) { f["hamlib/rigctl"] = "x" }, "hamlib/rigctl "},
		{"bad path", func(m *Manifest, f map[string]string) {
			m.Files = append(m.Files, File{Path: "../x"})
			f["../x"] = f["hamlib/rigctld.exe"]
		}, "../x"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, files, _ := built(t)
			c.change(&m, files)
			dir := t.TempDir()
			err := Pack(dir, m, files)
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("error %v, want one naming %s", err, c.says)
			}
			if left, _ := os.ReadDir(dir); len(left) != 0 {
				t.Errorf("a refused Pack wrote %v", left)
			}
		})
	}
}
