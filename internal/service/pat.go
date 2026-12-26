package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/AC8L/patcc/internal/patapi"
	"github.com/AC8L/patcc/internal/store"
)

const defaultPatAddr = "http://localhost:8080"

const patAnswers = "Pat answers at %s"

// What a radio's row says about its rig in Pat.
const (
	patHasIt   = "in_pat"
	patLacksIt = "not_in_pat"
	patDiffers = "differs" // the rig has another address there
	patUnknown = "unknown" // Pat cannot be reached
	patPending = "pending" // Pat has yet to be reloaded
)

// PatView is Pat as the page and the command line show it.
type PatView struct {
	Addr       string       `json:"addr"`
	Reachable  bool         `json:"reachable"`
	Session    bool         `json:"session"`
	NeedsApply bool         `json:"needs_apply"` // config written, reload still owed
	OtherRigs  []patapi.Rig `json:"other_rigs"`  // rigs patcc did not create
	Started    bool         `json:"started"`     // by patcc
	Output     []string     `json:"output"`
}

// patState is what patcc knows of Pat. Service.mu guards it.
type patState struct {
	asked     bool // at least once
	reachable bool // config and status could be read
	session   bool
	rigs      []patapi.Rig
	writes    int // counts them, so that a config read before one is not used after it

	owed  map[string]bool   // rigs changed in Pat's config since Pat was last reloaded
	notes map[string]string // by radio: why Pat did not take its rig

	// first holds the radios whose rig is still to be added for the first time:
	// true until the radio is ready, then false until the rig is dealt with. It
	// is not stored, so only an AddRadio of this run leads to that write.
	first map[string]bool
}

// reached notes whether Pat could be read, and reports whether that is news. The
// caller holds mu.
func (p *patState) reached(ok bool) (news bool) {
	news = !p.asked || p.reachable != ok
	p.asked, p.reachable = true, ok
	return news
}

// patAddr is Pat's address: the first of these that is given, or the default.
func patAddr(env, setting string) string {
	addr := cmp.Or(env, setting, defaultPatAddr)
	if base, err := patapi.Normalize(addr); err == nil {
		return base
	}
	return addr // each request to it says what is wrong
}

func (s *Service) patClient() patapi.Client {
	s.mu.Lock()
	setting := s.file.Settings.PatAddr
	s.mu.Unlock()
	return patapi.Client{Base: patAddr(s.o.Env("PATCC_PAT_ADDR"), setting)}
}

// Pat describes Pat as it was when it was last read. It asks Pat nothing.
func (s *Service) Pat() PatView {
	addr := s.patClient().Base
	s.mu.Lock()
	defer s.mu.Unlock()
	return PatView{
		Addr:       addr,
		Reachable:  s.pat.reachable,
		Session:    s.pat.session,
		NeedsApply: len(s.pat.owed) > 0,
		OtherRigs:  s.otherRigs(s.pat.rigs),
		Output:     []string{},
	}
}

// otherRigs are the rigs that patcc did not create. The caller holds mu.
func (s *Service) otherRigs(rigs []patapi.Rig) []patapi.Rig {
	others := []patapi.Rig{}
	for _, rig := range rigs {
		if r, err := s.radio(rig.Name); err != nil || !r.InPat {
			others = append(others, rig)
		}
	}
	return others
}

// inPat says how a radio's rig in Pat is, and why it is not there if that is
// known. The caller holds mu.
func (s *Service) inPat(r store.Radio) (state, detail string) {
	if !s.pat.reachable {
		return patUnknown, ""
	}
	i := slices.IndexFunc(s.pat.rigs, func(rig patapi.Rig) bool { return rig.Name == r.Name })
	switch {
	case i >= 0 && !r.InPat:
		return patLacksIt, fmt.Sprintf("the name %q is taken in Pat", r.Name)
	case i < 0:
		return patLacksIt, s.pat.notes[r.Name]
	case s.pat.rigs[i].Network != "tcp" || s.pat.rigs[i].Address != address(r.TCPPort):
		return patDiffers, s.pat.notes[r.Name]
	case s.pat.owed[r.Name]:
		return patPending, ""
	}
	return patHasIt, ""
}

// forgetPat drops what is kept about Pat for a radio whose name is no longer in
// use. The caller holds mu.
func (s *Service) forgetPat(name string) {
	delete(s.pat.first, name)
	delete(s.pat.notes, name)
}

// readPat reads Pat every PatPoll until the service ends. It never writes.
func (s *Service) readPat() {
	defer s.wg.Done()
	for s.bg.Err() == nil {
		s.lookAtPat()
		sleep(s.bg, s.o.Timings.PatPoll)
	}
}

func (s *Service) lookAtPat() {
	s.mu.Lock()
	writes := s.pat.writes
	s.mu.Unlock()

	c := s.patClient()
	config, err := c.Config(s.bg)
	var status patapi.Status
	if err == nil {
		status, err = c.Status(s.bg)
	}
	if s.bg.Err() != nil {
		return // that ended the request
	}

	s.mu.Lock()
	if s.pat.writes != writes {
		s.mu.Unlock()
		return // out of date
	}
	changed := s.pat.reached(err == nil)
	s.pat.session, s.pat.rigs = status.Session(), config.Rigs()
	s.mu.Unlock()

	switch {
	case !changed:
	case err != nil:
		s.log.Add("", "%v", patError(c, err))
	default:
		s.log.Add("", patAnswers, c.Base)
	}
}

// patError explains a failed request to Pat. Only an answer of 403 is a
// refusal, and only no answer at all means that Pat cannot be reached.
func patError(c patapi.Client, err error) error {
	var answer *patapi.StatusError
	switch {
	case !errors.As(err, &answer):
		return refuse("pat_unreachable", "Pat cannot be reached at %s: %v", c.Base, err)
	case answer.Code == http.StatusForbidden:
		return refuse("pat_refused", "%v", err)
	}
	return err
}

// askFirst refuses an action without confirm while Pat reports a session. Pat
// is asked now: what was read last may be older than the session.
func (s *Service) askFirst(confirm bool, action string) error {
	if confirm || !s.inSession() {
		return nil
	}
	return refuse("needs_confirm", "Pat is in a Winlink session; confirm to %s", action)
}

// inSession asks Pat whether it has a session. A Pat that cannot tell has none.
func (s *Service) inSession() bool {
	status, err := s.patClient().Status(s.bg)
	return err == nil && status.Session()
}

// askBeforeRemoval is the refusal to remove a radio without confirm. It names
// the transports in Pat that would be left without a rig.
func (s *Service) askBeforeRemoval(r store.Radio) error {
	msg := fmt.Sprintf("confirm to remove %s", r.Name)
	if s.inSession() {
		msg = "Pat is in a Winlink session; " + msg
	}
	if r.InPat {
		msg += " and its rig in Pat"
		if config, err := s.patClient().Config(s.bg); err == nil {
			if using := config.TransportsUsing(r.Name); len(using) > 0 {
				msg += "; these transports in Pat will have no rig: " + strings.Join(using, ", ")
			}
		}
	}
	return refuse("needs_confirm", "%s", msg)
}

// checkPatName refuses a name that a rig in Pat has which patcc did not create.
// Without an answer from Pat any name will do.
func (s *Service) checkPatName(name string) error {
	config, err := s.patClient().Config(s.bg)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rig := range s.otherRigs(config.Rigs()) {
		if strings.EqualFold(rig.Name, name) {
			return refuse("name_taken", "there is already a rig %q in Pat", rig.Name)
		}
	}
	return nil
}

// ready is told by a supervisor that its radio answers. It waits for nothing:
// the first add to Pat, if there is one to do, has its own goroutine.
func (s *Service) ready(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pat.first[name] && !s.closed {
		s.pat.first[name] = false
		s.wg.Add(1)
		go s.firstAdd(name)
	}
}

// firstAdd adds the rig of a radio that has become ready for the first time. It
// tries once; after that it is for the operator to do.
func (s *Service) firstAdd(name string) {
	defer s.wg.Done()
	end, err := s.begin()
	if err != nil {
		return
	}
	defer end()

	s.mu.Lock()
	waiting, have := s.pat.first[name]
	due := have && !waiting // else it was removed or renamed in the meantime
	if due {
		delete(s.pat.first, name)
	}
	r, err := s.radio(name)
	s.mu.Unlock()
	if !due || err != nil || r.InPat {
		return
	}
	if err := s.addRig(r); err != nil {
		s.log.Add(name, "rig %q not added to Pat: %v", name, err)
	}
}

// PatAddRig adds the rig of one radio to Pat, or repairs it there.
func (s *Service) PatAddRig(name string) error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	r, err := s.lookup(name)
	if err != nil {
		return err
	}
	return s.addRig(r)
}

// addRig gives Pat the rig of a radio, unless Pat has it already or has one of
// that name which patcc did not create. The caller holds op.
func (s *Service) addRig(r store.Radio) error {
	want := patapi.Rig{Name: r.Name, Network: "tcp", Address: address(r.TCPPort)}
	return s.writePat(r.Name, func(c patapi.Config) (string, error) {
		have, ok := c.Rig(r.Name)
		if ok && !r.InPat {
			return "", refuse("name_taken", "the name %q is taken in Pat", r.Name)
		}
		if ok && have == want {
			return "", nil
		}
		c.SetRig(r.Name, want.Address)
		return fmt.Sprintf("rig %q in Pat set to %s", r.Name, want.Address), nil
	})
}

// changeRig gives the rig of a radio its new name, its new address or both. If
// Pat does not take that, the radio keeps its change and the log says what Pat
// is left with. The caller holds op and has marked a renamed radio as not in
// Pat: until Pat has the new name, a rig of that name is not patcc's.
func (s *Service) changeRig(old, r store.Radio) {
	renamed, moved := r.Name != old.Name, r.TCPPort != old.TCPPort
	err := s.writePat(r.Name, func(c patapi.Config) (string, error) {
		var did []string
		if renamed {
			if _, taken := c.Rig(r.Name); taken {
				return "", refuse("name_taken", "the name %q is taken in Pat", r.Name)
			}
			_, had := c.Rig(old.Name)
			updated := c.RenameRig(old.Name, r.Name)
			if had {
				did = append(did, fmt.Sprintf("rig %q in Pat renamed to %q", old.Name, r.Name))
			}
			if len(updated) > 0 {
				did = append(did, fmt.Sprintf("rig %q in Pat chosen for %s", r.Name, strings.Join(updated, ", ")))
			}
		}
		if moved {
			c.SetRig(r.Name, address(r.TCPPort))
			did = append(did, fmt.Sprintf("rig %q in Pat set to %s", r.Name, address(r.TCPPort)))
		}
		return strings.Join(did, "; "), nil
	})
	switch {
	case err == nil:
	case renamed:
		s.log.Add(r.Name, "rig %q stays in Pat under that name, among the rigs patcc does not run; %q is not in Pat: %v", old.Name, r.Name, err)
	default:
		s.log.Add(r.Name, "rig %q in Pat not changed to %s: %v", r.Name, address(r.TCPPort), err)
	}
}

// removeRig takes the rig of a radio that is gone out of Pat, and out of the
// transports that named it. The caller holds op.
func (s *Service) removeRig(name string) {
	err := s.writePat(name, func(c patapi.Config) (string, error) {
		_, had := c.Rig(name)
		cleared := c.RemoveRig(name)
		var did []string
		if had {
			did = append(did, fmt.Sprintf("rig %q removed from Pat", name))
		}
		if len(cleared) > 0 {
			did = append(did, "no rig in Pat now for "+strings.Join(cleared, ", "))
		}
		return strings.Join(did, "; "), nil
	})
	if err != nil {
		s.log.Add(name, "rig %q stays in Pat, among the rigs patcc does not run: %v", name, err)
	}
}

// writePat is the one place that writes Pat's config. It reads the config, lets
// change alter the rig called name, sends the config back and has Pat reload
// it, unless there is a session. change returns what it did for the log, or ""
// when there is nothing to write. The caller holds op, for an operator's action.
//
// The error is nil once Pat has the config, also when the reload is still owed.
func (s *Service) writePat(name string, change func(patapi.Config) (string, error)) error {
	c := s.patClient()
	config, err := c.Config(s.bg)
	if err != nil {
		return patError(c, err)
	}
	did, err := change(config)
	if err != nil || did == "" {
		return err
	}
	// From here Close does not cut it short: patcc must know what Pat took.
	ctx := context.WithoutCancel(s.bg)
	if err := c.PutConfig(ctx, config); err != nil {
		var answer *patapi.StatusError
		s.mu.Lock()
		if _, missing := s.radio(name); missing == nil && errors.As(err, &answer) {
			s.pat.notes[name] = fmt.Sprintf("the rig is not as it should be in Pat: %v", err)
		}
		s.mu.Unlock()
		return patError(c, err)
	}
	s.log.Add(name, "%s", did)

	// The rig is patcc's before the page can see it in Pat.
	_, have := config.Rig(name)
	var saveErr error
	if r, err := s.lookup(name); err == nil && r.InPat != have {
		saveErr = s.replace(name, func(r *store.Radio) { r.InPat = have })
	}
	s.mu.Lock()
	s.pat.writes++
	news := s.pat.reached(true)
	s.pat.rigs = config.Rigs()
	s.pat.owed[name] = true
	delete(s.pat.notes, name)
	s.mu.Unlock()
	if news {
		s.log.Add("", patAnswers, c.Base)
	}

	if _, err := s.reloadPat(ctx, c); err != nil {
		s.log.Add(name, "Pat not reloaded yet for rig %q; apply it later: %v", name, err)
	} else {
		s.log.Add(name, "Pat reloaded for rig %q", name)
	}
	if saveErr != nil {
		return fmt.Errorf("Pat has the rig, but that could not be stored: %w", saveErr)
	}
	return nil
}

// reloadPat has Pat read its config again, unless Pat reports a session or
// cannot say. It returns the rigs whose change that has put into effect.
func (s *Service) reloadPat(ctx context.Context, c patapi.Client) (applied []string, err error) {
	// Nothing may come between these two requests.
	status, err := c.Status(ctx)
	if err == nil && !status.Session() {
		err = c.Reload(ctx)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case status.Session():
		s.pat.session = true
		return nil, refuse("pat_session", "Pat is in a Winlink session")
	case err != nil:
		return nil, patError(c, err)
	}
	s.pat.session = false
	applied = slices.Sorted(maps.Keys(s.pat.owed))
	clear(s.pat.owed)
	return applied, nil
}

// PatApply has Pat read its config again now. While Pat reports a session that
// is refused.
func (s *Service) PatApply() error {
	end, err := s.begin()
	if err != nil {
		return err
	}
	defer end()

	applied, err := s.reloadPat(s.bg, s.patClient())
	if err != nil {
		return err
	}
	what := "no change was waiting"
	if len(applied) > 0 {
		what = fmt.Sprintf("changed rigs: %q", applied)
	}
	s.log.Add("", "Pat reloaded by the operator (%s)", what)
	return nil
}
