// Package httpapi serves patcc's JSON API and the files of its page. It holds no
// rules of its own: each request is one call of the service.
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/eventlog"
	"github.com/AC8L/patcc/internal/install"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/web"
	"github.com/AC8L/patcc/internal/xara"
)

const (
	maxBody      = 64 << 10
	defaultLines = 100 // of the log
	maxLines     = 1000
)

type server struct {
	svc     *service.Service
	version string
}

type state struct {
	Version       string                 `json:"version"`
	Hamlib        hamlibState            `json:"hamlib"`
	Hamlibs       []service.HamlibView   `json:"hamlibs"`
	Components    []carried.Component    `json:"components"`
	CarriedDir    string                 `json:"carried_dir"`
	Pat           service.PatView        `json:"pat"`
	Radios        []service.RadioView    `json:"radios"`
	Bindings      []service.BindingView  `json:"bindings"`
	PatEntries    []service.PatEntryView `json:"pat_entries"`
	Xara          service.XaraView       `json:"xara"`
	OpenToNetwork bool                   `json:"open_to_network"`
	LogError      string                 `json:"log_error"`
}

type hamlibState struct {
	Dir     string `json:"dir"`
	Version string `json:"version"`
	Build   string `json:"build"` // what Hamlib says of itself after the version
	Error   string `json:"error"`
}

type model struct {
	ID     int    `json:"id"`
	Mfg    string `json:"mfg"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// New serves the API of svc and the page. version is patcc's own.
//
// An action can take the better part of a minute: it may have to stop a program,
// wait for Pat to return after a reload, and wait for another action before that.
// A server using this handler must therefore set no WriteTimeout.
func New(svc *service.Service, version string) http.Handler {
	hostname, _ := os.Hostname() // without it, an address or localhost still does
	return newHandler(svc, version, hostname)
}

// newHandler is New on a machine called hostname.
func newHandler(svc *service.Service, version, hostname string) http.Handler {
	s := server{svc: svc, version: version}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/models", s.models)
	mux.HandleFunc("GET /api/ports", s.ports)
	mux.HandleFunc("POST /api/radios", s.add)
	mux.HandleFunc("PUT /api/radios/{name}", s.edit)
	mux.HandleFunc("DELETE /api/radios/{name}", s.remove)
	mux.HandleFunc("POST /api/radios/{name}/on", s.setOn(true))
	mux.HandleFunc("POST /api/radios/{name}/off", s.setOn(false))
	mux.HandleFunc("POST /api/radios/{name}/restart", s.restart)
	mux.HandleFunc("POST /api/radios/{name}/move", s.move)
	mux.HandleFunc("GET /api/radios/{name}/output", s.output)
	mux.HandleFunc("POST /api/radios/{name}/pat", s.addToPat)
	mux.HandleFunc("POST /api/pat/apply", s.patAction(func(*http.Request) error { return svc.PatApply() }))
	mux.HandleFunc("POST /api/pat/start", s.patAction(func(*http.Request) error { return svc.PatStart() }))
	mux.HandleFunc("POST /api/pat/stop", s.patAction(func(r *http.Request) error { return svc.PatStop(confirmed(r)) }))
	mux.HandleFunc("GET /api/audio", s.audio)
	mux.HandleFunc("POST /api/bindings", s.bind)
	mux.HandleFunc("GET /api/bindings/{modem}/{mode}/{radio}", s.showBinding)
	mux.HandleFunc("PUT /api/bindings/{modem}/{mode}/{radio}", s.editBinding)
	mux.HandleFunc("DELETE /api/bindings/{modem}/{mode}/{radio}", s.unbind)
	mux.HandleFunc("POST /api/modems/{modem}/{mode}/stop", s.stopModem)
	mux.HandleFunc("POST /api/pat/use", s.use)
	mux.HandleFunc("GET /api/log", s.log)
	mux.HandleFunc("POST /api/hamlib/rescan", s.rescan)
	mux.HandleFunc("POST /api/stop", s.stop)
	mux.HandleFunc("GET /api/settings", s.settings)
	mux.HandleFunc("PUT /api/settings", s.updateSettings)
	mux.HandleFunc("GET /api/startup", s.startup)
	mux.HandleFunc("POST /api/startup", s.setStartup)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "there is no "+r.Method+" "+r.URL.Path)
	})
	mux.Handle("/", page())

	// Another web site, open in the operator's browser, must not work the radios.
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "forbidden", "patcc takes no changes from a page of another site")
	}))
	limited := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		mux.ServeHTTP(w, r)
	})
	return withPolicy(checkHost(hostname, protection.Handler(limited)))
}

// policy lets the page load only its own files, and lets no page of another
// site show it in a frame, where a click meant for that site would work a radio.
const policy = "default-src 'self'; frame-ancestors 'none'"

func withPolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy)
		next.ServeHTTP(w, r)
	})
}

// checkHost passes on only requests whose Host names this machine in a way that
// no other site can: by an address, as localhost or by hostname. A page of
// another site whose name has been pointed at this machine (DNS rebinding)
// passes the cross-origin protection, but still sends its own name.
func checkHost(hostname string, next http.Handler) http.Handler {
	names := service.HostNames(hostname)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil { // no port
			host = strings.TrimSuffix(strings.TrimPrefix(r.Host, "["), "]")
		}
		_, err = netip.ParseAddr(host)
		ours := func(name string) bool { return strings.EqualFold(host, name) }
		if host == "" || err != nil && !slices.ContainsFunc(names, ours) {
			writeError(w, http.StatusForbidden, "forbidden",
				"patcc does not answer to this name; open the page by IP address, by localhost or by this machine's name")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// page serves the embedded files.
func page() http.Handler {
	files := http.FileServerFS(web.Files())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		files.ServeHTTP(w, r)
	})
}

func (s server) state(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, state{
		Version:       s.version,
		Hamlib:        s.hamlib(),
		Hamlibs:       s.svc.Hamlibs(),
		Components:    s.svc.Components(),
		CarriedDir:    s.svc.CarriedDir(),
		Pat:           s.svc.Pat(),
		Radios:        s.svc.Radios(),
		Bindings:      s.bindings(),
		PatEntries:    s.patEntries(),
		Xara:          s.svc.Xara(),
		OpenToNetwork: openToNetwork(s.svc.ListenAddr()),
		LogError:      s.svc.LogError(),
	})
}

func (s server) hamlib() hamlibState {
	inst, err := s.svc.Hamlib()
	h := hamlibState{Dir: inst.Dir, Version: inst.Version, Build: inst.Build}
	if err != nil {
		h.Error = err.Error()
	}
	return h
}

// openToNetwork says whether other machines can reach a page served at addr.
func openToNetwork(addr string) bool {
	if addr == "" {
		return false
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true // better warned of than not
	}
	return !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback()
}

func (s server) models(w http.ResponseWriter, r *http.Request) {
	models := []model{}
	for _, m := range s.svc.Models(r.URL.Query().Get("test") == "1") {
		models = append(models, model{ID: m.ID, Mfg: m.Mfg, Name: m.Name, Status: m.Status})
	}
	writeJSON(w, http.StatusOK, models)
}

func (s server) ports(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Ports())
}

func (s server) add(w http.ResponseWriter, r *http.Request) {
	var in service.RadioInput
	if !readJSON(w, r, &in) {
		return
	}
	view, err := s.svc.AddRadio(in)
	answer(w, http.StatusCreated, view, err)
}

func (s server) edit(w http.ResponseWriter, r *http.Request) {
	var in service.RadioInput
	if !readJSON(w, r, &in) {
		return
	}
	view, err := s.svc.EditRadio(r.PathValue("name"), in, confirmed(r))
	answer(w, http.StatusOK, view, err)
}

func (s server) remove(w http.ResponseWriter, r *http.Request) {
	done(w, s.svc.RemoveRadio(r.PathValue("name"), confirmed(r)))
}

func (s server) setOn(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		s.radio(w, name, s.svc.SetOn(name, on, confirmed(r)))
	}
}

func (s server) restart(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.radio(w, name, s.svc.Restart(name, confirmed(r)))
}

func (s server) move(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Port int `json:"port"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	view, err := s.svc.Move(r.PathValue("name"), in.Port, confirmed(r))
	answer(w, http.StatusOK, view, err)
}

func (s server) addToPat(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.radio(w, name, s.svc.PatAddRig(name))
}

// radio answers an action on a radio with the radio as it is after it.
func (s server) radio(w http.ResponseWriter, name string, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	radios := s.svc.Radios()
	i := slices.IndexFunc(radios, func(r service.RadioView) bool { return r.Name == name })
	if i < 0 { // removed or renamed by another request just now
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("there is no radio %q", name))
		return
	}
	writeJSON(w, http.StatusOK, radios[i])
}

func (s server) output(w http.ResponseWriter, r *http.Request) {
	lines, err := s.svc.Output(r.PathValue("name"))
	answer(w, http.StatusOK, lines, err)
}

// device is a sound device as the answer holds it.
type device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func devices(all []xara.Device) []device {
	out := []device{}
	for _, d := range all {
		out = append(out, device(d))
	}
	return out
}

func (s server) audio(w http.ResponseWriter, _ *http.Request) {
	d, err := s.svc.AudioDevices()
	// On a system without an audio system for XARA there is nothing to list.
	// The program has just been asked, so the view can have no other reason.
	if x := s.svc.Xara(); err == nil && !x.Available && !x.Asking {
		writeError(w, statusOf["invalid"], "invalid", x.Error)
		return
	}
	answer(w, http.StatusOK, struct {
		Capture  []device `json:"capture"`
		Playback []device `json:"playback"`
	}{devices(d.Capture), devices(d.Playback)}, err)
}

// bindingBody is what a request says of a binding, but for which one it is. A
// value that is not sent stays as it is.
type bindingBody struct {
	Capture    *string `json:"capture"`
	Playback   *string `json:"playback"`
	Drive      *string `json:"drive"`
	FMWidth    *string `json:"fm_width"`
	Extra      *string `json:"extra"`
	Registered *bool   `json:"registered"`
}

func (b bindingBody) input(modem, mode, radio string, r *http.Request) service.BindingInput {
	return service.BindingInput{
		Modem: modem, Mode: mode, Radio: radio,
		Capture: b.Capture, Playback: b.Playback, Drive: b.Drive, FMWidth: b.FMWidth, Extra: b.Extra,
		Registered: b.Registered, Confirm: confirmed(r),
	}
}

func (s server) bind(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Modem string `json:"modem"`
		Mode  string `json:"mode"`
		Radio string `json:"radio"`
		bindingBody
	}
	if !readJSON(w, r, &in) {
		return
	}
	add := in.input(in.Modem, in.Mode, in.Radio, r)
	add.New = true
	s.binding(w, http.StatusCreated, in.Modem, in.Mode, in.Radio, s.svc.Bind(add))
}

func (s server) editBinding(w http.ResponseWriter, r *http.Request) {
	var in bindingBody
	if !readJSON(w, r, &in) {
		return
	}
	modem, mode, radio := r.PathValue("modem"), r.PathValue("mode"), r.PathValue("radio")
	change := in.input(modem, mode, radio, r)
	change.Change = true
	s.binding(w, http.StatusOK, modem, mode, radio, s.svc.Bind(change))
}

func (s server) showBinding(w http.ResponseWriter, r *http.Request) {
	s.binding(w, http.StatusOK, r.PathValue("modem"), r.PathValue("mode"), r.PathValue("radio"), nil)
}

// binding answers a request about a binding with the binding as it is after it.
func (s server) binding(w http.ResponseWriter, status int, modem, mode, radio string, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	v, err := s.svc.BindingDetails(modem, mode, radio)
	answer(w, status, listed(v), err)
}

func (s server) unbind(w http.ResponseWriter, r *http.Request) {
	err := s.svc.Unbind(r.PathValue("modem"), r.PathValue("mode"), r.PathValue("radio"), confirmed(r))
	done(w, err)
}

func (s server) stopModem(w http.ResponseWriter, r *http.Request) {
	done(w, s.svc.ModemStop(r.PathValue("modem"), r.PathValue("mode"), confirmed(r)))
}

func (s server) use(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode  string `json:"mode"`
		Modem string `json:"modem"`
		Radio string `json:"radio"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.svc.Use(in.Mode, in.Modem, in.Radio)
	answer(w, http.StatusOK, s.patEntries(), err)
}

// The lists of a view are sent as [] when they are empty, as the radios' are.
func listed(v service.BindingView) service.BindingView {
	if v.Command == nil {
		v.Command = []string{}
	}
	if v.Output == nil {
		v.Output = []string{}
	}
	return v
}

func (s server) bindings() []service.BindingView {
	views := s.svc.Bindings()
	for i := range views {
		views[i] = listed(views[i])
	}
	return views
}

func (s server) patEntries() []service.PatEntryView {
	views := s.svc.PatEntries()
	for i := range views {
		if views[i].Conflict == nil {
			views[i].Conflict = []string{}
		}
	}
	return views
}

func (s server) patAction(do func(*http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := do(r)
		answer(w, http.StatusOK, s.svc.Pat(), err)
	}
}

func (s server) log(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	n := defaultLines
	if query.Has("n") {
		var err error
		n, err = strconv.Atoi(query.Get("n"))
		if err != nil || n < 1 || n > maxLines {
			writeError(w, http.StatusBadRequest, "invalid", fmt.Sprintf("n must be a number from 1 to %d", maxLines))
			return
		}
	}
	events := s.svc.Log(query.Get("radio"), n)
	if events == nil {
		events = []eventlog.Event{}
	}
	writeJSON(w, http.StatusOK, events)
}

func (s server) rescan(w http.ResponseWriter, _ *http.Request) {
	err := s.svc.RescanHamlib()
	answer(w, http.StatusOK, s.hamlib(), err)
}

// stop asks patcc to stop. The answer says how to start it again, because the
// page cannot ask for anything after it.
func (s server) stop(w http.ResponseWriter, r *http.Request) {
	command, err := s.svc.Stop(confirmed(r))
	answer(w, http.StatusOK, struct {
		Start string `json:"start"`
	}{command}, err)
}

// settingsBody is the stored settings, and what goes before them where the
// service runs: its variables, and the option to start Pat. A request to change
// the settings may carry those too, so that what was read can be changed and
// sent back; they are not used.
type settingsBody struct {
	store.Settings
	// Those of the modems are shown also when they are blank. These fields go
	// before the ones of the same names inside Settings.
	XaraBin        string            `json:"xara_bin"`
	XaraHFAddr     string            `json:"xara_hf_addr"`
	XaraFMAddr     string            `json:"xara_fm_addr"`
	FirstModemPort int               `json:"first_modem_port"`
	Env            map[string]string `json:"env"`
	WithPatOption  bool              `json:"with_pat_option"`
}

func bodyOf(stored store.Settings) settingsBody {
	return settingsBody{Settings: stored, XaraBin: stored.XaraBin, XaraHFAddr: stored.XaraHFAddr,
		XaraFMAddr: stored.XaraFMAddr, FirstModemPort: stored.FirstModemPort}
}

// settings are those that the body holds.
func (b settingsBody) settings() store.Settings {
	s := b.Settings
	s.XaraBin, s.XaraHFAddr, s.XaraFMAddr, s.FirstModemPort = b.XaraBin, b.XaraHFAddr, b.XaraFMAddr, b.FirstModemPort
	return s
}

func (s server) settingsBody() settingsBody {
	body := bodyOf(s.svc.Settings())
	body.Env, body.WithPatOption = s.svc.SettingsEnv(), s.svc.WithPatOption()
	return body
}

func (s server) settings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsBody())
}

func (s server) updateSettings(w http.ResponseWriter, r *http.Request) {
	// The page and the commands do not know the settings of modems: one that
	// is not sent stays as it is, and a blank one that is sent is blank.
	in := bodyOf(s.svc.Settings())
	in.Settings = store.Settings{} // any other that is not sent is blank
	if !readJSON(w, r, &in) {
		return
	}
	err := s.svc.UpdateSettings(in.settings())
	answer(w, http.StatusOK, s.settingsBody(), err)
}

// startup is not a part of the state: it runs programs of the system, and the
// page asks for the state every few seconds. For the same reason a page of
// another site gets no answer, though this changes nothing: the cross-origin
// protection lets such a question through. Another port of this computer is
// "same-site", and is refused too. What is no browser sends no such header.
func (s server) startup(w http.ResponseWriter, r *http.Request) {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		writeError(w, http.StatusForbidden, "forbidden", "patcc does not ask the system for a page of another site")
		return
	}
	writeJSON(w, http.StatusOK, s.svc.Startup())
}

func (s server) setStartup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Level install.Level `json:"level"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	view, err := s.svc.SetStartup(in.Level)
	answer(w, http.StatusOK, view, err)
}

// confirmed says whether the operator has confirmed the action.
func confirmed(r *http.Request) bool { return r.URL.Query().Get("confirm") == "1" }

// readJSON reads a body that is one JSON object with no unknown field. If it is
// not, it answers the request and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	data, err := io.ReadAll(r.Body)
	if err == nil {
		// "null" would pass for an object with everything blank.
		if trimmed := bytes.TrimSpace(data); len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
			err = errors.New("not one JSON object")
		} else {
			d := json.NewDecoder(bytes.NewReader(trimmed))
			d.DisallowUnknownFields()
			err = d.Decode(into)
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid", "the request cannot be read: "+err.Error())
		return false
	}
	return true
}

// answer writes v with status, or the error if there is one.
func answer(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, status, v)
}

// done answers an action after which there is nothing to show.
func done(w http.ResponseWriter, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var statusOf = map[string]int{
	"not_found":       http.StatusNotFound,
	"invalid":         http.StatusBadRequest,
	"name_taken":      http.StatusConflict,
	"serial_in_use":   http.StatusConflict,
	"port_busy":       http.StatusConflict,
	"needs_confirm":   http.StatusConflict,
	"needs_command":   http.StatusConflict,
	"pat_session":     http.StatusConflict,
	"pat_unreachable": http.StatusBadGateway,
	"pat_refused":     http.StatusBadGateway,
	"no_hamlib":       http.StatusServiceUnavailable,
}

// fail writes an error of the service.
func fail(w http.ResponseWriter, err error) {
	code, status := "internal", http.StatusInternalServerError
	var refusal *service.Error
	if errors.As(err, &refusal) {
		code = refusal.Code
		if known, ok := statusOf[code]; ok {
			status = known
		}
	}
	writeError(w, status, code, err.Error())
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	type body struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	writeJSON(w, status, map[string]body{"error": {code, msg}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client has gone; nothing to do
}
