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
	"strconv"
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
	BuiltBy   string   `json:"built_by"`
	With      []with   `json:"with"`
	Patches   []patch  `json:"patches"`
}

// patch is a change of this repository to a source, for some platforms only.
// Its note goes to the component's note in the manifest of those.
type patch struct {
	File      string   `json:"file"`
	Platforms []string `json:"platforms"`
	Commit    string   `json:"commit"`
	Note      string   `json:"note"`
}

// with is a file that a source comes with. It is fetched like a source, but it
// is no component.
type with struct {
	ID      string `json:"id"`
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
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
	"BSD-2-Clause":      regexp.MustCompile(`provided with the distribution\.\s+THIS SOFTWARE IS PROVIDED`),
	"BSD-3-Clause":      regexp.MustCompile(`Neither the name`),
	"GPL-2.0-or-later":  regexp.MustCompile(`GNU GENERAL PUBLIC LICENSE\s+Version 2, June 1991`),
	"GPL-3.0-or-later":  regexp.MustCompile(`GNU GENERAL PUBLIC LICENSE\s+Version 3, 29 June 2007`),
	"LGPL-2.1-only":     regexp.MustCompile(`GNU LESSER GENERAL PUBLIC LICENSE\s+Version 2\.1, February 1999`),
	"LGPL-2.1-or-later": regexp.MustCompile(`GNU LESSER GENERAL PUBLIC LICENSE\s+Version 2\.1, February 1999`),
	"MIT":               regexp.MustCompile(`Permission is hereby granted, free of charge`),
	"Zlib":              regexp.MustCompile(`Altered source versions must be plainly marked`),
	// SPDX has no name for this one. It is what some files of Hamlib say, which
	// came from a program named AESStringCrypt.
	"LicenseRef-AESStringCrypt-freeware": regexp.MustCompile(`This software is licensed as "freeware\."\s+(\* )?Permission to distribute`),
	// These are the licences of what llvm-mingw puts into a program.
	"Apache-2.0 WITH LLVM-exception": regexp.MustCompile(`(?s)Apache License\s+Version 2\.0, January 2004.*LLVM Exceptions to the Apache 2\.0 License`),
	"ISC":                            regexp.MustCompile(`distribute this software for any\s+purpose with or without fee is hereby granted`),
	"ZPL-2.1":                        regexp.MustCompile(`not give you the right to use Servicemarks`),
	"LicenseRef-Lucent":              regexp.MustCompile(`the name of Lucent or any of its entities\s+not be used in advertising`),
	"LicenseRef-David-Gay":           regexp.MustCompile(`the name of\s+the author or any of his current or former employers not be used`),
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

	// fetch.sh finds a file that a source comes with by its id alone.
	for _, s := range sources {
		for _, w := range s.With {
			if !plain.MatchString(w.ID) {
				t.Errorf("%s: the id %q is not a plain name", s.ID, w.ID)
			}
			if ids[w.ID] {
				t.Errorf("%s: listed twice", w.ID)
			}
			ids[w.ID] = true
			if !hex64.MatchString(w.SHA256) {
				t.Errorf("%s: sha256 %q is not 64 hex digits", w.ID, w.SHA256)
			}
			if !strings.Contains(w.Archive, s.Version) {
				t.Errorf("%s: the archive is not version %s: %s", w.ID, s.Version, w.Archive)
			}
		}
		if len(s.With) > 0 && s.Archive == "" {
			t.Errorf("%s: comes with files, but is no archive itself", s.ID)
		}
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

// Hamlib is built as it was released, but for a commit of its own that a
// platform needs and the release lacks.
func TestEveryPatchIsHere(t *testing.T) {
	platforms := builtFor(t)
	var patched []string
	for _, s := range read(t) {
		if len(s.Patches) > 0 {
			patched = append(patched, s.ID)
		}
		for _, p := range s.Patches {
			name, ok := strings.CutPrefix(p.File, "third_party/patches/")
			if !ok || name != filepath.Base(name) {
				t.Errorf("%s: the patch %q is not a file of third_party/patches/", s.ID, p.File)
			} else if text, err := os.ReadFile(filepath.Join("patches", name)); err != nil {
				t.Errorf("%s: no patch: %v", s.ID, err)
			} else if !strings.Contains(string(text), p.Commit) {
				t.Errorf("%s: %s does not name the commit %s that it is from", s.ID, p.File, p.Commit)
			}
			// Without platforms build.sh would apply it for none.
			if len(p.Platforms) == 0 {
				t.Errorf("%s: %s is for no platform", s.ID, p.File)
			}
			for _, platform := range p.Platforms {
				if !slices.Contains(platforms, platform) {
					t.Errorf("%s: %s is for %q, which patcc is not built for", s.ID, p.File, platform)
				}
			}
			if !hex40.MatchString(p.Commit) {
				t.Errorf("%s: the commit %q of %s is not 40 hex digits", s.ID, p.Commit, p.File)
			}
			if p.Note == "" {
				t.Errorf("%s: %s has no note", s.ID, p.File)
			}
		}
	}
	if want := []string{"hamlib"}; !slices.Equal(patched, want) {
		t.Errorf("the sources with patches are %v, want %v", patched, want)
	}
}

// The compiler for Windows on Arm comes ready built, so the list pins its
// archive, and says who built what it puts into a program.
func TestLLVMMinGWIsForWindowsOnArm(t *testing.T) {
	for _, s := range read(t) {
		if s.ID != "llvm-mingw" {
			continue
		}
		// The archive named msvcrt has nearly the same name, and its programs
		// use another C library.
		want := "https://github.com/mstorsjo/llvm-mingw/releases/download/" + s.Version +
			"/llvm-mingw-" + s.Version + "-ucrt-ubuntu-22.04-x86_64.tar.xz"
		if s.Archive != want {
			t.Errorf("the archive of llvm-mingw is %s, want %s", s.Archive, want)
		}
		if want := []string{"hamlib", "hamlib-tx500mp"}; !slices.Equal(s.Inside, want) {
			t.Errorf("llvm-mingw is inside %v, want %v", s.Inside, want)
		}
		if want := []string{"windows/arm64"}; !slices.Equal(s.Platforms, want) {
			t.Errorf("llvm-mingw is for the platforms %v, want %v", s.Platforms, want)
		}
		if !s.Toolchain {
			t.Error("llvm-mingw is not marked as a toolchain")
		}
		if want := "the llvm-mingw project"; s.BuiltBy != want {
			t.Errorf("llvm-mingw is built by %q, want %q", s.BuiltBy, want)
		}
		text, err := os.ReadFile(filepath.Join("licenses", s.ID+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		parts := regexp.MustCompile(`(?m)^==== [^\r\n]*`).FindAllString(string(text), -1)
		wantParts := []string{
			"==== From aarch64-w64-mingw32/share/mingw32/COPYING.MinGW-w64-runtime.txt ====",
			"==== From aarch64-w64-mingw32/share/mingw32/COPYING.winpthreads.txt ====",
			"==== From LICENSE.TXT ====",
		}
		if !slices.Equal(parts, wantParts) {
			t.Errorf("the parts of the licence text of llvm-mingw are %q, want %q", parts, wantParts)
		}
		return
	}
	t.Error("components.json has no llvm-mingw")
}

// A release wants every platform of platforms.txt, so each of the three jobs
// that make its files must have an entry for each, and only one.
func TestWorkflowBuildsEveryPlatform(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows may check the file out with CR LF.
	workflow := strings.ReplaceAll(string(data), "\r\n", "\n")
	want := builtFor(t)
	slices.Sort(want)

	nextJob := regexp.MustCompile(`(?m)^  [a-z-]+:$`)
	platform := regexp.MustCompile(`(?m)^ *goos: (\S+)\n *goarch: "?([a-z0-9]+)"?$`)
	for _, job := range []string{"carried", "build", "check"} {
		_, part, ok := strings.Cut(workflow, "\n  "+job+":\n")
		if !ok {
			t.Errorf("the workflow has no job %s", job)
			continue
		}
		if end := nextJob.FindStringIndex(part); end != nil {
			part = part[:end[0]]
		}
		var got []string
		for _, m := range platform.FindAllStringSubmatch(part, -1) {
			got = append(got, m[1]+"/"+m[2])
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("the job %s of the workflow is for %v, want the platforms of platforms.txt, each once: %v", job, got, want)
		}
	}
}

// XARA's source, the crates it is built from and the change to it are Link705's
// files, which belong together only as they are in one commit.
func TestXaraIsOneCommitOfLink705(t *testing.T) {
	link705 := regexp.MustCompile(`^https://raw\.githubusercontent\.com/AC8L/Link705/([0-9a-f]{40})/third_party/xara/`)
	for _, s := range read(t) {
		if s.ID != "xara" {
			continue
		}
		archives := []string{s.Archive}
		var ids []string
		for _, w := range s.With {
			ids = append(ids, w.ID)
			archives = append(archives, w.Archive)
		}
		if want := []string{"xara-vendor", "xara-patch"}; !slices.Equal(ids, want) {
			t.Errorf("xara comes with %v, want %v", ids, want)
		}
		commits := map[string]bool{}
		for _, a := range archives {
			if m := link705.FindStringSubmatch(a); m == nil {
				t.Errorf("not a file of a commit of Link705: %s", a)
			} else {
				commits[m[1]] = true
			}
		}
		if len(commits) > 1 {
			t.Errorf("the files of XARA are from %d commits, want one", len(commits))
		}
		// Without its platforms build.sh would build XARA for none, and
		// check-release.sh would not miss it.
		var want []string
		for _, p := range builtFor(t) {
			if !strings.HasPrefix(p, "windows/") {
				want = append(want, p)
			}
		}
		got := slices.Clone(s.Platforms)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("xara is for the platforms %v, want all but Windows: %v", got, want)
		}
		return
	}
	t.Error("components.json has no xara")
}

// The standard library of the Rust that builds XARA becomes a part of it, so
// each archive of that Rust is pinned.
func TestRustIsPinned(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "scripts", "carried", "rust.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		About   string `json:"about"`
		Version string `json:"version"`
		Sources []with `json:"sources"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&list); err != nil {
		t.Fatalf("rust.json: %v", err)
	}
	m := regexp.MustCompile(`^(\d+)\.(\d+)\.\d+$`).FindStringSubmatch(list.Version)
	if m == nil {
		t.Fatalf("rust.json: the version %q is not three numbers", list.Version)
	}
	// XARA's Cargo.toml asks for this one or a later one.
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 1 || major == 1 && minor < 85 {
		t.Errorf("rust.json: Rust %s is older than 1.85.0", list.Version)
	}

	// A toolchain for each build machine, and the standard library for each
	// target that is not the machine's own.
	files := map[string]string{
		"linux/amd64":                     "rust-" + list.Version + "-x86_64-unknown-linux-gnu",
		"linux/arm64":                     "rust-" + list.Version + "-aarch64-unknown-linux-gnu",
		"darwin/arm64":                    "rust-" + list.Version + "-aarch64-apple-darwin",
		"std/arm-unknown-linux-gnueabihf": "rust-std-" + list.Version + "-arm-unknown-linux-gnueabihf",
		"std/x86_64-apple-darwin":         "rust-std-" + list.Version + "-x86_64-apple-darwin",
	}
	seen := map[string]bool{}
	for _, s := range list.Sources {
		file, ok := files[s.ID]
		if !ok || seen[s.ID] {
			t.Errorf("rust.json: %q is unknown or listed twice", s.ID)
			continue
		}
		seen[s.ID] = true
		if !strings.HasPrefix(s.Archive, "https://static.rust-lang.org/dist/") || !strings.HasSuffix(s.Archive, "/"+file+".tar.xz") {
			t.Errorf("rust.json: the archive for %s is not %s.tar.xz of static.rust-lang.org: %s", s.ID, file, s.Archive)
		}
		if !hex64.MatchString(s.SHA256) {
			t.Errorf("rust.json: the sha256 %q for %s is not 64 hex digits", s.SHA256, s.ID)
		}
	}
	for id := range files {
		if !seen[id] {
			t.Errorf("rust.json: no archive for %s", id)
		}
	}
}

// appimages.txt says which platforms get an AppImage, and what the processor is
// called in its file name. Each needs a pinned runtime under that name. The
// check of a release takes what it expects from that file, so a name with the
// wrong platform would be found nowhere else.
func TestAppImages(t *testing.T) {
	processors := map[string]string{"linux/amd64": "x86_64", "linux/arm64": "aarch64"}
	data, err := os.ReadFile("appimages.txt")
	if err != nil {
		t.Fatal(err)
	}
	sources := read(t)
	var archives []string
	for _, s := range sources {
		if s.ID != "appimagetool" && s.ID != "appimage-runtime" {
			continue
		}
		// With platforms check-release.sh would ask every manifest for them.
		if s.Platforms != nil || s.Inside != nil {
			t.Errorf("%s: has platforms or inside, but is no part of a manifest", s.ID)
		}
		archives = append(archives, s.Archive)
		for _, w := range s.With {
			archives = append(archives, w.Archive)
		}
	}

	// A library that is linked into the runtime is a source of its own, inside
	// the runtime and nothing else: build.sh then puts it into no manifest, and
	// appdir.sh names it in the notices of the AppImage, with who built it.
	var parts []string
	for _, s := range sources {
		if !slices.Contains(s.Inside, "appimage-runtime") {
			continue
		}
		parts = append(parts, s.ID)
		if len(s.Inside) != 1 || s.Platforms != nil {
			t.Errorf("%s: is inside %v for the platforms %v, want inside the runtime only, for no platform", s.ID, s.Inside, s.Platforms)
		}
		if s.BuiltBy == "" {
			t.Errorf("%s: no built_by, though patcc's build did not build it", s.ID)
		}
	}
	if !slices.Contains(parts, "libfuse") {
		t.Errorf("inside the AppImage runtime are %v, want libfuse among them", parts)
	}

	platforms := builtFor(t)
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Errorf("appimages.txt: %q is not a platform and a name", line)
			continue
		}
		platform, name := fields[0], fields[1]
		if !strings.HasPrefix(platform, "linux/") || !slices.Contains(platforms, platform) {
			t.Errorf("appimages.txt: %q is not a Linux platform of platforms.txt", platform)
		}
		if seen[platform] {
			t.Errorf("appimages.txt: %s is there twice", platform)
		}
		seen[platform] = true
		if want := processors[platform]; name != want {
			t.Errorf("appimages.txt: the processor of %s is %q, want %q", platform, name, want)
		}
		if !slices.ContainsFunc(archives, func(a string) bool { return strings.HasSuffix(a, "/runtime-"+name) }) {
			t.Errorf("appimages.txt: the list has no runtime for %q", name)
		}
	}
}
