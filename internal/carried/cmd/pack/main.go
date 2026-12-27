// Command pack writes the payload of carried programs from built files, for
// the build service.
//
//	pack -manifest FILE -from DIR -out DIR
//
// FILE is the manifest without sums and sizes, the -from folder holds each of
// its files as COMPONENT/NAME, and the -out folder receives the payload.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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
	manifest := flags.String("manifest", "", "the manifest, without sums")
	from := flags.String("from", "", "the folder holding COMPONENT/NAME")
	out := flags.String("out", "", "the folder to write the payload to")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *manifest == "" || *from == "" || *out == "" || flags.NArg() > 0 {
		return errors.New("usage: pack -manifest FILE -from DIR -out DIR")
	}

	data, err := os.ReadFile(*manifest)
	if err != nil {
		return err
	}
	var m carried.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("%s: %w", *manifest, err)
	}
	files := map[string]string{}
	for _, f := range m.Files {
		files[f.Path] = filepath.Join(*from, filepath.FromSlash(f.Path))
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
