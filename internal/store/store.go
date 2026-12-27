// Package store reads and writes the file in which patcc keeps its settings
// and radios.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// FileName is the name of the stored file inside the config folder.
const FileName = "radios.json"

// version is the version of the file format that this patcc reads and writes.
const version = 1

// Radio is one radio as the operator set it up.
type Radio struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"` // "serial"
	Port  string `json:"port"` // serial device; "" only for test models
	Model int    `json:"model"`
	// ModelIs is the maker and name of the model as Hamlib listed it under that
	// number when the radio was set up, "" until that is known. Hamlib may give
	// a number to another model.
	ModelIs    string `json:"model_is,omitempty"`
	Speed      int    `json:"speed"`  // 0 = the model's default
	Keying     string `json:"keying"` // "cat", "rts", "dtr", "none"
	Extra      string `json:"extra"`
	LeaveLines bool   `json:"leave_lines"`
	On         bool   `json:"on"`
	TCPPort    int    `json:"tcp_port"`
	VFO        string `json:"vfo"`    // "A", "B", or "" for the one the radio is on, as in Pat
	InPat      bool   `json:"in_pat"` // patcc created this rig in Pat

	// PatSeen is how the rig was in Pat, its address and VFO, when patcc last
	// set it or saw it there. A rig that is otherwise now was edited in Pat
	// since.
	PatSeen string `json:"pat_seen,omitempty"`
}

// Settings are the settings of patcc itself.
type Settings struct {
	PatAddr   string `json:"pat_addr"`
	PatBin    string `json:"pat_bin"`
	HamlibDir string `json:"hamlib_dir"`
	WithPat   bool   `json:"with_pat"`
	FirstPort int    `json:"first_port"`
}

// File is the content of the stored file.
type File struct {
	Version  int      `json:"version"` // 1
	Settings Settings `json:"settings"`
	Radios   []Radio  `json:"radios"`

	// PatReloadOwed: Pat's config was changed and Pat has not read it again yet.
	PatReloadOwed bool `json:"pat_reload_owed"`
}

// Load reads the stored file in dir. A missing file is an empty one. A file
// that cannot be understood is an error that names it.
func Load(dir string) (File, error) {
	path := filepath.Join(dir, FileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return File{Version: version}, nil
	}
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("%s is damaged: %w", path, err)
	}
	if f.Version != version {
		return File{}, fmt.Errorf("%s is version %d; this patcc reads version %d", path, f.Version, version)
	}
	return f, nil
}

// Save writes f to the stored file in dir. The file is replaced in one step:
// if Save fails, what was there before is still there.
func Save(dir string, f File) error {
	f.Version = version
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// CreateTemp makes the file with mode 0600.
	tmp, err := os.CreateTemp(dir, FileName+".tmp-*")
	if err != nil {
		return err
	}
	// After a successful rename there is nothing left to remove.
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(data, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, FileName))
}
