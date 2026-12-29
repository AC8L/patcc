package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/testkit"
)

const (
	tx500Line = "  2060  Lab599                 TX-500MP                20240101.0      Stable      RIG_MODEL_LAB599_TX500MP"
	wrongLine = "  2060  Other                  Wrong                   20240101.0      Stable      RIG_MODEL_WRONG"
)

// packed is a set of stand-ins: two Hamlibs, the second for model 2060 alone,
// with a library inside the first, and Pat. Who built the library is not said.
// The stand-ins say the versions given, and mainLists are lines that the first
// Hamlib lists too.
type packed struct {
	set carried.Set
	pat testkit.PatProgram
}

func pack(t *testing.T, mainSays, extraSays, patSays string, mainLists ...string) packed {
	t.Helper()
	main := testkit.NewHamlibWith(t, testkit.RigOK, mainLists...)
	main.SetVersion(t, mainSays+" 2026-06-21T13:07:37Z SHA=40f63488f 64-bit")
	extra := testkit.NewHamlibWith(t, testkit.RigOK, tx500Line)
	extra.SetVersion(t, extraSays+" 2026-12-26T07:31:58Z SHA=9ac4ff866 64-bit")
	pat := testkit.NewPatProgram(t, patSays)
	set := testkit.Carried(t, []carried.Component{
		{ID: "hamlib", Name: "Hamlib", Version: "4.7.2", From: "release 4.7.2", BuiltBy: "patcc's build service",
			Licence: "LGPL-2.1-or-later", Source: "github.com/Hamlib/Hamlib"},
		{ID: "hamlib-tx500mp", Name: "Hamlib for the Lab599 TX-500MP", Version: "4.8~git", From: "commit 9ac4ff866", BuiltBy: "patcc's build service",
			Licence: "LGPL-2.1-or-later", Source: "github.com/Hamlib/Hamlib/pull/2441", Note: "AC8L's build", Models: []int{2060}},
		{ID: "libusb", Name: "libusb", Version: "1.0.29", From: "release 1.0.29",
			Licence: "LGPL-2.1-or-later", Source: "github.com/libusb/libusb", Inside: "hamlib"},
		{ID: "pat", Name: "Pat", Version: "1.1.0", From: "release 1.1.0", BuiltBy: "patcc's build service",
			Licence: "MIT", Source: "github.com/la5nta/pat"},
	}, main.Dir, extra.Dir, "", pat.Dir)
	return packed{set, pat}
}

func rightPack(t *testing.T) packed {
	t.Helper()
	return pack(t, "4.7.2", "4.8~git", "1.1.0")
}

// surroundings are those of a command line that reaches nothing of this machine:
// folders of the test, a patcc address where nothing answers, a Pat address
// where nothing answers, no PATCC_PAT_BIN, and an empty PATH.
type surroundings struct {
	set           carried.Set
	setErr        error
	env           map[string]string
	config, state string
}

func newSurroundings(t *testing.T, set carried.Set) surroundings {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("PATCC_PAT_BIN", "")
	config, state := filepath.Join(t.TempDir(), "config"), filepath.Join(t.TempDir(), "state")
	return surroundings{set: set, config: config, state: state, env: map[string]string{
		"PATCC_ADDR":       nowhere,
		"PATCC_PAT_ADDR":   testkit.NoPat,
		"PATCC_CONFIG_DIR": config,
		"PATCC_STATE_DIR":  state,
		"PATCC_FIRST_PORT": strconv.Itoa(testkit.FreePort(t)),
	}}
}

func (s surroundings) run(args ...string) (code int, out, errOut string) {
	var o, e sharedBuffer
	code = dispatch(&Env{Stdin: strings.NewReader(""), Stdout: &o, Stderr: &e,
		Getenv:  func(name string) string { return s.env[name] },
		Carried: func() (carried.Set, error) { return s.set, s.setErr },
	}, args)
	return code, o.String(), e.String()
}

// files are the files below dir, none when it is not there.
func files(t *testing.T, dir string) (found []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && path != dir {
			found = append(found, path)
		}
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return found
}

func TestModelsWithoutServiceUnpacksNothing(t *testing.T) {
	// The first Hamlib has a 2060 of its own, which the merge leaves out.
	p := pack(t, "4.7.2", "4.8~git", "1.1.0", wrongLine)
	s := newSurroundings(t, p.set)
	const notYet = "the carried Hamlib is not unpacked yet: start \"patcc http\" once\n"

	code, out, errOut := s.run("models")
	if code != 1 || out != "" || errOut != notYet {
		t.Errorf("models: code %d, out %q, err %q", code, out, errOut)
	}
	if _, err := os.Stat(s.state); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the state folder was touched: %v, %v", files(t, s.state), err)
	}

	root := filepath.Join(s.state, "carried")
	if _, err := p.set.Unpack(root); err != nil {
		t.Fatal(err)
	}
	before := files(t, s.state)
	code, out, errOut = s.run("models")
	want := "1     Hamlib   Dummy\n2060  Lab599   TX-500MP\n2057  QRPLabs  QMX\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("models: code %d, out %q, err %q, want %q", code, out, errOut, want)
	}
	if after := files(t, s.state); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("the state folder was changed: %q, before %q", after, before)
	}

	// A file that is not the carried one is neither run nor put back.
	changed := p.set.Path(root, "hamlib/testkit.json")
	if err := os.WriteFile(changed, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut = s.run("models"); code != 1 || out != "" || errOut != notYet {
		t.Errorf("models with a changed file: code %d, out %q, err %q", code, out, errOut)
	}
	if data, err := os.ReadFile(changed); err != nil || string(data) != "{}" {
		t.Errorf("the changed file holds %q, %v", data, err)
	}
}

func TestModelsOfANamedFolderInACarryingPatcc(t *testing.T) {
	s := newSurroundings(t, rightPack(t).set)
	s.env["PATCC_HAMLIB_DIR"] = testkit.NewHamlib(t, testkit.RigOK).Dir
	code, out, errOut := s.run("models", "qmx")
	if code != 0 || out != "2057  QRPLabs  QMX\n" || errOut != "" {
		t.Errorf("models: code %d, out %q, err %q", code, out, errOut)
	}
}

func TestComponents(t *testing.T) {
	p := rightPack(t)
	s := newSurroundings(t, p.set)
	dir := filepath.Join(s.state, "carried", p.set.ID())
	list := `Third-party components

Hamlib 4.7.2
  built from: release 4.7.2
  built by: patcc's build service
  licence: LGPL-2.1-or-later
  source: github.com/Hamlib/Hamlib
  libusb 1.0.29
    built from: release 1.0.29
    licence: LGPL-2.1-or-later
    source: github.com/libusb/libusb
Hamlib for the Lab599 TX-500MP 4.8~git
  built from: commit 9ac4ff866
  built by: patcc's build service
  licence: LGPL-2.1-or-later
  source: github.com/Hamlib/Hamlib/pull/2441
  note: AC8L's build
Pat 1.1.0
  built from: release 1.1.0
  built by: patcc's build service
  licence: MIT
  source: github.com/la5nta/pat
`
	code, out, errOut := s.run("components")
	want := list + "\nNot unpacked yet; patcc unpacks them into " + dir + " when it first needs them\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("components: code %d, out %q, err %q, want %q", code, out, errOut, want)
	}
	if _, err := os.Stat(s.state); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the state folder was touched: %v", err)
	}
	t.Logf("patcc components:\n%s", out)

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, out, _ = s.run("components"); code != 0 || out != list+"\nUnpacked into "+dir+"\n" {
		t.Errorf("components once unpacked: code %d, out %q", code, out)
	}

	code, out, errOut = s.run("components", "--json")
	var m carried.Manifest
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	if code != 0 || errOut != "" || len(m.Components) != 4 || m.Components[2].Inside != "hamlib" ||
		len(m.Files) != len(p.set.Manifest().Files) || !strings.Contains(out, "\n  \"components\": [\n") {
		t.Errorf("components --json: code %d, err %q, out %s", code, errOut, out)
	}
}

func TestComponentsOfASourceBuild(t *testing.T) {
	s := newSurroundings(t, carried.Set{})
	code, out, errOut := s.run("components")
	if code != 0 || out != "This patcc carries no third-party programs.\n" || errOut != "" {
		t.Errorf("components: code %d, out %q, err %q", code, out, errOut)
	}
	code, out, errOut = s.run("components", "--json")
	want := "{\n  \"platform\": \"\",\n  \"components\": [],\n  \"files\": []\n}\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("components --json: code %d, out %q, err %q", code, out, errOut)
	}
}

func TestStatusNamesTheHamlibs(t *testing.T) {
	// A service's answer, so that the words are those of real programs. The
	// address of Pat is only printed; nothing asks it.
	answer := `{
	"hamlib": {"dir": "/c/hamlib", "version": "4.7.2", "build": "2026-06-21T13:07:37Z SHA=40f63488f 64-bit"},
	"hamlibs": [
		{"dir": "/c/hamlib", "version": "4.7.2", "build": "2026-06-21T13:07:37Z SHA=40f63488f 64-bit",
		 "origin": "carried", "component": "hamlib", "name": "Hamlib", "only": [], "only_names": []},
		{"dir": "/c/hamlib-tx500mp", "version": "4.8~git", "build": "2026-12-26T07:31:58Z SHA=9ac4ff866 64-bit",
		 "origin": "carried", "component": "hamlib-tx500mp", "note": "AC8L's build", "only": [2060], "only_names": ["Lab599 TX-500MP"]}
	],
	"pat": {"addr": "127.0.0.1:1", "reachable": true, "started": true, "version": "1.1.0", "carried": true}
}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	addr := strings.TrimPrefix(server.URL, "http://")
	status := func() string {
		t.Helper()
		code, out, errOut := run("status", "--addr", addr)
		if code != 0 || errOut != "" {
			t.Fatalf("status: code %d, out %q, err %q", code, out, errOut)
		}
		head, _, _ := strings.Cut(out, "\n\n")
		return head
	}

	want := `Hamlib 4.7.2 2026-06-21T13:07:37Z SHA=40f63488f 64-bit, carried by patcc
For the Lab599 TX-500MP: Hamlib 4.8~git 2026-12-26T07:31:58Z SHA=9ac4ff866 64-bit, AC8L's build, carried by patcc
Pat at 127.0.0.1:1: running, started by patcc (Pat 1.1.0, carried by patcc)`
	if got := status(); got != want {
		t.Errorf("status:\n%s\nwant:\n%s", got, want)
	}

	answer = `{"hamlibs": [
		{"origin": "carried", "error": "Hamlib cannot be used: broken", "only": [], "only_names": []},
		{"origin": "carried", "error": "Hamlib cannot be used: gone", "only": [2060, 2999], "only_names": ["Lab599 TX-500MP", "model 2999"]}
	], "pat": {"addr": "127.0.0.1:1"}}`
	want = `Hamlib cannot be used: broken
For the Lab599 TX-500MP, model 2999: Hamlib cannot be used: gone
Pat at 127.0.0.1:1: not reachable`
	if got := status(); got != want {
		t.Errorf("status with errors:\n%s\nwant:\n%s", got, want)
	}

	// One Hamlib that is not carried: the line with its folder.
	answer = `{"hamlib": {"dir": "/usr/bin", "version": "4.7.2", "build": "x"},
	"hamlibs": [{"dir": "/usr/bin", "version": "4.7.2", "build": "x", "origin": "path", "only": [], "only_names": []}],
	"pat": {"addr": "127.0.0.1:1"}}`
	want = "Hamlib 4.7.2 x in /usr/bin\nPat at 127.0.0.1:1: not reachable"
	if got := status(); got != want {
		t.Errorf("status with one Hamlib:\n%s\nwant:\n%s", got, want)
	}
}

// "patcc http" gives the service what patcc carries, and "patcc status" then
// names it.
func TestHTTPRunsWhatPatccCarries(t *testing.T) {
	p := rightPack(t)
	s := newSurroundings(t, p.set)
	addr := "127.0.0.1:" + strconv.Itoa(testkit.FreePort(t))
	ended := make(chan string, 1)
	go func() {
		code, out, errOut := s.run("http", "-a", addr)
		ended <- strconv.Itoa(code) + " " + out + errOut
	}()
	var out string
	defer func() {
		if code, _, errOut := s.run("stop", "--yes", "--addr", addr); code != 0 {
			t.Errorf("stop: %s", errOut)
			return
		}
		if got := <-ended; !strings.HasPrefix(got, "0 ") {
			t.Errorf("http ended: %s", got)
		}
	}()
	eventually(t, func() bool {
		var code int
		code, out, _ = s.run("status", "--addr", addr)
		return code == 0
	})
	head, _, _ := strings.Cut(out, "\n\n")
	want := `Hamlib 4.7.2 2026-06-21T13:07:37Z SHA=40f63488f 64-bit, carried by patcc
For the Lab599 TX-500MP: Hamlib 4.8~git 2026-12-26T07:31:58Z SHA=9ac4ff866 64-bit, AC8L's build, carried by patcc
Pat at ` + testkit.NoPat + `: not reachable`
	if head != want {
		t.Errorf("status:\n%s\nwant:\n%s", head, want)
	}
	t.Logf("patcc status:\n%s", out)
}

func TestHTTPStopsWhenWhatIsCarriedCannotBeRead(t *testing.T) {
	s := newSurroundings(t, carried.Set{})
	s.setErr = errors.New("carried programs: broken")
	code, out, errOut := s.run("http", "-a", "127.0.0.1:0")
	if code != 1 || out != "" || errOut != "carried programs: broken\n" {
		t.Errorf("http: code %d, out %q, err %q", code, out, errOut)
	}
	if found := files(t, s.state); len(found) != 0 {
		t.Errorf("written before the error: %q", found)
	}
}

func TestCarriedCheck(t *testing.T) {
	// carried-check unpacks below the folder for temporary files.
	temp := func(t *testing.T) string {
		dir := t.TempDir()
		name := "TMPDIR"
		if runtime.GOOS == "windows" {
			name = "TMP"
		}
		t.Setenv(name, dir)
		return dir
	}

	t.Run("right", func(t *testing.T) {
		p := rightPack(t)
		s := newSurroundings(t, p.set)
		dir := temp(t)
		code, out, errOut := s.run("carried-check")
		// What the programs said, for the person who reads the build's log.
		first, rest, _ := strings.Cut(out, "\n")
		want := `hamlib: rigctld Hamlib 4.7.2 2026-06-21T13:07:37Z SHA=40f63488f 64-bit
hamlib: 2 models
hamlib-tx500mp: rigctld Hamlib 4.8~git 2026-12-26T07:31:58Z SHA=9ac4ff866 64-bit
hamlib-tx500mp: 3 models
pat: Pat v1.1.0 (stub)
The carried programs are as their manifest says.
`
		if code != 0 || rest != want || errOut != "" {
			t.Fatalf("code %d, out %q, err %q", code, out, errOut)
		}
		if unpacked, ok := strings.CutPrefix(first, "Unpacked into "); !ok || !strings.HasPrefix(unpacked, dir+string(filepath.Separator)) {
			t.Errorf("the first line is %q, want a folder below %s", first, dir)
		}
		if found := files(t, dir); len(found) != 0 {
			t.Errorf("left behind: %q", found)
		}
		if _, err := os.Stat(s.state); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the state folder was touched: %v", err)
		}
		env := p.pat.Env(t)
		if len(env) != 3 {
			t.Fatalf("pat was given %q", env)
		}
		for i, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
			value, ok := strings.CutPrefix(env[i], name+"=")
			if !ok || !strings.HasPrefix(value, dir+string(filepath.Separator)) {
				t.Errorf("pat was given %q, want %s below %s", env[i], name, dir)
			}
		}
	})

	for name, c := range map[string]struct {
		main, extra, pat string
		lists            []string
		says             []string
	}{
		"the main Hamlib lists 2060": {"4.7.2", "4.8~git", "1.1.0", []string{wrongLine},
			[]string{"hamlib: ", "model 2060"}},
		"a Hamlib of another version": {"4.7.1", "4.8~git", "1.1.0", nil,
			[]string{"hamlib: ", `"4.7.2"`, "4.7.1"}},
		"a Pat of another version": {"4.7.2", "4.8~git", "1.0.0", nil,
			[]string{"pat: ", `"1.1.0"`, "Pat v1.0.0"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSurroundings(t, pack(t, c.main, c.extra, c.pat, c.lists...).set)
			dir := temp(t)
			code, out, errOut := s.run("carried-check")
			if code != 1 || out != "" || strings.Count(errOut, "\n") != 1 {
				t.Fatalf("code %d, out %q, err %q", code, out, errOut)
			}
			contains(t, errOut, c.says...)
			if found := files(t, dir); len(found) != 0 {
				t.Errorf("left behind: %q", found)
			}
		})
	}

	t.Run("a Hamlib without its model", func(t *testing.T) {
		h := testkit.NewHamlib(t, testkit.RigOK)
		set := testkit.Carried(t, []carried.Component{{ID: "hamlib-tx500mp", Version: "9.9.9", Models: []int{2060}}}, h.Dir)
		code, _, errOut := newSurroundings(t, set).run("carried-check")
		if code != 1 {
			t.Errorf("code %d, err %q", code, errOut)
		}
		contains(t, errOut, "hamlib-tx500mp: ", "must list model 2060")
	})

	// hamlibWithout is a stand-in Hamlib that lacks one of its programs.
	hamlibWithout := func(t *testing.T, name string) string {
		t.Helper()
		h := testkit.NewHamlibWith(t, testkit.RigOK, tx500Line)
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.Remove(filepath.Join(h.Dir, name)); err != nil {
			t.Fatal(err)
		}
		return h.Dir
	}
	for name, c := range map[string]struct {
		component carried.Component
		dir       func(t *testing.T) string // its files; nil for none
		says      []string
	}{
		"Pat without its program": {carried.Component{ID: "pat", Version: "1.1.0"}, nil,
			[]string{"pat: ", "no program pat"}},
		"a Hamlib without rigctld": {carried.Component{ID: "hamlib-tx500mp", Version: "9.9.9", Models: []int{2060}},
			func(t *testing.T) string { return hamlibWithout(t, "rigctld") },
			[]string{"hamlib-tx500mp: ", "no rigctld is"}},
		"a Hamlib without rigctl": {carried.Component{ID: "hamlib-tx500mp", Version: "9.9.9", Models: []int{2060}},
			func(t *testing.T) string { return hamlibWithout(t, "rigctl") },
			[]string{"hamlib-tx500mp: ", "no rigctl is"}},
		"models and no files": {carried.Component{ID: "hamlib-tx500mp", Version: "9.9.9", Models: []int{2060}}, nil,
			[]string{"hamlib-tx500mp: ", "no rigctld and no rigctl"}},
		"a program that patcc cannot run": {carried.Component{ID: "other", Version: "1"}, nil,
			[]string{"other: ", "no rigctld and no rigctl"}},
		"no version": {carried.Component{ID: "hamlib"},
			func(t *testing.T) string { return testkit.NewHamlib(t, testkit.RigOK).Dir },
			[]string{"hamlib: ", "no version"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := ""
			if c.dir != nil {
				dir = c.dir(t)
			}
			set := testkit.Carried(t, []carried.Component{c.component}, dir)
			code, out, errOut := newSurroundings(t, set).run("carried-check")
			if code != 1 || out != "" || strings.Count(errOut, "\n") != 1 {
				t.Fatalf("code %d, out %q, err %q", code, out, errOut)
			}
			contains(t, errOut, c.says...)
		})
	}

	xara := carried.Component{ID: "xara", Version: "1.3.0"}
	// xaraSet carries the stand-in xara, and with it any parts of it.
	xaraSet := func(t *testing.T, opts testkit.XaraOptions, parts ...carried.Component) (carried.Set, testkit.Xara) {
		t.Helper()
		x := testkit.NewXara(t, opts)
		return testkit.Carried(t, append([]carried.Component{xara}, parts...), filepath.Dir(x.Path)), x
	}

	t.Run("XARA as the manifest says", func(t *testing.T) {
		set, x := xaraSet(t, testkit.XaraOptions{})
		temp(t)
		code, out, errOut := newSurroundings(t, set).run("carried-check")
		_, rest, _ := strings.Cut(out, "\n")
		want := `xara: xara 1.3.0
xara: its help names --drive-max-db
The carried programs are as their manifest says.
`
		if code != 0 || rest != want || errOut != "" {
			t.Fatalf("code %d, out %q, err %q", code, out, errOut)
		}
		// No modem is started, and no sound device is listed.
		if runs := x.Runs(t); len(runs) != 0 {
			t.Errorf("xara was started as a modem: %q", runs)
		}
		if asked := x.Asked(t); !slices.Equal(asked, []string{"--version", "--help"}) {
			t.Errorf("xara was asked %q", asked)
		}
	})

	for name, c := range map[string]struct {
		opts testkit.XaraOptions
		says []string
	}{
		"an XARA of another version": {testkit.XaraOptions{Version: "1.2.0"},
			[]string{"xara: ", `"1.3.0"`, "xara 1.2.0"}},
		"an XARA without the drive change": {testkit.XaraOptions{NoDriveMax: true},
			[]string{"xara: ", "--drive-max-db"}},
	} {
		t.Run(name, func(t *testing.T) {
			set, _ := xaraSet(t, c.opts)
			dir := temp(t)
			code, out, errOut := newSurroundings(t, set).run("carried-check")
			if code != 1 || out != "" || strings.Count(errOut, "\n") != 1 {
				t.Fatalf("code %d, out %q, err %q", code, out, errOut)
			}
			contains(t, errOut, c.says...)
			if found := files(t, dir); len(found) != 0 {
				t.Errorf("left behind: %q", found)
			}
		})
	}

	t.Run("XARA without its program", func(t *testing.T) {
		set := testkit.Carried(t, []carried.Component{xara}, "")
		code, out, errOut := newSurroundings(t, set).run("carried-check")
		if code != 1 || out != "" || strings.Count(errOut, "\n") != 1 {
			t.Fatalf("code %d, out %q, err %q", code, out, errOut)
		}
		contains(t, errOut, "xara: ", "no program xara")
	})

	t.Run("a crate inside XARA is asked for no program", func(t *testing.T) {
		set, _ := xaraSet(t, testkit.XaraOptions{},
			carried.Component{ID: "crates.io/rustfft", Version: "6.4.1", Inside: "xara"})
		code, out, errOut := newSurroundings(t, set).run("carried-check")
		if code != 0 || errOut != "" {
			t.Errorf("code %d, out %q, err %q", code, out, errOut)
		}
	})

	// The build service must not take a build that lost its programs for a good one.
	t.Run("a patcc that carries nothing", func(t *testing.T) {
		code, out, errOut := newSurroundings(t, carried.Set{}).run("carried-check")
		if code != 1 || out != "" || errOut != "This patcc carries no third-party programs.\n" {
			t.Errorf("code %d, out %q, err %q", code, out, errOut)
		}
	})

	t.Run("not listed", func(t *testing.T) {
		if _, out, _ := run("help"); strings.Contains(out, "carried-check") {
			t.Errorf("help lists it: %q", out)
		}
	})
}
