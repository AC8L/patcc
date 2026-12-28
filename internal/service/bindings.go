package service

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/xara"
)

const (
	modemXara = "xara" // the one modem there is
	// xaraComponent is the carried component that is XARA.
	xaraComponent = "xara"

	modeHF, modeFM = "varahf", "varafm" // Pat's own names

	defaultXaraHFAddr = "127.0.0.1:8400"
	defaultXaraFMAddr = "127.0.0.1:8500"
	// patModemPort is where a default Pat looks for its modems.
	patModemPort = 8300

	// xaraAskLimit is how long a question to the program xara may take.
	xaraAskLimit = 10 * time.Second
	// xaraAskAgain is how old a failed question is when the view asks again, so
	// that a program put right in place is noticed.
	xaraAskAgain = 30 * time.Second
)

// modeNames are what Pat's page calls the modes.
var modeNames = map[string]string{modeHF: "VARA HF", modeFM: "VARA FM"}

// BindingInput is what the operator gives to bind a modem to a radio, or to
// change a binding. Modem, Mode and Radio say which binding it is.
type BindingInput struct {
	Modem, Mode, Radio                       string
	Capture, Playback, Drive, FMWidth, Extra *string // nil leaves the value of a binding that exists
	Registered                               *bool
	Confirm                                  bool // for a change while the binding's modem runs
	New, Change                              bool // refuse unless the binding is new, or is there
}

// Bind binds a modem to a radio, or changes the binding that the radio has for
// that modem and mode. It starts no modem; patcc listens for Pat from then on. A
// change needs Confirm while the binding's modem runs, which it stops.
func (s *Service) Bind(in BindingInput) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	in.Modem, in.Mode, in.Radio = trimmed(in.Modem, in.Mode, in.Radio)
	s.mu.Lock()
	old, exists := s.binding(in.Modem, in.Mode, in.Radio)
	s.mu.Unlock()
	switch {
	case in.New && exists:
		return refuse("name_taken", "%s has a binding of %s already", in.Radio, bindingName(old))
	case in.Change && !exists:
		return noBinding(in.Modem, in.Mode, in.Radio)
	}
	if in.Modem != modemXara {
		return refuse("invalid", "patcc has no modem %q; it has %s", in.Modem, modemXara)
	}
	if modeNames[in.Mode] == "" {
		return refuse("invalid", "the mode must be %s or %s, not %q", modeHF, modeFM, in.Mode)
	}
	r, err := s.lookup(in.Radio)
	if err != nil {
		return err
	}
	if r.VFO != "" {
		return refuse("invalid", "%s has a Default VFO, and XARA cannot key through a rigctld in VFO mode; "+
			"edit the radio to take the Default VFO away", r.Name)
	}

	b := old
	if !exists {
		b = store.Binding{Modem: in.Modem, Mode: in.Mode, Radio: in.Radio}
		if in.Mode == modeFM {
			b.FMWidth = "wide"
		}
	}
	// A device sent back as it is stored is not a choice of one: it may have
	// been unplugged since.
	if exists && in.Capture != nil && *in.Capture == old.Capture {
		in.Capture = nil
	}
	if exists && in.Playback != nil && *in.Playback == old.Playback {
		in.Playback = nil
	}
	switch {
	case given(in.Capture, b.Capture) == "":
		return refuse("invalid", "choose a sound device to receive from")
	case given(in.Playback, b.Playback) == "":
		return refuse("invalid", "choose a sound device to transmit to")
	}

	program, _, err := s.xaraProgram()
	if err != nil {
		return err
	}
	if in.Capture != nil || in.Playback != nil {
		devices, err := s.AudioDevices()
		if err != nil {
			return err
		}
		if in.Capture != nil {
			d, err := findDevice(devices.Capture, *in.Capture, "receive from")
			if err != nil {
				return err
			}
			b.Capture, b.CaptureName = d.ID, d.Name
		}
		if in.Playback != nil {
			d, err := findDevice(devices.Playback, *in.Playback, "transmit to")
			if err != nil {
				return err
			}
			b.Playback, b.PlaybackName = d.ID, d.Name
		}
	}

	start, most := xara.Limit(r.Model, cmp.Or(r.ModelIs, s.listedName(r.Model)))
	// A xara without --drive-max-db starts at its own level: a drive that
	// nobody gave must not make the binding fail.
	if !exists && program.DriveMax {
		b.Drive = start
	}
	b.Drive = strings.TrimSpace(given(in.Drive, b.Drive))
	// Also a drive that is not given: the radio may have another model now.
	if err := xara.CheckDrive(b.Drive, most, program.DriveMax); err != nil {
		return refuse("invalid", "%v", err)
	}
	if in.FMWidth != nil {
		b.FMWidth = strings.TrimSpace(*in.FMWidth)
		switch {
		case in.Mode != modeFM && b.FMWidth != "":
			return refuse("invalid", "only a binding for VARA FM has an FM width")
		case in.Mode == modeFM && b.FMWidth != "narrow" && b.FMWidth != "wide":
			return refuse("invalid", "the FM width must be narrow or wide, not %q", b.FMWidth)
		}
	}
	if in.Registered != nil {
		b.Registered = *in.Registered
	}
	b.Extra = strings.TrimSpace(given(in.Extra, b.Extra))
	if err := xara.CheckExtra(b.Extra); err != nil {
		return refuse("invalid", "%v", err)
	}
	if exists && b == old {
		return nil
	}
	if running := s.runningFor(b); running != nil && !in.Confirm {
		return refuse("needs_confirm", "%s; confirm to stop it and change its binding", running.about(b.Radio))
	}

	err = s.update(func(f *store.File) {
		if i := slices.IndexFunc(f.Bindings, sameBinding(b.Modem, b.Mode, b.Radio)); i >= 0 {
			f.Bindings[i] = b
		} else {
			f.Bindings = append(f.Bindings, b)
		}
	})
	if err != nil {
		return err
	}
	if !exists {
		s.mu.Lock()
		s.hints[keyOf(b)] = true
		s.mu.Unlock()
		s.log.Add(b.Radio, "XARA bound for %s by the operator: receive %q, transmit %q, drive %s",
			modeNames[b.Mode], b.CaptureName, b.PlaybackName, cmp.Or(b.Drive, "XARA's own"))
		s.forgetFailure(b)
		s.listenForPat()
		return nil
	}
	var fields []string
	for _, f := range []struct {
		what    string
		changed bool
	}{
		{"receive device", b.Capture != old.Capture || b.CaptureName != old.CaptureName},
		{"transmit device", b.Playback != old.Playback || b.PlaybackName != old.PlaybackName},
		{"drive", b.Drive != old.Drive},
		{"FM width", b.FMWidth != old.FMWidth},
		{"registered", b.Registered != old.Registered},
		{"extra options", b.Extra != old.Extra},
	} {
		if f.changed {
			fields = append(fields, f.what)
		}
	}
	s.log.Add(b.Radio, "binding of %s changed by the operator: %s", bindingName(b), strings.Join(fields, ", "))
	// Looked for again: Pat may have connected since the question.
	if running := s.runningFor(b); running != nil {
		running.launcher.StopNow(true)
	}
	s.forgetFailure(b)
	return nil
}

// Unbind removes a binding and stops its modem if that runs. It always needs
// confirm.
func (s *Service) Unbind(modem, mode, radio string, confirm bool) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	modem, mode, radio = trimmed(modem, mode, radio)
	s.mu.Lock()
	b, found := s.binding(modem, mode, radio)
	s.mu.Unlock()
	if !found {
		return noBinding(modem, mode, radio)
	}
	running := s.runningFor(b)
	if !confirm {
		about := ""
		if running != nil {
			about = running.about(radio) + "; "
		}
		return refuse("needs_confirm", "%sconfirm to remove the binding of %s of %s", about, bindingName(b), radio)
	}
	err = s.update(func(f *store.File) {
		f.Bindings = slices.DeleteFunc(f.Bindings, sameBinding(modem, mode, radio))
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.hints, keyOf(b))
	s.mu.Unlock()
	s.log.Add(radio, "binding of %s removed by the operator", bindingName(b))
	// Looked for again: Pat may have connected since the question.
	if running := s.runningFor(b); running != nil {
		running.launcher.StopNow(true)
	}
	s.forgetFailure(b)
	s.listenForPat()
	return nil
}

// trimmed are the names of a binding as an operator may have typed them, without
// the spaces around them. Whatever takes them from outside does this first.
func trimmed(modem, mode, radio string) (string, string, string) {
	return strings.TrimSpace(modem), strings.TrimSpace(mode), strings.TrimSpace(radio)
}

func noBinding(modem, mode, radio string) error {
	return refuse("not_found", "%s has no binding of %s for %s", radio, modem, cmp.Or(modeNames[mode], mode))
}

func keyOf(b store.Binding) bindingKey { return bindingKey{modemMode{b.Modem, b.Mode}, b.Radio} }

// forgetFailure ends the showing of what failed for a binding that is new,
// changed or removed.
func (s *Service) forgetFailure(b store.Binding) {
	if l := s.listener(b.Modem, b.Mode); l != nil {
		l.moveFailures(b.Radio, "")
	}
}

// runningFor is the listener whose modem runs, or is being started, for this
// binding, or nil.
func (s *Service) runningFor(b store.Binding) *modemListener {
	if l := s.listener(b.Modem, b.Mode); l != nil && l.busyWith(b.Radio) {
		return l
	}
	return nil
}

// given is the value that the input gives, or else the one that is there.
func given(in *string, have string) string {
	if in != nil {
		return *in
	}
	return have
}

// findDevice is the device with this id. The id is not tidied: macOS ids hold
// spaces, colons and commas, and xara takes them as they are.
func findDevice(devices []xara.Device, id, use string) (xara.Device, error) {
	if i := slices.IndexFunc(devices, func(d xara.Device) bool { return d.ID == id }); i >= 0 {
		return devices[i], nil
	}
	return xara.Device{}, refuse("invalid", `there is no sound device %q to %s; "patcc audio" lists those there are`, id, use)
}

func sameBinding(modem, mode, radio string) func(store.Binding) bool {
	return func(b store.Binding) bool { return b.Modem == modem && b.Mode == mode && b.Radio == radio }
}

// binding finds a binding. The caller holds mu.
func (s *Service) binding(modem, mode, radio string) (store.Binding, bool) {
	if i := slices.IndexFunc(s.file.Bindings, sameBinding(modem, mode, radio)); i >= 0 {
		return s.file.Bindings[i], true
	}
	return store.Binding{}, false
}

// boundTo names the bindings of a radio, as "XARA for VARA HF".
func (s *Service) boundTo(radio string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var names []string
	for _, b := range s.file.Bindings {
		if b.Radio == radio {
			names = append(names, bindingName(b))
		}
	}
	return names
}

// bindingName says which modem and mode a binding is of.
func bindingName(b store.Binding) string {
	return fmt.Sprintf("%s for %s", strings.ToUpper(b.Modem), cmp.Or(modeNames[b.Mode], b.Mode))
}

// modemAddr is the address of the listener of a modem and mode: that of the
// variable, else the setting, else the usual one. It is "" for a modem or mode
// that there is not.
func (s *Service) modemAddr(modem, mode string) string {
	if modem != modemXara || modeNames[mode] == "" {
		return ""
	}
	addr, _ := s.setModemAddr(s.Settings(), mode)
	return addr
}

// checkModemSettings refuses addresses and a port that patcc could not listen
// at. A blank address is the usual one, and is compared as that.
func checkModemSettings(in store.Settings) error {
	hf, err := checkModemAddr(modeHF, cmp.Or(in.XaraHFAddr, defaultXaraHFAddr))
	if err != nil {
		return err
	}
	fm, err := checkModemAddr(modeFM, cmp.Or(in.XaraFMAddr, defaultXaraFMAddr))
	if err != nil {
		return err
	}
	if err := checkApart(hf, fm); err != nil {
		return err
	}
	if p := in.FirstModemPort; p != 0 && (p < minPort || p >= maxPort) {
		return refuse("invalid", "the first modem port must be a number from %d to %d", minPort, maxPort-1)
	}
	return nil
}

// checkModemAddr refuses an address that patcc could not listen at for a mode,
// and returns the port of one that it could.
func checkModemAddr(mode, addr string) (int, error) {
	host, text, err := net.SplitHostPort(addr)
	port, notNumber := strconv.Atoi(text)
	switch {
	case err != nil || notNumber != nil || host == "" || strings.Contains(host, "/") || port < 1:
		return 0, refuse("invalid", "XARA's %s address must be HOST:PORT, such as %s, not %q",
			modeNames[mode], defaultXaraHFAddr, addr)
	case port >= maxPort:
		return 0, refuse("invalid", "XARA's %s address may have a port of at most %d, as the data port is the next",
			modeNames[mode], maxPort-1)
	case port == patModemPort || port+1 == patModemPort:
		return 0, refuse("invalid", "XARA's %s address cannot have port %d or the one before it, as the data port is the next: "+
			"a default Pat points VARA HF, VARA FM and Pactor PTB all to port %d, and patcc could not tell which of them "+
			"a connection is for", modeNames[mode], patModemPort, patModemPort)
	}
	return port, nil
}

// checkApart refuses ports of the two listeners that would meet.
func checkApart(hf, fm int) error {
	if apart := hf - fm; apart >= -1 && apart <= 1 {
		return refuse("invalid", "XARA's VARA HF and VARA FM addresses must have ports at least two apart, "+
			"as each takes its port and the next; they are %d and %d", hf, fm)
	}
	return nil
}

// xaraOutcome is what came of the last question to a program xara: what it
// told of itself, or why it cannot be used.
type xaraOutcome struct {
	path    string
	program xara.Program // without err
	err     error
	at      time.Time
}

// xaraPath is where the program xara in use is: that of PATCC_XARA_BIN, else of
// the setting, else the one that patcc carries, else the xara on the PATH. from
// says which of these, and carried that it is the one patcc carries. It runs
// nothing. The caller does not hold mu.
func (s *Service) xaraPath() (path, from string, carried bool, err error) {
	s.mu.Lock()
	setting := s.file.Settings.XaraBin
	s.mu.Unlock()

	program := "xara"
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	path, from = s.o.Env("PATCC_XARA_BIN"), "of PATCC_XARA_BIN"
	if path == "" {
		path, from = setting, "of the setting xara_bin"
	}
	if path == "" {
		path = s.o.Carried.Path(s.carriedRoot(), xaraComponent+"/"+program)
		from, carried = "that patcc carries", path != ""
	}
	if path == "" {
		found, err := s.o.LookPath("xara")
		if err != nil {
			return "", "", false, refuse("invalid", "there is no program xara: none is named by "+
				"the setting xara_bin, patcc carries none, and none is on the PATH: %v", err)
		}
		path, from = found, "on the PATH"
	}
	return path, from, carried, nil
}

// unusableXara says why the xara from there, as xaraPath has it, cannot be used.
func unusableXara(from string, err error) error {
	return refuse("invalid", "the xara %s cannot be used: %v", from, err)
}

// xaraProgram is the program xara in use, as found by xaraPath. It is asked
// what it can do once for each path, and again after a failure. carried says
// that it is the one patcc carries. With an error the Program holds the path
// alone, if there is one. It may take seconds. The caller does not hold mu.
func (s *Service) xaraProgram() (xara.Program, bool, error) {
	return s.askXara(time.Time{})
}

// askXara is xaraProgram. With since set, a failure that was learnt after it is
// answer enough.
func (s *Service) askXara(since time.Time) (xara.Program, bool, error) {
	path, from, carried, err := s.xaraPath()
	if err != nil {
		return xara.Program{}, false, err
	}
	// remember keeps the outcome for the view.
	remember := func(program xara.Program, err error) (xara.Program, bool, error) {
		if err != nil {
			program = xara.Program{Path: path}
			err = unusableXara(from, err)
		}
		s.mu.Lock()
		s.xaraSeen = xaraOutcome{path: path, program: program, err: err, at: time.Now()}
		s.mu.Unlock()
		return program, carried, err
	}
	// answered is the outcome that is there, if it will do.
	answered := func() (xaraOutcome, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		o := s.xaraSeen
		return o, o.path == path && (o.err == nil || !since.IsZero() && o.at.After(since))
	}

	if carried {
		if err := s.checkUnpacked(xaraComponent); err != nil {
			return remember(xara.Program{}, err)
		}
	}
	if o, ok := answered(); ok {
		return o.program, carried, o.err
	}
	s.asking.Lock()
	defer s.asking.Unlock()
	if o, ok := answered(); ok { // another caller has asked meanwhile
		return o.program, carried, o.err
	}
	ctx, cancel := context.WithTimeout(s.bg, xaraAskLimit)
	defer cancel()
	return remember(xara.Probe(ctx, path))
}

// AudioDevices are the sound devices that xara lists now.
func (s *Service) AudioDevices() (xara.Devices, error) {
	program, _, err := s.xaraProgram()
	if err != nil {
		return xara.Devices{}, err
	}
	ctx, cancel := context.WithTimeout(s.bg, xaraAskLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program.Path, "--list-devices")
	// A process that the program started may hold the output open after it.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		var said []byte
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			said = bytes.TrimSpace(exit.Stderr)
		}
		return xara.Devices{}, refuse("invalid", "xara could not list the sound devices: %v: %s", err, said)
	}
	return xara.ParseDevices(string(out)), nil
}

// XaraView describes the program xara for the page and the commands.
type XaraView struct {
	Path     string `json:"path"`
	Version  string `json:"version"`
	DriveMax bool   `json:"drive_max"`
	Carried  bool   `json:"carried"`
	// Available: a program was found, which without a binding means only that the
	// file is there, and this system has an audio system for it.
	Available bool   `json:"available"`
	Error     string `json:"error"`  // why not, in plain words
	Asking    bool   `json:"asking"` // the program has not told of itself yet
}

// Xara describes the program xara in use, as the last question to it found it.
// It waits for nothing: a program of which nothing is known yet, or whose
// failure is old, is asked in the background. That is so only while there is a
// binding. An operator who has none may not want what is there under the name
// xara to run, so then the view has the version only if an act of the operator's
// has asked. A failure of such an act is not kept, as nothing would ask again.
func (s *Service) Xara() XaraView {
	var v XaraView
	path, from, carried, err := s.xaraPath()
	if err == nil {
		again := cmp.Or(s.o.Timings.XaraAskAgain, xaraAskAgain)
		s.mu.Lock()
		o := s.xaraSeen
		bound := len(s.file.Bindings) > 0
		known := o.path == path && (bound || o.err == nil)
		if bound && (!known || o.err != nil && time.Since(o.at) > again) && !s.xaraAsking && !s.closed {
			s.xaraAsking = true
			s.wg.Add(1)
			go s.askForView()
		}
		s.mu.Unlock()
		v.Path, v.Carried, v.Asking = path, carried, bound && !known
		if known {
			v.Version, v.DriveMax, err = o.program.Version, o.program.DriveMax, o.err
		} else if !bound {
			if _, missing := exec.LookPath(path); missing != nil { // it runs nothing
				var named *exec.Error
				if errors.As(missing, &named) {
					missing = named.Err // which names the file too
				}
				err = unusableXara(from, missing)
			}
		}
	}
	switch _, has := xara.AudioSystem(runtime.GOOS); {
	case err != nil:
		v.Error = err.Error()
	case v.Asking:
	case !has:
		v.Error = fmt.Sprintf("XARA has no sound system on this computer's operating system (%s)", runtime.GOOS)
	default:
		v.Available = true
	}
	return v
}

// askForView asks the program xara for Xara, which does not wait for it.
func (s *Service) askForView() {
	defer s.wg.Done()
	s.askXara(time.Now())
	s.mu.Lock()
	s.xaraAsking = false
	s.mu.Unlock()
}
