package httpapi_test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AC8L/patcc/internal/fakepat"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/testkit"
	"github.com/AC8L/patcc/internal/xara"
)

// Devices of the list that the stand-in xara prints.
const (
	capture  = "AppleUSBAudioEngine:QRP Labs:QMX Transceiver:2110000:3"
	playback = "AppleUSBAudioEngine:C-Media Electronics Inc.:USB PnP Sound Device:2112000:2,1"
)

// radioName has what a path must escape, and what it need not.
const radioName = "QMX+ (my shack)"

// newXaraAPI is newAPI with a stand-in xara on the PATH and a radio that is a
// rig in Pat.
func newXaraAPI(t *testing.T) *api {
	t.Helper()
	if _, has := xara.AudioSystem(runtime.GOOS); !has {
		t.Skip("XARA has no sound system here")
	}
	x := testkit.NewXara(t, testkit.XaraOptions{})
	a := newAPI(t, testkit.RigOK, `{"mycall":"N0CALL"}`, func(o *service.Options) {
		o.LookPath = func(string) (string, error) { return x.Path, nil }
	})
	a.into(201, "POST", "/api/radios", dummy(radioName), nil)
	eventually(t, func() bool { return a.state().Radios[0].State == "ready" && a.hasRig(radioName) })
	return a
}

// newBody binds XARA to a radio.
func newBody(mode, radio string) string {
	data, _ := json.Marshal(map[string]string{
		"modem": "xara", "mode": mode, "radio": radio, "capture": capture, "playback": playback,
	})
	return string(data)
}

func bindingPath(mode, radio string, more ...string) string {
	return "/api/bindings/xara/" + mode + "/" + url.PathEscape(radio) + strings.Join(more, "")
}

// modems is what the state says of them.
type modems struct {
	Bindings   []service.BindingView  `json:"bindings"`
	PatEntries []service.PatEntryView `json:"pat_entries"`
	Xara       service.XaraView       `json:"xara"`
}

func (a *api) modems() (m modems) {
	a.t.Helper()
	a.into(200, "GET", "/api/state", "", &m)
	return m
}

func TestAudio(t *testing.T) {
	a := newXaraAPI(t)
	data := a.into(200, "GET", "/api/audio", "", nil)
	for _, want := range []string{
		`"capture":[{"id":"` + capture + `","name":"QMX Transceiver"},`,
		`"playback":[{"id":"` + playback + `","name":"USB PnP Sound Device"},`,
	} {
		if !strings.Contains(data, want) {
			t.Errorf("no %s in %s", want, data)
		}
	}
}

func TestAudioWithoutXaraIsRefused(t *testing.T) {
	a := newAPI(t, testkit.RigOK, `{}`, nil)
	a.refused(400, "invalid", "GET", "/api/audio", "")
}

func TestBindingAddShowChangeRemove(t *testing.T) {
	a := newXaraAPI(t)
	var v service.BindingView
	data := a.into(201, "POST", "/api/bindings", newBody("varafm", radioName), &v)
	if v.Modem != "xara" || v.Mode != "varafm" || v.Radio != radioName || v.Capture != capture ||
		v.CaptureName != "QMX Transceiver" || v.FMWidth != "wide" || !v.FirstHint {
		t.Errorf("added %+v", v)
	}
	for _, want := range []string{`"capture_name":`, `"playback_name":`, `"fm_width":"wide"`, `"drive_most":`,
		`"pat_listening":false`, `"used_by_pat":false`, `"first_hint":true`, `"command":[]`, `"output":[]`} {
		if !strings.Contains(data, want) {
			t.Errorf("no %s in %s", want, data)
		}
	}

	a.into(200, "PUT", bindingPath("varafm", radioName),
		`{"drive":"-7","fm_width":"narrow","extra":"","registered":true}`, &v)
	if v.Drive != "-7" || v.FMWidth != "narrow" || !v.Registered || v.Capture != capture || v.Playback != playback {
		t.Errorf("changed %+v", v)
	}
	a.into(200, "PUT", bindingPath("varafm", radioName), `{"drive":""}`, &v)
	if v.Drive != "" || v.FMWidth != "narrow" || !v.Registered {
		t.Errorf("drive cleared %+v", v)
	}
	v = service.BindingView{}
	a.into(200, "GET", bindingPath("varafm", radioName), "", &v)
	if v.Radio != radioName || v.FMWidth != "narrow" {
		t.Errorf("shown %+v", v)
	}

	a.refused(409, "needs_confirm", "DELETE", bindingPath("varafm", radioName), "")
	if status, body := a.send("DELETE", bindingPath("varafm", radioName, "?confirm=1"), ""); status != 204 || body != "" {
		t.Errorf("DELETE: %d %q", status, body)
	}
	if got := a.modems().Bindings; len(got) != 0 {
		t.Errorf("bindings %+v", got)
	}
}

// Spaces around a name do no harm, and the answer is about the binding that the
// request was for.
func TestBindingNamesAreTrimmed(t *testing.T) {
	a := newXaraAPI(t)
	var v service.BindingView
	a.into(201, "POST", "/api/bindings", newBody(" varahf ", " "+radioName+" "), &v)
	if v.Radio != radioName || v.Mode != "varahf" {
		t.Errorf("added %+v", v)
	}
	padded := "/api/bindings/" + url.PathEscape(" xara") + "/" + url.PathEscape("varahf ") + "/" + url.PathEscape(" "+radioName+" ")
	v = service.BindingView{}
	a.into(200, "PUT", padded, `{"drive":"-7"}`, &v)
	if v.Radio != radioName || v.Drive != "-7" {
		t.Errorf("changed %+v", v)
	}
	v = service.BindingView{}
	a.into(200, "GET", padded, "", &v)
	if v.Radio != radioName {
		t.Errorf("shown %+v", v)
	}
	if status, body := a.send("DELETE", padded+"?confirm=1", ""); status != 204 {
		t.Errorf("DELETE: %d %q", status, body)
	}
	if got := a.modems().Bindings; len(got) != 0 {
		t.Errorf("bindings %+v", got)
	}
}

func TestBindingRefusalIs4xxWithReason(t *testing.T) {
	a := newXaraAPI(t)
	// What is not there is not added by a change.
	a.refused(404, "not_found", "PUT", bindingPath("varahf", radioName), `{"drive":"-7"}`)
	a.refused(404, "not_found", "PUT", bindingPath("varahf", radioName),
		`{"capture":"`+capture+`","playback":"`+playback+`"}`)
	a.refused(404, "not_found", "PUT", "/api/bindings/nope/varahf/x", `{}`)
	a.refused(404, "not_found", "GET", bindingPath("varahf", radioName), "")
	a.refused(404, "not_found", "DELETE", bindingPath("varahf", radioName, "?confirm=1"), "")
	a.refused(404, "not_found", "POST", "/api/bindings", newBody("varahf", "nobody"))
	a.refused(400, "invalid", "POST", "/api/bindings", newBody("pactor", radioName))
	a.refused(400, "invalid", "POST", "/api/bindings", `{"modem":"xara","mode":"varahf","radio":"`+radioName+`"}`)
	for _, body := range []string{"", "null", `{"nope":1}`} {
		a.refused(400, "invalid", "POST", "/api/bindings", body)
	}
	a.refused(400, "invalid", "POST", "/api/pat/use", `{"nope":1}`)
	a.refused(404, "not_found", "POST", "/api/pat/use", `{"mode":"varahf","modem":"xara","radio":"`+radioName+`"}`)
	a.refused(404, "not_found", "POST", "/api/modems/nope/varahf/stop", "")
	a.refused(400, "invalid", "POST", "/api/modems/xara/varahf/stop", "")
	if got := a.modems().Bindings; len(got) != 0 {
		t.Fatalf("bindings %+v", got)
	}

	a.into(201, "POST", "/api/bindings", newBody("varahf", radioName), nil)
	a.refused(409, "name_taken", "POST", "/api/bindings", newBody("varahf", radioName))
	a.refused(409, "name_taken", "POST", "/api/bindings", newBody("varahf", " "+radioName+" "))
	// The path names the binding: its names are not taken from the body.
	a.refused(400, "invalid", "PUT", bindingPath("varahf", radioName), `{"radio":"x"}`)
	a.refused(400, "invalid", "PUT", bindingPath("varahf", radioName), `{"capture":"no such device"}`)
	a.refused(400, "invalid", "PUT", bindingPath("varahf", radioName), `{"fm_width":"wide"}`)
}

func TestPatUseOverHTTP(t *testing.T) {
	a := newXaraAPI(t)
	a.into(201, "POST", "/api/bindings", newBody("varahf", radioName), nil)
	eventually(t, func() bool { return a.state().Pat.Reachable })
	body := `{"mode":"varahf","modem":"xara","radio":"` + radioName + `"}`
	data := a.into(200, "POST", "/api/pat/use", body, nil)
	if !strings.Contains(data, `"mode":"varahf"`) {
		t.Errorf("answer %s", data)
	}
	want := service.PatEntryView{Mode: "varahf", Addr: a.o.Env("PATCC_XARA_HF_ADDR"), Rig: radioName,
		Modem: "xara", Radio: radioName, Conflict: []string{}}
	eventually(t, func() bool {
		got := a.modems().PatEntries
		return len(got) == 1 && got[0].Radio == want.Radio && got[0].Addr == want.Addr && got[0].Rig == want.Rig
	})
	data = a.into(200, "GET", "/api/state", "", nil)
	for _, field := range []string{`"ptt_ctrl":false`, `"conflict":[]`, `"listen_error":""`, `"owed":false`, `"used_by_pat":true`} {
		if !strings.Contains(data, field) {
			t.Errorf("no %s in %s", field, data)
		}
	}
}

func TestStopNeedsConfirmInSession(t *testing.T) {
	a := newXaraAPI(t)
	a.into(201, "POST", "/api/bindings", newBody("varahf", radioName), nil)
	eventually(t, func() bool { return a.state().Pat.Reachable })
	a.into(200, "POST", "/api/pat/use", `{"mode":"varahf","modem":"xara","radio":"`+radioName+`"}`, nil)

	// patcc listens a moment after the binding is there.
	var pat *fakepat.VaraClient
	eventually(t, func() bool {
		var err error
		pat, err = fakepat.DialVara(a.o.Env("PATCC_XARA_HF_ADDR"), "varahf", "N0CALL", 10*time.Second)
		return err == nil
	})
	t.Cleanup(pat.Close)
	if err := pat.Connect("W1AW"); err != nil {
		t.Fatal(err)
	}

	var v service.BindingView
	a.into(200, "GET", bindingPath("varahf", radioName), "", &v)
	if !v.Session || v.Peer != "W1AW" || len(v.Command) == 0 || !strings.HasPrefix(v.Page, ":") {
		t.Errorf("in a session: %+v", v)
	}
	// The state has no command and output, and says so with empty lists.
	got := a.modems().Bindings
	if len(got) != 1 || got[0].Command == nil || len(got[0].Command) != 0 || got[0].Output == nil || len(got[0].Output) != 0 {
		t.Errorf("state %+v", got)
	}

	a.refused(409, "needs_confirm", "POST", "/api/modems/xara/varahf/stop", "")
	a.refused(409, "needs_confirm", "PUT", bindingPath("varahf", radioName), `{"drive":"-7"}`)
	a.refused(409, "needs_confirm", "DELETE", bindingPath("varahf", radioName), "")
	select {
	case <-pat.Closed():
		t.Fatal("Pat's connection was closed without confirmation")
	default:
	}
	if status, body := a.send("POST", "/api/modems/xara/varahf/stop?confirm=1", ""); status != 204 || body != "" {
		t.Errorf("stop: %d %q", status, body)
	}
	select {
	case <-pat.Closed():
	case <-time.After(10 * time.Second):
		t.Fatal("Pat's connection was not closed")
	}
}

func TestStateHoldsBindings(t *testing.T) {
	a := newXaraAPI(t)
	state := func(wants ...string) {
		t.Helper()
		data := a.into(200, "GET", "/api/state", "", nil)
		for _, want := range wants {
			if !strings.Contains(data, want) {
				t.Errorf("no %s in %s", want, data)
			}
		}
	}
	// Without a binding xara is not asked for its version.
	state(`"bindings":[]`, `"pat_entries":[]`, `"version":"","drive_max":false,"carried":false,"available":true,"error":"","asking":false`)
	a.into(201, "POST", "/api/bindings", newBody("varahf", radioName), nil)
	eventually(t, func() bool { return !a.modems().Xara.Asking })
	state(`"version":"1.3.0","drive_max":true,"carried":false,"available":true,"error":"","asking":false`)
	a.into(201, "POST", "/api/bindings", newBody("varafm", radioName), nil)
	m := a.modems()
	var modes []string
	for _, b := range m.Bindings {
		modes = append(modes, b.Mode)
	}
	if !slices.Equal(modes, []string{"varahf", "varafm"}) || len(m.PatEntries) != 2 || m.Xara.Path == "" || m.Xara.Error != "" {
		t.Errorf("state %+v", m)
	}
}

// A state request waits for nothing, also not for a program xara that is slow to
// tell of itself.
func TestStateDoesNotWaitForXara(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the program here is a shell script")
	}
	slow := filepath.Join(t.TempDir(), "xara")
	script := "#!/bin/sh\ncase $1 in --version) sleep 5; echo 'xara 1.3.0';; esac\n"
	if err := os.WriteFile(slow, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	a := newAPI(t, testkit.RigOK, `{}`, func(o *service.Options) {
		o.LookPath = func(string) (string, error) { return slow, nil }
		file := store.File{
			Radios:   []store.Radio{{Name: "D", Kind: "serial", Model: 1, Keying: "cat", TCPPort: testkit.FreePort(t)}},
			Bindings: []store.Binding{{Modem: "xara", Mode: "varahf", Radio: "D", Capture: capture, Playback: playback}},
		}
		if err := store.Save(o.ConfigDir, file); err != nil {
			t.Fatal(err)
		}
	})
	began := time.Now()
	data := a.into(200, "GET", "/api/state", "", nil)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the state took %v", took)
	}
	if !strings.Contains(data, `"asking":true`) {
		t.Errorf("no asking in %s", data)
	}
}

func TestBindingRoutesRefuseOtherOrigin(t *testing.T) {
	a := newXaraAPI(t)
	a.into(201, "POST", "/api/bindings", newBody("varahf", radioName), nil)
	for _, r := range []struct{ method, path, body string }{
		{"POST", "/api/bindings", newBody("varafm", radioName)},
		{"PUT", bindingPath("varahf", radioName), `{"drive":"-7"}`},
		{"DELETE", bindingPath("varahf", radioName, "?confirm=1"), ""},
		{"POST", "/api/modems/xara/varahf/stop?confirm=1", ""},
		{"POST", "/api/pat/use", `{"mode":"varahf","modem":"xara","radio":"` + radioName + `"}`},
	} {
		status, body := a.send(r.method, r.path, r.body,
			"Origin", "http://evil.example", "Sec-Fetch-Site", "cross-site")
		if status != 403 || !strings.Contains(body, `"code":"forbidden"`) {
			t.Errorf("%s %s: %d %s", r.method, r.path, status, body)
		}
	}
	if got := a.modems().Bindings; len(got) != 1 || got[0].Drive != "" || got[0].UsedByPat {
		t.Errorf("bindings %+v", got)
	}
}
