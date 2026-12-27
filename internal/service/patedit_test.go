package service

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/proc"
	"github.com/AC8L/patcc/internal/store"
)

// stays fails when ok does not hold over several reads of Pat's config.
func stays(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if !ok() {
			t.Fatalf("%s did not stay so", what)
		}
	}
}

// storedRadio is the radio of that name in the stored file.
func storedRadio(t *testing.T, s *Service, name string) store.Radio {
	t.Helper()
	f, err := store.Load(s.o.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range f.Radios {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no radio %q in the stored file: %+v", name, f.Radios)
	return store.Radio{}
}

// isOther says whether Pat's rig of that name is listed among the rigs that
// patcc does not run.
func isOther(s *Service, name string) bool {
	return slices.ContainsFunc(s.Pat().OtherRigs, func(rig patapi.Rig) bool { return rig.Name == name })
}

// setVFO gives a rig in Pat's config a VFO, as Pat's own page can.
func setVFO(c patapi.Config, name, vfo string) {
	c["hamlib_rigs"].(map[string]any)[name].(map[string]any)["VFO"] = vfo
}

// A rig that the operator edits in Pat is Pat's from then on: patcc leaves it
// alone, lists it with the rigs set up in Pat, and its radio is not in Pat.
func TestRigEditedInPatIsLeftToPat(t *testing.T) {
	for what, edit := range map[string]func(c patapi.Config, v RadioView){
		"another port": func(c patapi.Config, v RadioView) { c.SetRig("QMX+", address(v.TCPPort+3)) },
		"localhost": func(c patapi.Config, v RadioView) {
			c.SetRig("QMX+", strings.Replace(v.Address, "127.0.0.1", "localhost", 1))
		},
		"another machine": func(c patapi.Config, v RadioView) { c.SetRig("QMX+", "192.168.1.9:4532") },
		"a VFO":           func(c patapi.Config, v RadioView) { setVFO(c, "QMX+", "A") },
		"a serial port": func(c patapi.Config, v RadioView) {
			rig := c["hamlib_rigs"].(map[string]any)["QMX+"].(map[string]any)
			rig["network"], rig["address"] = "serial", "/dev/ttyUSB0"
		},
	} {
		t.Run(what, func(t *testing.T) {
			s, p := newSvcWithPat(t, patConfig)
			old := addInPat(t, s, "QMX+")
			waitState(t, s, "QMX+", stateReady)
			pid := pidOf(s, "QMX+")

			p.edit(t, func(c patapi.Config) { edit(c, old) })
			puts, reloads := p.Puts(), p.Reloads()
			edited, _ := p.rig("QMX+")
			eventually(t, 5*time.Second, func() bool { return !get(t, s, "QMX+").InPat })
			v := waitPat(t, s, "QMX+", "not_in_pat")
			if !strings.Contains(v.Detail, "edited in Pat") || !isOther(s, "QMX+") {
				t.Errorf("view %+v, other rigs %v", v, s.Pat().OtherRigs)
			}
			stays(t, "the radio", func() bool {
				v = get(t, s, "QMX+")
				return v.Pat == "not_in_pat" && v.TCPPort == old.TCPPort && pidOf(s, "QMX+") == pid &&
					p.Puts() == puts && p.Reloads() == reloads
			})
			if !proc.Alive(pid) || v.State != stateReady {
				t.Errorf("view %+v", v)
			}
			if n := logged(s, "QMX+", `rig "QMX+" was edited in Pat`); n != 1 {
				t.Errorf("%d lines about the edit: %v", n, s.Log("QMX+", 0))
			}
			if r := storedRadio(t, s, "QMX+"); r.InPat || r.TCPPort != old.TCPPort || r.Name != "QMX+" {
				t.Errorf("stored %+v", r)
			}

			// Nothing done to the radio touches that rig any more.
			wantCode(t, s.PatAddRig("QMX+"), "name_taken")
			if _, err := s.Move("QMX+", 0, true); err != nil {
				t.Fatal(err)
			}
			if err := s.RemoveRadio("QMX+", true); err != nil {
				t.Fatal(err)
			}
			if rig, _ := p.rig("QMX+"); rig != edited || p.Puts() != puts {
				t.Errorf("rig %v, was %v; %d puts more", rig, edited, p.Puts()-puts)
			}
		})
	}
}

// After that the radio can be given another name and be added to Pat anew.
func TestRadioOfAnEditedRigCanBeAddedAnew(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	old := addInPat(t, s, "QMX+")
	p.edit(t, func(c patapi.Config) { c.SetRig("QMX+", "192.168.1.9:4532") })
	eventually(t, 5*time.Second, func() bool { return !get(t, s, "QMX+").InPat })

	if _, err := s.EditRadio("QMX+", dummy("QMX"), true); err != nil {
		t.Fatal(err)
	}
	if err := s.PatAddRig("QMX"); err != nil {
		t.Fatal(err)
	}
	if v := waitPat(t, s, "QMX", "in_pat"); v.Address != old.Address {
		t.Errorf("view %+v", v)
	}
	theirs, _ := p.rig("QMX+")
	ours, _ := p.rig("QMX")
	if theirs.Address != "192.168.1.9:4532" || ours.Address != old.Address || !isOther(s, "QMX+") || isOther(s, "QMX") {
		t.Errorf("rigs %v and %v, other rigs %v", theirs, ours, s.Pat().OtherRigs)
	}
}

// A rig that is renamed in Pat is a rig that patcc did not create, and the
// radio has none there any more. A rig that is removed likewise.
func TestRigRenamedOrRemovedInPat(t *testing.T) {
	for what, edit := range map[string]func(patapi.Config){
		"renamed": func(c patapi.Config) { c.RenameRig("QMX+", "Shack QMX") },
		"removed": func(c patapi.Config) { c.RemoveRig("QMX+") },
	} {
		t.Run(what, func(t *testing.T) {
			s, p := newSvcWithPat(t, patConfig)
			old := addInPat(t, s, "QMX+")
			waitState(t, s, "QMX+", stateReady)
			pid := pidOf(s, "QMX+")

			p.edit(t, edit)
			puts := p.Puts()
			waitPat(t, s, "QMX+", "not_in_pat")
			eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", `rig "QMX+" is no longer in Pat`) == 1 })
			stays(t, "the radio", func() bool {
				v := get(t, s, "QMX+")
				return v.Name == "QMX+" && v.Pat == "not_in_pat" && v.TCPPort == old.TCPPort &&
					pidOf(s, "QMX+") == pid && p.Puts() == puts
			})
			if logged(s, "QMX+", `rig "QMX+" is no longer in Pat`) != 1 {
				t.Errorf("log: %v", s.Log("QMX+", 0))
			}
			if _, renamed := p.rig("Shack QMX"); renamed != isOther(s, "Shack QMX") {
				t.Errorf("other rigs %v", s.Pat().OtherRigs)
			}
			// The radio can be added again, under its own name.
			if err := s.PatAddRig("QMX+"); err != nil {
				t.Fatal(err)
			}
			if rig, _ := p.rig("QMX+"); rig.Address != old.Address || get(t, s, "QMX+").Pat != "in_pat" {
				t.Errorf("rig %v, view %+v", rig, get(t, s, "QMX+"))
			}
		})
	}
}

// A change that the operator made in patcc and that Pat did not take is no
// edit made in Pat: the rig stays patcc's, in this run and the next, and can be
// repaired.
func TestOwnChangeIsNoEditInPat(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	old := addInPat(t, s, "QMX+")

	p.set(func(p *testPat) { p.refuse = true })
	moved, err := s.Move("QMX+", 0, false)
	if err != nil || moved.TCPPort == old.TCPPort {
		t.Fatalf("view %+v, %v", moved, err)
	}
	if rig, _ := p.rig("QMX+"); rig.Address != old.Address {
		t.Fatalf("Pat took it: %v", rig)
	}
	check := func() {
		t.Helper()
		waitPat(t, s, "QMX+", "differs")
		stays(t, "the radio", func() bool {
			v := get(t, s, "QMX+")
			return v.InPat && v.Pat == "differs" && v.TCPPort == moved.TCPPort && !isOther(s, "QMX+")
		})
		if logged(s, "QMX+", "edited in Pat") != 0 {
			t.Errorf("log: %v", s.Log("QMX+", 0))
		}
	}
	check()
	s.Close()
	s = startSvc(t, o)
	check()

	p.set(func(p *testPat) { p.refuse = false })
	if err := s.PatAddRig("QMX+"); err != nil {
		t.Fatal(err)
	}
	if rig, _ := p.rig("QMX+"); rig.Address != moved.Address || get(t, s, "QMX+").Pat != "in_pat" {
		t.Errorf("rig %v, view %+v", rig, get(t, s, "QMX+"))
	}
}

// What was edited in Pat while patcc did not run is seen when it starts.
func TestEditMadeWhilePatccWasStopped(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	old := addInPat(t, s, "QMX+")
	s.Close()

	p.edit(t, func(c patapi.Config) { c.SetRig("QMX+", address(old.TCPPort+3)) })
	s = startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return !get(t, s, "QMX+").InPat })
	if v := waitPat(t, s, "QMX+", "not_in_pat"); v.TCPPort != old.TCPPort || !isOther(s, "QMX+") {
		t.Errorf("view %+v, other rigs %v", v, s.Pat().OtherRigs)
	}
}
