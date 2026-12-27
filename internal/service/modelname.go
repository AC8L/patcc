package service

import "github.com/AC8L/patcc/internal/store"

// A radio is stored with its model's number, and Hamlib may give a number to
// another model. So the name is stored too, and a radio whose number the Hamlib
// in use lists under another name is not started.

// nameRecorded is the log's line for a name stored for a radio that had none.
const nameRecorded = `model %d recorded as "%s", as the Hamlib in use lists it`

// sameName refuses a radio whose model has another name now than when the radio
// was set up. A radio without a stored name has nothing to differ from. The
// caller holds mu and knows that the model is listed.
func (s *Service) sameName(r store.Radio) error {
	if listed := s.modelName(r.Model); r.ModelIs != "" && r.ModelIs != listed {
		return refuse("invalid", `model %d was "%s" when this radio was set up and is "%s" in the Hamlib in use; `+
			"edit the radio to choose its model", r.Model, r.ModelIs, listed)
	}
	return nil
}

// recordName stores the listed name of the model of a radio that has none, as
// one set up by an older patcc has, and returns the radio as it is stored then.
// It is the one change to a radio that patcc makes by itself here: it touches
// nothing the operator set, and Pat is told nothing. When the file cannot be
// written the radio stays without a name, until the next start. The caller
// holds op and mu, and knows that the model is listed.
func (s *Service) recordName(r store.Radio) store.Radio {
	if r.ModelIs != "" {
		return r
	}
	named := r
	named.ModelIs = s.modelName(r.Model)
	err := s.updateLocked(func(f *store.File) {
		for i := range f.Radios {
			if f.Radios[i].Name == named.Name {
				f.Radios[i].ModelIs = named.ModelIs
			}
		}
	})
	if err != nil {
		s.log.Add(r.Name, "model %d could not be recorded: %v", r.Model, err)
		return r
	}
	s.log.Add(r.Name, nameRecorded, named.Model, named.ModelIs)
	return named
}

// listedName is modelName for a caller that does not hold mu.
func (s *Service) listedName(model int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.modelName(model)
}
