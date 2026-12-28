package service

import (
	"fmt"
	"slices"
	"strings"

	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/store"
)

// Pat decides which modem and radio a connect uses, by the address and the rig
// of its entries for VARA HF and VARA FM. patcc sets those two when the operator
// chooses a binding for one, with Use, and at no other moment.

// PatEntryView is one of Pat's entries for VARA as the page and the command line
// show it.
type PatEntryView struct {
	Mode        string   `json:"mode"` // "varahf" or "varafm"
	Addr        string   `json:"addr"` // as saved in Pat's config, like the rig
	Rig         string   `json:"rig"`
	PTTCtrl     bool     `json:"ptt_ctrl"` // Pat's ptt_ctrl of the entry
	Modem       string   `json:"modem"`    // the binding that addr and rig name, "" when none of patcc's
	Radio       string   `json:"radio"`
	Conflict    []string `json:"conflict"`     // the other sections of Pat that point at the same listener
	ListenError string   `json:"listen_error"` // why patcc cannot listen for this mode
	Owed        bool     `json:"owed"`         // Pat has not reloaded since patcc wrote
}

// PatEntries is one view for each mode that has a binding, of Pat as it was when
// it was last read. It asks Pat nothing.
func (s *Service) PatEntries() []PatEntryView {
	addrs, _ := s.modemAddrs(s.Settings())
	views := []PatEntryView{}
	s.mu.Lock()
	for _, m := range modemModes {
		if !slices.ContainsFunc(s.file.Bindings, func(b store.Binding) bool { return b.Modem == m.modem && b.Mode == m.mode }) {
			continue
		}
		v := PatEntryView{Mode: m.mode, Owed: s.pat.owedAll || s.pat.owed[entryName(m.mode)]}
		if s.pat.reachable && s.pat.known {
			s.readEntry(&v, m, addrs[m])
		}
		views = append(views, v)
	}
	s.mu.Unlock()

	for _, l := range s.modemListeners() {
		for i := range views {
			if views[i].Mode == l.mode {
				views[i].ListenError = l.launcher.State().ListenError
			}
		}
	}
	return views
}

// readEntry puts into v what Pat holds for a mode whose listener is at addr. The
// caller holds mu.
func (s *Service) readEntry(v *PatEntryView, m modemMode, addr string) {
	entry := s.pat.vara[m.mode]
	v.Addr, v.Rig, v.PTTCtrl = entry.Addr, entry.Rig, entry.PTTCtrl
	for section, other := range s.pat.vara {
		if section != m.mode && patapi.SameAddr(other.Addr, addr) {
			v.Conflict = append(v.Conflict, sectionNames[section])
		}
	}
	slices.Sort(v.Conflict)
	if !patapi.SameAddr(entry.Addr, addr) {
		return
	}
	v.Modem = m.modem
	r, err := s.radio(entry.Rig)
	// InPat stays set when the rig is removed in Pat.
	has := slices.ContainsFunc(s.pat.rigs, func(rig patapi.Rig) bool { return rig.Name == entry.Rig })
	if _, bound := s.binding(m.modem, m.mode, entry.Rig); bound && err == nil && r.InPat && has {
		v.Radio = r.Name
	}
}

// Use chooses the binding of a modem and radio for Pat's entry of a mode: it
// sets the entry's address to where patcc listens for that modem, and its rig to
// the radio's. A radio of "" sets no rig, and leaves the address. While Pat has
// a session it takes the change and is reloaded later.
func (s *Service) Use(mode, modem, radio string) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	if modeNames[mode] == "" {
		return refuse("invalid", "the mode must be %s or %s, not %q", modeHF, modeFM, mode)
	}
	if modem != modemXara {
		return refuse("invalid", "patcc has no modem %q; it has %s", modem, modemXara)
	}
	m := modemMode{modem, mode}
	var addr, rig string
	did := fmt.Sprintf("Pat's %s set to no radio by the operator", modeNames[mode])
	if radio != "" {
		addrs, unusable := s.modemAddrs(s.Settings())
		s.mu.Lock()
		b, bound := s.binding(modem, mode, radio)
		r, missing := s.radio(radio)
		s.mu.Unlock()
		switch {
		case !bound || missing != nil:
			return noBinding(modem, mode, radio)
		case !r.InPat:
			return refuse("invalid", "%s is not in Pat as a rig of patcc; add it to Pat first", r.Name)
		case unusable[m] != "":
			return refuse("invalid", "patcc does not listen for %s: %s", m, unusable[m])
		}
		addr, rig = addrs[m], r.Name
		did = fmt.Sprintf("Pat's %s set to %s on %s by the operator: address %s, rig %q",
			modeNames[mode], strings.ToUpper(b.Modem), r.Name, addr, rig)
	}

	_, err = s.writePat(entryName(mode), func(c patapi.Config) (string, error) {
		// InPat stays set when the rig is removed in Pat, so the config is asked.
		if _, has := c.Rig(rig); rig != "" && !has {
			return "", refuse("invalid", "rig %q is no longer in Pat: it was removed or renamed there; add %s to Pat again", rig, radio)
		}
		have := c.Vara(mode)
		if have.Rig == rig && (addr == "" || have.Addr == addr) {
			return "", nil
		}
		c.SetVara(mode, addr, rig)
		return did, nil
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.hints, bindingKey{m, radio})
	s.mu.Unlock()
	return nil
}

// entryName stands for Pat's entry of a mode where writePat and what follows it
// take the name of a rig. No radio can have it, as a name has no slash.
func entryName(mode string) string { return "/" + mode }

// entryMode is the mode of the entry that name stands for, if it does for one.
func entryMode(name string) (mode string, entry bool) { return strings.CutPrefix(name, "/") }

// writtenName says in the log what a name of writePat stands for.
func writtenName(name string) string {
	if mode, entry := entryMode(name); entry {
		return fmt.Sprintf("the %s entry", modeNames[mode])
	}
	return fmt.Sprintf("rig %q", name)
}

// logRadio is the radio of a log line about what name stands for: an entry is
// no radio's.
func logRadio(name string) string {
	if _, entry := entryMode(name); entry {
		return ""
	}
	return name
}

// appliedNames says for the log what a reload has put into effect, or "".
func appliedNames(applied []string) string {
	var rigs, all []string
	for _, name := range applied {
		if _, entry := entryMode(name); entry {
			all = append(all, writtenName(name))
		} else {
			rigs = append(rigs, name)
		}
	}
	if len(rigs) > 0 {
		all = slices.Insert(all, 0, fmt.Sprintf("rigs %q", rigs))
	}
	if len(all) == 0 {
		return ""
	}
	return " for " + strings.Join(all, " and ")
}
