package carried

import (
	"compress/gzip"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// stand is the payload of built, packed and opened, its folder, and the
// contents of its files by File.Path.
func stand(t *testing.T) (Set, string, map[string]string) {
	t.Helper()
	m, files, contents := built(t)
	dir := t.TempDir()
	if err := Pack(dir, m, files); err != nil {
		t.Fatal(err)
	}
	s, err := Open(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	return s, dir, contents
}

// unpacked is a stand-in set already unpacked below a new root.
func unpacked(t *testing.T) (Set, string, map[string]string) {
	t.Helper()
	s, _, contents := stand(t)
	root := filepath.Join(t.TempDir(), "carried")
	if _, err := s.Unpack(root); err != nil {
		t.Fatal(err)
	}
	return s, root, contents
}

// tree is everything below root, by its path relative to root with "/".
func tree(t *testing.T, root string) map[string]fs.FileInfo {
	t.Helper()
	found := map[string]fs.FileInfo{}
	err := filepath.WalkDir(root, func(name string, _ fs.DirEntry, err error) error {
		if err != nil || name == root {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		// Not d.Info(): on Windows the listing's facts can lag behind a file written a moment ago.
		found[filepath.ToSlash(rel)], err = os.Lstat(name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// onlyCarried fails unless the files below root/ID are the carried ones, with
// the carried bytes and, on Unix, the right to run them.
func onlyCarried(t *testing.T, s Set, root string, contents map[string]string) {
	t.Helper()
	var files []string
	for name, info := range tree(t, filepath.Join(root, s.ID())) {
		if !info.IsDir() {
			files = append(files, name)
		}
	}
	slices.Sort(files)
	if want := slices.Sorted(maps.Keys(contents)); !slices.Equal(files, want) {
		t.Errorf("unpacked files %v, want %v", files, want)
	}
	for path, content := range contents {
		name := s.Path(root, path)
		if want := filepath.Join(root, s.ID(), filepath.FromSlash(path)); name != want {
			t.Errorf("Path(%s) = %q, want %q", path, name, want)
		}
		got, err := os.ReadFile(name)
		if err != nil {
			t.Error(err)
			continue
		}
		if string(got) != content {
			t.Errorf("%s holds %q, want %q", path, got, content)
		}
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
			t.Errorf("%s has mode %v, want 0755", path, info.Mode().Perm())
		}
	}
}

func TestUnpackFirst(t *testing.T) {
	s, _, contents := stand(t)
	root := filepath.Join(t.TempDir(), "carried")
	written, err := s.Unpack(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := slices.Sorted(maps.Keys(contents)); !slices.Equal(written, want) {
		t.Errorf("written = %v, want %v", written, want)
	}
	onlyCarried(t, s, root, contents)
	if runtime.GOOS == "windows" {
		return
	}
	for name, info := range tree(t, filepath.Dir(root)) {
		if info.IsDir() && info.Mode().Perm() != 0o700 {
			t.Errorf("the folder %s has mode %v, want 0700", name, info.Mode().Perm())
		}
	}
}

func TestUnpackAgainWritesNothing(t *testing.T) {
	s, root, contents := unpacked(t)
	then := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for path := range contents {
		if err := os.Chtimes(s.Path(root, path), then, then); err != nil {
			t.Fatal(err)
		}
	}
	written, err := s.Unpack(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 0 {
		t.Errorf("written = %v, want none", written)
	}
	for path := range contents {
		info, err := os.Stat(s.Path(root, path))
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(then) {
			t.Errorf("%s was touched: modified %v", path, info.ModTime())
		}
	}
}

func TestChangedFileIsPutBack(t *testing.T) {
	const path = "hamlib/rigctld.exe"
	// The second is as long as the carried file, so only its sum tells.
	for _, other := range []string{"something else", "the rigctld PROGRAM"} {
		s, root, contents := unpacked(t)
		change := func() {
			t.Helper()
			if err := os.WriteFile(s.Path(root, path), []byte(other), 0o755); err != nil {
				t.Fatal(err)
			}
		}

		change()
		written, err := s.Unpack(root)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(written, []string{path}) {
			t.Errorf("written = %v, want %s alone", written, path)
		}
		onlyCarried(t, s, root, contents)

		change()
		for _, want := range []bool{true, false} {
			rewritten, err := s.Check(root, path)
			if err != nil {
				t.Fatal(err)
			}
			if rewritten != want {
				t.Errorf("Check = %v, want %v", rewritten, want)
			}
		}
		onlyCarried(t, s, root, contents)
	}
}

func TestMissingFileIsPutBack(t *testing.T) {
	const path = "libusb/libusb-1.0.so.0"
	s, root, contents := unpacked(t)

	if err := os.RemoveAll(filepath.Dir(s.Path(root, path))); err != nil {
		t.Fatal(err)
	}
	written, err := s.Unpack(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written, []string{path}) {
		t.Errorf("written = %v, want %s alone", written, path)
	}
	onlyCarried(t, s, root, contents)

	if err := os.Remove(s.Path(root, path)); err != nil {
		t.Fatal(err)
	}
	if rewritten, err := s.Check(root, path); err != nil || !rewritten {
		t.Errorf("Check = %v, %v, want true", rewritten, err)
	}
	onlyCarried(t, s, root, contents)
}

func TestLostRightToRunIsGivenBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no right to run in a file's mode")
	}
	const path = "hamlib/rigctld.exe"
	s, root, contents := unpacked(t)
	if err := os.Chmod(s.Path(root, path), 0o644); err != nil {
		t.Fatal(err)
	}
	written, err := s.Unpack(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written, []string{path}) {
		t.Errorf("written = %v, want %s alone", written, path)
	}
	onlyCarried(t, s, root, contents)
}

func TestUnpackFails(t *testing.T) {
	t.Run("the root is a file", func(t *testing.T) {
		s, _, _ := stand(t)
		dir := t.TempDir()
		root := filepath.Join(dir, "carried")
		if err := os.WriteFile(root, []byte("in the way"), 0o644); err != nil {
			t.Fatal(err)
		}
		written, err := s.Unpack(root)
		if err == nil || !strings.Contains(err.Error(), root) {
			t.Errorf("error %v, want one naming %s", err, root)
		}
		if len(written) != 0 {
			t.Errorf("written = %v", written)
		}
		if _, err := s.Check(root, "hamlib/rigctld.exe"); err == nil || !strings.Contains(err.Error(), root) {
			t.Errorf("Check: error %v, want one naming %s", err, root)
		}
		if left := tree(t, dir); len(left) != 1 {
			t.Errorf("left below the folder: %v", slices.Sorted(maps.Keys(left)))
		}
	})
	t.Run("a folder where a file goes", func(t *testing.T) {
		const path = "hamlib/rigctld.exe"
		s, root, _ := unpacked(t)
		name := s.Path(root, path)
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(name, "full"), 0o700); err != nil {
			t.Fatal(err)
		}
		sameError(t, s, root, path)
		noTemporary(t, root)
	})
	t.Run("a folder that cannot be written to", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("no folder is closed to this user by its mode")
		}
		const path = "hamlib/rigctld.exe"
		s, root, _ := unpacked(t)
		name := s.Path(root, path)
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Dir(name), 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Dir(name), 0o700) })
		sameError(t, s, root, path)
	})
	t.Run("a damaged payload", func(t *testing.T) {
		const path = "hamlib/rigctld.exe"
		s, dir, _ := stand(t)
		f, err := os.Create(filepath.Join(dir, filepath.FromSlash(packed(path))))
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		_, err = z.Write([]byte("the rigctld PROGRAM"))
		if err := errors.Join(err, z.Close(), f.Close()); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		if _, err := s.Unpack(root); err == nil || !strings.Contains(err.Error(), s.Path(root, path)) {
			t.Errorf("error %v, want one naming %s", err, s.Path(root, path))
		}
		if _, err := os.Lstat(s.Path(root, path)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the wrong file is there: %v", err)
		}
		noTemporary(t, root)
	})
}

// sameError fails unless putting the file back fails twice in the same words,
// which name the file and nothing that is there for a moment only: a failure
// that repeats is logged once, and is known by its words.
func sameError(t *testing.T, s Set, root, path string) {
	t.Helper()
	var said []string
	for range 2 {
		_, err := s.Check(root, path)
		if err == nil || !strings.Contains(err.Error(), s.Path(root, path)) || strings.Contains(err.Error(), ".tmp") {
			t.Fatalf("error %v, want one naming %s and no temporary file", err, s.Path(root, path))
		}
		said = append(said, err.Error())
	}
	if said[0] != said[1] {
		t.Errorf("the same fault is %q, then %q", said[0], said[1])
	}
}

// A file that unpacks to more than the manifest says is not read to its end.
func TestLongerThanTheManifestSays(t *testing.T) {
	const path = "hamlib/rigctld.exe"
	s, dir, contents := stand(t)
	f, err := os.Create(filepath.Join(dir, filepath.FromSlash(packed(path))))
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	_, err = z.Write([]byte(contents[path] + strings.Repeat("and more ", 1000)))
	if err := errors.Join(err, z.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	name := s.Path(root, path)
	if _, err := s.Unpack(root); err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "more bytes than") {
		t.Errorf("error %v, want one that %s is too long", err, name)
	}
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the wrong file is there: %v", err)
	}
	noTemporary(t, root)
}

func noTemporary(t *testing.T, root string) {
	t.Helper()
	for name := range tree(t, root) {
		if strings.HasSuffix(name, ".tmp") {
			t.Errorf("a temporary file is left: %s", name)
		}
	}
}

func TestUnpacked(t *testing.T) {
	s, _, _ := stand(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "carried")
	is := func(want bool) {
		t.Helper()
		before := tree(t, dir)
		got, err := s.Unpacked(root)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("Unpacked = %v, want %v", got, want)
		}
		after := tree(t, dir)
		if !maps.EqualFunc(before, after, func(a, b fs.FileInfo) bool {
			return a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
		}) {
			t.Errorf("Unpacked changed the folder: %v, then %v",
				slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
		}
	}
	is(false)
	if _, err := s.Unpack(root); err != nil {
		t.Fatal(err)
	}
	is(true)
	if err := os.WriteFile(s.Path(root, "hamlib/rigctld.exe"), []byte("the rigctld PROGRAM"), 0o755); err != nil {
		t.Fatal(err)
	}
	is(false)
}

func TestNotCarried(t *testing.T) {
	s, _, _ := stand(t)
	root := t.TempDir()
	if p := s.Path(root, "hamlib/rigctl"); p != "" {
		t.Errorf("Path of a file that is not carried = %q", p)
	}
	if _, err := s.Check(root, "hamlib/rigctl"); err == nil || !strings.Contains(err.Error(), "hamlib/rigctl") {
		t.Errorf("Check: error %v, want one naming the file", err)
	}

	var none Set
	written, err := none.Unpack(filepath.Join(root, "carried"))
	if written != nil || err != nil {
		t.Errorf("the zero Set: Unpack = %v, %v", written, err)
	}
	if p := none.Path(root, "hamlib/rigctld"); p != "" {
		t.Errorf("the zero Set: Path = %q", p)
	}
	if left := tree(t, root); len(left) != 0 {
		t.Errorf("written below the root: %v", slices.Sorted(maps.Keys(left)))
	}
}

func TestOlder(t *testing.T) {
	root := t.TempDir()
	for _, folder := range []string{"bbbbbbbbbbbb", "aaaaaaaaaaaa", "0123456789ab",
		"cccc", "ABCDEFABCDEF", "gggggggggggg", "aaaaaaaaaaaaa"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "dddddddddddd"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	older, err := Older(root, "bbbbbbbbbbbb")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(root, "0123456789ab"), filepath.Join(root, "aaaaaaaaaaaa")}
	if !slices.Equal(older, want) {
		t.Errorf("Older = %v, want %v", older, want)
	}

	older, err = Older(filepath.Join(root, "not there"), "bbbbbbbbbbbb")
	if older != nil || err != nil {
		t.Errorf("Older of a folder that is not there = %v, %v", older, err)
	}
}

// A program depends on the files beside it and on those of what is inside it.
func TestCheckProgram(t *testing.T) {
	m := Manifest{Components: []Component{
		{ID: "hamlib"},
		{ID: "libusb", Inside: "hamlib"},
		{ID: "libudev", Inside: "libusb"}, // inside what is inside it
		{ID: "pat"},
	}}
	files := map[string]string{}
	source := t.TempDir()
	for _, path := range []string{"hamlib/rigctld", "libusb/usb", "libudev/udev", "pat/pat"} {
		component, name, _ := strings.Cut(path, "/")
		from := filepath.Join(source, component+"-"+name)
		if err := os.WriteFile(from, []byte("the file "+path), 0o644); err != nil {
			t.Fatal(err)
		}
		m.Files = append(m.Files, File{Path: path})
		files[path] = from
	}
	dir := t.TempDir()
	if err := Pack(dir, m, files); err != nil {
		t.Fatal(err)
	}
	s, err := Open(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "carried")
	if _, err := s.Unpack(root); err != nil {
		t.Fatal(err)
	}

	if got, err := s.CheckProgram(root, "hamlib"); err != nil || len(got) != 0 {
		t.Errorf("nothing to do: %v, %v", got, err)
	}

	if err := os.WriteFile(s.Path(root, "hamlib/rigctld"), []byte("changed"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.Path(root, "libudev/udev")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Path(root, "pat/pat"), []byte("changed"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := s.CheckProgram(root, "hamlib")
	if want := []string{"hamlib/rigctld", "libudev/udev"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("CheckProgram = %v, %v, want %v", got, err, want)
	}
	for _, path := range got {
		if data, err := os.ReadFile(s.Path(root, path)); err != nil || string(data) != "the file "+path {
			t.Errorf("%s holds %q (%v)", path, data, err)
		}
	}
	if data, err := os.ReadFile(s.Path(root, "pat/pat")); err != nil || string(data) != "changed" {
		t.Errorf("the other program's file holds %q (%v)", data, err)
	}

	if _, err := s.CheckProgram(root, "flrig"); err == nil || !strings.Contains(err.Error(), "flrig") {
		t.Errorf("an unknown component: %v", err)
	}
}
