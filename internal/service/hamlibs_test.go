package service_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/hamlib"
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
	return testkit.Carried(t, []carried.Component{
		{ID: "hamlib", Name: "Hamlib"},
		{ID: "hamlib-tx500mp", Name: "Hamlib for the Lab599 TX-500MP", Note: "a build of a test", Models: models},
	}, main.Dir, extra.Dir)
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
			Only: []int{2060, 2999}, OnlyNames: []string{"Lab599 TX-500MP", "model 2999"}},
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

// modelLine is a line of "rigctl -l".
func modelLine(id int, name string) string {
	return fmt.Sprintf("%6d  %-23s%-24s20240101.0      Stable      RIG_MODEL_TEST", id, "Acme", name)
}

func radioOf(t *testing.T, name string, model int) store.Radio {
	t.Helper()
	r := dummyRadio(t)
	r.Name, r.Model = name, model
	return r
}

// view is the radio with this name.
func view(t *testing.T, s *service.Service, name string) service.RadioView {
	t.Helper()
	for _, v := range s.Radios() {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no radio %q", name)
	return service.RadioView{}
}

func waitFor(t *testing.T, s *service.Service, name, state string) service.RadioView {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		v := view(t, s, name)
		if v.State == state {
			return v
		}
		if time.Now().After(end) {
			t.Fatalf("%s: state %q, detail %q, want %q", name, v.State, v.Detail, state)
		}
	}
}

func TestMergedModelList(t *testing.T) {
	// 3001 is the trap: the main Hamlib's name counts. 3002 only the extra one
	// lists and 3003, claimed for it, only the main one.
	main := testkit.NewHamlibWith(t, testkit.RigOK, modelLine(3001, "Main Name"), modelLine(3003, "Claimed"))
	extra := testkit.NewHamlibWith(t, testkit.RigOK, tx500Line, modelLine(3001, "Trap Name"), modelLine(3002, "Extra Only"))
	o := testkit.Options(t, "", "")
	o.Carried = carrying(t, main, extra, 2060, 3003)
	s := testkit.Start(t, o)

	for showTest, want := range map[bool][]string{
		true:  {"3001 Acme Main Name", "1 Hamlib Dummy", "2060 Lab599 TX-500MP", "2057 QRPLabs QMX"},
		false: {"3001 Acme Main Name", "2060 Lab599 TX-500MP", "2057 QRPLabs QMX"},
	} {
		var got []string
		for _, m := range s.Models(showTest) {
			got = append(got, fmt.Sprintf("%d %s %s", m.ID, m.Mfg, m.Name))
		}
		if !slices.Equal(got, want) {
			t.Errorf("Models(%v) = %q, want %q", showTest, got, want)
		}
	}
}

func TestRadioRunsOnItsHamlib(t *testing.T) {
	main, extra := standIns(t)
	o := testkit.Options(t, "", "")
	o.Carried = carrying(t, main, extra, 2060)
	saveStore(t, o, store.File{Radios: []store.Radio{radioOf(t, "MP", 2060), radioOf(t, "Dummy", 1)}})
	s := testkit.Start(t, o)

	for _, want := range []struct {
		radio, component, hamlib string
		standIn                  testkit.Hamlib
		model                    string
	}{
		{"MP", "hamlib-tx500mp", "Hamlib for the Lab599 TX-500MP", extra, "-m 2060 "},
		{"Dummy", "hamlib", "Hamlib", main, "-m 1 "},
	} {
		v := waitFor(t, s, want.radio, "ready")
		if dir := filepath.Join(s.CarriedDir(), want.component); !below(dir, v.Command[0]) {
			t.Errorf("%s runs %s, not from %s", want.radio, v.Command[0], dir)
		}
		if v.Hamlib != want.hamlib {
			t.Errorf("%s: hamlib %q, want %q", want.radio, v.Hamlib, want.hamlib)
		}
		if runs := want.standIn.Runs(t); len(runs) != 1 || !strings.Contains(runs[0]+" ", want.model) {
			t.Errorf("%s: runs of its Hamlib: %q", want.radio, runs)
		}
	}
	data, err := json.Marshal(view(t, s, "MP"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"hamlib":"Hamlib for the Lab599 TX-500MP"`) {
		t.Errorf("JSON = %s", data)
	}
}

func TestOneBrokenHamlibLeavesTheOther(t *testing.T) {
	for name, test := range map[string]struct {
		broken         string // the component whose rigctl fails
		stopped, ready []string
	}{
		"the extra one": {"hamlib-tx500mp", []string{"MP"}, []string{"Dummy", "QMX"}},
		"the main one":  {"hamlib", []string{"Dummy", "QMX"}, []string{"MP"}},
	} {
		t.Run(name, func(t *testing.T) {
			main, extra := standIns(t)
			if test.broken == "hamlib" {
				main.BreakRigctl(t, "it is broken")
			} else {
				extra.BreakRigctl(t, "it is broken")
			}
			o := testkit.Options(t, "", "")
			o.Carried = carrying(t, main, extra, 2060)
			saveStore(t, o, store.File{Radios: []store.Radio{
				radioOf(t, "MP", 2060), radioOf(t, "Dummy", 1), radioOf(t, "QMX", 2057),
			}})
			s := testkit.Start(t, o)

			var reason, broken string
			for _, h := range s.Hamlibs() {
				if h.Component == test.broken {
					reason, broken = h.Error, h.Name
				}
			}
			if !strings.Contains(reason, "it is broken") {
				t.Fatalf("Hamlibs() = %+v", s.Hamlibs())
			}
			for _, radio := range test.stopped {
				v := view(t, s, radio)
				if v.State != "stopped" || v.Detail != reason || v.Hamlib != broken {
					t.Errorf("%s: state %q, detail %q, hamlib %q", radio, v.State, v.Detail, v.Hamlib)
				}
			}
			for _, radio := range test.ready {
				waitFor(t, s, radio, "ready")
			}
			// The list has the part of the Hamlib that works.
			has := func(id int) bool {
				return slices.ContainsFunc(s.Models(true), func(m hamlib.Model) bool { return m.ID == id })
			}
			if main := test.broken == "hamlib"; has(1) == main || has(2060) != main {
				t.Errorf("Models() = %v", s.Models(true))
			}
		})
	}
}

// replaceFile puts another file at name, as an upgrade by hand would: nothing
// is written into a program that may be running.
func replaceFile(t *testing.T, name string) {
	t.Helper()
	other := name + ".other"
	if err := os.WriteFile(other, []byte("not what patcc carries"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, name); err != nil {
		t.Fatal(err)
	}
}

// pid is the process of a radio's rigctld, as the run file has it.
func pid(t *testing.T, o service.Options, radio string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(o.StateDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		Radio string
		PID   int
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Radio == radio {
			return e.PID
		}
	}
	t.Fatalf("no rigctld of %s in %s", radio, data)
	return 0
}

func TestChangedRigctldIsPutBack(t *testing.T) {
	main, extra := standIns(t)
	o := testkit.Options(t, "", "")
	o.Carried = carrying(t, main, extra, 2060)
	first, second := radioOf(t, "First", 1), radioOf(t, "Second", 1)
	first.On, second.On = false, false
	saveStore(t, o, store.File{Radios: []store.Radio{first, second}})
	s := testkit.Start(t, o)

	program := "rigctld"
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	rigctld := filepath.Join(s.CarriedDir(), "hamlib", program)
	carriedBytes, err := os.ReadFile(rigctld)
	if err != nil {
		t.Fatal(err)
	}
	switchOn := func(radio string, starts int) {
		t.Helper()
		replaceFile(t, rigctld)
		if err := s.SetOn(radio, true, false); err != nil {
			t.Fatal(err)
		}
		v := waitFor(t, s, radio, "ready")
		if v.Command[0] != rigctld {
			t.Errorf("%s runs %s", radio, v.Command[0])
		}
		if data, err := os.ReadFile(rigctld); err != nil || !bytes.Equal(data, carriedBytes) {
			t.Errorf("the carried rigctld is not there (%v)", err)
		}
		if runs := main.Runs(t); len(runs) != starts {
			t.Errorf("starts of the stand-in: %q", runs)
		}
		put := "put back hamlib/" + program + " in " + s.CarriedDir()
		got := lines(t, o, "put back ")
		if len(got) != starts || !strings.HasSuffix(got[starts-1], put) || !strings.Contains(got[starts-1], radio) {
			t.Errorf("put back lines %q, want %q for %s", got, put, radio)
		}
	}
	switchOn("First", 1)

	// On Windows the file of a running program cannot be replaced at all.
	if runtime.GOOS == "windows" {
		return
	}
	old := pid(t, o, "First")
	switchOn("Second", 2)
	if v := view(t, s, "First"); v.State != "ready" || pid(t, o, "First") != old {
		t.Errorf("the rigctld that ran is not left running: %q, %q", v.State, v.Detail)
	}
}

// A check that fails is a start that fails: the reason, the log and another try.
func TestFailedCheckIsAFailedStart(t *testing.T) {
	o := carryingOptions(t)
	r := radioOf(t, "Dummy", 1)
	r.On = false
	saveStore(t, o, store.File{Radios: []store.Radio{r}})
	s := testkit.Start(t, o)

	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	dir := filepath.Join(s.CarriedDir(), "hamlib")
	// rigctl is put back before the check comes to rigctld.
	if err := os.Remove(filepath.Join(dir, "rigctl"+exe)); err != nil {
		t.Fatal(err)
	}
	rigctld := filepath.Join(dir, "rigctld"+exe)
	if err := os.Remove(rigctld); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rigctld, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOn("Dummy", true, false); err != nil {
		t.Fatal(err)
	}
	v := waitFor(t, s, "Dummy", "stopped")
	if !strings.Contains(v.Detail, "rigctld could not be started: ") || !strings.Contains(v.Detail, rigctld) {
		t.Errorf("detail %q", v.Detail)
	}
	put := "put back hamlib/rigctl" + exe + " in " + s.CarriedDir()
	if got := lines(t, o, "put back "); len(got) != 1 || !strings.HasSuffix(got[0], put) {
		t.Errorf("put back lines %q, want %q", got, put)
	}
	if got := lines(t, o, "trying again in"); len(got) == 0 {
		t.Error("the failure is not logged")
	}
	// Each further try puts rigctl back too, so the second to do so comes after
	// the end of the first: that failed as before, and is not logged again.
	for tries := 2; tries <= 3; tries++ {
		if err := os.Remove(filepath.Join(dir, "rigctl"+exe)); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(10 * time.Second); len(lines(t, o, "put back ")) < tries; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no further try")
			}
		}
	}
	if got := lines(t, o, "trying again in"); len(got) != 1 {
		t.Errorf("a failure that repeats is logged each time: %q", got)
	}
	// The next try does it, once nothing is in the way.
	if err := os.RemoveAll(rigctld); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, "Dummy", "ready")
}

func TestModelTheHamlibLacks(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, h.Dir, "")
	saveStore(t, o, store.File{Radios: []store.Radio{radioOf(t, "MP", 2060)}})
	file := filepath.Join(o.ConfigDir, store.FileName)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	s := testkit.Start(t, o)

	const lacks = "the Hamlib in use has no model 2060"
	for range 3 {
		v := view(t, s, "MP")
		if v.State != "stopped" || v.Detail != lacks || v.Hamlib != "Hamlib 9.9.9 stub" || v.ModelName != "model 2060" {
			t.Errorf("state %q, detail %q, hamlib %q, model %q", v.State, v.Detail, v.Hamlib, v.ModelName)
		}
	}
	if got := lines(t, o, lacks); len(got) != 1 {
		t.Errorf("log after the start: %q", got)
	}
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}
	if got := lines(t, o, lacks); len(got) != 2 {
		t.Errorf("log after looking again: %q", got)
	}
	if err := s.Restart("MP", true); err == nil || err.Error() != lacks {
		t.Errorf("Restart() = %v", err)
	}
	in := service.RadioInput{Name: "Another", Model: 2060, Keying: "cat", Port: os.DevNull}
	if _, err := s.AddRadio(in); err == nil || err.Error() != "Hamlib has no radio model 2060" {
		t.Errorf("AddRadio() = %v", err)
	}
	if len(h.Runs(t)) != 0 {
		t.Errorf("rigctld was run: %q", h.Runs(t))
	}
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(after, before) {
		t.Errorf("the stored file changed: %s (%v)", after, err)
	}
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// waiting is a radio that waits on a carried Hamlib: it is switched on with a
// folder where its rigctld was, so that the check before each start fails.
func waiting(t *testing.T, s *service.Service, radio, component string) {
	t.Helper()
	rigctld := filepath.Join(s.CarriedDir(), component, exe("rigctld"))
	if err := os.Remove(rigctld); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rigctld, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOn(radio, true, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, radio, "stopped")
}

// nameFolder has the operator name a Hamlib folder and look for Hamlib again.
func nameFolder(t *testing.T, s *service.Service, dir string) {
	t.Helper()
	if err := s.UpdateSettings(store.Settings{HamlibDir: dir}); err != nil {
		t.Fatal(err)
	}
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}
}

// startedAgain is in the log only when a radio's rigctld really is to be started
// again after another look for Hamlib.
const startedAgain = "started again"

const onAnother = "rigctld is to be started again, as another Hamlib is in use"

// carryingOneOff is a service that carries the stand-ins, with one radio of
// this model that is switched off.
func carryingOneOff(t *testing.T, model int) (s *service.Service, o service.Options, main, extra testkit.Hamlib) {
	t.Helper()
	main, extra = standIns(t)
	o = testkit.Options(t, "", "")
	o.Carried = carrying(t, main, extra, 2060)
	r := radioOf(t, "Radio", model)
	r.On = false
	saveStore(t, o, store.File{Radios: []store.Radio{r}})
	return testkit.Start(t, o), o, main, extra
}

func TestRescanMovesAWaitingRadio(t *testing.T) {
	s, o, main, _ := carryingOneOff(t, 1)
	waiting(t, s, "Radio", "hamlib")
	folder := testkit.NewHamlib(t, testkit.RigOK)
	nameFolder(t, s, folder.Dir)

	v := waitFor(t, s, "Radio", "ready")
	if want := filepath.Join(folder.Dir, exe("rigctld")); v.Command[0] != want {
		t.Errorf("the radio runs %s, want %s", v.Command[0], want)
	}
	if runs := main.Runs(t); len(runs) != 0 {
		t.Errorf("the carried rigctld was started: %q", runs)
	}
	if got := lines(t, o, startedAgain); len(got) != 1 || !strings.Contains(got[0], "Radio") || !strings.HasSuffix(got[0], onAnother) {
		t.Errorf("log: %q", got)
	}
	if got := lines(t, o, "rigctld started on "); len(got) != 1 || !strings.HasSuffix(got[0], "(another Hamlib is in use)") {
		t.Errorf("log: %q", got)
	}
}

func TestRescanLeavesARunningRigctld(t *testing.T) {
	s, o, main, _ := carryingOneOff(t, 1)
	if err := s.SetOn("Radio", true, false); err != nil {
		t.Fatal(err)
	}
	before := waitFor(t, s, "Radio", "ready")
	old := pid(t, o, "Radio")
	folder := testkit.NewHamlib(t, testkit.RigOK)
	nameFolder(t, s, folder.Dir)

	v := view(t, s, "Radio")
	if v.State != "ready" || pid(t, o, "Radio") != old || v.Hamlib != "Hamlib" || !slices.Equal(v.Command, before.Command) {
		t.Errorf("the running rigctld: state %q, hamlib %q, command %q", v.State, v.Hamlib, v.Command)
	}
	if got := lines(t, o, startedAgain); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
	starts := len(main.Runs(t))

	p, err := os.FindProcess(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(folder.Dir, exe("rigctld"))
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		v = view(t, s, "Radio")
		if v.State == "ready" && v.Command[0] == want {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("state %q, detail %q, command %q", v.State, v.Detail, v.Command)
		}
	}
	if v.Hamlib != "Hamlib 9.9.9 stub" {
		t.Errorf("hamlib %q", v.Hamlib)
	}
	if runs := main.Runs(t); len(runs) != starts {
		t.Errorf("the carried rigctld was started again: %q", runs)
	}
	if got := lines(t, o, startedAgain); len(got) != 1 || !strings.HasSuffix(got[0], onAnother) {
		t.Errorf("log: %q", got)
	}
}

// While Hamlib is looked for again a rigctld exits whose Hamlib was not in use,
// and the look finds that Hamlib: it is not another one.
func TestRescanFindsTheHamlibOfARadioAgain(t *testing.T) {
	first, second := testkit.NewHamlib(t, testkit.RigOK), testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, first.Dir, "")
	env := o.Env
	var folder atomic.Pointer[func() string]
	o.Env = func(name string) string {
		if f := folder.Load(); f != nil && name == "PATCC_HAMLIB_DIR" {
			return (*f)()
		}
		return env(name)
	}
	saveStore(t, o, store.File{Radios: []store.Radio{radioOf(t, "Radio", 1)}})
	s := testkit.Start(t, o)
	waitFor(t, s, "Radio", "ready")
	toSecond := func() string { return second.Dir }
	folder.Store(&toSecond)
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}

	looking, goOn := make(chan struct{}), make(chan struct{})
	var once sync.Once
	backToFirst := func() string {
		once.Do(func() { close(looking) })
		<-goOn
		return first.Dir
	}
	folder.Store(&backToFirst)
	found := make(chan error, 1)
	go func() { found <- s.RescanHamlib() }()
	<-looking
	// Released before the service is closed, whatever fails until then.
	release := sync.OnceFunc(func() { close(goOn) })
	t.Cleanup(release)
	p, err := os.FindProcess(pid(t, o, "Radio"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, "Radio", "starting")
	release()
	if err := <-found; err != nil {
		t.Fatal(err)
	}

	if v := waitFor(t, s, "Radio", "ready"); !below(first.Dir, v.Command[0]) {
		t.Errorf("the radio runs %s, not from %s", v.Command[0], first.Dir)
	}
	const again = "rigctld is to be started again, as its Hamlib is in use again"
	if got := lines(t, o, startedAgain); len(got) != 1 || !strings.HasSuffix(got[0], again) {
		t.Errorf("log: %q", got)
	}
	if runs := second.Runs(t); len(runs) != 0 {
		t.Errorf("the other rigctld was started: %q", runs)
	}
}

// Without a carried Hamlib a look that fails leaves a waiting radio with the
// reason, and the next one that finds Hamlib starts it.
func TestFailedRescanStopsAWaitingRadio(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, "", "")
	o.LookPath = func(name string) (string, error) { return filepath.Join(h.Dir, name), nil }
	r := radioOf(t, "Radio", 1)
	r.Port = filepath.Join(t.TempDir(), "port")
	saveStore(t, o, store.File{Radios: []store.Radio{r}})
	s := testkit.Start(t, o)
	waitFor(t, s, "Radio", "unplugged")

	h.BreakRigctl(t, "it is broken")
	err := s.RescanHamlib()
	if err == nil || !strings.Contains(err.Error(), "it is broken") {
		t.Fatalf("RescanHamlib() = %v", err)
	}
	if v := view(t, s, "Radio"); v.State != "stopped" || v.Detail != err.Error() {
		t.Errorf("state %q, detail %q, want %q", v.State, v.Detail, err)
	}
	if got := lines(t, o, startedAgain); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
	if err := os.WriteFile(r.Port, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if runs := h.Runs(t); len(runs) != 0 {
		t.Errorf("rigctld was run: %q", runs)
	}

	h.BreakRigctl(t, "")
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, "Radio", "ready")
	if runs := h.Runs(t); len(runs) != 1 {
		t.Errorf("runs: %q", runs)
	}
}

func TestRescanStopsARadioTheFolderLacks(t *testing.T) {
	s, o, _, extra := carryingOneOff(t, 2060)
	waiting(t, s, "Radio", "hamlib-tx500mp")
	folder := testkit.NewHamlib(t, testkit.RigOK)
	nameFolder(t, s, folder.Dir)

	const lacks = "the Hamlib in use has no model 2060"
	if v := view(t, s, "Radio"); v.State != "stopped" || v.Detail != lacks {
		t.Errorf("state %q, detail %q", v.State, v.Detail)
	}
	tries := len(lines(t, o, "trying again in"))
	time.Sleep(time.Second) // longer than the longest pause between tries
	if got := len(lines(t, o, "trying again in")); got != tries {
		t.Errorf("tries went on: %d, then %d", tries, got)
	}
	if runs := append(folder.Runs(t), extra.Runs(t)...); len(runs) != 0 {
		t.Errorf("rigctld was run: %q", runs)
	}
	if got := lines(t, o, "rigctld not started: "+lacks); len(got) != 1 {
		t.Errorf("log: %q", got)
	}
	if got := lines(t, o, startedAgain); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
}
