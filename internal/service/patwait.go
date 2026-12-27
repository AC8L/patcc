package service

import (
	"context"
	"net"
	"slices"
	"time"
)

// listenPoll is the pause between two looks at a rigctld that does not take
// connections yet.
const listenPoll = 50 * time.Millisecond

// patRigctld is the rigctld of a radio that is a rig in Pat and switched on.
type patRigctld struct {
	name, addr string
	vfo        bool // the rig has a VFO: Pat loads it only if it can reach it
	running    bool // it is being started or runs
}

// patRigctlds are the rigctld that Pat connects to when it reads its rigs.
func (s *Service) patRigctlds() []patRigctld {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []patRigctld
	for _, r := range s.file.Radios {
		if !r.InPat || !r.On {
			continue
		}
		c := patRigctld{name: r.Name, addr: address(r.TCPPort), vfo: r.VFO != ""}
		if v := s.sups[r.Name]; v != nil {
			v.mu.Lock()
			c.running = v.state == stateStarting || v.state == stateReady || v.state == stateNotAnswering
			v.mu.Unlock()
		}
		all = append(all, c)
	}
	return all
}

// takesConnections says whether a program accepts a connection at addr.
func takesConnections(ctx context.Context, addr string) bool {
	dialer := net.Dialer{Timeout: dialLimit}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// awaitRigctlds is called before Pat is made to read its rigs, by a reload or
// by its start. Pat connects to a rig with a VFO at that moment and is without
// the rig if that fails, and of a rig without one it gets no frequency. So this
// waits until the rigctld of every radio that is a rig in Pat takes
// connections: only for a rigctld that is being started or runs, no longer than
// Timings.RigctldWait, and not past ctx.
//
// It returns the radios with a VFO whose rigctld does not take connections even
// so: Pat will be without their rigs until it reads them again.
func (s *Service) awaitRigctlds(ctx context.Context) (unreached []string) {
	limit := time.Now().Add(s.o.Timings.RigctldWait)
	for {
		unreached = nil
		coming := false
		for _, c := range s.patRigctlds() {
			if takesConnections(ctx, c.addr) {
				continue
			}
			coming = coming || c.running
			if c.vfo {
				unreached = append(unreached, c.name)
			}
		}
		if !coming || ctx.Err() != nil || !time.Now().Before(limit) {
			return unreached
		}
		sleep(ctx, listenPoll)
	}
}

// oweLoad follows a reading of its rigs by Pat that could not reach the rigctld
// of these radios: Pat is without their rigs, so a reload stays owed for each,
// and the operator applies it once the radio is ready.
func (s *Service) oweLoad(unreached []string) {
	if len(unreached) == 0 {
		return
	}
	s.mu.Lock()
	unreached = slices.DeleteFunc(slices.Clone(unreached), func(name string) bool {
		_, err := s.radio(name)
		return err != nil
	})
	for _, name := range unreached {
		s.pat.owed[name] = true
	}
	s.mu.Unlock()
	s.storeOwed()
	for _, name := range unreached {
		s.log.Add(name, "rigctld does not take connections, so Pat cannot load rig %q: with a VFO set, Pat needs the rigctld when it reads its rigs. Apply to Pat once the radio is ready", name)
	}
}
