package service

import (
	"testing"
	"time"
)

// reloadTime is how long the pretend Pat of these tests is away after a reload.
const reloadTime = time.Second

const notBack = "has not answered again"

func TestTwoRadiosAddedDuringReload(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	p.SetReloadTime(reloadTime)
	add(t, s, dummy("QMX+"))
	add(t, s, dummy("QMX"))
	for _, name := range []string{"QMX+", "QMX"} {
		v := waitPat(t, s, name, "in_pat")
		if rig, _ := p.rig(name); rig.Address != v.Address {
			t.Errorf("%s: rig %+v, want address %s", name, rig, v.Address)
		}
	}
	if p.Puts() != 2 || p.Reloads() != 2 {
		t.Errorf("%d puts, %d reloads, want 2 of each", p.Puts(), p.Reloads())
	}
	// Nor does the regular question find Pat away, which it would log.
	if err := s.PatApply(); err != nil { // comes after the wait
		t.Error(err)
	}
	if logged(s, "", "cannot be reached") > 0 || logged(s, "", notBack) > 0 {
		dumpPat(t, s)
		t.Error("the reload is logged as an absence of Pat")
	}
}

func TestRenameDuringReload(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	p.SetReloadTime(reloadTime)
	addInPat(t, s, "QMX+")
	// Confirmed, or a Pat that is away would lead to a question first.
	v, err := s.EditRadio("QMX+", dummy("QMX"), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, have := p.rig("QMX+"); have {
		t.Error("the old rig is still in Pat")
	}
	if rig, _ := p.rig("QMX"); rig.Address != v.Address || v.Pat != "in_pat" {
		t.Errorf("rig %+v, view %+v", rig, v)
	}
}

func TestRemovalDuringReload(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	p.SetReloadTime(reloadTime)
	addInPat(t, s, "QMX+")
	if err := s.RemoveRadio("QMX+", true); err != nil {
		t.Fatal(err)
	}
	if _, have := p.rig("QMX+"); have {
		t.Error("the rig is still in Pat")
	}
}

func TestCloseDuringReload(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	o.Timings.ReloadWait = 20 * time.Second
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	p.SetReloadTime(time.Minute)
	applied := make(chan error, 1)
	go func() { applied <- s.PatApply() }()
	eventually(t, 5*time.Second, func() bool { return p.Reloads() == 1 })
	select {
	case err := <-applied:
		t.Fatalf("it did not wait for Pat: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	began := time.Now()
	s.Close()
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("Close took %v", took)
	}
	if err := <-applied; err != nil {
		t.Errorf("the reload was accepted, but: %v", err)
	}
	if logged(s, "", notBack) > 0 {
		t.Error("the end of patcc is logged as a failure of Pat")
	}
}

func TestPatDoesNotComeBack(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	o.Timings.ReloadWait = 300 * time.Millisecond
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	p.SetReloadTime(time.Minute)

	began := time.Now()
	err := s.PatApply()
	if took := time.Since(began); err != nil || took < o.Timings.ReloadWait || took > 3*time.Second {
		t.Errorf("%v after %v", err, took)
	}
	if s.Pat().NeedsApply {
		t.Error("a reload is owed although Pat accepted it")
	}
	if logged(s, "", notBack) != 1 || logged(s, "", "Pat reloaded by the operator") != 1 {
		dumpPat(t, s)
		t.Error("the log does not tell what happened")
	}
	// From now on it is followed again.
	eventually(t, 5*time.Second, func() bool { return !s.Pat().Reachable })
}
