package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/proc"
)

// Where a Hamlib in use comes from.
const (
	originFolder  = "folder" // named by the operator
	originCarried = "carried"
	originPath    = "path"
)

// carriedName is the folder below the state folder that the carried programs
// are unpacked into.
const carriedName = "carried"

// HamlibView is one Hamlib in use, as the page and the command line show it.
type HamlibView struct {
	Dir       string   `json:"dir"`
	Version   string   `json:"version"`
	Build     string   `json:"build"`
	Origin    string   `json:"origin"`     // "folder" (named by the operator), "carried", "path"
	Component string   `json:"component"`  // the carried component's ID, "" otherwise
	Name      string   `json:"name"`       // the component's name, "" otherwise
	Note      string   `json:"note"`       // the component's note, "" otherwise
	Only      []int    `json:"only"`       // the models it alone serves; empty: every other model
	OnlyNames []string `json:"only_names"` // maker and name of each model of Only
	Error     string   `json:"error"`      // why it cannot be used, "" when it can
}

// hamlibUse is one Hamlib in use. It is not changed once it is in the service.
type hamlibUse struct {
	view   HamlibView
	inst   hamlib.Install // the zero Install when err is set
	models []hamlib.Model
	err    error // nil when it is usable
}

// newHamlibUse is a Hamlib that has not been looked at yet.
func newHamlibUse(origin, dir string) hamlibUse {
	return hamlibUse{view: HamlibView{Origin: origin, Dir: dir, Only: []int{}, OnlyNames: []string{}}}
}

// use is the Hamlib that runs a model: the one that serves it alone, otherwise
// the one for every other model. It is nil when there is neither. The caller
// holds mu.
func (s *Service) use(model int) *hamlibUse {
	var general *hamlibUse
	for i := range s.hamlibs {
		u := &s.hamlibs[i]
		switch {
		case slices.Contains(u.view.Only, model):
			return u
		case len(u.view.Only) == 0:
			general = u
		}
	}
	return general
}

// hamlibFor is the Hamlib that runs a model, or why none does. The caller holds mu.
func (s *Service) hamlibFor(model int) (hamlib.Install, error) {
	u := s.use(model)
	if u == nil {
		return hamlib.Install{}, refuse("no_hamlib", "no Hamlib is carried for model %d", model)
	}
	return u.inst, u.err
}

// usable says why no Hamlib can run a model, or nil.
func (s *Service) usable(model int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.hamlibFor(model)
	return err
}

// general is the Hamlib for every model without one of its own, or nil. Model
// numbers begin at 1. The caller holds mu.
func (s *Service) general() *hamlibUse { return s.use(0) }

// Hamlib is the installation in use for every model without one of its own, or
// the reason there is none.
func (s *Service) Hamlib() (hamlib.Install, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.general()
	if u == nil { // every carried Hamlib is for models of its own
		return hamlib.Install{}, refuse("no_hamlib", "no Hamlib is carried for radios without one of their own")
	}
	return u.inst, u.err
}

// Hamlibs are the Hamlibs in use. It is never nil.
func (s *Service) Hamlibs() []HamlibView {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := []HamlibView{}
	for _, u := range s.hamlibs {
		v := u.view
		v.Only, v.OnlyNames = slices.Clone(v.Only), slices.Clone(v.OnlyNames)
		views = append(views, v)
	}
	return views
}

// CarriedDir is the folder the carried programs are unpacked into, "" when
// this patcc carries none or uses none.
func (s *Service) CarriedDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.hamlibs {
		if u.view.Origin == originCarried {
			return s.carriedSetDir()
		}
	}
	return ""
}

func (s *Service) carriedRoot() string { return filepath.Join(s.o.StateDir, carriedName) }

func (s *Service) carriedSetDir() string { return filepath.Join(s.carriedRoot(), s.o.Carried.ID()) }

// Models lists the radio models Hamlib knows, with its own stand-ins only when
// showTest is set.
func (s *Service) Models(showTest bool) []hamlib.Model {
	s.mu.Lock()
	defer s.mu.Unlock()
	models := []hamlib.Model{}
	if u := s.general(); u != nil {
		for _, m := range u.models {
			if showTest || !hamlib.IsTest(m) {
				models = append(models, m)
			}
		}
	}
	return models
}

// RescanHamlib looks for Hamlib again and starts the radios that were waiting
// for it. A rigctld that runs is left running.
func (s *Service) RescanHamlib() error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()
	err = s.findHamlib(s.bg)
	s.startIdle("Hamlib was found") // the radios of each Hamlib that can be used
	return err
}

// findHamlib decides which Hamlibs are in use, unpacks the carried ones if it
// is them, and reads the models of each. It returns why the first one that
// cannot be used cannot. The caller holds op and not mu, which is taken only to
// read the setting and to hand over the result.
func (s *Service) findHamlib(ctx context.Context) error {
	s.mu.Lock()
	dir := s.file.Settings.HamlibDir
	s.mu.Unlock()
	if env := s.o.Env("PATCC_HAMLIB_DIR"); env != "" {
		dir = env
	}

	var uses []hamlibUse
	switch components := s.carriedHamlibs(); {
	case dir != "": // whether or not it can be used: there is no falling back
		uses = []hamlibUse{s.readHamlib(ctx, newHamlibUse(originFolder, dir), dir)}
	case len(components) > 0:
		uses = s.unpackHamlibs(ctx, components)
	default:
		uses = []hamlibUse{s.readHamlib(ctx, newHamlibUse(originPath, ""), "")}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.hamlibs = uses
	for _, u := range uses {
		if u.err != nil {
			return u.err
		}
	}
	return nil
}

// carriedHamlibs are the carried components that are a Hamlib: those with both
// of its programs.
func (s *Service) carriedHamlibs() []carried.Component {
	has := func(component, program string) bool {
		if runtime.GOOS == "windows" {
			program += ".exe"
		}
		return s.o.Carried.Path(s.carriedRoot(), component+"/"+program) != ""
	}
	var hamlibs []carried.Component
	for _, c := range s.o.Carried.Manifest().Components {
		if has(c.ID, "rigctld") && has(c.ID, "rigctl") {
			hamlibs = append(hamlibs, c)
		}
	}
	return hamlibs
}

// unpackHamlibs unpacks what patcc carries and reads each Hamlib of it.
func (s *Service) unpackHamlibs(ctx context.Context, components []carried.Component) []hamlibUse {
	dir := s.carriedSetDir()
	written, err := s.o.Carried.Unpack(s.carriedRoot())
	// Also after a failure: what was written before it is there now, and the
	// next look finds it as it should be.
	if len(written) > 0 {
		s.log.Add("", "unpacked %s into %s", strings.Join(written, ", "), dir)
	}
	if err != nil {
		err = refuse("no_hamlib", "Hamlib cannot be used: %v", err)
		s.log.Add("", "%v", err)
	}

	var uses []hamlibUse
	for _, c := range components {
		folder := filepath.Join(dir, c.ID)
		u := newHamlibUse(originCarried, folder)
		u.view.Component, u.view.Name, u.view.Note = c.ID, c.Name, c.Note
		u.view.Only = append(u.view.Only, c.Models...)
		if err != nil {
			u.err, u.view.Error = err, err.Error()
		} else {
			u = s.readHamlib(ctx, u, folder)
		}
		for _, id := range u.view.Only {
			name := strconv.Itoa(id)
			if i := slices.IndexFunc(u.models, func(m hamlib.Model) bool { return m.ID == id }); i >= 0 {
				name = u.models[i].Mfg + " " + u.models[i].Name
			}
			u.view.OnlyNames = append(u.view.OnlyNames, name)
		}
		uses = append(uses, u)
	}
	return uses
}

// readHamlib finds the Hamlib in dir, or on the PATH when dir is "", reads its
// models, fills in u and logs how that went.
func (s *Service) readHamlib(ctx context.Context, u hamlibUse, dir string) hamlibUse {
	var models []hamlib.Model
	inst, err := hamlib.Find(dir, s.o.LookPath)
	if err == nil {
		models, err = inst.Models(ctx)
	}
	switch {
	case err != nil:
		err = refuse("no_hamlib", "Hamlib cannot be used: %v", err)
	case len(models) == 0:
		err = refuse("no_hamlib", "Hamlib cannot be used: %s lists no radio models", inst.Rigctl)
	}
	if err != nil {
		u.err, u.view.Error = err, err.Error()
		s.log.Add("", "%v", err)
		return u
	}
	u.inst, u.models = inst, models
	u.view.Dir, u.view.Version, u.view.Build = inst.Dir, inst.Version, inst.Build
	from := ""
	if u.view.Origin == originCarried {
		from = ", carried by patcc"
	}
	s.log.Add("", "using %s in %s%s", inst.Name(), inst.Dir, from)
	return u
}

// removeOlder removes the carried programs that other patccs unpacked, each
// unless a program of running is below it. A patcc that carries nothing leaves
// them, as it cannot tell which of them are old.
func (s *Service) removeOlder(running []runEntry) {
	if !s.o.Carried.Carries() {
		return
	}
	root := s.carriedRoot()
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return // nothing there; a file in the way is reported by unpacking
	}
	older, err := carried.Older(root, s.o.Carried.ID())
	if err != nil {
		s.log.Add("", "the carried programs of an older patcc cannot be looked for: %v", err)
		return
	}
	for _, dir := range older {
		if slices.ContainsFunc(running, func(e runEntry) bool { return below(dir, e.Program) }) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			s.log.Add("", "the carried programs of an older patcc in %s cannot be removed: %v", dir, err)
			continue
		}
		s.log.Add("", "removed the carried programs of an older patcc in %s", dir)
	}
}

// below reports whether program is a file somewhere below the folder dir.
func below(dir, program string) bool {
	if program == "" {
		return false
	}
	absDir, err1 := filepath.Abs(dir)
	absProgram, err2 := filepath.Abs(program)
	if err1 != nil || err2 != nil {
		return true // when in doubt the folder stays
	}
	rel, err := filepath.Rel(absDir, absProgram)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// alive are the entries whose program still runs.
func alive(entries []runEntry) []runEntry {
	return slices.DeleteFunc(entries, func(e runEntry) bool { return !proc.Alive(e.PID) })
}
