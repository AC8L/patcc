package service

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/netport"
	"github.com/AC8L/patcc/internal/serialports"
	"github.com/AC8L/patcc/internal/store"
)

const (
	maxName          = 40
	defaultFirstPort = 4532
	minPort          = 1024
	maxPort          = 65535
)

// RadioInput is what the operator gives to set up or change a radio.
type RadioInput struct {
	Name       string `json:"name"`
	Port       string `json:"port"`
	Model      int    `json:"model"`
	Speed      int    `json:"speed"`
	Keying     string `json:"keying"`
	Extra      string `json:"extra"`
	LeaveLines bool   `json:"leave_lines"`
	TCPPort    int    `json:"tcp_port"` // 0 = next free (add) or unchanged (edit)
	VFO        string `json:"vfo"`      // "A", "B" or "", as in Pat
}

// AddRadio sets up a radio, switched on, and starts its rigctld. When that is
// ready for the first time, the radio is added to Pat as a rig.
func (s *Service) AddRadio(in RadioInput) (RadioView, error) {
	end, err := s.begin()
	if err != nil {
		return RadioView{}, err
	}
	defer end()

	in, err = s.check(in, "")
	if err != nil {
		return RadioView{}, err
	}
	if err := s.checkPatName(in.Name); err != nil {
		return RadioView{}, err
	}
	if in.TCPPort == 0 {
		in.TCPPort, err = s.nextPort()
	} else {
		err = s.checkPort(in.TCPPort, "")
	}
	if err != nil {
		return RadioView{}, err
	}

	r := in.apply(store.Radio{Kind: "serial", On: true})
	r.ModelIs = s.listedName(r.Model)
	if err := s.update(func(f *store.File) { f.Radios = append(f.Radios, r) }); err != nil {
		return RadioView{}, err
	}
	s.log.Add(r.Name, "radio added by the operator: model %d, serial port %s, address %s",
		r.Model, cmp.Or(r.Port, "none"), address(r.TCPPort))
	s.mu.Lock()
	s.pat.first[r.Name] = true
	s.mu.Unlock()
	s.start(r.Name, "radio added")
	return s.viewOf(r.Name)
}

// EditRadio gives a radio new settings and starts its rigctld again with them.
// A name that differs from the present one renames the radio.
func (s *Service) EditRadio(name string, in RadioInput, confirm bool) (RadioView, error) {
	end, err := s.begin()
	if err != nil {
		return RadioView{}, err
	}
	defer end()

	old, err := s.lookup(name)
	if err != nil {
		return RadioView{}, err
	}
	in, err = s.check(in, name)
	if err != nil {
		return RadioView{}, err
	}
	if in.Name != old.Name {
		if err := s.checkPatName(in.Name); err != nil {
			return RadioView{}, err
		}
	}
	if in.TCPPort == 0 {
		in.TCPPort = old.TCPPort
	}
	if in.TCPPort != old.TCPPort {
		if err := s.checkPort(in.TCPPort, name); err != nil {
			return RadioView{}, err
		}
	}
	if bound := s.boundTo(name); in.VFO != "" && len(bound) > 0 {
		return RadioView{}, refuse("invalid", "%s is bound (%s), and XARA cannot key through a rigctld in VFO mode; "+
			"remove the binding before giving the radio a Default VFO", name, strings.Join(bound, ", "))
	}
	if err := s.askFirst(confirm, name, "change "+name); err != nil {
		return RadioView{}, err
	}
	r := in.apply(old)
	r.ModelIs = s.listedName(r.Model) // the model is chosen anew with every edit
	return s.change(old, r)
}

// Move gives a radio another TCP port, the next free one when port is 0, and
// starts its rigctld again there.
func (s *Service) Move(name string, port int, confirm bool) (RadioView, error) {
	end, err := s.begin()
	if err != nil {
		return RadioView{}, err
	}
	defer end()

	old, err := s.lookup(name)
	if err != nil {
		return RadioView{}, err
	}
	if err := s.usable(old); err != nil {
		return RadioView{}, err
	}
	switch port {
	case 0:
		port, err = s.nextPort()
	case old.TCPPort:
		err = refuse("invalid", "%s already has port %d", name, port)
	default:
		err = s.checkPort(port, name)
	}
	if err != nil {
		return RadioView{}, err
	}
	if err := s.askFirst(confirm, name, "move "+name); err != nil {
		return RadioView{}, err
	}
	r := old
	r.TCPPort = port
	return s.change(old, r)
}

// change replaces a radio's settings, logs what is new and has Pat follow a new
// name or port. Without a difference it does nothing. The caller holds op.
func (s *Service) change(old, r store.Radio) (RadioView, error) {
	var fields []string
	for _, f := range []struct {
		what    string
		changed bool
	}{
		{"name (was " + old.Name + ")", r.Name != old.Name},
		{"serial port", r.Port != old.Port},
		{"model", r.Model != old.Model},
		{"speed", r.Speed != old.Speed},
		{"keying", r.Keying != old.Keying},
		{"extra arguments", r.Extra != old.Extra},
		{"RTS and DTR", r.LeaveLines != old.LeaveLines},
		{"VFO", r.VFO != old.VFO},
	} {
		if f.changed {
			fields = append(fields, f.what)
		}
	}
	moved := r.TCPPort != old.TCPPort
	if len(fields) == 0 && !moved && r.ModelIs == old.ModelIs {
		return s.viewOf(old.Name)
	}

	renamed := r.Name != old.Name
	if renamed {
		r.InPat, r.PatSeen = false, "" // until Pat has a rig of that name from patcc
	}
	retold := moved || r.VFO != old.VFO // what Pat has to be told about a rig it has
	if retold && r.InPat && r.PatSeen == "" {
		// Pat still has the rig as it was, and that is no edit made in Pat.
		r.PatSeen = asSeen(asWritten(old))
	}
	err := s.update(func(f *store.File) {
		for i := range f.Radios {
			if f.Radios[i].Name == old.Name {
				f.Radios[i] = r
			}
		}
		for i := range f.Bindings {
			if f.Bindings[i].Radio == old.Name {
				f.Bindings[i].Radio = r.Name
			}
		}
	})
	if err != nil {
		return RadioView{}, err
	}
	if renamed {
		s.mu.Lock()
		if _, have := s.pat.first[old.Name]; have {
			s.pat.first[r.Name] = true // when it is ready under its new name
		}
		s.forgetPat(old.Name)
		for _, m := range modemModes {
			was := bindingKey{m, old.Name}
			if s.hints[was] {
				delete(s.hints, was)
				s.hints[bindingKey{m, r.Name}] = true
			}
		}
		s.mu.Unlock()
	}
	if len(fields) > 0 {
		s.log.Add(r.Name, "radio edited by the operator: %s", strings.Join(fields, ", "))
	}
	if r.Model == old.Model && r.ModelIs != old.ModelIs {
		if old.ModelIs == "" {
			s.log.Add(r.Name, nameRecorded, r.Model, r.ModelIs)
		} else {
			s.log.Add(r.Name, `model %d is now "%s"; it was "%s" when this radio was set up`, r.Model, r.ModelIs, old.ModelIs)
		}
	}
	if moved {
		s.log.Add(r.Name, "port changed %d -> %d by the operator", old.TCPPort, r.TCPPort)
	}
	s.stopModems(old.Name)
	s.stopRadio(old.Name, "settings changed")
	if renamed {
		for _, l := range s.modemListeners() {
			l.moveFailures(old.Name, r.Name)
		}
		s.mu.Lock()
		if s.untold[old.Name] {
			delete(s.untold, old.Name)
			s.untold[r.Name] = true
		}
		s.mu.Unlock()
		s.recorded(s.run.rename(old.Name, r.Name))
	}
	s.start(r.Name, "settings changed")
	if old.InPat && (renamed || retold) {
		s.changeRig(old, r)
	}
	return s.viewOf(r.Name)
}

// RemoveRadio stops a radio's rigctld, forgets the radio and removes its rig
// from Pat. It always needs confirm.
func (s *Service) RemoveRadio(name string, confirm bool) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	r, err := s.lookup(name)
	if err != nil {
		return err
	}
	if !confirm {
		return s.askBeforeRemoval(r)
	}
	bound := s.boundTo(name)
	err = s.update(func(f *store.File) {
		f.Radios = slices.DeleteFunc(f.Radios, func(r store.Radio) bool { return r.Name == name })
		f.Bindings = slices.DeleteFunc(f.Bindings, func(b store.Binding) bool { return b.Radio == name })
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.forgetPat(name)
	for _, m := range modemModes {
		delete(s.hints, bindingKey{m, name})
	}
	s.mu.Unlock()
	s.log.Add(name, "radio removed by the operator")
	if len(bound) > 0 {
		s.log.Add(name, "its bindings removed with it: %s", strings.Join(bound, ", "))
	}
	s.stopModems(name)
	s.stopRadio(name, "radio removed")
	for _, l := range s.modemListeners() {
		l.moveFailures(name, "")
	}
	s.mu.Lock()
	delete(s.untold, name)
	s.mu.Unlock()
	s.recorded(s.run.told(name)) // there is none to tell any more
	s.listenForPat()
	if r.InPat {
		s.removeRig(name)
	}
	return nil
}

// SetOn switches a radio on or off. Off, it has no rigctld, and its serial port
// is free for other programs.
func (s *Service) SetOn(name string, on, confirm bool) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	r, err := s.lookup(name)
	if err != nil {
		return err
	}
	if r.On == on {
		return nil
	}
	if !on {
		if err := s.askFirst(confirm, name, "switch off "+name); err != nil {
			return err
		}
	}
	if err := s.replace(name, func(r *store.Radio) { r.On = on }); err != nil {
		return err
	}
	if on {
		s.log.Add(name, "switched on by the operator")
		s.start(name, "switched on")
	} else {
		s.log.Add(name, "switched off by the operator")
		s.stopModems(name)
		s.stopRadio(name, "switched off")
	}
	return nil
}

// Restart stops a radio's rigctld and starts it again.
func (s *Service) Restart(name string, confirm bool) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	r, err := s.lookup(name)
	if err != nil {
		return err
	}
	if !r.On {
		return refuse("invalid", "%s is switched off", name)
	}
	if err := s.usable(r); err != nil {
		return err
	}
	if err := s.askFirst(confirm, name, "restart "+name); err != nil {
		return err
	}
	s.stopModems(name)
	s.stopRadio(name, "restart by the operator")
	s.start(name, "restart by the operator")
	return nil
}

// Output is what a radio's newest rigctld printed last, oldest line first.
func (s *Service) Output(name string) ([]string, error) {
	s.mu.Lock()
	_, err := s.radio(name)
	v := s.sups[name]
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	lines := []string{}
	if v != nil {
		lines = append(lines, v.output()...)
	}
	return lines, nil
}

// apply puts the input into a radio, keeping what the input does not hold.
func (in RadioInput) apply(r store.Radio) store.Radio {
	r.Name, r.Port, r.Model, r.Speed = in.Name, in.Port, in.Model, in.Speed
	r.Keying, r.Extra, r.LeaveLines = in.Keying, in.Extra, in.LeaveLines
	r.TCPPort, r.VFO = in.TCPPort, in.VFO
	return r
}

// radio finds a radio by its exact name. The caller holds mu.
func (s *Service) radio(name string) (store.Radio, error) {
	for _, r := range s.file.Radios {
		if r.Name == name {
			return r, nil
		}
	}
	return store.Radio{}, refuse("not_found", "there is no radio %q", name)
}

func (s *Service) lookup(name string) (store.Radio, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.radio(name)
}

// others are the radios except the one with this name.
func (s *Service) others(name string) []store.Radio {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.file.Radios), func(r store.Radio) bool { return r.Name == name })
}

// replace changes one stored radio.
func (s *Service) replace(name string, change func(*store.Radio)) error {
	return s.update(func(f *store.File) {
		for i := range f.Radios {
			if f.Radios[i].Name == name {
				change(&f.Radios[i])
				return
			}
		}
	})
}

// start starts a radio by its name.
func (s *Service) start(name, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err := s.radio(name); err == nil {
		s.startRadio(r, why)
	}
}

// check validates the input for the radio self ("" for a new one), except its
// TCP port, and returns it tidied.
func (s *Service) check(in RadioInput, self string) (RadioInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Port = strings.TrimSpace(in.Port)
	in.Extra = strings.TrimSpace(in.Extra)
	in.VFO = strings.ToUpper(strings.TrimSpace(in.VFO))

	s.mu.Lock()
	model, known := s.model(in.Model)
	_, err := s.hamlibFor(in.Model)
	s.mu.Unlock()
	if err != nil {
		return in, err
	}
	if err := checkName(in.Name); err != nil {
		return in, err
	}
	others := s.others(self)
	for _, r := range others {
		if strings.EqualFold(r.Name, in.Name) {
			return in, refuse("name_taken", "there is already a radio %q", r.Name)
		}
	}

	switch {
	case !known:
		return in, refuse("invalid", "Hamlib has no radio model %d", in.Model)
	case in.Port == "" && !hamlib.IsTest(model):
		return in, refuse("invalid", "choose a serial port")
	case in.Speed < 0:
		return in, refuse("invalid", "the speed cannot be negative")
	case !slices.Contains([]string{"cat", "rts", "dtr", "none"}, in.Keying):
		return in, refuse("invalid", "keying must be cat, rts, dtr or none, not %q", in.Keying)
	case in.Port == "" && (in.Keying == "rts" || in.Keying == "dtr"):
		return in, refuse("invalid", "keying by %s needs a serial port", strings.ToUpper(in.Keying))
	case !slices.Contains([]string{"", "A", "B"}, in.VFO):
		return in, refuse("invalid", "the VFO must be A or B, or empty for the one the radio is on, not %q", in.VFO)
	}
	if err := hamlib.CheckExtra(in.Extra, in.LeaveLines); err != nil {
		return in, refuse("invalid", "%v", err)
	}
	for _, r := range others {
		if in.Port != "" && r.Port != "" && serialports.Same(in.Port, r.Port) {
			return in, refuse("serial_in_use", "serial port %s is already used by %s", in.Port, r.Name)
		}
	}
	return in, nil
}

func checkName(name string) error {
	switch {
	case name == "":
		return refuse("invalid", "the radio needs a name")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return refuse("invalid", "the name contains characters that cannot be shown")
	case utf8.RuneCountInString(name) > maxName:
		return refuse("invalid", "the name is longer than %d characters", maxName)
	case strings.Contains(name, "/"):
		return refuse("invalid", "the name cannot contain a slash")
	case name == "." || name == "..": // the page could not address such a radio
		return refuse("invalid", "the name cannot be %q", name)
	}
	return nil
}

// checkPort says whether the radio self ("" for a new one) can have a TCP port
// that the operator chose.
func (s *Service) checkPort(port int, self string) error {
	if port < minPort || port > maxPort {
		return refuse("invalid", "the port must be a number from %d to %d", minPort, maxPort)
	}
	for _, r := range s.others(self) {
		if r.TCPPort == port {
			return refuse("port_busy", "port %d belongs to %s", port, r.Name)
		}
	}
	if !netport.Free(port) {
		return refuse("port_busy", "port %d is in use", port)
	}
	return nil
}

// nextPort chooses a TCP port: the first free one that no radio has.
func (s *Service) nextPort() (int, error) {
	first, err := s.firstPort()
	if err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for _, r := range s.others("") {
		taken[r.TCPPort] = true
	}
	port, err := netport.NextFree(first, taken)
	if err != nil {
		return 0, refuse("port_busy", "%v", err)
	}
	return port, nil
}

// firstPort is where the search for a free TCP port begins.
func (s *Service) firstPort() (int, error) {
	s.mu.Lock()
	first := s.file.Settings.FirstPort
	s.mu.Unlock()
	if first == 0 {
		first = defaultFirstPort
	}
	if env := s.o.Env("PATCC_FIRST_PORT"); env != "" {
		first, _ = strconv.Atoi(env) // 0 on failure, refused below
	}
	if first < minPort || first > maxPort {
		return 0, refuse("invalid", "the first port (PATCC_FIRST_PORT or first_port) must be a number from %d to %d", minPort, maxPort)
	}
	return first, nil
}
