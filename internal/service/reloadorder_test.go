package service

import (
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/store"
)

// reaches notes, each time Pat reads its config again, whether a rig's rigctld
// takes connections at that moment: Pat is without a rig with a VFO otherwise.
type reaches struct {
	mu   sync.Mutex
	seen []bool
}

func (r *reaches) watch(p *testPat, addr string) {
	p.set(func(p *testPat) {
		p.onReload = func() {
			conn, err := net.DialTimeout("tcp", addr, time.Second)
			if err == nil {
				conn.Close()
			}
			r.mu.Lock()
			r.seen = append(r.seen, err == nil)
			r.mu.Unlock()
		}
	})
}

func (r *reaches) all() []bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.seen)
}

// A change that restarts a radio's rigctld has Pat reload only once that
// rigctld takes connections.
func TestPatReloadsOnceTheRigctldListens(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	t.Setenv(stubMode, "slow")
	add(t, s, dummy("QMX+"))
	v := waitPat(t, s, "QMX+", "in_pat")
	waitState(t, s, "QMX+", stateReady)
	s.op.Lock() // the add is over
	s.op.Unlock()

	var r reaches
	r.watch(p, v.Address)
	for _, vfo := range []string{"A", "B", ""} {
		if _, err := s.EditRadio("QMX+", withVFO("QMX+", vfo), false); err != nil {
			t.Fatal(err)
		}
		if v := get(t, s, "QMX+"); v.Pat != "in_pat" || s.Pat().NeedsApply {
			t.Errorf("VFO %q: view %+v, Pat %+v", vfo, v, s.Pat())
		}
	}
	if seen := r.all(); !slices.Equal(seen, []bool{true, true, true}) {
		t.Errorf("at Pat's reloads the rigctld took connections: %v", seen)
	}
	if n := logged(s, "QMX+", "does not take connections"); n != 0 {
		t.Errorf("log: %v", s.Log("QMX+", 0))
	}
}

// A rigctld that runs and never takes connections holds Pat's reload up for
// RigctldWait and no longer. Pat is then without a rig that has a VFO, so its
// reload stays owed and the log says why; the operator applies it later.
func TestRigctldThatNeverListens(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	o.Timings.RigctldWait = 300 * time.Millisecond
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	add(t, s, withVFO("QMX+", "A"))
	v := waitPat(t, s, "QMX+", "in_pat")
	waitState(t, s, "QMX+", stateReady)
	s.op.Lock() // the add is over
	s.op.Unlock()

	var r reaches
	r.watch(p, v.Address)
	t.Setenv(stubMode, "deaf")
	began := time.Now()
	if _, err := s.EditRadio("QMX+", withVFO("QMX+", "B"), false); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took < o.Timings.RigctldWait || took > 3*time.Second {
		t.Errorf("the edit took %v", took)
	}
	if rig, _ := p.rig("QMX+"); rig.VFO != "B" || !slices.Equal(r.all(), []bool{false}) {
		t.Errorf("rig %+v, reloads %v", rig, r.all())
	}
	if v := get(t, s, "QMX+"); v.Pat != "pending" || !s.Pat().NeedsApply ||
		logged(s, "QMX+", `rigctld does not take connections, so Pat cannot load rig "QMX+"`) != 1 {
		t.Errorf("view %+v, Pat %+v, log %v", v, s.Pat(), s.Log("QMX+", 0))
	}

	// Once the rigctld is up, applying to Pat settles it.
	t.Setenv(stubMode, "ok")
	if err := s.Restart("QMX+", true); err != nil {
		t.Fatal(err)
	}
	if err := s.PatApply(); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX+"); v.Pat != "in_pat" || s.Pat().NeedsApply || !slices.Equal(r.all(), []bool{false, true}) {
		t.Errorf("view %+v, Pat %+v, reloads %v", v, s.Pat(), r.all())
	}
	if n := logged(s, "QMX+", "does not take connections"); n != 1 {
		t.Errorf("log: %v", s.Log("QMX+", 0))
	}
}

// A radio without a VFO needs no second reload: Pat keeps such a rig.
func TestNoVFONoOwedReload(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	o.Timings.RigctldWait = 300 * time.Millisecond
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	add(t, s, dummy("QMX+"))
	waitPat(t, s, "QMX+", "in_pat")
	waitState(t, s, "QMX+", stateReady)
	s.op.Lock() // the add is over
	s.op.Unlock()

	t.Setenv(stubMode, "deaf")
	in := dummy("QMX+")
	in.TCPPort = get(t, s, "QMX+").TCPPort + 7
	if _, err := s.EditRadio("QMX+", in, false); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX+"); v.Pat != "in_pat" || s.Pat().NeedsApply || logged(s, "QMX+", "does not take connections") != 0 {
		t.Errorf("view %+v, Pat %+v, log %v", v, s.Pat(), s.Log("QMX+", 0))
	}
}

// The Pat that patcc starts is started once the rigctlds take connections, and
// is not held up by a radio whose rigctld is not running.
func TestPatStartedOnceTheRigctldsListen(t *testing.T) {
	o, _ := patOptions(t, "")
	o.WithPat = true
	t.Setenv(stubMode, "slow")
	port := testPort(t)
	t.Setenv(patStubRigs, address(port))
	f := store.File{Radios: []store.Radio{
		{Name: "A", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: port, VFO: "A", InPat: true},
		{Name: "gone", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testPort(t), VFO: "B", InPat: true,
			Port: "/dev/patcc-test-missing"},
	}}
	if err := store.Save(o.ConfigDir, f); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	s := startSvc(t, o)
	waitOwnPat(t, s)
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("Pat was started after %v", took)
	}
	eventually(t, 5*time.Second, func() bool {
		return slices.ContainsFunc(s.Pat().Output, func(line string) bool { return strings.HasPrefix(line, "stub: rig") })
	})
	if out := s.Pat().Output; !slices.Contains(out, "stub: rig "+address(port)+" up") {
		t.Errorf("Pat's output: %q", out)
	}
	// Pat is without the rig of the unplugged radio, and only that one.
	if logged(s, "gone", `Pat cannot load rig "gone"`) != 1 || logged(s, "A", "does not take connections") != 0 || !s.Pat().NeedsApply {
		t.Errorf("Pat %+v", s.Pat())
		dumpPat(t, s)
	}
}
