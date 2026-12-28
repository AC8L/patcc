package service_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
)

// storedFile is the stored file as it is on the disk.
func storedFile(t *testing.T, o service.Options) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(o.ConfigDir, store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// storedName is the model's name that the stored file has for a radio.
func storedName(t *testing.T, o service.Options, radio string) string {
	t.Helper()
	f, err := store.Load(o.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range f.Radios {
		if r.Name == radio {
			return r.ModelIs
		}
	}
	t.Fatalf("no radio %q in the stored file", radio)
	return ""
}

func TestModelNameIsStored(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, h.Dir, "")
	s := testkit.Start(t, o)

	v, err := s.AddRadio(service.RadioInput{Name: "Radio", Model: 1, Keying: "cat"})
	if err != nil {
		t.Fatal(err)
	}
	if v.ModelIs != "Hamlib Dummy" || storedName(t, o, "Radio") != "Hamlib Dummy" {
		t.Errorf("after add: %q, stored %q", v.ModelIs, storedName(t, o, "Radio"))
	}
	if err := s.SetOn("Radio", false, true); err != nil {
		t.Fatal(err)
	}
	in := service.RadioInput{Name: "Radio", Model: 2057, Keying: "cat", Port: os.DevNull}
	if _, err := s.EditRadio("Radio", in, true); err != nil {
		t.Fatal(err)
	}
	if got := storedName(t, o, "Radio"); got != "QRPLabs QMX" {
		t.Errorf("after edit: %q", got)
	}
	// Another model is another name, and nothing that needs saying.
	for _, said := range []string{" is now ", " recorded as "} {
		if got := lines(t, o, said); len(got) != 0 {
			t.Errorf("log: %q", got)
		}
	}
}

// An edit stores the name of a radio that has none, and says so also when it
// changes nothing else.
func TestEditRecordsAMissingName(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, h.Dir, "")
	off := radioOf(t, "Off", 1)
	off.On = false
	saveStore(t, o, store.File{Radios: []store.Radio{off}})
	s := testkit.Start(t, o)

	in := service.RadioInput{Name: "Off", Model: 1, Keying: "cat"}
	for range 2 {
		if _, err := s.EditRadio("Off", in, true); err != nil {
			t.Fatal(err)
		}
		if got := storedName(t, o, "Off"); got != "Hamlib Dummy" {
			t.Errorf("model_is %q", got)
		}
		const line = `model 1 recorded as "Hamlib Dummy", as the Hamlib in use lists it`
		if got := lines(t, o, line); len(got) != 1 || !strings.Contains(got[0], "Off") {
			t.Errorf("log: %q", got)
		}
	}
	if got := lines(t, o, "edited"); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
}

func TestOlderRadioGetsItsNameOnce(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	older, off := dummyRadio(t), radioOf(t, "Off", 1)
	off.On = false
	older.InPat, older.PatSeen = true, "127.0.0.1:"+strconv.Itoa(older.TCPPort)
	pat, addr := testkit.NewPat(t, `{"hamlib_rigs":{"Dummy":{"network":"tcp","address":"`+older.PatSeen+`"}}}`)
	o := testkit.Options(t, h.Dir, addr)
	saveStore(t, o, store.File{Radios: []store.Radio{older, off}})
	before := storedFile(t, o)
	if bytes.Contains(before, []byte("model_is")) {
		t.Fatalf("stored file %s", before)
	}

	const line = `model 1 recorded as "Hamlib Dummy", as the Hamlib in use lists it`
	s := testkit.Start(t, o)
	ready(t, s)
	for end := time.Now().Add(10 * time.Second); view(t, s, "Dummy").Pat != "in_pat"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("pat %q", view(t, s, "Dummy").Pat)
		}
	}
	after := storedFile(t, o)
	// The name is all that is new in the file.
	if got := strings.Replace(string(after), "\n      \"model_is\": \"Hamlib Dummy\",", "", 1); got != string(before) {
		t.Errorf("stored file %s, was %s", after, before)
	}
	f, err := store.Load(o.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	want := older
	want.ModelIs = "Hamlib Dummy"
	if !reflect.DeepEqual(f.Radios, []store.Radio{want, off}) {
		t.Errorf("radios %+v", f.Radios)
	}
	if got := lines(t, o, line); len(got) != 1 || !strings.Contains(got[0], "Dummy") {
		t.Errorf("log: %q", got)
	}
	s.Close()

	s = testkit.Start(t, o)
	ready(t, s)
	if got := lines(t, o, line); len(got) != 1 {
		t.Errorf("log after a second start: %q", got)
	}
	if got := storedFile(t, o); !bytes.Equal(got, after) {
		t.Errorf("stored file %s", got)
	}
	// It is not the operator's change, so Pat hears nothing of it.
	if pat.Puts() != 0 || pat.Reloads() != 0 {
		t.Errorf("Pat got %d configs and %d reloads", pat.Puts(), pat.Reloads())
	}
}

func TestRenumberedModelIsNotStarted(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, h.Dir, "")
	r := dummyRadio(t)
	r.ModelIs = "Acme Old Rig"
	saveStore(t, o, store.File{Radios: []store.Radio{r}})
	before := storedFile(t, o)
	s := testkit.Start(t, o)

	const detail = `model 1 was "Acme Old Rig" when this radio was set up and is "Hamlib Dummy" ` +
		`in the Hamlib in use; edit the radio to choose its model`
	for range 3 {
		if v := view(t, s, "Dummy"); v.State != "stopped" || v.Detail != detail || v.ModelIs != "Acme Old Rig" {
			t.Errorf("state %q, detail %q, model_is %q", v.State, v.Detail, v.ModelIs)
		}
	}
	const notStarted = "rigctld not started: " + detail
	if got := lines(t, o, notStarted); len(got) != 1 || !strings.Contains(got[0], "Dummy") {
		t.Errorf("log after the start: %q", got)
	}
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}
	if got := lines(t, o, notStarted); len(got) != 2 {
		t.Errorf("log after looking again: %q", got)
	}
	if err := s.Restart("Dummy", true); err == nil || err.Error() != detail {
		t.Errorf("Restart() = %v", err)
	}
	if _, err := s.Move("Dummy", 0, true); err == nil || err.Error() != detail {
		t.Errorf("Move() = %v", err)
	}
	if runs := h.Runs(t); len(runs) != 0 {
		t.Errorf("rigctld was run: %q", runs)
	}
	if got := storedFile(t, o); !bytes.Equal(got, before) {
		t.Errorf("the stored file changed: %s", got)
	}

	// Nothing but the name is new in this edit.
	in := service.RadioInput{Name: "Dummy", Model: 1, Keying: "cat"}
	if _, err := s.EditRadio("Dummy", in, true); err != nil {
		t.Fatal(err)
	}
	ready(t, s)
	if got := storedName(t, o, "Dummy"); got != "Hamlib Dummy" {
		t.Errorf("model_is %q", got)
	}
	const chosen = `model 1 is now "Hamlib Dummy"; it was "Acme Old Rig" when this radio was set up`
	if got := lines(t, o, chosen); len(got) != 1 || !strings.Contains(got[0], "Dummy") {
		t.Errorf("log: %q", got)
	}
}

// A list read anew that names the number otherwise leaves a running rigctld
// alone, and starts none after it.
func TestRenumberedModelRunsUntilItExits(t *testing.T) {
	testkit.MoreModels(t, modelLine(3001, "First Rig"))
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, h.Dir, "")
	saveStore(t, o, store.File{Radios: []store.Radio{radioOf(t, "Radio", 3001)}})
	s := testkit.Start(t, o)
	waitFor(t, s, "Radio", "ready")
	old := pid(t, o, "Radio")

	testkit.MoreModels(t, modelLine(3001, "Second Rig"))
	if err := s.RescanHamlib(); err != nil {
		t.Fatal(err)
	}
	if v := view(t, s, "Radio"); v.State != "ready" || pid(t, o, "Radio") != old {
		t.Errorf("the running rigctld: state %q, detail %q", v.State, v.Detail)
	}
	p, err := os.FindProcess(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	const detail = `model 3001 was "Acme First Rig" when this radio was set up and is "Acme Second Rig" ` +
		`in the Hamlib in use; edit the radio to choose its model`
	// Not for the state: the radio is stopped for a moment before it has a reason.
	notStarted := func() []string { return lines(t, o, "rigctld not started: "+detail) }
	for end := time.Now().Add(10 * time.Second); len(notStarted()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			v := view(t, s, "Radio")
			t.Fatalf("not in the log; state %q, detail %q", v.State, v.Detail)
		}
	}
	if v := view(t, s, "Radio"); v.State != "stopped" || v.Detail != detail {
		t.Errorf("state %q, detail %q", v.State, v.Detail)
	}
	if got := notStarted(); len(got) != 1 {
		t.Errorf("log: %q", got)
	}
	if got := lines(t, o, startedAgain); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
	if runs := h.Runs(t); len(runs) != 1 {
		t.Errorf("runs: %q", runs)
	}
}

func TestNameIsNotRecordedWithoutAList(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	h.BreakRigctl(t, "it is broken")
	o := testkit.Options(t, h.Dir, "")
	saveStore(t, o, store.File{Radios: []store.Radio{dummyRadio(t)}})
	before := storedFile(t, o)
	s := testkit.Start(t, o)

	if v := view(t, s, "Dummy"); v.State != "stopped" || v.ModelIs != "" || !strings.Contains(v.Detail, "it is broken") {
		t.Errorf("state %q, detail %q, model_is %q", v.State, v.Detail, v.ModelIs)
	}
	if got := storedFile(t, o); !bytes.Equal(got, before) {
		t.Errorf("the stored file changed: %s", got)
	}
	if got := lines(t, o, "recorded"); len(got) != 0 {
		t.Errorf("log: %q", got)
	}

	h.BreakRigctl(t, "")
	for range 2 {
		if err := s.RescanHamlib(); err != nil {
			t.Fatal(err)
		}
		ready(t, s)
	}
	if got := storedName(t, o, "Dummy"); got != "Hamlib Dummy" {
		t.Errorf("model_is %q", got)
	}
	if got := lines(t, o, `model 1 recorded as "Hamlib Dummy"`); len(got) != 1 {
		t.Errorf("log: %q", got)
	}
}

// A name that cannot be written is not kept either, and the radio runs.
func TestNameNotRecordedWhenTheFileCannotBeWritten(t *testing.T) {
	h := testkit.NewHamlib(t, testkit.RigOK)
	o := testkit.Options(t, h.Dir, "")
	saveStore(t, o, store.File{Radios: []store.Radio{dummyRadio(t)}})
	s, err := service.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	// A folder with something in it cannot be replaced by a file.
	file := filepath.Join(o.ConfigDir, store.FileName)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(file, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.Start(context.Background())

	if v := ready(t, s); v.ModelIs != "" {
		t.Errorf("model_is %q", v.ModelIs)
	}
	if got := lines(t, o, "model 1 could not be recorded: "); len(got) != 1 || !strings.Contains(got[0], "Dummy") {
		t.Errorf("log: %q", got)
	}
	if got := lines(t, o, "recorded as"); len(got) != 0 {
		t.Errorf("log: %q", got)
	}
}
