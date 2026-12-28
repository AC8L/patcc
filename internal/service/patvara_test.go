package service_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/testkit"
)

// entry waits until patcc's view of the entry of a mode is as ok says.
func (st *station) entry(mode string, ok func(service.PatEntryView) bool) (v service.PatEntryView) {
	st.t.Helper()
	st.until("the entry of "+mode+" as wanted", func() bool {
		all := st.s.PatEntries()
		i := slices.IndexFunc(all, func(e service.PatEntryView) bool { return e.Mode == mode })
		if i < 0 {
			return false
		}
		v = all[i]
		return ok(v)
	})
	return v
}

// stored is one section of the config that the pretend Pat has.
func (st *station) stored(section string) map[string]any {
	st.t.Helper()
	fields, _ := st.pat.Stored()[section].(map[string]any)
	return fields
}

func (st *station) use(mode, radio string) {
	st.t.Helper()
	if err := st.s.Use(mode, "xara", radio); err != nil {
		st.t.Fatal(err)
	}
}

func (st *station) written(puts, reloads int) {
	st.t.Helper()
	if st.pat.Puts() != puts || st.pat.Reloads() != reloads {
		st.t.Errorf("%d puts and %d reloads, want %d and %d", st.pat.Puts(), st.pat.Reloads(), puts, reloads)
	}
}

// unchosen has a Pat whose VARA HF is as a new Pat has it, but for a key that
// patcc does not know.
func unchosen(t *testing.T) *station {
	t.Helper()
	st := newStation(t, testkit.XaraOptions{})
	st.config["varahf"] = map[string]any{
		"addr": "localhost:8300", "rig": "", "bandwidth": 500, "ptt_ctrl": true, "later": "kept",
	}
	return st
}

func TestUseWritesAddrAndRig(t *testing.T) {
	st := unchosen(t)
	st.start()
	before := st.pat.Stored()
	st.use("varahf", "Test")

	// Nothing of Pat's config is changed but the address and the rig.
	entry := before["varahf"].(map[string]any)
	entry["addr"], entry["rig"] = st.hf, "Test"
	if after := st.pat.Stored(); !reflect.DeepEqual(after, before) {
		t.Errorf("Pat has %v, want %v", after, before)
	}

	got := st.stored("varahf")
	if got["addr"] != st.hf || got["rig"] != "Test" || got["ptt_ctrl"] != true || got["later"] != "kept" || fmt.Sprint(got["bandwidth"]) != "500" {
		t.Errorf("Pat has %v", got)
	}
	st.written(1, 1)
	want := `Pat's VARA HF set to XARA on Test by the operator: address ` + st.hf + `, rig "Test"`
	if st.logged(want) != 1 || st.logged("Pat reloaded for the VARA HF entry") != 1 {
		t.Errorf("log: %q", lines(t, st.o, "Pat"))
	}
	v := st.entry("varahf", func(v service.PatEntryView) bool { return v.Radio == "Test" })
	if want := (service.PatEntryView{Mode: "varahf", Addr: st.hf, Rig: "Test", PTTCtrl: true, Modem: "xara", Radio: "Test"}); !reflect.DeepEqual(v, want) {
		t.Errorf("the entry is %+v, want %+v", v, want)
	}

	// Pat has it already.
	st.use("varahf", "Test")
	st.written(1, 1)
}

func TestUseClearsFirstHint(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.radio("Second")
	st.start()
	bind(t, st.s, newBinding("Second", "varahf"))
	if !st.view("varahf", "Second").FirstHint {
		t.Fatal("a new binding has no hint")
	}
	st.use("varahf", "Second")
	st.use("varahf", "Test")
	if st.view("varahf", "Second").FirstHint {
		t.Error("the hint is still there after the binding was chosen")
	}
}

// With the last binding of a mode the page's line for Pat's entry goes too, so the
// log says that Pat still points at patcc.
func TestLastBindingGoneWhilePatPointsHere(t *testing.T) {
	const still = "Pat's VARA HF still points at "
	for name, act := range map[string]func(s *service.Service) error{
		"unbind":       func(s *service.Service) error { return s.Unbind("xara", "varahf", "Test", true) },
		"remove radio": func(s *service.Service) error { return s.RemoveRadio("Test", true) },
	} {
		t.Run(name, func(t *testing.T) {
			st := twoOnHF(t, testkit.XaraOptions{})
			st.start()
			st.until("in use by Pat", func() bool { return st.view("varahf", "Test").UsedByPat })
			if err := st.s.Unbind("xara", "varahf", "Second", true); err != nil {
				t.Fatal(err)
			}
			if n := st.logged(still); n != 0 {
				t.Errorf("said %d times while there is a binding", n)
			}
			if err := act(st.s); err != nil {
				t.Fatal(err)
			}
			if st.logged(still+st.hf) != 1 || st.logged("Configure page") != 1 {
				t.Errorf("log: %q", lines(t, st.o, "VARA HF"))
			}
		})
	}
	t.Run("points elsewhere", func(t *testing.T) {
		st := newStation(t, testkit.XaraOptions{})
		st.section("varahf")["addr"] = "localhost:8300"
		st.start()
		st.until("read Pat", func() bool { return st.s.Pat().Reachable })
		if err := st.s.Unbind("xara", "varahf", "Test", true); err != nil {
			t.Fatal(err)
		}
		if n := st.logged(still); n != 0 {
			t.Errorf("said %d times", n)
		}
	})
}

func TestUseNoRadio(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.section("varahf")["addr"] = "localhost:8300"
	st.start()
	if err := st.s.Unbind("xara", "varahf", "Test", true); err != nil {
		t.Fatal(err)
	}
	st.use("varahf", "")
	if got := st.stored("varahf"); got["addr"] != "localhost:8300" || got["rig"] != "" {
		t.Errorf("Pat has %v", got)
	}
	st.written(1, 1)
	if st.logged("Pat's VARA HF set to no radio by the operator") != 1 {
		t.Errorf("log: %q", lines(t, st.o, "Pat"))
	}
}

func TestUseWaitsForSession(t *testing.T) {
	st := unchosen(t)
	st.start()
	st.pat.SetSession(true, false)
	st.use("varahf", "Test")
	st.written(1, 0)
	if v := st.entry("varahf", func(service.PatEntryView) bool { return true }); !v.Owed || v.Rig != "Test" {
		t.Errorf("the entry is %+v", v)
	}
	if !st.s.Pat().NeedsApply {
		t.Error("no reload is said to be owed")
	}
	st.pat.SetSession(false, false)
	if err := st.s.PatApply(); err != nil {
		t.Fatal(err)
	}
	st.written(1, 1)
	st.entry("varahf", func(v service.PatEntryView) bool { return !v.Owed })
	if st.logged("Pat reloaded by the operator for the VARA HF entry") != 1 || st.logged("/varahf") != 0 {
		t.Errorf("log: %q", lines(t, st.o, "Pat"))
	}
}

func TestUseRefusesUnknownBinding(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.radio("Second")
	st.radio("Aside")
	st.file.Radios[2].InPat = false
	delete(st.config["hamlib_rigs"].(map[string]any), "Aside")
	st.bind("varahf", "Aside")
	st.file.Radios[2].On = false // so that it is not added to Pat
	st.start()

	refused(t, st.s.Use("varahf", "xara", "Second"), "not_found", "Second has no binding of xara for VARA HF")
	refused(t, st.s.Use("varafm", "xara", "Test"), "not_found", "VARA FM")
	refused(t, st.s.Use("varahf", "xara", "Nobody"), "not_found", "Nobody")
	refused(t, st.s.Use("pactor_ptb", "xara", "Test"), "invalid", "varahf or varafm")
	refused(t, st.s.Use("varahf", "other", "Test"), "invalid", `"other"`)
	refused(t, st.s.Use("varahf", "xara", "Aside"), "invalid", "Aside is not in Pat")
	st.written(0, 0)
}

// An address that patcc does not listen at is of no use to Pat.
func TestUseRefusesUnusableAddress(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.env["PATCC_XARA_HF_ADDR"] = "127.0.0.1:8300"
	st.start()
	refused(t, st.s.Use("varahf", "xara", "Test"), "invalid", "PATCC_XARA_HF_ADDR")
	st.written(0, 0)
}

// Without Pat's answer to a write, what Pat then holds tells whether it took it.
func TestUseWhenPatDoesNotAnswerTheWrite(t *testing.T) {
	for name, taken := range map[string]bool{"taken": true, "not taken": false} {
		t.Run(name, func(t *testing.T) {
			st := unchosen(t)
			st.prepare()
			handler := st.pat.Handler()
			silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					if taken {
						handler.ServeHTTP(httptest.NewRecorder(), r)
					}
					panic(http.ErrAbortHandler)
				}
				handler.ServeHTTP(w, r)
			}))
			t.Cleanup(silent.Close)
			st.env["PATCC_PAT_ADDR"] = silent.URL
			st.s = testkit.Start(t, st.o)
			st.ready()

			err := st.s.Use("varahf", "xara", "Test")
			if taken {
				if err != nil {
					t.Fatal(err)
				}
				st.written(1, 1)
				return
			}
			refused(t, err, "pat_unreachable")
			st.written(0, 0)
			if st.s.Pat().NeedsApply || st.logged("set to XARA") != 0 {
				t.Errorf("log: %q", lines(t, st.o, "Pat"))
			}
		})
	}
}

func TestEntryShowsWhatPatHolds(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	st.entry("varahf", func(v service.PatEntryView) bool { return v.Modem == "xara" && v.Radio == "Test" })
	if n := len(st.s.PatEntries()); n != 1 {
		t.Errorf("%d entries, want that of the mode with a binding", n)
	}

	// Another spelling of the address is the same one.
	st.edit(func(c patapi.Config) { c.SetVara("varahf", "localhost"+st.hf[len("127.0.0.1"):], "Flex") })
	v := st.entry("varahf", func(v service.PatEntryView) bool { return v.Rig == "Flex" })
	if v.Modem != "xara" || v.Radio != "" {
		t.Errorf("a rig that is not of patcc: %+v", v)
	}
	st.edit(func(c patapi.Config) { c.SetVara("varahf", "192.0.2.1:8300", "Test") })
	v = st.entry("varahf", func(v service.PatEntryView) bool { return v.Rig == "Test" })
	if v.Addr != "192.0.2.1:8300" || v.Modem != "" || v.Radio != "" {
		t.Errorf("an address that is not patcc's: %+v", v)
	}
}

func TestEntryConflict(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.section("varafm")["addr"] = st.hf
	st.config["pactor_ptb"] = map[string]any{"addr": st.hf, "rig": ""}
	st.start()
	v := st.entry("varahf", func(v service.PatEntryView) bool { return len(v.Conflict) > 0 })
	if !slices.Equal(v.Conflict, []string{"Pactor PTB", "VARA FM"}) {
		t.Errorf("conflict %q", v.Conflict)
	}
}

func TestEntryWithoutPat(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.env["PATCC_PAT_ADDR"] = testkit.NoPat
	st.start()
	if got, want := st.s.PatEntries(), []service.PatEntryView{{Mode: "varahf"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("entries %+v, want %+v", got, want)
	}
}

func TestEntryListenError(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	taken := listenAt(t, st.hf)
	defer taken.Close()
	st.start()
	st.entry("varahf", func(v service.PatEntryView) bool { return v.ListenError != "" })
}

// Only Use writes Pat's entries.
func TestNoWriteWithoutUse(t *testing.T) {
	st := unchosen(t)
	st.section("varahf")["addr"], st.section("varahf")["rig"] = st.hf, "Test"
	st.radio("Second")
	st.start()
	bind(t, st.s, newBinding("Second", "varafm"))
	st.dial("varahf").Close()
	if err := st.s.Unbind("xara", "varafm", "Second", true); err != nil {
		t.Fatal(err)
	}
	st.written(0, 0)
}

// listenAt has another program at an address.
func listenAt(t *testing.T, addr string) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A rig that the operator removes on Pat's Configure page leaves the radio
// stored as in Pat.
func TestUseRefusesRigGoneFromPat(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	st.edit(func(c patapi.Config) { c.RemoveRig("Test") })
	puts := st.pat.Puts()
	refused(t, st.s.Use("varahf", "xara", "Test"), "invalid",
		`rig "Test" is no longer in Pat: it was removed or renamed there`, "add Test to Pat again")
	if st.pat.Puts() != puts || st.stored("varahf")["rig"] != "" || st.logged("set to XARA") != 0 {
		t.Errorf("%d puts more, Pat has %v, log: %q", st.pat.Puts()-puts, st.stored("varahf"), lines(t, st.o, "Pat"))
	}
}

func TestEntryWithRigGoneFromPat(t *testing.T) {
	st := newStation(t, testkit.XaraOptions{})
	st.start()
	st.entry("varahf", func(v service.PatEntryView) bool { return v.Radio == "Test" })
	// The rig alone, so that the entry still names it.
	st.edit(func(c patapi.Config) { delete(c["hamlib_rigs"].(map[string]any), "Test") })
	st.until("seen to be gone", func() bool { return view(t, st.s, "Test").Pat == "not_in_pat" })
	v := st.entry("varahf", func(service.PatEntryView) bool { return true })
	if v.Rig != "Test" || v.Modem != "xara" || v.Radio != "" {
		t.Errorf("the entry is %+v", v)
	}
}
