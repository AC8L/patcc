package service

import (
	"fmt"
	"slices"
	"strings"

	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/store"
)

// A radio of patcc is a serial port of this machine behind 127.0.0.1 and a
// port, and its rig in Pat names just that. A rig in Pat can be much else, such
// as a radio that runs its own rigctld on the network. So a rig that the
// operator edits in Pat is Pat's from then on: patcc leaves it alone and lists
// it with the rigs that were set up in Pat. It writes nothing to Pat for that
// and logs it.
//
// A rig that differs from its radio was edited in Pat only if it also differs
// from what patcc last saw there, which is stored with the radio. If it does
// not, the radio was changed in patcc and Pat has yet to take that.

// asWritten is the rig that patcc writes to Pat for a radio.
func asWritten(r store.Radio) patapi.Rig {
	return patapi.Rig{Name: r.Name, Network: "tcp", Address: address(r.TCPPort), VFO: r.VFO}
}

// asSeen is how a rig is in Pat, but for its name: what it points at and its
// VFO, as text.
func asSeen(rig patapi.Rig) string {
	if rig.VFO == "" {
		return where(rig)
	}
	return where(rig) + ", VFO " + rig.VFO
}

// where is what a rig in Pat points at, as text.
func where(rig patapi.Rig) string {
	if rig.Network == "tcp" {
		return rig.Address
	}
	return strings.TrimSpace(rig.Network + " " + rig.Address)
}

// lastSeen is how the rig of a radio was when patcc last saw it in Pat. A file
// of an older patcc does not say, and then the rig was as the radio is.
func lastSeen(r store.Radio) string {
	if r.PatSeen != "" {
		return r.PatSeen
	}
	return asSeen(asWritten(r))
}

// rigNotKept says why the rig of a radio in this config of Pat's is not the one
// that patcc keeps there, "" if it is. A radio's InPat says only how that was when
// patcc last dealt with the rig.
func rigNotKept(c patapi.Config, r store.Radio) string {
	rig, has := c.Rig(r.Name)
	switch {
	case !has:
		return fmt.Sprintf("rig %q is no longer in Pat: it was removed or renamed there; add %s to Pat again", r.Name, r.Name)
	case rig == asWritten(r) || asSeen(rig) == lastSeen(r): // the latter while Pat has yet to take a change
		return ""
	}
	return fmt.Sprintf("rig %q was edited in Pat (now %s), so it is not the rig of patcc's radio %s; "+
		"remove it in Pat and add %s to Pat again", r.Name, asSeen(rig), r.Name, r.Name)
}

// A rigEdit is what patcc finds in Pat about the rig of one of its radios and
// has yet to deal with.
type rigEdit struct {
	radio  store.Radio
	at     string // not "": the rig is as patcc wrote it, and this is to be stored as seen
	edited string // not "": the rig was edited in Pat, and this is how it is now
	gone   bool   // Pat has no rig of that name any more
}

// rigEdits are the edits to deal with now. The caller holds mu.
func (s *Service) rigEdits() []rigEdit {
	if !s.pat.reachable || !s.pat.known {
		return nil
	}
	var edits []rigEdit
	for _, r := range s.file.Radios {
		if !r.InPat {
			continue
		}
		if e, due := s.rigEdit(r); due {
			edits = append(edits, e)
		}
	}
	return edits
}

// rigEdit compares the rig of one radio in Pat with the radio. due is false
// when there is nothing new to do or to say. The caller holds mu.
func (s *Service) rigEdit(r store.Radio) (e rigEdit, due bool) {
	e.radio = r
	i := slices.IndexFunc(s.pat.rigs, func(rig patapi.Rig) bool { return rig.Name == r.Name })
	if i < 0 {
		e.gone = true
		return e, s.pat.found[r.Name] == ""
	}
	rig := s.pat.rigs[i]
	switch {
	case rig == asWritten(r):
		e.at = asSeen(rig)
		return e, r.PatSeen != e.at || s.pat.found[r.Name] != ""
	case asSeen(rig) == lastSeen(r):
		return e, false // the radio is ahead of Pat
	}
	e.edited = asSeen(rig)
	return e, true
}

// yieldRigs deals with what the operator changed in Pat about the rigs of
// patcc's radios; see the top of this file. It runs after each read of Pat's
// config that was understood.
func (s *Service) yieldRigs() {
	s.mu.Lock()
	due := len(s.rigEdits()) > 0
	s.mu.Unlock()
	if !due {
		return
	}
	// As an operator's action: none is under way while a radio is changed.
	end, err := s.begin()
	if err != nil {
		return
	}
	defer end()

	// Anew, because an action may have come before.
	s.mu.Lock()
	edits := s.rigEdits()
	s.mu.Unlock()
	for _, e := range edits {
		name := e.radio.Name
		switch {
		case e.gone:
			s.tell(name, "rig %q is no longer in Pat: it was removed or renamed there; patcc changes nothing", name)
		case e.edited != "":
			text := fmt.Sprintf("rig %q was edited in Pat (now %s); patcc leaves it to Pat, among the rigs it does not run, and this radio is not in Pat",
				name, e.edited)
			// The row has the reason from the moment it says "not in Pat".
			s.mu.Lock()
			before := s.pat.found[name]
			s.pat.found[name] = text
			s.mu.Unlock()
			err := s.replace(name, func(r *store.Radio) { r.InPat, r.PatSeen = false, "" })
			if err != nil {
				s.mu.Lock()
				s.pat.found[name] = before
				s.mu.Unlock()
				s.tell(name, "rig %q was edited in Pat, and patcc could not store that: %v", name, err)
				continue
			}
			s.log.Add(name, "%s", text)
		default:
			err := s.replace(name, func(r *store.Radio) { r.PatSeen = e.at })
			if err != nil {
				s.tell(name, "patcc could not store what it saw of rig %q in Pat: %v", name, err)
				continue
			}
			s.mu.Lock()
			delete(s.pat.found, name)
			s.mu.Unlock()
		}
	}
}

// tell notes what patcc found in Pat about a radio's rig, for the radio's row,
// and logs it unless the log has it already.
func (s *Service) tell(name, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	s.mu.Lock()
	news := s.pat.found[name] != text
	s.pat.found[name] = text
	s.mu.Unlock()
	if news {
		s.log.Add(name, "%s", text)
	}
}
