package service

import (
	"cmp"
	"fmt"

	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/store"
	"github.com/AC8L/patcc/internal/xara"
)

// The states of a radio.
const (
	stateOff          = "off"
	stateUnplugged    = "unplugged"
	statePortConflict = "port_conflict"
	stateStarting     = "starting"
	stateReady        = "ready"
	stateNotAnswering = "not_answering"
	stateStopped      = "stopped"
)

// RadioView is a radio as the page and the command line show it.
type RadioView struct {
	store.Radio
	ModelName string   `json:"model_name"` // "QRPLabs QMX"
	Address   string   `json:"address"`    // "127.0.0.1:4532"
	State     string   `json:"state"`      // "off", "unplugged", "port_conflict", "starting", "ready", "not_answering", "stopped"
	Detail    string   `json:"detail"`     // for example "port 4535 is in use"
	Freq      int64    `json:"freq"`       // Hz; 0 when unknown
	Command   []string `json:"command"`    // rigctld and its arguments
	Pat       string   `json:"pat"`        // "in_pat", "not_in_pat", "differs", "unknown", "pending"
	Hamlib    string   `json:"hamlib"`     // the Hamlib that runs, or would run, it; "" when none is in use
	// What a binding of this radio starts its drive at, "" when at XARA's own,
	// and the most it may be: see xara.Limit.
	DriveStart string `json:"drive_start"`
	DriveMost  int    `json:"drive_most"`
}

// Radios returns every radio in the order in which they were added. It reads
// what the supervisors and the reader of Pat last published and waits for
// nothing.
func (s *Service) Radios() []RadioView {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := make([]RadioView, len(s.file.Radios))
	for i, r := range s.file.Radios {
		views[i] = s.view(r)
	}
	return views
}

// viewOf is the view of the radio with this name.
func (s *Service) viewOf(name string) (RadioView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.radio(name)
	if err != nil {
		return RadioView{}, err
	}
	return s.view(r), nil
}

// view describes one radio. The caller holds mu.
func (s *Service) view(r store.Radio) RadioView {
	inst, hamlibErr := s.runnable(r)
	v := RadioView{
		Radio:     r,
		ModelName: s.modelName(r.Model),
		Address:   address(r.TCPPort),
		Command:   command(inst, r),
	}
	v.DriveStart, v.DriveMost = xara.Limit(r.Model, cmp.Or(r.ModelIs, s.modelName(r.Model)))
	if u := s.use(r.Model); u != nil {
		v.Hamlib = u.name()
	}
	sup := s.sups[r.Name]
	switch {
	case !r.On:
		v.State = stateOff
	case sup != nil:
		sup.mu.Lock()
		v.State, v.Detail, v.Freq = sup.state, sup.detail, sup.freq
		sup.mu.Unlock()
		v.Command, v.Hamlib = sup.command, sup.hamlibName
	case hamlibErr != nil:
		v.State, v.Detail = stateStopped, hamlibErr.Error()
	case s.ctx == nil || s.closed:
		v.State = stateStopped
	default: // between the old rigctld and the new one
		v.State = stateStarting
	}
	var detail string
	v.Pat, detail = s.inPat(r)
	v.Detail = join(v.Detail, detail)
	return v
}

// modelName is the maker and name of a model. The caller holds mu.
func (s *Service) modelName(id int) string {
	if m, ok := s.model(id); ok {
		return m.Mfg + " " + m.Name
	}
	return fmt.Sprintf("model %d", id)
}

// model finds a model in the list of the Hamlib that runs it. The caller holds
// mu.
func (s *Service) model(id int) (hamlib.Model, bool) {
	if u := s.use(id); u != nil {
		for _, m := range u.models {
			if m.ID == id {
				return m, true
			}
		}
	}
	return hamlib.Model{}, false
}
