package service

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/rigctl"
)

// withVFO is the input for a radio of Hamlib's Dummy model with that VFO.
func withVFO(name, vfo string) RadioInput {
	in := dummy(name)
	in.VFO = vfo
	return in
}

func inVFOMode(v RadioView) bool { return slices.Contains(v.Command, "--vfo") }

// The VFO that is set for a radio is the VFO of its rig in Pat, and with one
// rigctld runs in VFO mode, without which Pat cannot use it.
func TestVFOGoesToPatAndRigctld(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	if _, err := s.AddRadio(withVFO("QMX+", "a")); err != nil { // as Pat, patcc takes either case
		t.Fatal(err)
	}
	v := waitPat(t, s, "QMX+", "in_pat")
	waitState(t, s, "QMX+", stateReady)
	s.op.Lock() // the add is over
	s.op.Unlock()
	want := patapi.Rig{Name: "QMX+", Network: "tcp", Address: v.Address, VFO: "A"}
	if rig, _ := p.rig("QMX+"); rig != want || v.VFO != "A" || !inVFOMode(v) {
		t.Errorf("rig %+v, view %+v", rig, v)
	}
	if r := storedRadio(t, s, "QMX+"); r.VFO != "A" || !r.InPat {
		t.Errorf("stored %+v", r)
	}
	stays(t, "the rig", func() bool { v := get(t, s, "QMX+"); return v.InPat && v.Pat == "in_pat" })

	// Another VFO, and none, go to Pat as well.
	for _, vfo := range []string{"B", ""} {
		v, err := s.EditRadio("QMX+", withVFO("QMX+", vfo), false)
		if err != nil {
			t.Fatal(err)
		}
		want.VFO = vfo
		if rig, _ := p.rig("QMX+"); rig != want || v.VFO != vfo || inVFOMode(v) != (vfo != "") || v.Pat != "in_pat" {
			t.Errorf("VFO %q: rig %+v, view %+v", vfo, rig, v)
		}
		waitState(t, s, "QMX+", stateReady)
		if logged(s, "QMX+", "radio edited by the operator: VFO") == 0 {
			t.Errorf("log: %v", s.Log("QMX+", 0))
		}
		stays(t, "the rig", func() bool { v := get(t, s, "QMX+"); return v.InPat && v.Pat == "in_pat" })
	}
}

func TestVFORules(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	for _, vfo := range []string{"C", "VFOA", "A B", "-"} {
		_, err := s.AddRadio(withVFO("QMX", vfo))
		wantCode(t, err, "invalid")
	}
	// rigctld is given the option by patcc, when it is needed.
	for _, extra := range []string{"--vfo", "-o", "--vf"} {
		in := dummy("QMX")
		in.Extra = extra
		_, err := s.AddRadio(in)
		wantCode(t, err, "invalid")
	}
	if v := add(t, s, dummy("QMX")); v.VFO != "" || inVFOMode(v) {
		t.Errorf("view %+v", v)
	}
}

// Hamlib's own rigctld, in VFO mode, answers patcc and is unkeyed before a stop.
func TestVFOModeWithHamlib(t *testing.T) {
	s := newSvc(t, needHamlib(t))
	add(t, s, withVFO("QMX", "A"))
	v := waitState(t, s, "QMX", stateReady)
	if v.Freq == 0 || !inVFOMode(v) {
		t.Errorf("view %+v", v)
	}
	c := s.client(v.Radio)
	if err := c.SetPTT(true); err != nil {
		t.Fatal(err)
	}
	if err := s.Restart("QMX", false); err != nil {
		t.Fatal(err)
	}
	if logged(s, "QMX", "transmit ended")+logged(s, "QMX", "sent the command to unkey it") != 1 {
		t.Errorf("log: %v", s.Log("", 0))
	}
	waitState(t, s, "QMX", stateReady)
	if on, err := c.PTT(); on {
		t.Error("the radio transmits after the restart")
	} else if err != nil {
		t.Log("this Hamlib does not report the transmit state:", err)
	}
}

// A VFO that was set in patcc and that Pat did not take is no edit made in
// Pat: the rig stays patcc's and can be repaired.
func TestVFOThatPatDidNotTake(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	p.set(func(p *testPat) { p.refuse = true })
	if _, err := s.EditRadio("QMX+", withVFO("QMX+", "B"), false); err != nil {
		t.Fatal(err)
	}
	waitPat(t, s, "QMX+", "differs")
	stays(t, "the rig", func() bool { v := get(t, s, "QMX+"); return v.InPat && v.Pat == "differs" && v.VFO == "B" })
	if logged(s, "QMX+", "edited in Pat") != 0 {
		t.Errorf("log: %v", s.Log("QMX+", 0))
	}
	p.set(func(p *testPat) { p.refuse = false })
	if err := s.PatAddRig("QMX+"); err != nil {
		t.Fatal(err)
	}
	if rig, _ := p.rig("QMX+"); rig.VFO != "B" || get(t, s, "QMX+").Pat != "in_pat" {
		t.Errorf("rig %+v, view %+v", rig, get(t, s, "QMX+"))
	}
}

// A VFO that is changed in Pat is an edit made in Pat, whatever the radio has.
func TestVFOChangedInPat(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	if _, err := s.AddRadio(withVFO("QMX+", "A")); err != nil {
		t.Fatal(err)
	}
	waitPat(t, s, "QMX+", "in_pat")
	s.op.Lock()
	s.op.Unlock()
	p.edit(t, func(c patapi.Config) { setVFO(c, "QMX+", "") })
	eventually(t, 5*time.Second, func() bool { return !get(t, s, "QMX+").InPat })
	if v := waitPat(t, s, "QMX+", "not_in_pat"); !strings.Contains(v.Detail, "edited in Pat") || !isOther(s, "QMX+") {
		t.Errorf("view %+v", v)
	}
}

// A rigctld in VFO mode that an earlier run left behind is unkeyed in its way.
func TestLeftoverInVFOModeIsUnkeyed(t *testing.T) {
	dir, commands := stubHamlib(t, "keyed")
	o := testOptions(t, dir)
	port := testPort(t)
	pid, exited := startByHand(t, filepath.Join(dir, "rigctld"), "-t", strconv.Itoa(port), "-m", "1", "--vfo")
	c := rigctl.Client{Addr: address(port), VFOMode: true}
	eventually(t, 5*time.Second, func() bool { _, err := c.Freq(); return err == nil })
	writeRunFile(t, o.StateDir, runEntry{Radio: "QMX", PID: pid, TCPPort: port, VFOMode: true})

	startSvc(t, o)
	<-exited
	if got := received(t, commands); !strings.Contains(got, "T currVFO 0\n") {
		t.Errorf("the leftover was sent %q", got)
	}
}
