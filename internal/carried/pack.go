package carried

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Pack writes a payload to dir: manifest.json and files/COMPONENT/NAME.gz.
// An earlier payload there is removed first; anything else in dir stays.
// files maps each File.Path to the built file. It fills in SHA256 and Size.
func Pack(dir string, m Manifest, files map[string]string) error {
	if err := m.check(); err != nil {
		return err
	}
	listed := map[string]bool{}
	for _, f := range m.Files {
		if _, ok := files[f.Path]; !ok {
			return fmt.Errorf("the manifest lists %s, but no file was given for it", f.Path)
		}
		listed[f.Path] = true
	}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if !listed[path] {
			return fmt.Errorf("a file was given for %s but the manifest does not list it", path)
		}
	}

	// The manifest first, so that there is none without its files.
	if err := os.RemoveAll(filepath.Join(dir, manifestName)); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(dir, filesDir)); err != nil {
		return err
	}

	m.Files = slices.Clone(m.Files) // the caller's stays as it was
	for i := range m.Files {
		f := &m.Files[i]
		var err error
		f.SHA256, f.Size, err = packFile(filepath.Join(dir, filepath.FromSlash(packed(f.Path))), files[f.Path])
		if err != nil {
			return fmt.Errorf("packing %s: %w", f.Path, err)
		}
	}
	data, err := json.MarshalIndent(m, "", "\t")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Last, so that a payload with a manifest has its files.
	return os.WriteFile(filepath.Join(dir, manifestName), append(data, '\n'), 0o644)
}

// packFile writes from, compressed, to the file to and returns the SHA-256
// and size of what from holds.
func packFile(to, from string) (sum string, size int64, err error) {
	in, err := os.Open(from)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", 0, err
	}
	out, err := os.Create(to)
	if err != nil {
		return "", 0, err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	z := gzip.NewWriter(out)
	hash := sha256.New()
	size, err = io.Copy(io.MultiWriter(z, hash), in)
	if err != nil {
		return "", 0, err
	}
	if err := z.Close(); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}
