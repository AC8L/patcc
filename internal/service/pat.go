package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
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
	patDiffers = "differs" // Pat has yet to take the radio's new address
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
	Started    bool         `json:"started"`     // by patcc, which starts it again if it exits
	Output     []string     `json:"output"`      // of the newest Pat that patcc started
	Version    string       `json:"version"`     // of the carried Pat while patcc runs that, "" otherwise
	Carried    bool         `json:"carried"`     // the Pat that patcc runs is the one it carries
}

// patState is what patcc knows of Pat. Service.mu guards it.
type patState struct {
	asked     bool   // at least once
	reachable bool   // it answered, if only with an error
	answer    string // that error
	session   bool
	known     bool // whether the config could be read, and so rigs holds
	rigs      []patapi.Rig
	vara      map[string]patapi.VaraEntry // the entries of sectionNames, if known
	writes    int                         // counts them, so that a config read before one is not used after it

	reloading bool // a reload is being sent or waited for, and readPat asks nothing

	// Rigs changed in Pat's config since Pat was last reloaded. Whether there
	// are any is kept in the stored file too; owedAll is set when an earlier run
	// of patcc left it there, and then any rig may be one of them.
	owed    map[string]bool
	owedAll bool

	// sent holds, by radio, the rig of a write after which patcc could not make
	// sure or could not store that the rig is its own. It serves only to know
	// that very rig again when the operator has it added.
	sent map[string]patapi.Rig

	notes map[string]string // by radio: why Pat did not take its rig

	// found holds, by radio, what patcc saw that the operator did to its rig in
	// Pat, as the log has it; see yieldRigs.
	found map[string]string

	// first holds the radios whose rig is still to be added for the first time:
	// true until the radio is ready, then false until the rig is dealt with. It
	// is not stored, so only an AddRadio of this run leads to that write.
	first map[string]bool
}

// read keeps what patcc looks at of Pat's config. The caller holds mu.
func (p *patState) read(config patapi.Config) {
	p.rigs = config.Rigs()
	p.vara = map[string]patapi.VaraEntry{}
	for section := range sectionNames {
		p.vara[section] = config.Vara(section)
	}
}

// reached notes whether Pat answered, and with what error if so, and reports
// whether that is news. The caller holds mu.
func (p *patState) reached(ok bool, answer string) (news bool) {
	news = !p.asked || p.reachable != ok || p.answer != answer
	p.asked, p.reachable, p.answer = true, ok, answer
	return news
}

// forget drops what was read of Pat, a read under way included, because Pat is
// gone or is now looked for elsewhere. The caller holds mu.
func (p *patState) forget() {
	p.writes++
	p.asked, p.reachable, p.answer = false, false, ""
	p.session, p.known, p.rigs, p.vara = false, false, nil, nil
}

// reloadOwed says whether Pat is still to be reloaded. The caller holds mu.
func (p *patState) reloadOwed() bool { return p.owedAll || len(p.owed) > 0 }

// isSent says whether rig is the one that patcc sent for its radio without
// learning what became of it. The caller holds mu.
func (p *patState) isSent(rig patapi.Rig) bool {
	sent, ok := p.sent[rig.Name]
	return ok && rig == sent
}

// patAddr is Pat's address: the first of these that is given, or the default.
func patAddr(env, setting string) string {
	addr := cmp.Or(env, setting, defaultPatAddr)
	if base, err := patapi.Normalize(addr); err == nil {
		return base
	}
	return addr // each request to it says what is wrong
}

// patAddress is Pat's address as it is set. It may stand for every interface of
// this machine; see patReach.
func (s *Service) patAddress() string {
	s.mu.Lock()
	setting := s.file.Settings.PatAddr
	s.mu.Unlock()
	return patAddr(s.o.Env("PATCC_PAT_ADDR"), setting)
}

// patClient talks to the Pat at patAddress.
func (s *Service) patClient() patapi.Client {
	return patapi.Client{Base: patReach(s.patAddress())}
}

// Pat describes Pat as it was when it was last read. It asks Pat nothing.
func (s *Service) Pat() PatView {
	addr := s.patAddress()
	s.mu.Lock()
	defer s.mu.Unlock()
	output := []string{}
	if s.patChild != nil {
		output = append(output, s.patChild.Output()...)
	}
	// Between an exit and the next start no Pat of patcc's runs.
	fromCarried := s.patRun != nil && s.patCarried && !exited(s.patChild, 0)
	var version string
	if fromCarried {
		c, _ := s.o.Carried.Component(patComponent)
		version = c.Version
	}
	return PatView{
		Version:    version,
		Carried:    fromCarried,
		Addr:       addr,
		Reachable:  s.pat.reachable,
		Session:    s.pat.session,
		NeedsApply: s.pat.reloadOwed(),
		OtherRigs:  s.otherRigs(s.pat.rigs),
		Started:    s.patRun != nil,
		Output:     output,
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
	if !s.pat.reachable || !s.pat.known {
		return patUnknown, s.pat.answer
	}
	i := slices.IndexFunc(s.pat.rigs, func(rig patapi.Rig) bool { return rig.Name == r.Name })
	switch {
	case i >= 0 && !r.InPat && s.pat.isSent(s.pat.rigs[i]):
		state, detail = patLacksIt, "Pat has the rig, but patcc is not sure of it; add it to Pat again"
	case i >= 0 && !r.InPat:
		state, detail = patLacksIt, join(s.pat.found[r.Name], fmt.Sprintf("the name %q is taken in Pat", r.Name))
	case i < 0:
		state, detail = patLacksIt, join(s.pat.found[r.Name], s.pat.notes[r.Name])
	case s.pat.rigs[i] != asWritten(r):
		state, detail = patDiffers, join("Pat has this rig at "+where(s.pat.rigs[i]), s.pat.notes[r.Name])
	case s.pat.owedAll || s.pat.owed[r.Name]:
		state = patPending
	default:
		state = patHasIt
	}
	return state, join(detail, s.pat.answer)
}

// join puts two remarks after each other, either of which may be "".
func join(a, b string) string {
	if a != "" && b != "" {
		a += "; "
	}
	return a + b
}

// forgetPat drops what is kept about Pat for a radio whose name is no longer in
// use. The caller holds mu.
func (s *Service) forgetPat(name string) {
	delete(s.pat.first, name)
	delete(s.pat.notes, name)
	delete(s.pat.sent, name)
	delete(s.pat.found, name)
}

// readPat reads Pat every PatPoll until the service ends. It never writes to
// Pat. A rig of patcc's that it finds edited there is left to Pat.
func (s *Service) readPat() {
	defer s.wg.Done()
	for s.bg.Err() == nil {
		s.lookAtPat()
		sleep(s.bg, s.o.Timings.PatPoll)
	}
}

func (s *Service) lookAtPat() {
	s.mu.Lock()
	writes, reloading := s.pat.writes, s.pat.reloading
	s.mu.Unlock()
	if reloading {
		return
	}

	c := s.patClient()
	config, err := c.Config(s.bg)
	known := err == nil
	var status patapi.Status
	if known {
		status, err = c.Status(s.bg)
	}
	if s.bg.Err() != nil {
		return // that ended the request
	}
	var answer string
	if isAnswer(err) {
		answer = err.Error()
	}

	s.mu.Lock()
	if s.pat.writes != writes {
		s.mu.Unlock()
		return // out of date
	}
	news := s.pat.reached(err == nil || answer != "", answer)
	s.pat.session, s.pat.known = status.Session(), known
	s.pat.read(config)
	s.mu.Unlock()

	switch {
	case !news:
	case answer != "":
		s.log.Add("", "Pat answers at %s, but with an error: %s", c.Base, answer)
	case err != nil:
		s.log.Add("", "%v", patError(c, err))
	default:
		s.log.Add("", patAnswers, c.Base)
	}
	if known && err == nil {
		s.yieldRigs()
	}
}

// isAnswer says whether a failed request to Pat was answered, with an error.
func isAnswer(err error) bool {
	var answer *patapi.StatusError
	return errors.As(err, &answer)
}

// patError explains a failed request to Pat: any answer is a refusal, and only
// no answer means that Pat cannot be reached.
func patError(c patapi.Client, err error) error {
	if isAnswer(err) {
		return refuse("pat_refused", "%v", err)
	}
	return refuse("pat_unreachable", "Pat cannot be reached at %s: %v", c.Base, err)
}

// askFirst refuses an action on a radio without confirm while a modem runs on it,
// and while Pat reports a session or does not say whether it has one. Pat is asked
// now: what was read last may be older than the session.
func (s *Service) askFirst(confirm bool, radio, action string) error {
	if confirm {
		return nil
	}
	if about := join(s.aboutModems(radio), s.sessionAt(s.patClient())); about != "" {
		return refuse("needs_confirm", "%s; confirm to %s", about, action)
	}
	return nil
}

// askFirstAt is askFirst for the Pat at c itself.
func (s *Service) askFirstAt(c patapi.Client, confirm bool, action string) error {
	if confirm {
		return nil
	}
	if about := s.sessionAt(c); about != "" {
		return refuse("needs_confirm", "%s; confirm to %s", about, action)
	}
	return nil
}

// sessionAt asks the Pat at c about a session. It returns "" when there is none,
// which includes that nothing listens there, and else what to tell the operator.
func (s *Service) sessionAt(c patapi.Client) string {
	status, err := c.Status(s.bg)
	switch {
	case err == nil && status.Session():
		return "Pat is in a Winlink session"
	case err == nil:
		return ""
	case isAnswer(err) || listens(s.bg, c.Base) || s.bg.Err() != nil: // the last ends the questions early
		return "Pat does not say whether it has a session"
	}
	return ""
}

// askBeforeRemoval is the refusal to remove a radio without confirm. It names
// the bindings that go with it, and the transports in Pat that would be left
// without a rig.
func (s *Service) askBeforeRemoval(r store.Radio) error {
	msg := fmt.Sprintf("confirm to remove %s", r.Name)
	if about := join(s.aboutModems(r.Name), s.sessionAt(s.patClient())); about != "" {
		msg = about + "; " + msg
	}
	if bound := s.boundTo(r.Name); len(bound) > 0 {
		msg += " with its bindings (" + strings.Join(bound, ", ") + ")"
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
	if logged, err := s.addRig(r); err != nil && !logged {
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
	_, err = s.addRig(r)
	return err
}

// addRig gives Pat the rig of a radio, unless Pat has it already or has one of
// that name which patcc did not create. The results are those of writePat. The
// caller holds op.
func (s *Service) addRig(r store.Radio) (logged bool, err error) {
	want := asWritten(r)
	var asWanted patapi.Config // Pat's, when there is nothing to write
	logged, err = s.writePat(r.Name, func(c patapi.Config) (string, error) {
		have, ok := c.Rig(r.Name)
		s.mu.Lock()
		own := r.InPat || s.pat.isSent(have)
		s.mu.Unlock()
		if ok && !own {
			return "", refuse("name_taken", "the name %q is taken in Pat", r.Name)
		}
		if ok && have == want {
			asWanted = c
			return "", nil
		}
		c.SetRigVFO(r.Name, want.Address, want.VFO)
		return fmt.Sprintf("rig %q in Pat set to %s", r.Name, asSeen(want)), nil
	})
	if err != nil || asWanted == nil {
		return logged, err
	}
	s.mu.Lock()
	settled := r.InPat && !s.pat.owedAll && !s.pat.owed[r.Name]
	s.mu.Unlock()
	if settled {
		return false, nil
	}
	return s.patTook(s.patClient(), r.Name, asWanted)
}

// changeRig gives the rig of a radio its new name, its new address or both. If
// Pat does not take that, the radio keeps its change and the log says what Pat
// is left with. The caller holds op and has marked a renamed radio as not in
// Pat: until Pat has the new name, a rig of that name is not patcc's.
func (s *Service) changeRig(old, r store.Radio) {
	renamed, moved := r.Name != old.Name, r.TCPPort != old.TCPPort || r.VFO != old.VFO
	want := asWritten(r)
	logged, err := s.writePat(r.Name, func(c patapi.Config) (string, error) {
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
			c.SetRigVFO(r.Name, want.Address, want.VFO)
			did = append(did, fmt.Sprintf("rig %q in Pat set to %s", r.Name, asSeen(want)))
		}
		return strings.Join(did, "; "), nil
	})
	switch {
	case err == nil || logged:
	case renamed:
		s.log.Add(r.Name, "rig %q stays in Pat under that name, among the rigs patcc does not run; %q is not in Pat: %v", old.Name, r.Name, err)
	default:
		s.log.Add(r.Name, "rig %q in Pat not changed to %s: %v", r.Name, asSeen(want), err)
	}
}

// removeRig takes the rig of a radio that is gone out of Pat, and out of the
// transports that named it. The caller holds op.
func (s *Service) removeRig(name string) {
	logged, err := s.writePat(name, func(c patapi.Config) (string, error) {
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
	if err != nil && !logged {
		s.log.Add(name, "rig %q stays in Pat, among the rigs patcc does not run: %v", name, err)
	}
}

// writePat is the one place that writes Pat's config. It reads the config, lets
// change alter the rig called name, or the entry that name stands for (see
// entryName), sends the config back and has Pat reload it, unless there is a
// session. change returns what it did for the log, or "" when there is nothing
// to write. The caller holds op, for an operator's action.
//
// The error is nil once Pat has the config and that is stored, also when the
// reload is still owed. With an error, logged says that Pat has the change or
// may have it, and that the log tells so; otherwise Pat is as it was.
func (s *Service) writePat(name string, change func(patapi.Config) (string, error)) (logged bool, err error) {
	c := s.patClient()
	config, err := c.Config(s.bg)
	if err != nil {
		return false, patError(c, err)
	}
	did, err := change(config)
	if err != nil || did == "" {
		return false, err
	}
	// From here Close does not cut it short: patcc must know what Pat took.
	ctx := context.WithoutCancel(s.bg)
	err = c.PutConfig(ctx, config)
	if isAnswer(err) {
		s.mu.Lock()
		if _, missing := s.radio(name); missing == nil {
			s.pat.notes[name] = fmt.Sprintf("the rig is not as it should be in Pat: %v", err)
		}
		s.mu.Unlock()
		return false, patError(c, err)
	}
	if err != nil {
		// Pat may have taken the config although its answer did not arrive.
		s.remember(name, config)
		now, readErr := c.Config(ctx)
		if readErr != nil {
			return true, s.unknownOutcome(c, name, did, err)
		}
		if !sameAt(now, config, name) {
			return false, patError(c, err)
		}
		config = now
	}
	s.log.Add(logRadio(name), "%s", did)
	return s.patTook(c, name, config)
}

// sameRig says whether two configs agree on the rig called name and on the
// transports that use it.
func sameRig(a, b patapi.Config, name string) bool {
	rigA, inA := a.Rig(name)
	rigB, inB := b.Rig(name)
	return inA == inB && rigA == rigB && slices.Equal(a.TransportsUsing(name), b.TransportsUsing(name))
}

// sameAt says whether two configs agree on what name stands for in writePat.
func sameAt(a, b patapi.Config, name string) bool {
	if mode, entry := entryMode(name); entry {
		return a.Vara(mode) == b.Vara(mode)
	}
	return sameRig(a, b, name)
}

// remember keeps the rig that was sent for a radio, for isSent.
func (s *Service) remember(name string, config patapi.Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.radio(name); err != nil {
		return
	}
	if rig, ok := config.Rig(name); ok {
		s.pat.sent[name] = rig
	}
}

// unknownOutcome notes that Pat may have taken a change. If it has, it needs a
// reload. What was read of Pat's config before says nothing any more.
func (s *Service) unknownOutcome(c patapi.Client, name, did string, cause error) error {
	s.mu.Lock()
	s.pat.writes++
	s.pat.known = false
	s.pat.owed[name] = true
	s.mu.Unlock()
	s.storeOwed()
	s.log.Add(logRadio(name), "Pat did not answer, so it is not known whether it took this: %s: %v", did, cause)
	return refuse("pat_unreachable", "Pat at %s did not answer, so it is not known whether it took this: %s: %v", c.Base, did, cause)
}

// patTook follows a change to the rig called name, or to the entry that name
// stands for, that Pat has in its config: it stores that a rig is patcc's and
// has Pat reload. The results are those of writePat. The caller holds op.
func (s *Service) patTook(c patapi.Client, name string, config patapi.Config) (logged bool, err error) {
	// The rig is patcc's before the page can see it in Pat.
	rig, have := config.Rig(name)
	saveErr := s.update(func(f *store.File) {
		f.PatReloadOwed = true
		for i := range f.Radios {
			if f.Radios[i].Name == name {
				f.Radios[i].InPat, f.Radios[i].PatSeen = have, ""
				if have {
					f.Radios[i].PatSeen = asSeen(rig)
				}
			}
		}
	})
	if saveErr != nil {
		s.remember(name, config)
	}

	s.mu.Lock()
	s.pat.writes++
	news := s.pat.reached(true, "")
	s.pat.known = true
	s.pat.read(config)
	s.pat.owed[name] = true
	delete(s.pat.notes, name)
	delete(s.pat.found, name)
	if saveErr == nil {
		delete(s.pat.sent, name)
	}
	s.mu.Unlock()
	if news {
		s.log.Add("", patAnswers, c.Base)
	}

	what := writtenName(name)
	if _, err := s.reloadPat(context.WithoutCancel(s.bg), c); err != nil {
		s.log.Add(logRadio(name), "Pat not reloaded yet for %s; apply it later: %v", what, err)
	} else {
		s.log.Add(logRadio(name), "Pat reloaded for %s", what)
	}
	if saveErr != nil {
		s.log.Add(logRadio(name), "Pat has taken the change of %s, but patcc could not store that: %v", what, saveErr)
		return true, fmt.Errorf("Pat has taken the change of %s, but patcc could not store that: %w", what, saveErr)
	}
	return false, nil
}

// storeOwed puts into the stored file whether a reload of Pat is owed.
func (s *Service) storeOwed() {
	s.mu.Lock()
	same := s.file.PatReloadOwed == s.pat.reloadOwed()
	s.mu.Unlock()
	if same {
		return
	}
	if err := s.update(func(f *store.File) { f.PatReloadOwed = s.pat.reloadOwed() }); err != nil {
		s.log.Add("", "patcc could not store whether Pat needs a reload: %v", err)
	}
}

// reloadPat has Pat read its config again, unless Pat reports a session or
// cannot say, and waits until Pat answers again. Before that it waits for the
// rigctld that are starting, see awaitRigctlds. It returns the rigs whose
// change that has put into effect.
func (s *Service) reloadPat(ctx context.Context, c patapi.Client) (applied []string, err error) {
	// Pat connects to its rigs when it reads them. Close ends this wait.
	unreached := s.awaitRigctlds(s.bg)

	// Nothing may come between these two requests.
	status, err := c.Status(ctx)
	if err == nil && !status.Session() {
		s.setReloading(true)
		defer s.setReloading(false)
		err = c.Reload(ctx)
	}

	switch {
	case status.Session():
		s.mu.Lock()
		s.pat.session = true
		s.mu.Unlock()
		return nil, refuse("pat_session", "Pat is in a Winlink session")
	case err != nil:
		return nil, patError(c, err)
	}
	s.mu.Lock()
	s.pat.session = false
	applied = slices.Sorted(maps.Keys(s.pat.owed))
	applied = slices.DeleteFunc(applied, func(name string) bool { return slices.Contains(unreached, name) })
	clear(s.pat.owed)
	s.pat.owedAll = false
	s.mu.Unlock()
	s.storeOwed()
	s.oweLoad(unreached)
	s.awaitPat(c)
	return applied, nil
}

// setReloading keeps readPat from asking a Pat that is away only to reload.
// What it is asking at the moment is not used.
func (s *Service) setReloading(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pat.reloading = on
	s.pat.writes++
}

// awaitPat waits until Pat answers again after a reload it has accepted: it
// starts its page anew and refuses connections meanwhile. Close ends the wait.
func (s *Service) awaitPat(c patapi.Client) {
	t := s.o.Timings
	ctx, cancel := context.WithTimeout(s.bg, t.ReloadWait)
	defer cancel()
	var err error
	for {
		// The pause comes first: at once, the Pat from before may still answer.
		sleep(ctx, t.ReloadPoll)
		if ctx.Err() != nil {
			break
		}
		if _, err = c.Status(ctx); err == nil || isAnswer(err) {
			return
		}
	}
	if s.bg.Err() == nil {
		s.log.Add("", "Pat was reloaded but has not answered again within %v: %v", t.ReloadWait, err)
	}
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
	s.log.Add("", "Pat reloaded by the operator%s", appliedNames(applied))
	return nil
}
