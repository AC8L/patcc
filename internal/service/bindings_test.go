package service_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
	"github.com/AC8L/patcc/internal/xara"
)

// The devices of the stand-in xara's sample of a Mac's list.
const (
	qmxIn      = "AppleUSBAudioEngine:QRP Labs:QMX Transceiver:2110000:3"
	qmxInName  = "QMX Transceiver"
	usbOut     = "AppleUSBAudioEngine:C-Media Electronics Inc.:USB PnP Sound Device:2112000:2,1"
	usbOutName = "USB PnP Sound Device"
	cableIn    = "com.vbaudio.vbcable:B6E6D02E-CD32-4C95-B60B-2FC2621CA4E0"
	speakers   = "BuiltInSpeakerDevice"
)

func text(s string) *string { return &s }

// bindService starts a service with a stand-in xara named by the setting and
// two radios: "Dummy", and "QMX" of Hamlib's model 2057.
func bindService(t *testing.T) (*service.Service, service.Options) {
	t.Helper()
	o := testkit.Options(t, testkit.NewHamlib(t, testkit.RigOK).Dir, "")
	saveStore(t, o, store.File{Settings: store.Settings{XaraBin: testkit.NewXara(t, testkit.XaraOptions{}).Path}})
	s := testkit.Start(t, o)
	port := filepath.Join(t.TempDir(), "radio")
	if err := os.WriteFile(port, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, in := range []service.RadioInput{
		{Name: "Dummy", Model: 1, Keying: "cat"},
		{Name: "QMX", Model: 2057, Port: port, Keying: "cat"},
	} {
		if _, err := s.AddRadio(in); err != nil {
			t.Fatal(err)
		}
	}
	return s, o
}

// The form of a binding names a radio's drive before the radio has one.
func TestRadioViewNamesItsDrive(t *testing.T) {
	s, _ := bindService(t)
	want := map[string]struct {
		start string
		most  int
	}{"Dummy": {"", 0}, "QMX": {"4", 12}}
	for _, v := range s.Radios() {
		if w := want[v.Name]; v.DriveStart != w.start || v.DriveMost != w.most {
			t.Errorf("%s: drive starts at %q and may be %d, want %q and %d", v.Name, v.DriveStart, v.DriveMost, w.start, w.most)
		}
		delete(want, v.Name)
	}
	if len(want) > 0 {
		t.Errorf("no view of %v", want)
	}
}

// newBinding is what binds XARA to a radio with devices of the sample list.
func newBinding(radio, mode string) service.BindingInput {
	return service.BindingInput{Modem: "xara", Mode: mode, Radio: radio, Capture: text(qmxIn), Playback: text(usbOut)}
}

func bind(t *testing.T, s *service.Service, in service.BindingInput) {
	t.Helper()
	if err := s.Bind(in); err != nil {
		t.Fatal(err)
	}
}

func bindings(t *testing.T, o service.Options) []store.Binding {
	t.Helper()
	f, err := store.Load(o.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	return f.Bindings
}

// refused checks that err is a refusal of this code that says each of words.
func refused(t *testing.T, err error, code string, words ...string) {
	t.Helper()
	var e *service.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Errorf("error %v, want a refusal %q", err, code)
		return
	}
	for _, w := range words {
		if !strings.Contains(e.Msg, w) {
			t.Errorf("%q does not say %q", e.Msg, w)
		}
	}
}

func TestBindAdds(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))

	want := store.Binding{Modem: "xara", Mode: "varahf", Radio: "Dummy",
		Capture: qmxIn, CaptureName: qmxInName, Playback: usbOut, PlaybackName: usbOutName}
	if got := bindings(t, o); !slices.Equal(got, []store.Binding{want}) {
		t.Errorf("stored %+v, want %+v", got, want)
	}
	if n := len(lines(t, o, "XARA bound for VARA HF by the operator")); n != 1 {
		t.Errorf("%d lines in the log", n)
	}
}

func TestBindChangesOnlyWhatIsGiven(t *testing.T) {
	s, o := bindService(t)
	in := newBinding("Dummy", "varafm")
	in.Drive, in.Extra = text("-10"), text(" --verbose ")
	bind(t, s, in)
	before := bindings(t, o)[0]
	if before.FMWidth != "wide" || before.Extra != "--verbose" || before.Registered {
		t.Fatalf("stored %+v", before)
	}

	registered := true
	bind(t, s, service.BindingInput{Modem: "xara", Mode: "varafm", Radio: "Dummy", Registered: &registered})
	want := before
	want.Registered = true
	if got := bindings(t, o); !slices.Equal(got, []store.Binding{want}) {
		t.Errorf("stored %+v, want %+v", got, want)
	}

	bind(t, s, service.BindingInput{Modem: "xara", Mode: "varafm", Radio: "Dummy",
		Capture: text(cableIn), FMWidth: text("narrow"), Drive: text(""), Extra: text("")})
	want.Capture, want.CaptureName = cableIn, "VB-Cable, virtual"
	want.FMWidth, want.Drive, want.Extra = "narrow", "", ""
	if got := bindings(t, o); !slices.Equal(got, []store.Binding{want}) {
		t.Errorf("stored %+v, want %+v", got, want)
	}
	if n := len(lines(t, o, "binding of XARA for VARA FM changed by the operator")); n != 2 {
		t.Errorf("%d lines about changes", n)
	}
	// The same again is no change.
	bind(t, s, service.BindingInput{Modem: "xara", Mode: "varafm", Radio: "Dummy", FMWidth: text("narrow")})
	if n := len(lines(t, o, "binding of XARA for VARA FM changed by the operator")); n != 2 {
		t.Errorf("%d lines about changes after no change", n)
	}
}

func TestBindRefusals(t *testing.T) {
	s, o := bindService(t)
	for name, c := range map[string]struct {
		change func(*service.BindingInput)
		code   string
		word   string
	}{
		"modem":       {func(in *service.BindingInput) { in.Modem = "ardop" }, "invalid", "ardop"},
		"mode":        {func(in *service.BindingInput) { in.Mode = "pactor" }, "invalid", "pactor"},
		"radio":       {func(in *service.BindingInput) { in.Radio = "other" }, "not_found", "other"},
		"no capture":  {func(in *service.BindingInput) { in.Capture = nil }, "invalid", "receive"},
		"no playback": {func(in *service.BindingInput) { in.Playback = text("") }, "invalid", "transmit"},
		"width":       {func(in *service.BindingInput) { in.Mode, in.FMWidth = "varafm", text("medium") }, "invalid", "medium"},
		"HF width":    {func(in *service.BindingInput) { in.FMWidth = text("wide") }, "invalid", "VARA FM"},
		"drive":       {func(in *service.BindingInput) { in.Drive = text("loud") }, "invalid", "loud"},
		"extra":       {func(in *service.BindingInput) { in.Extra = text("--port=1") }, "invalid", "--port"},
	} {
		t.Run(name, func(t *testing.T) {
			in := newBinding("Dummy", "varahf")
			c.change(&in)
			refused(t, s.Bind(in), c.code, c.word)
		})
	}
	if got := bindings(t, o); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
}

func TestBindRefusesUnknownDevice(t *testing.T) {
	s, o := bindService(t)
	in := newBinding("Dummy", "varahf")
	in.Capture = text("no such device")
	refused(t, s.Bind(in), "invalid", "no such device", "patcc audio")
	// A device to transmit to is none to receive from.
	in.Capture = text(speakers)
	refused(t, s.Bind(in), "invalid", speakers, "patcc audio")
	in = newBinding("Dummy", "varahf")
	in.Playback = text(qmxIn)
	refused(t, s.Bind(in), "invalid", "patcc audio")
	if got := bindings(t, o); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
}

// A binding whose device is gone can still be changed in its other values.
func TestEditKeepsGoneDevice(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	before := bindings(t, o)[0]

	other := testkit.NewXara(t, testkit.XaraOptions{Devices: "coreaudio capture:\n  other  (Other)\ncoreaudio playback:\n"})
	settings := s.Settings()
	settings.XaraBin = other.Path
	if err := s.UpdateSettings(settings); err != nil {
		t.Fatal(err)
	}
	devices, err := s.AudioDevices()
	if err != nil || len(devices.Capture) != 1 || len(devices.Playback) != 0 {
		t.Fatalf("devices %+v, %v", devices, err)
	}

	bind(t, s, service.BindingInput{Modem: "xara", Mode: "varahf", Radio: "Dummy", Drive: text("-7")})
	want := before
	want.Drive = "-7"
	if got := bindings(t, o); !slices.Equal(got, []store.Binding{want}) {
		t.Errorf("stored %+v, want %+v", got, want)
	}
	// Given anew, a device has to be there.
	err = s.Bind(service.BindingInput{Modem: "xara", Mode: "varahf", Radio: "Dummy", Capture: text(cableIn)})
	refused(t, err, "invalid", "patcc audio")
}

// A page or command may send back the devices as they are, also one that has
// been unplugged since.
func TestBindSameGoneDeviceIsKept(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	before := bindings(t, o)[0]

	other := testkit.NewXara(t, testkit.XaraOptions{Devices: "coreaudio capture:\n  other  (Other)\ncoreaudio playback:\n"})
	settings := s.Settings()
	settings.XaraBin = other.Path
	if err := s.UpdateSettings(settings); err != nil {
		t.Fatal(err)
	}

	in := newBinding("Dummy", "varahf")
	in.Drive = text("-7")
	bind(t, s, in)
	want := before
	want.Drive = "-7"
	if got := bindings(t, o); !slices.Equal(got, []store.Binding{want}) {
		t.Errorf("stored %+v, want %+v", got, want)
	}
	// Another device than the stored one has to be there, also one that was
	// stored for the other direction.
	in.Capture = text(usbOut)
	refused(t, s.Bind(in), "invalid", "patcc audio")
	// A binding that is new has no device stored.
	refused(t, s.Bind(newBinding("Dummy", "varafm")), "invalid", "patcc audio")
}

func TestBindStartsQMXAtFour(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("QMX", "varahf"))
	if got := bindings(t, o)[0].Drive; got != "4" {
		t.Errorf("drive %q", got)
	}
	// What the operator gives goes before it, also XARA's own.
	in := newBinding("QMX", "varafm")
	in.Drive = text("")
	bind(t, s, in)
	if got := bindings(t, o)[1].Drive; got != "" {
		t.Errorf("drive %q", got)
	}
	refused(t, s.Bind(service.BindingInput{Modem: "xara", Mode: "varahf", Radio: "QMX", Drive: text("13")}),
		"invalid", "at most 12")
}

// A starting drive that nobody gave must not make a binding fail.
func TestBindStartsBlankWithoutDriveMax(t *testing.T) {
	s, o := bindService(t)
	settings := s.Settings()
	settings.XaraBin = testkit.NewXara(t, testkit.XaraOptions{NoDriveMax: true}).Path
	if err := s.UpdateSettings(settings); err != nil {
		t.Fatal(err)
	}
	bind(t, s, newBinding("QMX", "varahf"))
	if got := bindings(t, o)[0].Drive; got != "" {
		t.Errorf("drive %q", got)
	}
	in := newBinding("QMX", "varafm")
	in.Drive = text("4")
	refused(t, s.Bind(in), "invalid", "--drive-max-db")
	if n := len(bindings(t, o)); n != 1 {
		t.Errorf("%d bindings", n)
	}
}

func TestBindRefusesDriveAboveMost(t *testing.T) {
	s, o := bindService(t)
	in := newBinding("Dummy", "varahf")
	in.Drive = text("1")
	refused(t, s.Bind(in), "invalid", "above 0 dB")
	if got := bindings(t, o); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
}

func TestBindRefusesDefaultVFO(t *testing.T) {
	s, o := bindService(t)
	in := service.RadioInput{Name: "Dummy", Model: 1, Keying: "cat", VFO: "A"}
	if _, err := s.EditRadio("Dummy", in, true); err != nil {
		t.Fatal(err)
	}
	refused(t, s.Bind(newBinding("Dummy", "varahf")), "invalid", "Default VFO")
	if got := bindings(t, o); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
}

func TestEditRadioRefusesVFOWhenBound(t *testing.T) {
	s, _ := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	in := service.RadioInput{Name: "Dummy", Model: 1, Keying: "cat", VFO: "b"}
	_, err := s.EditRadio("Dummy", in, true)
	refused(t, err, "invalid", "Default VFO", "XARA for VARA HF")
	if v := view(t, s, "Dummy"); v.VFO != "" {
		t.Errorf("VFO %q", v.VFO)
	}
}

func TestRenameRadioKeepsBindings(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	bind(t, s, newBinding("QMX", "varahf"))
	in := service.RadioInput{Name: "Renamed", Model: 1, Keying: "cat"}
	if _, err := s.EditRadio("Dummy", in, true); err != nil {
		t.Fatal(err)
	}
	var radios []string
	for _, b := range bindings(t, o) {
		radios = append(radios, b.Radio)
	}
	if !slices.Equal(radios, []string{"Renamed", "QMX"}) {
		t.Errorf("bound %v", radios)
	}
}

// If the stored file cannot be written, the bindings stay as they were.
func TestSaveFailureKeepsBindings(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	if err := os.RemoveAll(o.ConfigDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.ConfigDir, nil, 0o600); err != nil { // a file where the folder should be
		t.Fatal(err)
	}
	in := service.RadioInput{Name: "Renamed", Model: 1, Keying: "cat"}
	if _, err := s.EditRadio("Dummy", in, true); err == nil {
		t.Error("no error from the rename")
	}
	refused(t, s.Unbind("xara", "varahf", "Dummy", false), "needs_confirm")
}

func TestRemoveRadioRemovesBindings(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	bind(t, s, newBinding("Dummy", "varafm"))
	bind(t, s, newBinding("QMX", "varahf"))

	refused(t, s.RemoveRadio("Dummy", false), "needs_confirm", "XARA for VARA HF", "XARA for VARA FM")
	if n := len(bindings(t, o)); n != 3 {
		t.Fatalf("%d bindings after a question", n)
	}
	if err := s.RemoveRadio("Dummy", true); err != nil {
		t.Fatal(err)
	}
	if got := bindings(t, o); len(got) != 1 || got[0].Radio != "QMX" {
		t.Errorf("stored %+v", got)
	}
}

func TestBothModesOnOneRadio(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	bind(t, s, newBinding("Dummy", "varafm"))
	got := bindings(t, o)
	if len(got) != 2 || got[0].Mode != "varahf" || got[0].FMWidth != "" || got[1].Mode != "varafm" || got[1].FMWidth != "wide" {
		t.Errorf("stored %+v", got)
	}
}

func TestUnbind(t *testing.T) {
	s, o := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	bind(t, s, newBinding("Dummy", "varafm"))

	refused(t, s.Unbind("xara", "varahf", "QMX", true), "not_found", "QMX", "VARA HF")
	refused(t, s.Unbind("xara", "varahf", "Dummy", false), "needs_confirm", "XARA for VARA HF", "Dummy")
	if n := len(bindings(t, o)); n != 2 {
		t.Fatalf("%d bindings after a question", n)
	}
	if err := s.Unbind("xara", "varahf", "Dummy", true); err != nil {
		t.Fatal(err)
	}
	if got := bindings(t, o); len(got) != 1 || got[0].Mode != "varafm" {
		t.Errorf("stored %+v", got)
	}
	if n := len(lines(t, o, "binding of XARA for VARA HF removed by the operator")); n != 1 {
		t.Errorf("%d lines in the log", n)
	}
}

// atLine calls do once, while the log writes the first line that holds text.
type atLine struct {
	text string
	do   func()
}

func (w *atLine) Write(line []byte) (int, error) {
	if w.do != nil && strings.Contains(string(line), w.text) {
		do := w.do
		w.do = nil
		do()
	}
	return len(line), nil
}

// Pat may connect after patcc has looked whether the modem runs.
func TestBindStopsAModemStartedMeanwhile(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	var pat *fakepat.VaraClient // nil if the connect was closed before it was served
	dialed := make(chan struct{})
	st.o.LogOut = &atLine{"changed by the operator", func() {
		go func() {
			defer close(dialed)
			for err := error(syscall.ECONNREFUSED); errors.Is(err, syscall.ECONNREFUSED); { // until patcc listens
				pat, err = fakepat.DialVara(st.hf, "varahf", "N0CALL", patience)
			}
		}()
		st.until("starting", func() bool { return st.view("varahf", "Test").State == "starting" })
	}}
	st.start()
	in := newBinding("Test", "varahf")
	in.Drive = text("-7")
	bind(t, st.s, in)
	if <-dialed; pat != nil {
		defer pat.Close()
		closed(t, pat)
	}
	st.untilState("varahf", "Test", "idle")
	st.dial("varahf")
	runs := st.xara.Runs(t)
	if got := option(runs[len(runs)-1], "--drive-db"); got != "-7" {
		t.Errorf("the next one has drive %q", got)
	}
}

func TestAudioDevices(t *testing.T) {
	s, _ := bindService(t)
	got, err := s.AudioDevices()
	if err != nil {
		t.Fatal(err)
	}
	want := []xara.Device{{ID: qmxIn, Name: qmxInName}, {ID: cableIn, Name: "VB-Cable, virtual"}}
	if !slices.Equal(got.Capture, want) || len(got.Playback) != 2 || got.Playback[0] != (xara.Device{ID: usbOut, Name: usbOutName}) {
		t.Errorf("devices %+v", got)
	}
}

// saveBound stores these settings with a radio that has a binding, so that patcc
// asks the program xara about itself. The address of the binding's mode cannot be
// used, so there is no listener, which would ask as well.
func saveBound(t *testing.T, o *service.Options, settings store.Settings) {
	t.Helper()
	env := o.Env
	o.Env = func(name string) string {
		if name == "PATCC_XARA_HF_ADDR" {
			return "127.0.0.1:65535"
		}
		return env(name)
	}
	r := dummyRadio(t)
	r.On = false
	b := store.Binding{Modem: "xara", Mode: "varahf", Radio: r.Name, Capture: qmxIn, Playback: usbOut}
	saveStore(t, *o, store.File{Settings: settings, Radios: []store.Radio{r}, Bindings: []store.Binding{b}})
}

// A xara that says nothing leaves no loose end in the reason.
func TestAudioDevicesFailSilently(t *testing.T) {
	s, _, _ := scripted(t, goodXara+"\n[ $1 != --list-devices ] || exit 3", nil)
	_, err := s.AudioDevices()
	refused(t, err, "invalid")
	if want := "xara could not list the sound devices: exit status 3"; err == nil || err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
}

// settled is what Xara says once the program has told of itself, or failed to.
func settled(t *testing.T, s *service.Service) (v service.XaraView) {
	t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		if v = s.Xara(); !v.Asking {
			return v
		}
		if time.Now().After(end) {
			t.Fatalf("still asking: %+v", v)
		}
	}
}

// scripted starts a service whose setting names a shell script with this body as
// xara. runs counts how often the script was asked for its version. write gives
// the script another body.
func scripted(t *testing.T, body string, change func(*service.Options)) (s *service.Service, runs func() int, write func(string)) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the program here is a shell script")
	}
	path := filepath.Join(t.TempDir(), "xara")
	write = func(body string) {
		t.Helper()
		script := "#!/bin/sh\necho \"$1\" >> \"$0.args\"\n" + body + "\n"
		if err := os.WriteFile(path+".new", []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	write(body)
	o := testkit.Options(t, testkit.NewHamlib(t, testkit.RigOK).Dir, "")
	if change != nil {
		change(&o)
	}
	saveBound(t, &o, store.Settings{XaraBin: path})
	runs = func() int {
		data, _ := os.ReadFile(path + ".args")
		return strings.Count(string(data), "--version\n")
	}
	return testkit.Start(t, o), runs, write
}

const (
	goodXara   = `case $1 in --version) echo 'xara 1.3.0';; --help) echo '--drive-max-db';; esac`
	brokenXara = `echo broken >&2; exit 1`
)

func TestXaraViewDoesNotWait(t *testing.T) {
	const delay = 3 * time.Second
	s, runs, _ := scripted(t, "if [ $1 = --version ]; then sleep 3; fi\n"+goodXara, nil)
	began := time.Now()
	for range 3 {
		v := s.Xara()
		if !v.Asking || v.Available || v.Error != "" || v.Path != s.Settings().XaraBin {
			t.Fatalf("view %+v", v)
		}
	}
	if took := time.Since(began); took > delay/2 {
		t.Fatalf("the view took %v", took)
	}
	v := settled(t, s)
	if v.Version != "1.3.0" || !v.DriveMax {
		t.Errorf("view %+v", v)
	}
	available(t, v)
	if n := runs(); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

func TestXaraViewRemembersFailure(t *testing.T) {
	s, runs, write := scripted(t, brokenXara, nil)
	v := settled(t, s)
	if v.Available || !strings.Contains(v.Error, "broken") || !strings.Contains(v.Error, "xara_bin") {
		t.Fatalf("view %+v", v)
	}
	for range 20 {
		if got := s.Xara(); got != v {
			t.Fatalf("view %+v, want %+v", got, v)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := runs(); n != 1 {
		t.Fatalf("asked %d times", n)
	}

	// An action asks for itself, and what it learns is what the view shows.
	_, err := s.AudioDevices()
	refused(t, err, "invalid", "broken")
	if n := runs(); n != 2 {
		t.Errorf("asked %d times", n)
	}
	write(goodXara)
	if _, err := s.AudioDevices(); err != nil {
		t.Fatal(err)
	}
	if v = s.Xara(); v.Asking || v.Version != "1.3.0" {
		t.Errorf("view %+v", v)
	}
}

// A program put right in place is noticed without a restart.
func TestXaraViewAsksAgainAfterAWhile(t *testing.T) {
	s, _, write := scripted(t, brokenXara, func(o *service.Options) {
		o.Timings.XaraAskAgain = 50 * time.Millisecond
	})
	if v := settled(t, s); !strings.Contains(v.Error, "broken") {
		t.Fatalf("view %+v", v)
	}
	write(goodXara)
	for end := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		v := s.Xara()
		// The old failure stays until there is something newer to show.
		if v.Asking || v.Version == "" && !strings.Contains(v.Error, "broken") {
			t.Fatalf("view %+v", v)
		}
		if v.Version == "1.3.0" {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("not asked again: %+v", v)
		}
	}
}

// available is what Xara says of a program that was found, which depends on
// the system the test runs on.
func available(t *testing.T, v service.XaraView) {
	t.Helper()
	_, has := xara.AudioSystem(runtime.GOOS)
	if v.Available != has || (v.Error == "") != has {
		t.Errorf("view %+v on %s", v, runtime.GOOS)
	}
}

// Without a binding nothing of xara runs because somebody looks, and the view has
// what can be known without that.
func TestXaraIsAskedOnlyWithABinding(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.file.Bindings = nil
	st.start()
	look := func(want service.XaraView) {
		t.Helper()
		for range 20 {
			if v := st.s.Xara(); v != want {
				t.Fatalf("view %+v, want %+v", v, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	look(service.XaraView{Path: st.xara.Path, Available: true})
	if asked := st.xara.Asked(t); len(asked) != 0 {
		t.Fatalf("asked %q", asked)
	}

	bind(t, st.s, newBinding("Test", "varahf"))
	known := service.XaraView{Path: st.xara.Path, Version: "1.3.0", DriveMax: true, Available: true}
	if v := settled(t, st.s); v != known {
		t.Errorf("view with a binding %+v", v)
	}
	if err := st.s.Unbind("xara", "varahf", "Test", true); err != nil {
		t.Fatal(err)
	}
	asked := len(st.xara.Asked(t))
	look(known) // what it has told stays
	if n := len(st.xara.Asked(t)); n != asked {
		t.Errorf("asked %d times more", n-asked)
	}
	// Nor is another program asked.
	other := testkit.NewXara(t, testkit.XaraOptions{Version: "1.2.0"})
	settings := st.s.Settings()
	settings.XaraBin = other.Path
	if err := st.s.UpdateSettings(settings); err != nil {
		t.Fatal(err)
	}
	look(service.XaraView{Path: other.Path, Available: true})
	if asked := other.Asked(t); len(asked) != 0 {
		t.Errorf("the other was asked %q", asked)
	}
}

// Without a binding only an act of the operator's asks. What failed then is told
// there and does not stay: nothing would ask again, and the page would offer no
// binding with a program that was put right since.
func TestXaraFailureIsNotKeptWithoutABinding(t *testing.T) {
	s, runs, write := scripted(t, brokenXara, nil)
	if err := s.Unbind("xara", "varahf", "Dummy", true); err != nil {
		t.Fatal(err)
	}
	_, err := s.AudioDevices()
	refused(t, err, "invalid", "broken")
	refused(t, s.Bind(newBinding("Dummy", "varahf")), "invalid", "broken")
	asked := runs()
	v := s.Xara()
	if v.Asking || v.Version != "" || v.Path != s.Settings().XaraBin {
		t.Errorf("view %+v", v)
	}
	available(t, v)
	if n := runs(); n != asked {
		t.Errorf("asked %d times more", n-asked)
	}
	write(goodXara)
	if _, err := s.AudioDevices(); err != nil {
		t.Fatal(err)
	}
	if v := s.Xara(); v.Version != "1.3.0" || !v.DriveMax { // for the form
		t.Errorf("view %+v", v)
	}
}

func TestXaraView(t *testing.T) {
	s, _ := bindService(t)
	bind(t, s, newBinding("Dummy", "varahf"))
	v := settled(t, s)
	if v.Path != s.Settings().XaraBin || v.Version != "1.3.0" || !v.DriveMax || v.Carried {
		t.Errorf("view %+v", v)
	}
	available(t, v)

	// A change of the setting asks the program that is named then.
	old := testkit.NewXara(t, testkit.XaraOptions{Version: "1.2.0", NoDriveMax: true})
	settings := s.Settings()
	settings.XaraBin = old.Path
	if err := s.UpdateSettings(settings); err != nil {
		t.Fatal(err)
	}
	if v = settled(t, s); v.Path != old.Path || v.Version != "1.2.0" || v.DriveMax {
		t.Errorf("view %+v", v)
	}
}

func TestNoXaraProgram(t *testing.T) {
	o := testkit.Options(t, testkit.NewHamlib(t, testkit.RigOK).Dir, "")
	missing := filepath.Join(t.TempDir(), "not there")
	saveStore(t, o, store.File{Settings: store.Settings{XaraBin: missing}, Radios: []store.Radio{dummyRadio(t)}})
	s := testkit.Start(t, o)

	refused(t, s.Bind(newBinding("Dummy", "varahf")), "invalid", "xara_bin", missing)
	_, err := s.AudioDevices()
	refused(t, err, "invalid", "xara_bin")
	if v := settled(t, s); v.Available || v.Path != missing || !strings.Contains(v.Error, "xara_bin") {
		t.Errorf("view %+v", v)
	}

	// With nothing named, carried or on the PATH.
	if err := s.UpdateSettings(store.Settings{}); err != nil {
		t.Fatal(err)
	}
	refused(t, s.Bind(newBinding("Dummy", "varahf")), "invalid", "xara_bin", "PATH")
	if v := s.Xara(); v.Available || v.Path != "" || v.Error == "" {
		t.Errorf("view %+v", v)
	}
	if got := bindings(t, o); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
}

func TestXaraCarriedAndOnThePath(t *testing.T) {
	onPath := testkit.NewXara(t, testkit.XaraOptions{Version: "1.0.0"})
	inside := testkit.NewXara(t, testkit.XaraOptions{Version: "1.1.0"})
	o := testkit.Options(t, testkit.NewHamlib(t, testkit.RigOK).Dir, "")
	o.LookPath = func(name string) (string, error) {
		if name != "xara" {
			return "", os.ErrNotExist
		}
		return onPath.Path, nil
	}
	saveBound(t, &o, store.Settings{})
	s := testkit.Start(t, o)
	if v := settled(t, s); v.Path != onPath.Path || v.Version != "1.0.0" || v.Carried {
		t.Errorf("on the PATH: %+v", v)
	}
	s.Close()

	o.Carried = testkit.Carried(t, []carried.Component{{ID: "xara", Name: "XARA"}}, filepath.Dir(inside.Path))
	s = testkit.Start(t, o)
	v := settled(t, s)
	if !v.Carried || v.Version != "1.1.0" || !below(o.StateDir, v.Path) {
		t.Fatalf("carried: %+v", v)
	}
	// What was changed is put back before the program is used.
	replaceFile(t, v.Path)
	if _, err := s.AudioDevices(); err != nil {
		t.Error(err)
	}
}

func TestXaraVariableGoesBeforeSetting(t *testing.T) {
	setting := testkit.NewXara(t, testkit.XaraOptions{Version: "1.0.0"})
	variable := testkit.NewXara(t, testkit.XaraOptions{Version: "1.1.0"})
	o := testkit.Options(t, testkit.NewHamlib(t, testkit.RigOK).Dir, "")
	env := o.Env
	o.Env = func(name string) string {
		if name == "PATCC_XARA_BIN" {
			return variable.Path
		}
		return env(name)
	}
	saveBound(t, &o, store.Settings{XaraBin: setting.Path})
	s := testkit.Start(t, o)

	if v := settled(t, s); v.Path != variable.Path || v.Version != "1.1.0" {
		t.Errorf("view %+v", v)
	}
	if got := s.SettingsEnv()["PATCC_XARA_BIN"]; got != variable.Path {
		t.Errorf("SettingsEnv has %q", got)
	}
	in := s.Settings()
	in.XaraBin = setting.Path + "x"
	if err := s.UpdateSettings(in); err != nil {
		t.Fatal(err)
	}
	if n := len(lines(t, o, "the xara program (without effect while PATCC_XARA_BIN is set)")); n != 1 {
		t.Errorf("%d lines in the log", n)
	}
}

func TestSettingsRefuse8300(t *testing.T) {
	o := testkit.Options(t, testkit.NewHamlib(t, testkit.RigOK).Dir, "")
	s := testkit.Start(t, o)
	for _, c := range []struct {
		in   store.Settings
		word string
	}{
		{store.Settings{XaraHFAddr: "127.0.0.1:8300"}, "VARA HF, VARA FM and Pactor PTB"},
		{store.Settings{XaraFMAddr: "localhost:8300"}, "VARA HF, VARA FM and Pactor PTB"},
		{store.Settings{XaraHFAddr: "127.0.0.1:8299"}, "data port is the next"},
		{store.Settings{XaraHFAddr: "8400"}, "HOST:PORT"},
		{store.Settings{XaraHFAddr: ":8400"}, "HOST:PORT"},
		{store.Settings{XaraHFAddr: "http://127.0.0.1:8400"}, "HOST:PORT"},
		{store.Settings{XaraFMAddr: "127.0.0.1:x"}, "HOST:PORT"},
		{store.Settings{XaraFMAddr: "127.0.0.1:0"}, "HOST:PORT"},
		{store.Settings{XaraFMAddr: "127.0.0.1:65535"}, "65534"},
		{store.Settings{XaraHFAddr: "127.0.0.1:9000", XaraFMAddr: "127.0.0.1:9000"}, "apart"},
		{store.Settings{XaraHFAddr: "127.0.0.1:9000", XaraFMAddr: "localhost:9001"}, "apart"},
		{store.Settings{XaraHFAddr: "127.0.0.1:8499"}, "apart"}, // beside the default of the other
		{store.Settings{FirstModemPort: 65535}, "65534"},
		{store.Settings{FirstModemPort: 80}, "65534"},
		{store.Settings{FirstModemPort: -1}, "65534"},
	} {
		err := s.UpdateSettings(c.in)
		refused(t, err, "invalid", c.word)
	}
	if s.Settings() != (store.Settings{}) {
		t.Errorf("a refused change left %+v", s.Settings())
	}

	good := store.Settings{XaraBin: " /opt/xara ", XaraHFAddr: " 127.0.0.1:9000 ", XaraFMAddr: "[::1]:9002", FirstModemPort: 65534}
	if err := s.UpdateSettings(good); err != nil {
		t.Fatal(err)
	}
	want := store.Settings{XaraBin: "/opt/xara", XaraHFAddr: "127.0.0.1:9000", XaraFMAddr: "[::1]:9002", FirstModemPort: 65534}
	if got := s.Settings(); got != want {
		t.Errorf("stored %+v, want %+v", got, want)
	}
	for _, text := range []string{"the xara program", "XARA's VARA HF address", "XARA's VARA FM address", "the first modem port"} {
		if n := len(lines(t, o, text)); n != 1 {
			t.Errorf("%q is in the log %d times", text, n)
		}
	}
}
