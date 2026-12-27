// Command pack writes the payload of carried programs from built files, for
// the build service.
//
//	pack -manifest FILE -from DIR -out DIR
//
// FILE is the manifest without its files. The -from folder holds them, as
// COMPONENT/NAME for the manifest's components: what is in those folders is
// carried. The -out folder receives the payload.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/AC8L/patcc/internal/carried"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "pack:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("pack", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // main says what is wrong, once
	manifest := flags.String("manifest", "", "the manifest, without files")
	from := flags.String("from", "", "the folder holding COMPONENT/NAME")
	out := flags.String("out", "", "the folder to write the payload to")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *manifest == "" || *from == "" || *out == "" || flags.NArg() > 0 {
		return errors.New("usage: pack -manifest FILE -from DIR -out DIR")
	}

	m, err := readManifest(*manifest)
	if err != nil {
		return err
	}
	files, err := listFiles(&m, *from)
	if err != nil {
		return err
	}
	if err := carried.Pack(*out, m, files); err != nil {
		return err
	}
	// Reading it back gives its ID, and shows that patcc can read it.
	set, err := carried.Open(os.DirFS(*out))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "%s: %d files\n", set.ID(), len(set.Manifest().Files))
	return err
}

// readManifest reads the manifest strictly: a misspelt field would otherwise
// be dropped without a word.
func readManifest(name string) (carried.Manifest, error) {
	var m carried.Manifest
	f, err := os.Open(name)
	if err != nil {
		return m, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, fmt.Errorf("%s: %w", name, err)
	}
	if _, err := d.Token(); err != io.EOF {
		return m, fmt.Errorf("%s: something follows the manifest", name)
	}
	if m.Files != nil {
		return m, fmt.Errorf(`%s: it has "files", which are made from what the -from folder holds`, name)
	}
	return m, nil
}

// listFiles lists in m the files of its components' folders below from, and
// returns where each one is, as carried.Pack takes it.
func listFiles(m *carried.Manifest, from string) (map[string]string, error) {
	files := map[string]string{}
	for _, c := range m.Components {
		entries, err := os.ReadDir(filepath.Join(from, c.ID))
		// A component that is inside a program may have no file of its own.
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if len(entries) == 0 && c.Inside == "" {
			return nil, fmt.Errorf("%s holds no file of the program %q", from, c.ID)
		}
		for _, e := range entries {
			path := c.ID + "/" + e.Name()
			if e.IsDir() {
				return nil, fmt.Errorf("%s is a folder, not a file to carry", path)
			}
			m.Files = append(m.Files, carried.File{Path: path})
			files[path] = filepath.Join(from, c.ID, e.Name())
		}
	}
	return files, nil
}
