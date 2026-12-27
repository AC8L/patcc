package service_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
)

// This package's TestMain serves stand-ins of its own, so those of the test kit
// are served before it.
func init() { testkit.StandIn() }

const tx500Line = "  2060  Lab599                 TX-500MP                20240101.0      Stable      RIG_MODEL_LAB599_TX500MP"

// standIns are a released Hamlib and one for the TX-500MP that tell themselves
// apart by their versions.
func standIns(t *testing.T) (main, extra testkit.Hamlib) {
	t.Helper()
	main = testkit.NewHamlib(t, testkit.RigOK)
	main.SetVersion(t, "4.7.2 main")
	extra = testkit.NewHamlibWith(t, testkit.RigOK, tx500Line)
	extra.SetVersion(t, "4.8.0 tx500mp")
	return main, extra
}

// carrying packs two stand-in Hamlibs as the components "hamlib" and
// "hamlib-tx500mp", the second serving models alone.
func carrying(t *testing.T, main, extra testkit.Hamlib, models ...int) carried.Set {
	t.Helper()
	m := carried.Manifest{Components: []carried.Component{
		{ID: "hamlib", Name: "Hamlib"},
		{ID: "hamlib-tx500mp", Name: "Hamlib for the Lab599 TX-500MP", Note: "a build of a test", Models: models},
	}}
	files := map[string]string{}
	for i, h := range []testkit.Hamlib{main, extra} {
		entries, err := os.ReadDir(h.Dir) // the programs and what they need
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			path := m.Components[i].ID + "/" + e.Name()
			m.Files = append(m.Files, carried.File{Path: path})
			files[path] = filepath.Join(h.Dir, e.Name())
		}
	}
	dir := t.TempDir()
	if err := carried.Pack(dir, m, files); err != nil {
		t.Fatal(err)
	}
	set, err := carried.Open(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// carryingOptions are the options of a service that carries the stand-ins and
// has no Hamlib folder named and none on the PATH.
func carryingOptions(t *testing.T) service.Options {
	t.Helper()
	main, extra := standIns(t)
	o := testkit.Options(t, "", "")
	o.Carried = carrying(t, main, extra, 2060)
	return o
}

// lines are the lines of the log file that contain fragment.
func lines(t *testing.T, o service.Options, fragment string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(o.StateDir, eventlog.FileName))
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.Contains(line, fragment) {
			found = append(found, line)
		}
	}
	return found
}

func below(dir, name string) bool {
	rel, err := filepath.Rel(dir, name)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func saveStore(t *testing.T, o service.Options, f store.File) {
	t.Helper()
	if err := store.Save(o.ConfigDir, f); err != nil {
		t.Fatal(err)
	}
}

func dummyRadio(t *testing.T) store.Radio {
	t.Helper()
	return store.Radio{Name: "Dummy", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testkit.FreePort(t)}
}

func ready(t *testing.T, s *service.Service) service.RadioView {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		v := s.Radios()[0]
		if v.State == "ready" {
			return v
		}
		if time.Now().After(end) {
			t.Fatalf("state %q, detail %q", v.State, v.Detail)
		}
	}
}

func TestSourceBuildUsesThePath(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, "", "")
	o.LookPath = func(name string) (string, error) { return filepath.Join(h.Dir, name), nil }
	s := testkit.Start(t, o)

	views := s.Hamlibs()
	if len(views) != 1 {
		t.Fatalf("Hamlibs() = %+v", views)
	}
	v := views[0]
	if v.Origin != "path" || v.Dir != h.Dir || v.Version != "9.9.9" || v.Build != "stub" ||
		v.Component != "" || v.Name != "" || v.Note != "" || v.Error != "" {
		t.Errorf("view = %+v", v)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"only":[],"only_names":[]`) {
		t.Errorf("JSON = %s", data)
	}
	if dir := s.CarriedDir(); dir != "" {
		t.Errorf("CarriedDir() = %q", dir)
	}
	if got := lines(t, o, "using Hamlib 9.9.9 stub in "+h.Dir); len(got) != 1 || strings.Contains(got[0], "carried") {
		t.Errorf("using lines: %q", got)
	}
}

func TestCarriedHamlibsAreUsed(t *testing.T) {
	main, extra := standIns(t)
	o := testkit.Options(t, "", "")
	o.Carried = carrying(t, main, extra, 2060, 2999)
	saveStore(t, o, store.File{Radios: []store.Radio{dummyRadio(t)}})
	s := testkit.Start(t, o)

	dir := filepath.Join(o.StateDir, "carried", o.Carried.ID())
	if got := s.CarriedDir(); got != dir {
		t.Errorf("CarriedDir() = %q, want %q", got, dir)
	}
	views := s.Hamlibs()
	if len(views) != 2 {
		t.Fatalf("Hamlibs() = %+v", views)
	}
	for i, want := range []service.HamlibView{
		{Dir: filepath.Join(dir, "hamlib"), Version: "4.7.2", Build: "main", Origin: "carried",
			Component: "hamlib", Name: "Hamlib", Only: []int{}, OnlyNames: []string{}},
		{Dir: filepath.Join(dir, "hamlib-tx500mp"), Version: "4.8.0", Build: "tx500mp", Origin: "carried",
			Component: "hamlib-tx500mp", Name: "Hamlib for the Lab599 TX-500MP", Note: "a build of a test",
			Only: []int{2060, 2999}, OnlyNames: []string{"Lab599 TX-500MP", "2999"}},
	} {
		got := views[i]
		if got.Dir != want.Dir || got.Version != want.Version || got.Build != want.Build || got.Origin != want.Origin ||
			got.Component != want.Component || got.Name != want.Name || got.Note != want.Note || got.Error != "" ||
			!slices.Equal(got.Only, want.Only) || got.Only == nil ||
			!slices.Equal(got.OnlyNames, want.OnlyNames) || got.OnlyNames == nil {
			t.Errorf("view %d = %+v, want %+v", i, got, want)
		}
	}
	if inst, err := s.Hamlib(); err != nil || inst.Version != "4.7.2" {
		t.Errorf("Hamlib() = %v, %v", inst, err)
	}
	if v := ready(t, s); !below(filepath.Join(dir, "hamlib"), v.Command[0]) {
		t.Errorf("the radio runs %s", v.Command[0])
	}
	if len(main.Runs(t)) != 1 {
		t.Errorf("runs of the main Hamlib: %q", main.Runs(t))
	}

	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	var written []string
	for _, f := range o.Carried.Manifest().Files {
		written = append(written, f.Path)
	}
	slices.Sort(written)
	if !slices.Contains(written, "hamlib/rigctld"+exe) {
		t.Fatalf("packed %q", written)
	}
	unpacked := "unpacked " + strings.Join(written, ", ") + " into " + dir
	if got := lines(t, o, "unpacked "); len(got) != 1 || !strings.HasSuffix(got[0], unpacked) {
		t.Errorf("unpacked lines %q, want %q", got, unpacked)
	}
	using := lines(t, o, "using ")
	if len(using) != 2 {
		t.Fatalf("using lines: %q", using)
	}
	for i, want := range []string{
		"using Hamlib 4.7.2 main in " + filepath.Join(dir, "hamlib") + ", carried by patcc",
		"using Hamlib 4.8.0 tx500mp in " + filepath.Join(dir, "hamlib-tx500mp") + ", carried by patcc",
	} {
		if !strings.HasSuffix(using[i], want) {
			t.Errorf("using line %q, want %q", using[i], want)
		}
	}
}

func TestNamedFolderReplacesCarried(t *testing.T) {
	for name, named := range map[string]func(*testing.T, testkit.Hamlib) service.Options{
		"the setting": func(t *testing.T, h testkit.Hamlib) service.Options {
			o := testkit.Options(t, "", "")
			saveStore(t, o, store.File{Settings: store.Settings{HamlibDir: h.Dir}})
			return o
		},
		"the variable": func(t *testing.T, h testkit.Hamlib) service.Options {
			return testkit.Options(t, h.Dir, "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			main, extra := standIns(t)
			h := testkit.NewHamlib(t, testkit.RigOK)
			o := named(t, h)
			o.Carried = carrying(t, main, extra, 2060)
			s := testkit.Start(t, o)

			views := s.Hamlibs()
			if len(views) != 1 || views[0].Origin != "folder" || views[0].Dir != h.Dir ||
				views[0].Component != "" || views[0].Error != "" {
				t.Errorf("Hamlibs() = %+v", views)
			}
			if dir := s.CarriedDir(); dir != "" {
				t.Errorf("CarriedDir() = %q", dir)
			}
			if _, err := os.Stat(filepath.Join(o.StateDir, "carried")); !os.IsNotExist(err) {
				t.Errorf("something was unpacked: %v", err)
			}
			if got := lines(t, o, "unpacked "); len(got) != 0 {
				t.Errorf("log: %q", got)
			}
		})
	}
}

func TestNamedFolderDoesNotFallBack(t *testing.T) {
	o := carryingOptions(t)
	folder := t.TempDir()
	onPath := testkit.NewHamlib(t, testkit.RigOK)
	o.LookPath = func(name string) (string, error) { return filepath.Join(onPath.Dir, name), nil }
	saveStore(t, o, store.File{
		Settings: store.Settings{HamlibDir: folder},
		Radios:   []store.Radio{dummyRadio(t)},
	})
	s := testkit.Start(t, o)

	views := s.Hamlibs()
	if len(views) != 1 || views[0].Origin != "folder" || views[0].Dir != folder || !strings.Contains(views[0].Error, folder) {
		t.Fatalf("Hamlibs() = %+v", views)
	}
	if v := s.Radios()[0]; v.State != "stopped" || v.Detail != views[0].Error {
		t.Errorf("state %q, detail %q", v.State, v.Detail)
	}
	if len(onPath.Runs(t)) != 0 {
		t.Error("the Hamlib on the PATH was run")
	}
	if _, err := os.Stat(filepath.Join(o.StateDir, "carried")); !os.IsNotExist(err) {
		t.Errorf("something was unpacked: %v", err)
	}
}

func TestSecondStartUnpacksNothing(t *testing.T) {
	o := carryingOptions(t)
	testkit.Start(t, o).Close()
	s := testkit.Start(t, o)
	if views := s.Hamlibs(); len(views) != 2 || views[0].Error != "" || views[1].Error != "" {
		t.Errorf("Hamlibs() = %+v", views)
	}
	if got := lines(t, o, "unpacked "); len(got) != 1 {
		t.Errorf("unpacked lines: %q", got)
	}
}

// Looking again puts a carried file that is gone back.
func TestRescanCarriedPutsBack(t *testing.T) {
	o := carryingOptions(t)
	s := testkit.Start(t, o)
	gone := filepath.Join(s.CarriedDir(), "hamlib", "testkit.json")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RescanHamlib(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(gone); err != nil {
		t.Error(err)
	}
	got := lines(t, o, "unpacked ")
	if len(got) != 2 || !strings.HasSuffix(got[1], "unpacked hamlib/testkit.json into "+s.CarriedDir()) {
		t.Errorf("unpacked lines: %q", got)
	}
}

// What was put back before unpacking failed is in the log all the same.
func TestUnpackFailureLogsWhatWasWritten(t *testing.T) {
	o := carryingOptions(t)
	s := testkit.Start(t, o)
	dir := s.CarriedDir()
	// The first file to put back comes before the second in the manifest, and a
	// folder with something in it cannot be replaced by a file.
	gone := filepath.Join(dir, "hamlib", "testkit.json")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(dir, "hamlib-tx500mp", "testkit.json")
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(blocked, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}

	err := s.RescanHamlib()
	if err == nil || !strings.Contains(err.Error(), blocked) {
		t.Fatalf("RescanHamlib() = %v", err)
	}
	for _, v := range s.Hamlibs() {
		if v.Error != err.Error() {
			t.Errorf("view %s: error %q", v.Component, v.Error)
		}
	}
	got := lines(t, o, "unpacked ")
	if len(got) != 2 || !strings.HasSuffix(got[1], "unpacked hamlib/testkit.json into "+dir) {
		t.Errorf("unpacked lines: %q", got)
	}
	if got := lines(t, o, err.Error()); len(got) != 1 {
		t.Errorf("the reason %d times in the log: %q", len(got), got)
	}
}

func TestOlderSetIsRemoved(t *testing.T) {
	o := carryingOptions(t)
	root := filepath.Join(o.StateDir, "carried")
	old, used := filepath.Join(root, "000000000000"), filepath.Join(root, "111111111111")
	other := filepath.Join(root, "not-a-set")
	for _, dir := range []string{old, used, other} {
		if err := os.MkdirAll(filepath.Join(dir, "hamlib"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A program that still runs, as a Pat that patcc left alone does. This
	// process stands in for it.
	data, err := json.Marshal([]map[string]any{{
		"radio": "", "pid": os.Getpid(), "tcp_port": 0,
		"program": filepath.Join(used, "hamlib", "rigctld"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.StateDir, "run.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	testkit.Start(t, o)

	for dir, want := range map[string]bool{old: false, used: true, other: true} {
		_, err := os.Stat(dir)
		if there := err == nil; there != want {
			t.Errorf("%s: there %v, want %v (%v)", dir, there, want, err)
		}
	}
	removed := "removed the carried programs of an older patcc in " + old
	if got := lines(t, o, removed); len(got) != 1 {
		t.Errorf("%q: %q", removed, got)
	}
	if got := lines(t, o, used); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
}

// A rigctld that patcc runs is recorded with its program, which keeps the set
// it is from.
func TestRunFileNamesTheProgram(t *testing.T) {
	o := carryingOptions(t)
	saveStore(t, o, store.File{Radios: []store.Radio{dummyRadio(t)}})
	s := testkit.Start(t, o)
	v := ready(t, s)
	data, err := os.ReadFile(filepath.Join(o.StateDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct{ Program string }
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Program != v.Command[0] {
		t.Errorf("run file %s, the radio runs %s", data, v.Command[0])
	}
}

func TestUnpackFailure(t *testing.T) {
	o := carryingOptions(t)
	root := filepath.Join(o.StateDir, "carried")
	if err := os.MkdirAll(o.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	onPath := testkit.NewHamlib(t, testkit.RigOK)
	o.LookPath = func(name string) (string, error) { return filepath.Join(onPath.Dir, name), nil }
	saveStore(t, o, store.File{Radios: []store.Radio{dummyRadio(t)}})
	s := testkit.Start(t, o)

	views := s.Hamlibs()
	if len(views) != 2 {
		t.Fatalf("Hamlibs() = %+v", views)
	}
	reason := views[0].Error
	if !strings.Contains(reason, root) || views[1].Error != reason {
		t.Errorf("errors %q and %q", views[0].Error, views[1].Error)
	}
	if _, err := s.Hamlib(); err == nil || err.Error() != reason {
		t.Errorf("Hamlib() error = %v", err)
	}
	if v := s.Radios()[0]; v.State != "stopped" || v.Detail != reason {
		t.Errorf("state %q, detail %q", v.State, v.Detail)
	}
	if got := lines(t, o, reason); len(got) != 1 {
		t.Errorf("the reason %d times in the log: %q", len(got), got)
	}
	if got := lines(t, o, "using "); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
	if len(onPath.Runs(t)) != 0 {
		t.Error("the Hamlib on the PATH was run")
	}

	named := testkit.NewHamlib(t, testkit.RigOK)
	if err := s.UpdateSettings(store.Settings{HamlibDir: named.Dir}); err != nil {
		t.Fatal(err)
	}
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}
	if v := ready(t, s); !below(named.Dir, v.Command[0]) {
		t.Errorf("the radio runs %s, not from %s", v.Command[0], named.Dir)
	}
}
