// Package thirdparty tests components.json, the one list of what patcc
// carries. It holds no code of its own: the scripts and the build service
// read the list.
package thirdparty

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type source struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Licence   string   `json:"licence"`
	Home      string   `json:"home"`
	Archive   string   `json:"archive"`
	SHA256    string   `json:"sha256"`
	Git       string   `json:"git"`
	Commit    string   `json:"commit"`
	Ref       string   `json:"ref"`
	Inside    []string `json:"inside"`
	Models    []int    `json:"models"`
	Note      string   `json:"note"`
	Platforms []string `json:"platforms"`
	Toolchain bool     `json:"toolchain"`
}

// builtFor reads the platforms patcc is built for, which check-release.sh wants
// a release to have.
func builtFor(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("platforms.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

var (
	hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hex40 = regexp.MustCompile(`^[0-9a-f]{40}$`)
	plain = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// The text of each licence that the list may name, known by words that tell
// it from the other texts here and from the notices at the tops of files.
var licenceTexts = map[string]*regexp.Regexp{
	"BSD-1-Clause":      regexp.MustCompile(`Redistributions of source code must retain[^.]*\.\s+THIS SOFTWARE IS PROVIDED`),
	"BSD-3-Clause":      regexp.MustCompile(`Neither the name of`),
	"GPL-2.0-or-later":  regexp.MustCompile(`GNU GENERAL PUBLIC LICENSE\s+Version 2, June 1991`),
	"GPL-3.0-or-later":  regexp.MustCompile(`GNU GENERAL PUBLIC LICENSE\s+Version 3, 29 June 2007`),
	"LGPL-2.1-or-later": regexp.MustCompile(`GNU LESSER GENERAL PUBLIC LICENSE\s+Version 2\.1, February 1999`),
	"MIT":               regexp.MustCompile(`Permission is hereby granted, free of charge`),
	// SPDX has no name for this one. It is what some files of Hamlib say, which
	// came from a program named AESStringCrypt.
	"LicenseRef-AESStringCrypt-freeware": regexp.MustCompile(`This software is licensed as "freeware\."\s+(\* )?Permission to distribute`),
}

// read reads the list. An unknown field is refused, so that a misspelt one
// does not pass for an absent one.
func read(t *testing.T) []source {
	t.Helper()
	data, err := os.ReadFile("components.json")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Sources []source `json:"sources"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&list); err != nil {
		t.Fatalf("components.json: %v", err)
	}
	if len(list.Sources) == 0 {
		t.Fatal("components.json lists no source")
	}
	return list.Sources
}

// A licence that the list names must not be without its text.
func TestEveryNamedLicenceHasItsText(t *testing.T) {
	for _, s := range read(t) {
		text, err := os.ReadFile(filepath.Join("licenses", s.ID+".txt"))
		if err != nil {
			t.Errorf("%s: no licence text: %v", s.ID, err)
			continue
		}
		// The list joins licences with AND only.
		for _, id := range strings.Split(s.Licence, " AND ") {
			switch words := licenceTexts[id]; {
			case words == nil:
				t.Errorf("%s: the test knows no text for the licence %q", s.ID, id)
			case !words.Match(text):
				t.Errorf("%s: names %s, but licenses/%s.txt does not hold its text", s.ID, id, s.ID)
			}
		}
	}
}

// Go is named in three places: for patcc in the workflow, for the carried Pat
// in go.json, and for the 32-bit Windows programs as go-legacy-win7, which
// adds a number of its own to Go's version.
func TestOneGoVersionEverywhere(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "scripts", "carried", "go.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Version string `json:"version"`
		Sources []struct {
			ID      string `json:"id"`
			Archive string `json:"archive"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("go.json: %v", err)
	}
	want, ok := strings.CutPrefix(list.Version, "go")
	if !ok || !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(want) {
		t.Fatalf("go.json: the version %q is not a whole Go version", list.Version)
	}
	for _, s := range list.Sources {
		if !strings.Contains(s.Archive, "/"+list.Version+".") {
			t.Errorf("go.json: the archive for %s is not %s: %s", s.ID, list.Version, s.Archive)
		}
	}

	workflow, err := os.ReadFile(filepath.Join("..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	set := regexp.MustCompile(`(?m)^\s*go-version: "([^"]*)"$`).FindAllSubmatch(workflow, -1)
	if uses := bytes.Count(workflow, []byte("uses: actions/setup-go@")); uses == 0 || len(set) != uses {
		t.Errorf("the workflow uses actions/setup-go %d times and sets go-version %d times", uses, len(set))
	}
	for _, m := range set {
		if string(m[1]) != want {
			t.Errorf("the workflow sets Go %s, go.json has %s", m[1], want)
		}
	}

	found := false
	for _, s := range read(t) {
		if s.ID != "go-legacy-win7" {
			continue
		}
		found = true
		version, _, _ := strings.Cut(s.Version, "-")
		if version != want {
			t.Errorf("go-legacy-win7 %s is Go %s, go.json has %s", s.Version, version, want)
		}
		if !strings.Contains(s.Archive, "/v"+s.Version+"/go-legacy-win7-"+s.Version+".") {
			t.Errorf("the archive of go-legacy-win7 is not version %s: %s", s.Version, s.Archive)
		}
	}
	if !found {
		t.Error("components.json has no go-legacy-win7")
	}
}

func TestEverySourceIsPinned(t *testing.T) {
	sources := read(t)
	ids := map[string]bool{}
	for _, s := range sources {
		// An id names a licence file and a folder.
		if !plain.MatchString(s.ID) {
			t.Errorf("the id %q is not a plain name", s.ID)
		}
		// A source inside several programs becomes SOURCE-in-PROGRAM, and the
		// scripts cut that at the first "-in-".
		if strings.Contains(s.ID, "-in-") {
			t.Errorf("the id %q holds \"-in-\"", s.ID)
		}
		if ids[s.ID] {
			t.Errorf("%s: listed twice", s.ID)
		}
		ids[s.ID] = true
	}

	platforms := builtFor(t)
	var withModels []string
	for _, s := range sources {
		switch {
		case s.Archive != "" && s.Git != "":
			t.Errorf("%s: has both archive and git", s.ID)
		case s.Archive != "":
			if !hex64.MatchString(s.SHA256) {
				t.Errorf("%s: sha256 %q is not 64 hex digits", s.ID, s.SHA256)
			}
			// A new archive under the old version would be named wrongly everywhere.
			if !strings.Contains(s.Archive, s.Version) {
				t.Errorf("%s: the archive is not version %s: %s", s.ID, s.Version, s.Archive)
			}
			if s.Commit != "" || s.Ref != "" {
				t.Errorf("%s: an archive has no commit or ref", s.ID)
			}
		case s.Git != "":
			if !hex40.MatchString(s.Commit) {
				t.Errorf("%s: commit %q is not 40 hex digits", s.ID, s.Commit)
			}
			if s.Ref == "" {
				t.Errorf("%s: no ref to fetch the commit by", s.ID)
			}
			if s.SHA256 != "" {
				t.Errorf("%s: a git source has no sha256", s.ID)
			}
		default:
			t.Errorf("%s: has neither archive nor git", s.ID)
		}

		for field, value := range map[string]string{"name": s.Name, "version": s.Version, "licence": s.Licence, "home": s.Home} {
			if value == "" {
				t.Errorf("%s: no %s", s.ID, field)
			}
		}
		for _, id := range s.Inside {
			if !ids[id] || id == s.ID {
				t.Errorf("%s: inside %q, which is not another source of the list", s.ID, id)
			}
		}
		for _, p := range s.Platforms {
			if !slices.Contains(platforms, p) {
				t.Errorf("%s: patcc is not built for %q", s.ID, p)
			}
		}
		if s.Models != nil {
			withModels = append(withModels, s.ID)
			if !reflect.DeepEqual(s.Models, []int{2060}) {
				t.Errorf("%s: models %v, want [2060]", s.ID, s.Models)
			}
		}
		if text, err := os.ReadFile(filepath.Join("licenses", s.ID+".txt")); err != nil {
			t.Errorf("%s: no licence text: %v", s.ID, err)
		} else if len(bytes.TrimSpace(text)) == 0 {
			t.Errorf("%s: the licence text is empty", s.ID)
		}
	}
	if len(withModels) != 1 {
		t.Errorf("%d sources have models (%v), want one", len(withModels), withModels)
	}
}
