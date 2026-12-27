package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/store"
)

// patConfig has a rig that patcc did not create, and settings it does not know.
const patConfig = `{"mycall":"N0CALL","secure_login_password":"hunter2","locator":"JO59jw",
 "gpsd":{"enable_http":true,"addr":"localhost:2947"},"unknown":{"big":12345678901234567890,"list":[1.50,null]},
 "hamlib_rigs":{"Shack SDR":{"network":"tcp","address":"192.168.1.20:4532","VFO":"","note":"mine"}},
 "ardop":{"rig":"Shack SDR"},"ax25":{"rig":""},"pactor":{"rig":""},"varafm":{"rig":""},"varahf":{"rig":"","bandwidth":2300}}`

// testPat is a pretend Pat that can also be away or refuse a new config.
type testPat struct {
	*fakepat.Server
	url string

	mu           sync.Mutex
	down, refuse bool
	vague        bool   // the status does not say whether there is a session
	failNext     bool   // the next request gets a 500
	fail         string // requests with this method and path, or this path, get a 500
	lose         bool   // a new config is taken, and the connection ends without an answer
	thenDown     bool   // after that Pat is away
	onPut        func() // called before a new config is taken
	onReload     func() // called before Pat reads its config again
}

func (p *testPat) set(change func(p *testPat)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(p)
}

func newPat(t *testing.T, config string) *testPat {
	t.Helper()
	p := &testPat{Server: fakepat.New(config)}
	handler := p.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		down, refuse, onPut, onReload := p.down, p.refuse, p.onPut, p.onReload
		fail := p.failNext || p.fail != "" && strings.HasSuffix(r.Method+" "+r.URL.Path, p.fail)
		lose := p.lose && r.Method == http.MethodPut
		p.down = p.down || lose && p.thenDown
		p.failNext = false
		vague := p.vague && strings.HasSuffix(r.URL.Path, "/api/status")
		p.mu.Unlock()
		switch put := r.Method == http.MethodPut; {
		case down:
			panic(http.ErrAbortHandler) // the connection ends without an answer
		case fail:
			http.Error(w, "not now", http.StatusInternalServerError)
			return
		case vague:
			w.Write([]byte("{}"))
			return
		case put && refuse:
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		case lose:
			handler.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		case put && onPut != nil:
			onPut()
		case onReload != nil && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/api/reload"):
			onReload()
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

// options are those of a service that uses the stub Hamlib and this Pat.
func (p *testPat) options(t *testing.T) Options {
	t.Helper()
	dir, _ := stubHamlib(t, "ok")
	o := testOptions(t, dir)
	env := o.Env
	o.Env = func(name string) string {
		if name == "PATCC_PAT_ADDR" {
			return p.url
		}
		return env(name)
	}
	return o
}

func newSvcWithPat(t *testing.T, config string) (*Service, *testPat) {
	t.Helper()
	p := newPat(t, config)
	s := startSvc(t, p.options(t))
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	return s, p
}

// edit changes Pat's config as an operator does in Pat itself.
func (p *testPat) edit(t *testing.T, change func(patapi.Config)) {
	t.Helper()
	c := patapi.Client{Base: p.url}
	config, err := c.Config(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	change(config)
	if err := c.PutConfig(context.Background(), config); err != nil {
		t.Fatal(err)
	}
}

func (p *testPat) rig(name string) (patapi.Rig, bool) { return patapi.Config(p.Stored()).Rig(name) }

func (p *testPat) transport(name string) any {
	return p.Stored()[name].(map[string]any)["rig"]
}

func waitPat(t *testing.T, s *Service, name, want string) RadioView {
	t.Helper()
	var last RadioView
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if last = get(t, s, name); last.Pat == want {
			return last
		}
	}
	for _, e := range s.Log("", 0) {
		t.Log(e.Radio, e.Text)
	}
	t.Fatalf("%s: Pat %q (%s), want %q", name, last.Pat, last.Detail, want)
	return last
}

// addInPat adds a radio and returns when its rig is in Pat and the add is over,
// with its wait for the reloaded Pat: what a test then does to that Pat meets no
// request of the add.
func addInPat(t *testing.T, s *Service, name string) RadioView {
	t.Helper()
	add(t, s, dummy(name))
	v := waitPat(t, s, name, "in_pat")
	s.op.Lock()
	defer s.op.Unlock()
	return v
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRigAddedAfterReady(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	before := p.Stored()
	v := addInPat(t, s, "QMX+")
	after := p.Stored()
	rigs := after["hamlib_rigs"].(map[string]any)
	want := map[string]any{"network": "tcp", "address": v.Address, "VFO": ""}
	if !reflect.DeepEqual(rigs["QMX+"], want) {
		t.Errorf("rig %v, want %v", rigs["QMX+"], want)
	}
	if after["secure_login_password"] != "hunter2" {
		t.Errorf("password %v", after["secure_login_password"])
	}
	// Nothing but that entry is different.
	delete(rigs, "QMX+")
	if got, want := asJSON(t, after), asJSON(t, before); got != want {
		t.Errorf("the config changed from\n%s\nto\n%s", want, got)
	}
	eventually(t, 5*time.Second, func() bool { return p.Reloads() == 1 })
	if f, err := store.Load(s.o.ConfigDir); err != nil || !f.Radios[0].InPat {
		t.Errorf("stored %+v, %v", f, err)
	}
	if p.Puts() != 1 || s.Pat().NeedsApply {
		t.Errorf("%d puts, %+v", p.Puts(), s.Pat())
	}
}

// The rig is added when the radio is ready, not when it is set up.
func TestRigWaitsForReady(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	in := dummy("QMX+")
	in.Port = tempDevice(t)
	unplug(t, in.Port)
	add(t, s, in)
	waitState(t, s, "QMX+", stateUnplugged)
	waitPat(t, s, "QMX+", "not_in_pat")

	// A new name before that is the name the rig gets.
	in.Name = "QMX"
	if _, err := s.EditRadio("QMX+", in, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, "QMX", stateUnplugged)
	if p.Puts() != 0 {
		t.Errorf("%d puts before the radio was ready", p.Puts())
	}
	plug(t, in.Port)
	waitPat(t, s, "QMX", "in_pat")
	if _, have := p.rig("QMX+"); have || p.Puts() != 1 {
		t.Errorf("%d puts, config %v", p.Puts(), p.Stored())
	}
}

func TestNothingWrittenWithoutAnOperatorAction(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	v := addInPat(t, s, "QMX+")
	eventually(t, 5*time.Second, func() bool { return p.Reloads() == 1 })

	// A rig that was changed in Pat is not repaired: see TestRigEditedInPatIsLeftToPat.
	for what, c := range map[string]struct {
		change func(patapi.Config)
		want   string
	}{
		"rig deleted": {func(c patapi.Config) { c.RemoveRig("QMX+") }, "not_in_pat"},
	} {
		p.edit(t, c.change)
		puts, reloads := p.Puts(), p.Reloads()
		waitPat(t, s, "QMX+", c.want)
		pid := pidOf(s, "QMX+")
		kill(t, pid) // ready once more is not the first time
		eventually(t, 5*time.Second, func() bool { return pidOf(s, "QMX+") != pid })
		waitState(t, s, "QMX+", stateReady)
		time.Sleep(200 * time.Millisecond) // several reads of the config
		if p.Puts() != puts || p.Reloads() != reloads {
			t.Errorf("%s: patcc wrote to Pat by itself", what)
		}
		if err := s.PatAddRig("QMX+"); err != nil {
			t.Fatal(err)
		}
		if got := get(t, s, "QMX+").Pat; got != "in_pat" {
			t.Errorf("%s: Pat %q after the repair", what, got)
		}
		if rig, _ := p.rig("QMX+"); rig != (patapi.Rig{Name: "QMX+", Network: "tcp", Address: v.Address}) {
			t.Errorf("%s: rig %v after the repair", what, rig)
		}
	}
	// With nothing to repair nothing is written.
	puts := p.Puts()
	if err := s.PatAddRig("QMX+"); err != nil || p.Puts() != puts {
		t.Errorf("%v, %d puts more", err, p.Puts()-puts)
	}
	wantCode(t, s.PatAddRig("no such"), "not_found")
}

func TestNameTakenInPat(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	for _, name := range []string{"Shack SDR", "shack sdr"} {
		_, err := s.AddRadio(dummy(name))
		wantCode(t, err, "name_taken")
	}
	addInPat(t, s, "QMX+")
	_, err := s.EditRadio("QMX+", dummy("Shack SDR"), true)
	wantCode(t, err, "name_taken")
	// The name of its own rig is not taken for the radio itself.
	if _, err := s.EditRadio("QMX+", dummy("qmx+"), true); err != nil {
		t.Error(err)
	}
	if _, have := p.rig("qmx+"); !have {
		t.Errorf("config %v", p.Stored())
	}
}

// The name was free when the radio was set up, and is not when it is ready.
func TestNameTakenAtFirstAdd(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	in := dummy("QMX+")
	in.Port = tempDevice(t)
	unplug(t, in.Port)
	add(t, s, in)
	p.edit(t, func(c patapi.Config) { c.SetRig("QMX+", "192.168.1.21:4532") })
	puts := p.Puts()
	plug(t, in.Port)
	waitState(t, s, "QMX+", stateReady)
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "not added to Pat") == 1 })
	v := waitPat(t, s, "QMX+", "not_in_pat")
	if !strings.Contains(v.Detail, "taken in Pat") || v.InPat {
		t.Errorf("view %+v", v)
	}
	wantCode(t, s.PatAddRig("QMX+"), "name_taken")

	// That rig is not patcc's: nothing done to the radio touches it.
	if _, err := s.Move("QMX+", 0, true); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveRadio("QMX+", true); err != nil {
		t.Fatal(err)
	}
	if rig, _ := p.rig("QMX+"); rig.Address != "192.168.1.21:4532" || p.Puts() != puts {
		t.Errorf("rig %v, %d puts more", rig, p.Puts()-puts)
	}
}

func TestOtherRigsListedAndUntouched(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	want := []patapi.Rig{{Name: "Shack SDR", Network: "tcp", Address: "192.168.1.20:4532"}}
	before := p.Stored()
	check := func(what string) {
		t.Helper()
		eventually(t, 5*time.Second, func() bool { return reflect.DeepEqual(s.Pat().OtherRigs, want) })
		got := p.Stored()["hamlib_rigs"].(map[string]any)["Shack SDR"]
		if asJSON(t, got) != asJSON(t, before["hamlib_rigs"].(map[string]any)["Shack SDR"]) {
			t.Errorf("after %s: %v", what, got)
		}
	}
	check("nothing")
	addInPat(t, s, "QMX+")
	check("add")
	if _, err := s.EditRadio("QMX+", dummy("QMX"), true); err != nil {
		t.Fatal(err)
	}
	check("rename")
	if _, err := s.Move("QMX", 0, true); err != nil {
		t.Fatal(err)
	}
	check("move")
	if err := s.RemoveRadio("QMX", true); err != nil {
		t.Fatal(err)
	}
	check("remove")
	if got, want := asJSON(t, p.Stored()), asJSON(t, before); got != want {
		t.Errorf("the config is\n%s\nnot as at first\n%s", got, want)
	}
	if p.Puts() != 4 || p.Reloads() != 4 {
		t.Errorf("%d puts, %d reloads", p.Puts(), p.Reloads())
	}
}

func TestSessionDefersReload(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "first")
	eventually(t, 5*time.Second, func() bool { return p.Reloads() == 1 })
	p.SetSession(false, true)
	add(t, s, dummy("QMX+"))
	waitPat(t, s, "QMX+", "pending")
	if v := s.Pat(); p.Puts() != 2 || p.Reloads() != 1 || !v.NeedsApply {
		t.Errorf("%d puts, %d reloads, %+v", p.Puts(), p.Reloads(), v)
	}
	if v := get(t, s, "first"); v.Pat != "in_pat" {
		t.Errorf("the other radio: Pat %q", v.Pat)
	}
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "not reloaded yet") == 1 })
	wantCode(t, s.PatApply(), "pat_session")
	p.SetSession(true, false)
	wantCode(t, s.PatApply(), "pat_session")

	p.SetSession(false, false)
	time.Sleep(200 * time.Millisecond) // several reads of the status
	if p.Reloads() != 1 || !s.Pat().NeedsApply {
		t.Error("Pat was reloaded without the operator")
	}
	if err := s.PatApply(); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX+"); p.Reloads() != 2 || s.Pat().NeedsApply || v.Pat != "in_pat" {
		t.Errorf("%d reloads, %+v, radio %q", p.Reloads(), s.Pat(), v.Pat)
	}
}

// A session that began after the last look at Pat, even during the write
// itself, is noticed.
func TestSessionIsAskedForAtTheTime(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	o.Timings.PatPoll = time.Hour
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	p.set(func(p *testPat) { p.onPut = func() { p.SetSession(true, false) } })
	add(t, s, dummy("QMX+"))
	waitPat(t, s, "QMX+", "pending")
	if p.Reloads() != 0 {
		t.Error("Pat was reloaded in a session")
	}
	p.set(func(p *testPat) { p.onPut = nil })
	p.SetSession(false, false)
	if err := s.PatApply(); err != nil {
		t.Fatal(err)
	}
	p.SetSession(false, true)
	wantCode(t, s.Restart("QMX+", false), "needs_confirm")
}

func TestRenameUpdatesPat(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	p.edit(t, func(c patapi.Config) { c["varahf"].(map[string]any)["rig"] = "QMX+" })
	v, err := s.EditRadio("QMX+", dummy("QMX"), false)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pat != "in_pat" || !v.InPat {
		t.Errorf("view %+v", v)
	}
	if _, have := p.rig("QMX+"); have {
		t.Error("the old rig is still there")
	}
	if rig, _ := p.rig("QMX"); rig.Address != v.Address || p.transport("varahf") != "QMX" || p.transport("ardop") != "Shack SDR" {
		t.Errorf("config %v", p.Stored())
	}

	// A new name and a new port at once are one write.
	puts := p.Puts()
	in := dummy("QMX+")
	in.TCPPort = testPort(t)
	if v, err = s.EditRadio("QMX", in, false); err != nil {
		t.Fatal(err)
	}
	if rig, _ := p.rig("QMX+"); rig.Address != address(in.TCPPort) || p.Puts() != puts+1 || v.Pat != "in_pat" {
		t.Errorf("rig %v, %d puts more, view %+v", rig, p.Puts()-puts, v)
	}

	// Other settings are no matter for Pat.
	in.Speed = 9600
	if _, err = s.EditRadio("QMX+", in, false); err != nil || p.Puts() != puts+1 {
		t.Errorf("%v, %d puts more", err, p.Puts()-puts)
	}
}

// Pat could not give its config when the new name was looked at, and at the write it turns
// out that another rig has it.
func TestRenameOntoAnotherRig(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	o.Timings.PatPoll = time.Hour
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	addInPat(t, s, "QMX+")
	before := asJSON(t, p.Stored())
	p.set(func(p *testPat) { p.failNext = true })
	v, err := s.EditRadio("QMX+", dummy("Shack SDR"), true)
	if err != nil {
		t.Fatal(err)
	}
	if v.InPat || v.Pat != "not_in_pat" || !strings.Contains(v.Detail, "taken in Pat") {
		t.Errorf("view %+v", v)
	}
	if after := asJSON(t, p.Stored()); after != before || p.Puts() != 1 {
		t.Errorf("%d puts, config %s", p.Puts(), after)
	}
	if logged(s, "Shack SDR", `rig "QMX+" stays in Pat`) != 1 {
		t.Errorf("log: %v", s.Log("Shack SDR", 0))
	}
}

// A rig that was deleted in Pat is not brought back by a rename, but the
// transports that still name it follow.
func TestRenameOfMissingRig(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	p.edit(t, func(c patapi.Config) {
		c.RemoveRig("QMX+")
		c["varahf"].(map[string]any)["rig"] = "QMX+"
	})
	v, err := s.EditRadio("QMX+", dummy("QMX"), false)
	if err != nil || v.Pat != "not_in_pat" {
		t.Errorf("Pat %q, %v", v.Pat, err)
	}
	if _, have := p.rig("QMX"); have || p.transport("varahf") != "QMX" {
		t.Errorf("config %v", p.Stored())
	}
	if err := s.PatAddRig("QMX"); err != nil || get(t, s, "QMX").Pat != "in_pat" {
		t.Errorf("%v, view %+v", err, get(t, s, "QMX"))
	}
}

func TestRemoveNeedsConfirmAndListsTransports(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	p.edit(t, func(c patapi.Config) { c["varahf"].(map[string]any)["rig"] = "QMX+" })
	puts := p.Puts()
	err := s.RemoveRadio("QMX+", false)
	wantCode(t, err, "needs_confirm")
	if err == nil || !strings.Contains(err.Error(), "varahf") || strings.Contains(err.Error(), "ardop") {
		t.Errorf("message %v", err)
	}
	if p.Puts() != puts || len(s.Radios()) != 1 {
		t.Error("the refusal had an effect")
	}
	if err := s.RemoveRadio("QMX+", true); err != nil {
		t.Fatal(err)
	}
	if _, have := p.rig("QMX+"); have || p.transport("varahf") != "" || p.transport("ardop") != "Shack SDR" {
		t.Errorf("config %v", p.Stored())
	}
}

func TestMoveUpdatesPat(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	old := addInPat(t, s, "QMX+")
	v, err := s.Move("QMX+", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if rig, _ := p.rig("QMX+"); v.Address == old.Address || rig.Address != v.Address || v.Pat != "in_pat" {
		t.Errorf("rig %v, view %+v", rig, v)
	}
}

// Without Hamlib the moved rigctld could not be started again.
func TestMoveNeedsHamlib(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	o := testOptions(t, dir)
	env, gone := o.Env, false
	o.Env = func(name string) string {
		if name == "PATCC_HAMLIB_DIR" && gone {
			return t.TempDir()
		}
		return env(name)
	}
	s := startSvc(t, o)
	port := add(t, s, dummy("QMX+")).TCPPort
	waitState(t, s, "QMX+", stateReady)
	pid := pidOf(s, "QMX+")
	gone = true
	wantCode(t, s.RescanHamlib(), "no_hamlib")
	_, err := s.Move("QMX+", 0, true)
	wantCode(t, err, "no_hamlib")
	if v := get(t, s, "QMX+"); v.State != stateReady || v.TCPPort != port || pidOf(s, "QMX+") != pid {
		t.Errorf("view %+v", v)
	}
}

func TestConfirmDuringSession(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	eventually(t, 5*time.Second, func() bool { return p.Reloads() == 1 })
	in := dummy("QMX+")
	in.Speed = 9600
	actions := []struct {
		what string
		do   func(confirm bool) error
	}{
		{"restart", func(c bool) error { return s.Restart("QMX+", c) }},
		{"edit", func(c bool) error { _, err := s.EditRadio("QMX+", in, c); return err }},
		{"move", func(c bool) error { _, err := s.Move("QMX+", 0, c); return err }},
		{"off", func(c bool) error { return s.SetOn("QMX+", false, c) }},
		{"remove", func(c bool) error { return s.RemoveRadio("QMX+", c) }},
	}
	before, pid := get(t, s, "QMX+").Radio, pidOf(s, "QMX+")
	for _, session := range [][2]bool{{true, false}, {false, true}} {
		p.SetSession(session[0], session[1])
		for _, a := range actions {
			err := a.do(false)
			wantCode(t, err, "needs_confirm")
			if err == nil || !strings.Contains(err.Error(), "session") {
				t.Errorf("%s: message %v", a.what, err)
			}
		}
	}
	if v := get(t, s, "QMX+"); v.Radio != before || pidOf(s, "QMX+") != pid || p.Puts() != 1 {
		t.Errorf("a refusal had an effect: %+v", v)
	}
	for _, a := range actions {
		if err := a.do(true); err != nil {
			t.Errorf("%s: %v", a.what, err)
		}
	}
	if p.Reloads() != 1 {
		t.Error("Pat was reloaded in a session")
	}
}

// A Pat that does not say whether it has a session may have one.
func TestUnknownSession(t *testing.T) {
	for what, set := range map[string]func(*testPat){
		"error":     func(p *testPat) { p.fail = "/api/status" },
		"no fields": func(p *testPat) { p.vague = true },
	} {
		t.Run(what, func(t *testing.T) {
			s, p := newSvcWithPat(t, patConfig)
			addInPat(t, s, "QMX+")
			eventually(t, 5*time.Second, func() bool { return p.Reloads() == 1 })
			p.set(set)

			in := dummy("QMX+")
			in.Speed = 9600
			for action, do := range map[string]func() error{
				"restart": func() error { return s.Restart("QMX+", false) },
				"edit":    func() error { _, err := s.EditRadio("QMX+", in, false); return err },
				"move":    func() error { _, err := s.Move("QMX+", 0, false); return err },
				"off":     func() error { return s.SetOn("QMX+", false, false) },
				"remove":  func() error { return s.RemoveRadio("QMX+", false) },
			} {
				err := do()
				wantCode(t, err, "needs_confirm")
				if err == nil || !strings.Contains(err.Error(), "does not say whether it has a session") {
					t.Errorf("%s: %v", action, err)
				}
			}

			if _, err := s.Move("QMX+", 0, true); err != nil {
				t.Fatal(err)
			}
			if p.Puts() != 2 || p.Reloads() != 1 || !s.Pat().NeedsApply {
				t.Errorf("%d puts, %d reloads, %+v", p.Puts(), p.Reloads(), s.Pat())
			}
			wantCode(t, s.PatApply(), "pat_refused", "pat_unreachable")
			if p.Reloads() != 1 || !s.Pat().NeedsApply {
				t.Error("Pat was reloaded without a status that shows no session")
			}
			p.set(func(p *testPat) { p.fail, p.vague = "", false })
			if err := s.PatApply(); err != nil || p.Reloads() != 2 {
				t.Errorf("%v, %d reloads", err, p.Reloads())
			}
		})
	}
}

// Something that listens at Pat's address and is silent may be a busy Pat;
// where nothing listens there is no session.
func TestRestartBesideASilentPat(t *testing.T) {
	for _, listening := range []bool{true, false} {
		dir, _ := stubHamlib(t, "ok")
		o := testOptions(t, dir)
		addr := address(testPort(t))
		o.Env = withEnv(o.Env, map[string]string{"PATCC_PAT_ADDR": "http://" + addr})
		if listening {
			silent(t, addr)
		}
		s := startSvc(t, o)
		s.mu.Lock()
		s.file.Radios = append(s.file.Radios, store.Radio{Name: "QMX", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testPort(t)})
		s.mu.Unlock()
		s.startIdle("test")
		waitState(t, s, "QMX", stateReady)
		pid := pidOf(s, "QMX")
		err := s.Restart("QMX", false)
		if !listening {
			if err != nil || pidOf(s, "QMX") == pid {
				t.Errorf("nothing listens: %v", err)
			}
			continue
		}
		wantCode(t, err, "needs_confirm")
		if pidOf(s, "QMX") != pid {
			t.Error("restarted without confirm")
		}
	}
}

func TestPatUnreachable(t *testing.T) {
	dir, _ := stubHamlib(t, "ok")
	s := newSvc(t, dir)
	add(t, s, dummy("QMX+"))
	waitState(t, s, "QMX+", stateReady)
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "not added to Pat") == 1 })
	if v := get(t, s, "QMX+"); v.Pat != "unknown" || v.InPat {
		t.Errorf("view %+v", v)
	}
	if v := s.Pat(); v.Reachable || v.Addr != "http://127.0.0.1:1" || v.OtherRigs == nil || v.Output == nil {
		t.Errorf("%+v", v)
	}
	wantCode(t, s.PatAddRig("QMX+"), "pat_unreachable")
	wantCode(t, s.PatApply(), "pat_unreachable")
	if n := logged(s, "", "cannot be reached"); n != 2 { // the reader's line and the radio's
		t.Errorf("%d lines: %v", n, s.Log("", 0))
	}
}

// What was missed while Pat was away is not made up for by itself.
func TestNothingIsQueuedForPat(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	down := func(is bool) {
		t.Helper()
		p.set(func(p *testPat) { p.down = is })
		eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable != is })
	}
	for _, name := range []string{"moved", "renamed", "removed"} {
		addInPat(t, s, name)
	}
	eventually(t, 5*time.Second, func() bool { return p.Reloads() == 3 })
	before := asJSON(t, p.Stored())

	down(true)
	add(t, s, dummy("new"))
	eventually(t, 5*time.Second, func() bool { return logged(s, "new", "not added to Pat") == 1 })
	// This Pat takes connections and answers none, so these need confirm.
	if v, err := s.Move("moved", 0, true); err != nil || v.Pat != "unknown" {
		t.Errorf("Pat %q, %v", v.Pat, err)
	}
	if _, err := s.EditRadio("renamed", dummy("Shack SDR"), true); err != nil {
		t.Error(err)
	}
	if err := s.RemoveRadio("removed", true); err != nil {
		t.Error(err)
	}
	for _, c := range [][2]string{
		{"moved", "in Pat not changed"}, {"Shack SDR", `rig "renamed" stays in Pat`}, {"removed", "stays in Pat"},
	} {
		if logged(s, c[0], c[1]) != 1 {
			t.Errorf("no line %q for %s: %v", c[1], c[0], s.Log(c[0], 0))
		}
	}

	down(false)
	waitPat(t, s, "new", "not_in_pat")
	waitPat(t, s, "moved", "differs")
	// The rig that has the new name is the operator's own.
	if v := waitPat(t, s, "Shack SDR", "not_in_pat"); !strings.Contains(v.Detail, "taken in Pat") {
		t.Errorf("detail %q", v.Detail)
	}
	wantCode(t, s.PatAddRig("Shack SDR"), "name_taken")
	var others []string
	for _, rig := range s.Pat().OtherRigs {
		others = append(others, rig.Name)
	}
	if want := []string{"Shack SDR", "removed", "renamed"}; !slices.Equal(others, want) {
		t.Errorf("other rigs %q, want %q", others, want)
	}
	time.Sleep(200 * time.Millisecond)
	if after := asJSON(t, p.Stored()); after != before || p.Puts() != 3 || p.Reloads() != 3 {
		t.Errorf("%d puts, %d reloads, config\n%s\nbefore\n%s", p.Puts(), p.Reloads(), after, before)
	}
	for _, name := range []string{"new", "moved"} {
		if err := s.PatAddRig(name); err != nil || get(t, s, name).Pat != "in_pat" {
			t.Errorf("%s: %v, %+v", name, err, get(t, s, name))
		}
	}
}

func TestPutRefusedIsReported(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	p.set(func(p *testPat) { p.refuse = true })
	add(t, s, dummy("QMX+"))
	eventually(t, 5*time.Second, func() bool { return strings.Contains(get(t, s, "QMX+").Detail, "refused") })
	if v := get(t, s, "QMX+"); v.Pat != "not_in_pat" || v.InPat || v.State != stateReady {
		t.Errorf("view %+v", v)
	}
	wantCode(t, s.PatAddRig("QMX+"), "pat_refused")
	if p.Reloads() != 0 || s.Pat().NeedsApply {
		t.Error("a reload although nothing was written")
	}
	p.set(func(p *testPat) { p.refuse = false })
	if err := s.PatAddRig("QMX+"); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX+"); v.Pat != "in_pat" || v.Detail != "" {
		t.Errorf("view %+v", v)
	}
}

func TestEveryPatWriteIsLogged(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	check := func(radio, write string, n int) {
		t.Helper()
		eventually(t, 5*time.Second, func() bool { return p.Reloads() == n && logged(s, "", "Pat reloaded") == n })
		if logged(s, radio, write) != 1 || logged(s, radio, `Pat reloaded for rig "`+radio+`"`) == 0 || p.Puts() != n {
			t.Errorf("%d puts, log of %s: %v", p.Puts(), radio, s.Log(radio, 0))
		}
	}
	v := addInPat(t, s, "QMX+")
	check("QMX+", `rig "QMX+" in Pat set to `+v.Address, 1)
	v, err := s.Move("QMX+", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	check("QMX+", `rig "QMX+" in Pat set to `+v.Address, 2)
	if _, err := s.EditRadio("QMX+", dummy("QMX"), false); err != nil {
		t.Fatal(err)
	}
	check("QMX", `rig "QMX+" in Pat renamed to "QMX"`, 3)
	if err := s.RemoveRadio("QMX", true); err != nil {
		t.Fatal(err)
	}
	check("QMX", `rig "QMX" removed from Pat`, 4)
}

// A radio stored by an earlier run is not added to Pat by a start of patcc.
func TestStartWritesNothing(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	err := store.Save(o.ConfigDir, store.File{Radios: []store.Radio{
		{Name: "QMX+", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testPort(t)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s := startSvc(t, o)
	waitState(t, s, "QMX+", stateReady)
	waitPat(t, s, "QMX+", "not_in_pat")
	time.Sleep(200 * time.Millisecond)
	if p.Puts() != 0 || p.Reloads() != 0 {
		t.Errorf("%d puts, %d reloads", p.Puts(), p.Reloads())
	}
}

// Close comes while the reader and a radio's first add wait for a Pat that does
// not answer.
func TestCloseDuringPatRequest(t *testing.T) {
	asked := make(chan struct{}, 100)
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(silent.Close)
	p := &testPat{url: silent.URL}
	o := p.options(t)
	s := startSvc(t, o)
	<-asked // the reader
	s.mu.Lock()
	s.file.Radios = []store.Radio{{Name: "QMX+", Kind: "serial", Model: 1, Keying: "cat", On: true, TCPPort: testPort(t)}}
	s.pat.first["QMX+"] = true
	s.mu.Unlock()
	s.start("QMX+", "test")
	waitState(t, s, "QMX+", stateReady) // Radios answers although Pat does not
	<-asked                             // the first add
	began := time.Now()
	s.Close()
	s.Close()
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("Close took %v", took)
	}
}

// Pat takes the new config, but its answer is lost.
func TestLostAnswerToPut(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	p.set(func(p *testPat) { p.lose = true })

	v := addInPat(t, s, "QMX+")
	if !v.InPat || p.Puts() != 1 || p.Reloads() != 1 || logged(s, "QMX+", "not added") != 0 {
		t.Errorf("add: %d puts, %d reloads, %v", p.Puts(), p.Reloads(), s.Log("QMX+", 0))
	}
	v, err := s.Move("QMX+", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pat != "in_pat" || p.Puts() != 2 || p.Reloads() != 2 || logged(s, "QMX+", "not changed") != 0 {
		t.Errorf("move: view %+v, %d puts, %d reloads", v, p.Puts(), p.Reloads())
	}
	if v, err = s.EditRadio("QMX+", dummy("QMX"), false); err != nil {
		t.Fatal(err)
	}
	if !v.InPat || v.Pat != "in_pat" || p.Reloads() != 3 || logged(s, "QMX", "stays in Pat") != 0 {
		t.Errorf("rename: view %+v, %v", v, s.Log("QMX", 0))
	}
	if err := s.RemoveRadio("QMX", true); err != nil {
		t.Fatal(err)
	}
	if p.Puts() != 4 || p.Reloads() != 4 || logged(s, "QMX", "stays in Pat") != 0 {
		t.Errorf("remove: %d puts, %d reloads, %v", p.Puts(), p.Reloads(), s.Log("QMX", 0))
	}
}

func TestUnknownOutcomeOfFirstAdd(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	p.set(func(p *testPat) { p.lose, p.thenDown = true, true })
	add(t, s, dummy("QMX+"))
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "not known whether") == 1 })
	if logged(s, "QMX+", "not added") != 0 || !s.Pat().NeedsApply {
		t.Errorf("%+v, log %v", s.Pat(), s.Log("QMX+", 0))
	}
	p.set(func(p *testPat) { p.lose, p.thenDown, p.down = false, false, false })
	v := waitPat(t, s, "QMX+", "not_in_pat")
	if strings.Contains(v.Detail, "taken in Pat") || v.Detail == "" {
		t.Errorf("detail %q", v.Detail)
	}
	time.Sleep(200 * time.Millisecond)
	if p.Puts() != 1 || p.Reloads() != 0 || get(t, s, "QMX+").InPat {
		t.Error("something was done without the operator")
	}
	if err := s.PatAddRig("QMX+"); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX+"); !v.InPat || v.Pat != "in_pat" || p.Puts() != 1 || p.Reloads() != 1 {
		t.Errorf("view %+v, %d puts, %d reloads", v, p.Puts(), p.Reloads())
	}
}

// Only the very entry that patcc sent is taken for its own.
func TestUnknownOutcomeAndAnotherRig(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	p.set(func(p *testPat) { p.lose, p.thenDown = true, true })
	v := add(t, s, dummy("QMX+"))
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "not known whether") == 1 })
	p.set(func(p *testPat) { p.lose, p.thenDown, p.down = false, false, false })
	for _, field := range [][2]string{{"address", "192.168.1.21:4532"}, {"network", "unix"}, {"VFO", "A"}} {
		p.edit(t, func(c patapi.Config) {
			c.SetRig("QMX+", v.Address)
			c["hamlib_rigs"].(map[string]any)["QMX+"].(map[string]any)[field[0]] = field[1]
		})
		puts := p.Puts()
		wantCode(t, s.PatAddRig("QMX+"), "name_taken")
		if p.Puts() != puts {
			t.Errorf("%s: another rig was changed", field[0])
		}
	}
}

// What was read before a write of unknown outcome is not shown after it.
func TestUnknownOutcomeHidesOldConfig(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	o.Timings.PatPoll = time.Hour
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	addInPat(t, s, "QMX+")
	p.set(func(p *testPat) { p.lose, p.thenDown = true, true })
	if v, err := s.Move("QMX+", 0, false); err != nil || v.Pat != "unknown" {
		t.Errorf("Pat %q, %v", v.Pat, err)
	}
}

func TestUnknownOutcomeOfMove(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	p.set(func(p *testPat) { p.lose, p.thenDown = true, true })
	if _, err := s.Move("QMX+", 0, false); err != nil {
		t.Fatal(err)
	}
	if logged(s, "QMX+", "not known whether") != 1 || logged(s, "QMX+", "not changed") != 0 || !s.Pat().NeedsApply {
		t.Errorf("%+v, log %v", s.Pat(), s.Log("QMX+", 0))
	}
	p.set(func(p *testPat) { p.lose, p.thenDown, p.down = false, false, false })
	waitPat(t, s, "QMX+", "pending")
	if p.Reloads() != 1 {
		t.Error("Pat was reloaded without the operator")
	}
	if err := s.PatAddRig("QMX+"); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX+"); v.Pat != "in_pat" || p.Puts() != 2 || p.Reloads() != 2 || s.Pat().NeedsApply {
		t.Errorf("view %+v, %d puts, %d reloads", v, p.Puts(), p.Reloads())
	}
}

func TestOwedReloadSurvivesRestart(t *testing.T) {
	p := newPat(t, patConfig)
	o := p.options(t)
	s := startSvc(t, o)
	eventually(t, 5*time.Second, func() bool { return s.Pat().Reachable })
	p.SetSession(false, true)
	add(t, s, dummy("QMX+"))
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "not reloaded yet") == 1 })
	s.Close()
	stored := func() bool {
		f, err := store.Load(o.ConfigDir)
		if err != nil {
			t.Fatal(err)
		}
		return f.PatReloadOwed
	}
	if !stored() {
		t.Error("not stored")
	}

	p.SetSession(false, false)
	s = startSvc(t, o)
	if !s.Pat().NeedsApply {
		t.Error("forgotten by the restart")
	}
	waitPat(t, s, "QMX+", "pending")
	if p.Reloads() != 0 {
		t.Error("Pat was reloaded without the operator")
	}
	if err := s.PatApply(); err != nil {
		t.Fatal(err)
	}
	if get(t, s, "QMX+").Pat != "in_pat" || s.Pat().NeedsApply || stored() || p.Reloads() != 1 {
		t.Errorf("%+v, stored %v, %d reloads", s.Pat(), stored(), p.Reloads())
	}
}

func TestErrorAnswersOfPat(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	p.edit(t, func(c patapi.Config) { c.RemoveRig("QMX+") })
	for _, request := range []string{"PUT /api/config", "GET /api/config"} {
		p.set(func(p *testPat) { p.fail = request })
		err := s.PatAddRig("QMX+")
		wantCode(t, err, "pat_refused")
		if err == nil || !strings.Contains(err.Error(), "500") {
			t.Errorf("%s: message %v", request, err)
		}
	}
	// Pat answers, although not with its config.
	eventually(t, 5*time.Second, func() bool { return strings.Contains(get(t, s, "QMX+").Detail, "GET /api/config") })
	if v := s.Pat(); !v.Reachable {
		t.Errorf("%+v", v)
	}
	if v := get(t, s, "QMX+"); v.Pat != "unknown" || !strings.Contains(v.Detail, "500") {
		t.Errorf("view %+v", v)
	}
	// Without the status the rigs are known all the same.
	p.set(func(p *testPat) { p.fail = "/api/status" })
	v := waitPat(t, s, "QMX+", "not_in_pat")
	if !s.Pat().Reachable || !strings.Contains(v.Detail, "GET /api/status") {
		t.Errorf("%+v, view %+v", s.Pat(), v)
	}
	wantCode(t, s.PatApply(), "pat_refused")
}

// Close waits for an action that is writing to Pat, so that the log has it.
func TestCloseWaitsForAction(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	addInPat(t, s, "QMX+")
	writing, goOn := make(chan struct{}), make(chan struct{})
	p.set(func(p *testPat) { p.onPut = func() { close(writing); <-goOn } })
	moved := make(chan error, 1)
	go func() { _, err := s.Move("QMX+", 0, false); moved <- err }()
	<-writing
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
		t.Error("Close did not wait")
	case <-time.After(300 * time.Millisecond):
	}
	close(goOn)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs")
	}
	if err := <-moved; err != nil {
		t.Error(err)
	}
	data, err := os.ReadFile(filepath.Join(s.o.StateDir, "patcc.log"))
	if err != nil || strings.Count(string(data), "Pat reloaded for rig") != 2 {
		t.Errorf("log file %s, %v", data, err)
	}
}

// Close while an action waits for a supervisor to stop.
func TestCloseDuringStop(t *testing.T) {
	dir, _ := stubHamlib(t, "silent")
	s := newSvc(t, dir)
	add(t, s, dummy("QMX+"))
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "rigctld started") == 1 })
	// The stop is slow only once the rigctld takes connections: until then
	// the question about keying is refused at once and the stop is over
	// before Close is called.
	listening(t, get(t, s, "QMX+").Address)
	off := make(chan struct{})
	go func() { s.SetOn("QMX+", false, true); close(off) }()
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "switched off") >= 1 })
	closed := make(chan struct{})
	go func() { s.Close(); s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close hangs")
	}
	<-off
}

func TestOwnRigThatCannotBeStored(t *testing.T) {
	s, p := newSvcWithPat(t, patConfig)
	aside := s.o.ConfigDir + "-aside"
	p.set(func(p *testPat) {
		p.onPut = func() { // from now on the file cannot be saved
			if os.Rename(s.o.ConfigDir, aside) == nil {
				os.WriteFile(s.o.ConfigDir, nil, 0o600)
			}
		}
	})
	add(t, s, dummy("QMX+"))
	eventually(t, 5*time.Second, func() bool { return logged(s, "QMX+", "could not store") == 1 })
	if logged(s, "QMX+", "not added to Pat")+logged(s, "QMX+", "stays in Pat") != 0 {
		t.Errorf("the log contradicts itself: %v", s.Log("QMX+", 0))
	}
	// Once the file can be saved the operator can put that right.
	if err := os.Remove(s.o.ConfigDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, s.o.ConfigDir); err != nil {
		t.Fatal(err)
	}
	if err := s.PatAddRig("QMX+"); err != nil {
		t.Fatal(err)
	}
	if v := get(t, s, "QMX+"); !v.InPat || v.Pat != "in_pat" || p.Puts() != 1 {
		t.Errorf("view %+v, %d puts", v, p.Puts())
	}
}
