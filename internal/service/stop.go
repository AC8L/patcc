package service

import "strings"

// Stop is the operator's request, from the page or the command line, to stop
// patcc. Before anything is stopped the log says how patcc is started again,
// because after it the page no longer answers. Stop itself stops nothing: who
// runs the service waits for StopRequested and then closes it, as at an
// interrupt. The command is returned too, for the page and the command line to
// show.
func (s *Service) Stop(confirm bool) (startCommand string, err error) {
	if !confirm {
		var running, stops []string
		for _, l := range s.modemListeners() {
			if radio := l.radioNow(l.launcher.State()); radio != "" {
				running = append(running, l.about(radio))
			}
		}
		if len(running) == 1 {
			stops = append(stops, "it")
		} else if len(running) > 1 {
			stops = append(stops, "them")
		}
		s.mu.Lock()
		if len(s.sups) > 0 {
			stops = append(stops, "the rigctld of every radio")
		}
		if s.patRun != nil {
			stops = append(stops, "the Pat that it started")
		}
		s.mu.Unlock()
		what := "patcc's page will no longer answer"
		if len(stops) > 0 {
			last := stops[len(stops)-1]
			if before := stops[:len(stops)-1]; len(before) > 0 {
				last = strings.Join(before, ", ") + " and " + last
			}
			what = "patcc will stop " + last + ", and its page will no longer answer"
		}
		what = join(strings.Join(running, "; "), what)
		return "", refuse("needs_confirm", "%s; confirm to stop patcc", what)
	}
	s.stopOnce.Do(func() {
		s.log.Add("", "patcc is stopped by the operator; to start it again: %s", s.o.StartCommand)
		close(s.stopAsked)
	})
	return s.o.StartCommand, nil
}

// StopRequested is closed once the operator has asked for patcc to stop.
func (s *Service) StopRequested() <-chan struct{} { return s.stopAsked }
