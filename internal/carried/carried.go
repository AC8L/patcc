// Package carried holds the third-party programs that are placed inside
// patcc: what they are, and the files themselves.
//
// They come as a payload: manifest.json, and for each file it lists
// files/COMPONENT/NAME.gz. The payload built into patcc is the folder
// payload/, which is empty in the repository, so a plain "go build" carries
// nothing.
package carried

import (
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// all: so that the folder can be embedded when .keep is all it holds.
//
//go:embed all:payload
var embedded embed.FS

// What a payload holds.
const (
	manifestName = "manifest.json"
	filesDir     = "files"
)

// Component is one third-party component that this patcc names.
type Component struct {
	ID      string `json:"id"`               // "hamlib", "hamlib-tx500mp", "pat", "libusb", ...
	Name    string `json:"name"`             // "Hamlib", "Hamlib for the Lab599 TX-500MP", "Pat"
	Version string `json:"version"`          // "4.7.2"
	From    string `json:"from"`             // "release 4.7.2", "commit 9ac4ff8661… (Hamlib/Hamlib#2441)"
	Licence string `json:"licence"`          // an SPDX identifier
	Source  string `json:"source"`           // where the source is
	Inside  string `json:"inside,omitempty"` // the ID of the carried program it is part of; "" for a program
	BuiltBy string `json:"built_by"`         // "patcc's build service"
	Note    string `json:"note,omitempty"`   // said after its name, for example "AC8L's build"
	Models  []int  `json:"models,omitempty"` // a Hamlib that serves these models and no other
}

// File is one carried file. Path is "COMPONENT/NAME", for example "hamlib/rigctld".
type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"` // of the file as unpacked
	Size   int64  `json:"size"`
}

// Manifest says what a payload holds.
type Manifest struct {
	Platform   string      `json:"platform"` // "linux/arm64"
	Components []Component `json:"components"`
	Files      []File      `json:"files"`
}

// Set is what one patcc carries. The zero Set carries nothing.
type Set struct {
	manifest Manifest
	fsys     fs.FS
	id       string
}

// Embedded is the payload built into this program.
func Embedded() (Set, error) {
	payload, err := fs.Sub(embedded, "payload")
	if err != nil {
		return Set{}, err
	}
	return Open(payload)
}

// Open reads a payload's manifest and checks that the payload has what it
// lists and no other file under files/. The files' contents are not read:
// their sums are for whoever unpacks them. A file system without a manifest
// gives the zero Set.
func Open(fsys fs.FS) (Set, error) {
	data, err := fs.ReadFile(fsys, manifestName)
	if errors.Is(err, fs.ErrNotExist) {
		return Set{}, nil
	}
	if err != nil {
		return Set{}, fmt.Errorf("carried programs: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Set{}, fmt.Errorf("carried programs: %s: %w", manifestName, err)
	}
	if err := m.check(); err != nil {
		return Set{}, fmt.Errorf("carried programs: %w", err)
	}
	listed := map[string]bool{}
	for _, f := range m.Files {
		if _, err := fs.Stat(fsys, packed(f.Path)); err != nil {
			return Set{}, fmt.Errorf("carried programs: %s is not in the payload: %w", f.Path, err)
		}
		listed[packed(f.Path)] = true
	}
	if err := unlisted(fsys, listed); err != nil {
		return Set{}, fmt.Errorf("carried programs: %w", err)
	}
	sum := sha256.Sum256(data)
	return Set{manifest: m, fsys: fsys, id: hex.EncodeToString(sum[:])[:12]}, nil
}

// unlisted refuses a payload with a file under files/ that is not of its
// manifest: left over or stray, it would be built into patcc unnoticed.
func unlisted(fsys fs.FS, listed map[string]bool) error {
	return fs.WalkDir(fsys, filesDir, func(name string, d fs.DirEntry, err error) error {
		switch {
		case name == filesDir && errors.Is(err, fs.ErrNotExist):
			return nil // a payload without files has no such folder
		case err != nil:
			return err
		case !d.IsDir() && !listed[name]:
			return fmt.Errorf("%s is in the payload, but the manifest does not list it", name)
		}
		return nil
	})
}

// check refuses a manifest that does not hang together. Every Path it lets
// through is safe to use as a file's place below a folder.
func (m Manifest) check() error {
	components := map[string]bool{}
	for _, c := range m.Components {
		if components[c.ID] {
			return fmt.Errorf("the manifest lists the component %q twice", c.ID)
		}
		components[c.ID] = true
	}
	for _, c := range m.Components {
		if c.Inside != "" && !components[c.Inside] {
			return fmt.Errorf("the component %q is inside %q, which the manifest does not list", c.ID, c.Inside)
		}
	}
	paths := map[string]bool{}
	for _, f := range m.Files {
		component, name, _ := strings.Cut(f.Path, "/")
		if !plainName(component) || !plainName(name) {
			return fmt.Errorf("the file %s is not named COMPONENT/NAME", f.Path)
		}
		if !components[component] {
			return fmt.Errorf("the file %s is of a component that the manifest does not list", f.Path)
		}
		if paths[f.Path] {
			return fmt.Errorf("the manifest lists the file %s twice", f.Path)
		}
		paths[f.Path] = true
	}
	return nil
}

// plainName reports whether s names one thing in a folder, on every platform.
func plainName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}

// packed is where a payload keeps the file of a File.Path.
func packed(path string) string {
	return filesDir + "/" + path + ".gz"
}

// Carries reports whether there is any carried file.
func (s Set) Carries() bool { return len(s.manifest.Files) > 0 }

// ID tells one set from another: the first 12 hex digits of the SHA-256 of
// its manifest. The zero Set's is "".
func (s Set) ID() string { return s.id }

// Manifest is what the set holds. It is not to be changed.
func (s Set) Manifest() Manifest { return s.manifest }

// Component is the component with this ID.
func (s Set) Component(id string) (Component, bool) {
	for _, c := range s.manifest.Components {
		if c.ID == id {
			return c, true
		}
	}
	return Component{}, false
}

// Programs are the components that are not part of another one.
func (s Set) Programs() []Component {
	var programs []Component
	for _, c := range s.manifest.Components {
		if c.Inside == "" {
			programs = append(programs, c)
		}
	}
	return programs
}

// open reads the carried file of a File.Path, unpacked.
func (s Set) open(path string) (io.ReadCloser, error) {
	f, err := s.fsys.Open(packed(path))
	if err != nil {
		return nil, fmt.Errorf("carried programs: %s: %w", path, err)
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("carried programs: %s: %w", path, err)
	}
	return unpacking{z, f}, nil
}

// unpacking is a carried file being read: closing it closes the packed file.
type unpacking struct {
	*gzip.Reader
	packed io.Closer
}

func (u unpacking) Close() error {
	return errors.Join(u.Reader.Close(), u.packed.Close())
}
