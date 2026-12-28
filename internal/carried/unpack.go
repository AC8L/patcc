package carried

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Unpack makes root/ID hold every carried file as carried, with the right to
// run it. It writes only a file that is missing or differs, and returns the
// paths it wrote, relative to root/ID. A file that only had lost its right to
// run is given it back and counts as written. With an error, the paths are
// those written before it. The zero Set does nothing.
func (s Set) Unpack(root string) (written []string, err error) {
	for _, f := range s.manifest.Files {
		wrote, err := s.put(root, f)
		if wrote {
			written = append(written, f.Path)
		}
		if err != nil {
			slices.Sort(written)
			return written, err
		}
	}
	slices.Sort(written)
	return written, nil
}

// Path is where the carried file is once unpacked: root/ID/COMPONENT/NAME.
// It is "" for a file that is not carried.
func (s Set) Path(root, file string) string {
	if _, ok := s.file(file); !ok {
		return ""
	}
	return filepath.Join(root, s.id, filepath.FromSlash(file))
}

// Check puts one carried file back if it is missing or differs, and reports
// whether it had to.
func (s Set) Check(root, file string) (rewritten bool, err error) {
	f, ok := s.file(file)
	if !ok {
		return false, fmt.Errorf("carried programs: %s is not carried", file)
	}
	return s.put(root, f)
}

// CheckProgram checks every file of the component with this ID and of what is
// inside it, as a program depends on the files beside it, and puts back what is
// missing or differs. It returns the paths it wrote, sorted; with an error,
// those written before it.
func (s Set) CheckProgram(root, component string) (rewritten []string, err error) {
	if _, ok := s.Component(component); !ok {
		return nil, fmt.Errorf("carried programs: %s is not carried", component)
	}
	for _, f := range s.manifest.Files {
		of, _, _ := strings.Cut(f.Path, "/")
		if !s.partOf(of, component) {
			continue
		}
		var wrote bool
		wrote, err = s.put(root, f)
		if wrote {
			rewritten = append(rewritten, f.Path)
		}
		if err != nil {
			break
		}
	}
	slices.Sort(rewritten)
	return rewritten, err
}

// partOf reports whether the component id is whole or is inside it, at any
// depth. The steps are counted, as nothing stops a manifest from going round.
func (s Set) partOf(id, whole string) bool {
	for range s.manifest.Components {
		if id == whole {
			return true
		}
		c, ok := s.Component(id)
		if !ok {
			return false
		}
		id = c.Inside
	}
	return false
}

// Unpacked reports whether every carried file is below root/ID with the
// carried size and SHA-256. It only reads.
func (s Set) Unpacked(root string) (bool, error) {
	for _, f := range s.manifest.Files {
		_, same, err := holds(s.Path(root, f.Path), f)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("carried programs: %w", err)
		}
		if !same {
			return false, nil
		}
	}
	return true, nil
}

// setName is the form of a Set's ID.
var setName = regexp.MustCompile(`^[0-9a-f]{12}$`)

// Older lists the folders of other sets below root. The caller removes them,
// so nothing that is not named like a set's folder is listed.
func Older(root, keep string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("carried programs: %w", err)
	}
	var older []string
	for _, e := range entries { // sorted by name
		if e.IsDir() && e.Name() != keep && setName.MatchString(e.Name()) {
			older = append(older, filepath.Join(root, e.Name()))
		}
	}
	return older, nil
}

// file is the carried file of a File.Path.
func (s Set) file(path string) (File, bool) {
	for _, f := range s.manifest.Files {
		if f.Path == path {
			return f, true
		}
	}
	return File{}, false
}

// holds reports whether name is a file with the size and SHA-256 of f, and
// gives what it is. A link is not: what it leads to is not patcc's to run.
func holds(name string, f File) (fs.FileInfo, bool, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || info.Size() != f.Size {
		return info, false, nil
	}
	in, err := os.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer in.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, in); err != nil {
		return nil, false, err
	}
	return info, hex.EncodeToString(hash.Sum(nil)) == f.SHA256, nil
}

// put makes the unpacked file of f as carried and reports whether it changed
// anything.
func (s Set) put(root string, f File) (bool, error) {
	name := s.Path(root, f.Path)
	info, same, err := holds(name, f)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, fmt.Errorf("carried programs: %w", err)
	case same:
		// Windows has no right to run in a file's mode.
		if runtime.GOOS == "windows" || info.Mode().Perm()&0o100 != 0 {
			return false, nil
		}
		if err := os.Chmod(name, 0o755); err != nil {
			return false, fmt.Errorf("carried programs: %w", err)
		}
		return true, nil
	}
	if err := s.write(name, f); err != nil {
		return false, fmt.Errorf("unpacking %s: %w", name, err)
	}
	return true, nil
}

// write unpacks f to a temporary file and renames it to name, so that a
// half-written program is never run. Its errors do not name the temporary file:
// that name is another one each time, and a failure that repeats is known by
// its words.
func (s Set) write(name string, f File) (err error) {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return reason(err)
	}
	out, err := os.CreateTemp(dir, ".*.tmp")
	if err != nil {
		return reason(err)
	}
	defer func() {
		if err != nil {
			out.Close() // closed already, unless the copy failed
			os.Remove(out.Name())
		}
	}()
	in, err := s.open(f.Path)
	if err != nil {
		return err
	}
	defer in.Close()
	hash := sha256.New()
	// One byte more than there may be is enough to tell that it is too long.
	size, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(in, f.Size+1))
	if err != nil {
		return reason(err)
	}
	if err := out.Close(); err != nil {
		return reason(err)
	}
	if size > f.Size {
		return errors.New("what patcc carries has more bytes than its manifest says: this patcc is damaged")
	}
	if size != f.Size || hex.EncodeToString(hash.Sum(nil)) != f.SHA256 {
		return errors.New("what patcc carries does not have the SHA-256 of its manifest: this patcc is damaged")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(out.Name(), 0o755); err != nil {
			return reason(err)
		}
	}
	err = reason(os.Rename(out.Name(), name))
	if err != nil && runtime.GOOS == "windows" {
		if _, statErr := os.Lstat(name); statErr == nil {
			return fmt.Errorf("the file there cannot be replaced; Windows does not allow it while the file is in use, for example by a running program: %w", err)
		}
	}
	return err
}

// reason is why something could not be done with a file, without the names that
// the os package puts before it.
func reason(err error) error {
	var path *os.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return path.Err
	case errors.As(err, &link):
		return link.Err
	}
	return err
}
