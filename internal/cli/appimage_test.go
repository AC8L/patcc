package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOwnAppImage(t *testing.T) {
	oldGOOS, oldExe, oldEnviron := goos, executable, environ
	t.Cleanup(func() { goos, executable, environ = oldGOOS, oldExe, oldEnviron })

	// The rows with relative paths are from this folder.
	t.Chdir(t.TempDir())
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file := func(parts ...string) string {
		path := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	image := file("patcc-x86_64.AppImage")
	mount := filepath.Join(root, ".mount_patccAbC")
	mounted := file(".mount_patccAbC", "usr", "bin", "patcc")
	unpacked := filepath.Join(root, "appimage_extracted_123")
	extracted := file("appimage_extracted_123", "usr", "bin", "patcc")
	plain := file("bin", "patcc")
	longer := file(".mount_patccAbCd", "usr", "bin", "patcc")
	link := filepath.Join(root, "link", ".mount_linked")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	linkError := os.Symlink(mount, link)
	gone := filepath.Join(root, "appimage_extracted_gone")
	rootLink := filepath.Join(t.TempDir(), "tmp")
	if err := os.Symlink(root, rootLink); err != nil {
		linkError = err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	vars := func(appImage, appDir string, more ...string) []string {
		return append([]string{"APPIMAGE=" + appImage, "APPDIR=" + appDir}, more...)
	}

	for _, c := range []struct {
		name    string
		system  string
		exe     string
		environ []string
		want    appImage
		inside  bool
		fails   bool
	}{
		{name: "mounted", exe: mounted, environ: vars(image, mount),
			want: appImage{File: image, Mounted: true}, inside: true},
		{name: "unpacked", exe: extracted, environ: vars(image, unpacked),
			want: appImage{File: image}, inside: true},
		{name: "no variables", exe: mounted},
		{name: "APPIMAGE alone", exe: mounted, environ: []string{"APPIMAGE=" + image}},
		{name: "APPDIR alone", exe: mounted, environ: []string{"APPDIR=" + mount}},
		{name: "variables of another AppImage", exe: plain, environ: vars(image, mount, "OWD="+root)},
		{name: "APPDIR begins the path but is not above it", exe: longer, environ: vars(image, mount)},
		{name: "unpacked with OWD inherited", exe: extracted, environ: vars(image, unpacked, "OWD="+root),
			want: appImage{File: image}, inside: true},
		{name: "APPDIR through a link", exe: mounted, environ: vars(image, link),
			want: appImage{File: image, Mounted: true}, inside: true},
		{name: "unpacked folder gone", exe: filepath.Join(gone, "usr", "bin", "patcc"), environ: vars(image, gone),
			want: appImage{File: image}, inside: true},
		{name: "unpacked folder gone, below a link", exe: filepath.Join(realRoot, "appimage_extracted_gone", "usr", "bin", "patcc"),
			environ: vars(image, filepath.Join(rootLink, "appimage_extracted_gone")), want: appImage{File: image}, inside: true},
		{name: "the AppImage gone", exe: mounted, environ: vars(filepath.Join(root, "gone.AppImage"), mount),
			want: appImage{File: filepath.Join(root, "gone.AppImage"), Mounted: true}, inside: true, fails: true},
		{name: "relative APPDIR", exe: mounted, environ: vars(image, ".mount_patccAbC"),
			want: appImage{File: image, Mounted: true}, inside: true},
		{name: "relative APPDIR, unpacked", exe: extracted, environ: vars(image, "./appimage_extracted_123"),
			want: appImage{File: image}, inside: true},
		{name: "relative APPDIR of another AppImage", exe: plain, environ: vars(image, ".mount_patccAbC")},
		{name: "relative APPIMAGE", exe: mounted, environ: vars("patcc-x86_64.AppImage", mount),
			want: appImage{File: image, Mounted: true}, inside: true},
		{name: "relative APPIMAGE gone", exe: mounted, environ: vars("gone.AppImage", mount),
			want: appImage{File: filepath.Join(root, "gone.AppImage"), Mounted: true}, inside: true, fails: true},
		{name: "APPIMAGE names a folder", exe: mounted, environ: vars(filepath.Join(root, "bin"), mount),
			want: appImage{File: filepath.Join(root, "bin"), Mounted: true}, inside: true, fails: true},
		{name: "not Linux", system: "darwin", exe: mounted, environ: vars(image, mount)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if strings.Contains(c.name, "a link") && linkError != nil {
				t.Skipf("no symbolic links here: %v", linkError)
			}
			goos = "linux"
			if c.system != "" {
				goos = c.system
			}
			executable = func() (string, error) { return c.exe, nil }
			environ = func() []string { return c.environ }
			got, inside, err := ownAppImage()
			if got != c.want || inside != c.inside || (err != nil) != c.fails {
				t.Errorf("got %+v, inside %v, error %v; want %+v, inside %v, an error %v",
					got, inside, err, c.want, c.inside, c.fails)
			}
		})
	}
}

// Without the working folder a relative path leads nowhere. Then patcc cannot
// tell where it is, and another AppImage's variables still do not count.
func TestOwnAppImageWithoutWorkingFolder(t *testing.T) {
	m := pretend(t, "linux")
	m.inAppImage(t, m.exe+".AppImage", ".mount_patccAAAAAA")
	mount, plain := filepath.Join(m.temp, ".mount_patccAAAAAA"), filepath.Join(m.home, "patcc")
	folder := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	if err := os.Remove(folder); err != nil {
		t.Skipf("the working folder cannot be removed here: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("the working folder is still known here")
	}
	for _, c := range []struct {
		exe, file, dir string
		inside         bool
	}{
		{m.exe, m.exe + ".AppImage", ".mount_patccAAAAAA", true},
		{m.exe, "patcc.AppImage", mount, true},
		{plain, "other.AppImage", mount, false},
	} {
		executable = func() (string, error) { return c.exe, nil }
		environ = func() []string { return []string{"APPIMAGE=" + c.file, "APPDIR=" + c.dir} }
		image, inside, err := ownAppImage()
		if image != (appImage{}) || inside != c.inside || (err != nil) != c.inside {
			t.Errorf("%+v: got %+v, %v, %v", c, image, inside, err)
		}
		if exe, err := ownFile(); c.inside && (exe != "" || err == nil || strings.Contains(err.Error(), ".mount_")) {
			t.Errorf("%+v: ownFile gives %q, %v", c, exe, err)
		}
	}
}

// Of a relative path whose first folder is not there, all of it stays.
func TestResolvedPathOfNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	here, err := os.Getwd()
	if err == nil {
		here, err = filepath.EvalSymlinks(here)
	}
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolvedPath(filepath.Join("nofoo", "bar"))
	if want := filepath.Join(here, "nofoo", "bar"); err != nil || got != want {
		t.Errorf("got %s, %v, want %s", got, err, want)
	}
}

// openFilesRole makes the test binary one of the programs of TestKeepOpenFiles,
// and openFilesPath names the file that it hands on.
const (
	openFilesRole = "TEST_OPEN_FILES_ROLE"
	openFilesPath = "TEST_OPEN_FILES_PATH"
)

func TestKeepOpenFiles(t *testing.T) {
	const content = "held by the AppImage"
	switch os.Getenv(openFilesRole) {
	case "grandchild":
		// The runtime may open a file of its own as number 3, so ask for the
		// very file.
		held, err := os.NewFile(3, "handed on").Stat()
		want, wantErr := os.Stat(os.Getenv(openFilesPath))
		if wantErr != nil {
			t.Fatal(wantErr)
		}
		fmt.Printf("grandchild has the file: %v\n", err == nil && os.SameFile(held, want))
		return
	case "child keeping", "child":
		if os.Getenv(openFilesRole) == "child keeping" {
			if err := keepOpenFiles(); err != nil {
				t.Fatal(err)
			}
		}
		fmt.Print(startSelf(t, "grandchild", os.Getenv(openFilesPath), nil))
		data, err := io.ReadAll(os.NewFile(3, "handed on"))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("child reads: %s\n", data)
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows hands no extra files on")
	}
	path := filepath.Join(t.TempDir(), "held")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for role, has := range map[string]bool{"child": true, "child keeping": false} {
		t.Run(role, func(t *testing.T) {
			// Opened anew, so that each child reads it from the start.
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			out := startSelf(t, role, path, f)
			for _, want := range []string{
				fmt.Sprintf("grandchild has the file: %v\n", has),
				"child reads: " + content + "\n",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("no %q in:\n%s", want, out)
				}
			}
		})
	}
}

// startSelf runs TestKeepOpenFiles of this test binary in a role, with held as
// its file number 3 if there is one, and returns what it printed.
func startSelf(t *testing.T, role, path string, held *os.File) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestKeepOpenFiles$")
	cmd.Env = append(os.Environ(), openFilesRole+"="+role, openFilesPath+"="+path)
	if held != nil {
		cmd.ExtraFiles = []*os.File{held}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", role, err, out)
	}
	return string(out)
}
