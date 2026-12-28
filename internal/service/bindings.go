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
)

// modeNames are what Pat's page calls the modes.
var modeNames = map[string]string{modeHF: "VARA HF", modeFM: "VARA FM"}

// BindingInput is what the operator gives to bind a modem to a radio, or to
// change a binding. Modem, Mode and Radio say which binding it is.
type BindingInput struct {
	Modem, Mode, Radio                       string
	Capture, Playback, Drive, FMWidth, Extra *string // nil leaves the value of a binding that exists
	Registered                               *bool
}

// Bind binds a modem to a radio, or changes the binding that the radio has for
// that modem and mode. It starts no modem.
func (s *Service) Bind(in BindingInput) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	in.Modem, in.Mode, in.Radio = strings.TrimSpace(in.Modem), strings.TrimSpace(in.Mode), strings.TrimSpace(in.Radio)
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

	s.mu.Lock()
	old, exists := s.binding(in.Modem, in.Mode, in.Radio)
	s.mu.Unlock()
	b := old
	if !exists {
		b = store.Binding{Modem: in.Modem, Mode: in.Mode, Radio: in.Radio}
		if in.Mode == modeFM {
			b.FMWidth = "wide"
		}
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
		s.log.Add(b.Radio, "XARA bound for %s by the operator: receive %q, transmit %q, drive %s",
			modeNames[b.Mode], b.CaptureName, b.PlaybackName, cmp.Or(b.Drive, "XARA's own"))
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
	return nil
}

// Unbind removes a binding. It always needs confirm.
func (s *Service) Unbind(modem, mode, radio string, confirm bool) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	s.mu.Lock()
	b, found := s.binding(modem, mode, radio)
	s.mu.Unlock()
	if !found {
		return refuse("not_found", "%s has no binding of %s for %s", radio, modem, cmp.Or(modeNames[mode], mode))
	}
	if !confirm {
		return refuse("needs_confirm", "confirm to remove the binding of %s of %s", bindingName(b), radio)
	}
	err = s.update(func(f *store.File) {
		f.Bindings = slices.DeleteFunc(f.Bindings, sameBinding(modem, mode, radio))
	})
	if err != nil {
		return err
	}
	s.log.Add(radio, "binding of %s removed by the operator", bindingName(b))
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
	if modem != modemXara {
		return ""
	}
	s.mu.Lock()
	set := s.file.Settings
	s.mu.Unlock()
	switch mode {
	case modeHF:
		return cmp.Or(s.o.Env("PATCC_XARA_HF_ADDR"), set.XaraHFAddr, defaultXaraHFAddr)
	case modeFM:
		return cmp.Or(s.o.Env("PATCC_XARA_FM_ADDR"), set.XaraFMAddr, defaultXaraFMAddr)
	}
	return ""
}

// checkModemSettings refuses addresses and a port that patcc could not listen
// at. A blank address is the usual one, and is compared as that.
func checkModemSettings(in store.Settings) error {
	var ports []int
	for _, a := range []struct{ mode, addr string }{
		{modeHF, cmp.Or(in.XaraHFAddr, defaultXaraHFAddr)},
		{modeFM, cmp.Or(in.XaraFMAddr, defaultXaraFMAddr)},
	} {
		host, text, err := net.SplitHostPort(a.addr)
		port, notNumber := strconv.Atoi(text)
		switch {
		case err != nil || notNumber != nil || host == "" || strings.Contains(host, "/") || port < 1:
			return refuse("invalid", "XARA's %s address must be HOST:PORT, such as %s, not %q",
				modeNames[a.mode], defaultXaraHFAddr, a.addr)
		case port >= maxPort:
			return refuse("invalid", "XARA's %s address may have a port of at most %d, as the data port is the next",
				modeNames[a.mode], maxPort-1)
		case port == patModemPort:
			return refuse("invalid", "XARA's %s address cannot have port %d: a default Pat points VARA HF, VARA FM "+
				"and Pactor PTB all there, and patcc could not tell which of them a connection is for",
				modeNames[a.mode], patModemPort)
		}
		ports = append(ports, port)
	}
	if apart := ports[0] - ports[1]; apart >= -1 && apart <= 1 {
		return refuse("invalid", "XARA's VARA HF and VARA FM addresses must have ports at least two apart, "+
			"as each takes its port and the next; they are %d and %d", ports[0], ports[1])
	}
	if p := in.FirstModemPort; p != 0 && (p < minPort || p >= maxPort) {
		return refuse("invalid", "the first modem port must be a number from %d to %d", minPort, maxPort-1)
	}
	return nil
}

// xaraProgram is the program xara in use: that of PATCC_XARA_BIN, else of the
// setting, else the one that patcc carries, else the xara on the PATH. It is
// asked what it can do once for each path. carried says that it is the one
// patcc carries. With an error the Program holds the path alone, if there is
// one. The caller does not hold mu.
func (s *Service) xaraProgram() (xara.Program, bool, error) {
	s.mu.Lock()
	setting, known := s.file.Settings.XaraBin, s.xaraKnown
	s.mu.Unlock()

	program := "xara"
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	path, from, carried := s.o.Env("PATCC_XARA_BIN"), "of PATCC_XARA_BIN", false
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
			return xara.Program{}, false, refuse("invalid", "there is no program xara: none is named by "+
				"the setting xara_bin, patcc carries none, and none is on the PATH: %v", err)
		}
		path, from = found, "on the PATH"
	}

	cannot := func(err error) (xara.Program, bool, error) {
		return xara.Program{Path: path}, carried, refuse("invalid", "the xara %s cannot be used: %v", from, err)
	}
	if carried {
		if err := s.checkUnpacked(xaraComponent); err != nil {
			return cannot(err)
		}
	}
	if known.Path == path {
		return known, carried, nil
	}
	ctx, cancel := context.WithTimeout(s.bg, xaraAskLimit)
	defer cancel()
	asked, err := xara.Probe(ctx, path)
	if err != nil {
		return cannot(err)
	}
	s.mu.Lock()
	s.xaraKnown = asked
	s.mu.Unlock()
	return asked, carried, nil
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
	Path, Version string
	// Available: a program was found and this system has an audio system for it.
	DriveMax, Carried, Available bool
	Error                        string // why not, in plain words
}

// Xara describes the program xara in use.
func (s *Service) Xara() XaraView {
	program, carried, err := s.xaraProgram()
	v := XaraView{Path: program.Path, Version: program.Version, DriveMax: program.DriveMax, Carried: carried}
	switch _, has := xara.AudioSystem(runtime.GOOS); {
	case err != nil:
		v.Error = err.Error()
	case !has:
		v.Error = fmt.Sprintf("XARA has no sound system on this computer's operating system (%s)", runtime.GOOS)
	default:
		v.Available = true
	}
	return v
}
