package supervisor

// run is the supervision loop: one channel watched, one sentence per fact.
//
// docs/design/lifecycle.md section 3. The loop selects on the dead client's
// Exited() and nothing else, so there is exactly one exit detector in the app
// (acp.Client, which closes Exited from stdout EOF and from the reaper's wait
// result). The write-failure path in .74 reaches the same channel through
// exitError, and a supervisor that added a second detector would race it.

import (
	"strconv"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

func (s *Supervisor) loop(c *acp.Client) {
	defer close(s.done)
	defer close(s.events)
	for {
		select {
		case <-c.Exited():
			// A stop is not a crash. Stop cancels this context before it closes
			// the client, so both channels can be ready at the same instant and
			// Go picks between ready cases at random: without this check a
			// deliberate quit would sometimes paint "muse-core exited (signal:
			// terminated)" in the transcript, which is a lie about who ended the
			// session and makes a real crash sentence worthless.
			if s.ctx.Err() != nil {
				return
			}
		case <-s.ctx.Done():
			return
		}

		// Copy what only this client knows, while it is still the current one:
		// Close() releases the streams, and the exit status and stderr tail are
		// the two facts a crash sentence is made of.
		stderr := c.StderrTail(8)
		waitErr, reaped := c.WaitErr()
		err := c.ExitError()
		if !s.send(Event{
			Kind:      Stopped,
			Err:       err,
			WaitErr:   waitErr,
			Reaped:    reaped,
			SessionID: s.SessionID(),
			Stderr:    stderr,
			Version:   s.Version(),
		}) {
			return
		}
		_ = c.Close()

		// A crash is a crash: restartable until the budget says otherwise, even
		// when the exit status is a cause that would have been permanent at
		// spawn time. Only the spawner can know that (run: restart()).
		next, version, attempt, ok := s.restart()
		if !ok {
			return
		}
		s.mu.Lock()
		s.client, s.version = next, version
		s.mu.Unlock()
		if !s.send(Event{
			Kind:      Recovered,
			Client:    next,
			Attempt:   attempt,
			Max:       s.opts.Policy.Max,
			SessionID: s.SessionID(),
			Version:   version,
		}) {
			return
		}
		c = next
	}
}

// restart waits and spawns until it has a live client: the budget is gone, the
// spawn failed permanently, or the person stopped the app.
//
// The attempt number is the count of crashes inside the window, so the pauses
// escalate with the failures the person actually saw, and a core that recovers
// and runs for a while starts again at the first pause.
func (s *Supervisor) restart() (*acp.Client, string, int, bool) {
	for {
		now := s.opts.Now()
		s.mu.Lock()
		s.crashes = s.opts.Policy.Within(s.crashes, now)
		exhausted := s.opts.Policy.Exhausted(s.crashes, now)
		if !exhausted {
			s.crashes = append(s.crashes, now)
		}
		attempt := len(s.crashes)
		s.mu.Unlock()

		if exhausted {
			s.send(Event{
				Kind:      GaveUp,
				Err:       ErrBudget,
				Attempt:   attempt,
				Max:       s.opts.Policy.Max,
				SessionID: s.SessionID(),
			})
			return nil, "", attempt, false
		}

		delay := s.opts.Policy.Delay(attempt)
		if !s.send(Event{
			Kind:      Restarting,
			Attempt:   attempt,
			Max:       s.opts.Policy.Max,
			Delay:     delay,
			SessionID: s.SessionID(),
		}) {
			return nil, "", attempt, false
		}
		if !s.opts.Sleep(s.ctx, delay) || s.ctx.Err() != nil {
			return nil, "", attempt, false
		}

		c, version, err := s.opts.Spawn(s.ctx, s.sessionID)
		if err == nil {
			return c, version, attempt, true
		}
		if s.ctx.Err() != nil {
			return nil, "", attempt, false
		}
		s.logf("attempt " + strconv.Itoa(attempt) + ": " + err.Error())
		if acp.IsPermanent(err) {
			s.send(Event{
				Kind:      GaveUp,
				Err:       err,
				Permanent: true,
				Attempt:   attempt,
				Max:       s.opts.Policy.Max,
				SessionID: s.SessionID(),
			})
			return nil, "", attempt, false
		}
	}
}

// send hands an event to the reader, or reports false when supervision ended.
func (s *Supervisor) send(e Event) bool {
	select {
	case s.events <- e:
		return true
	case <-s.ctx.Done():
		return false
	}
}

func (s *Supervisor) logf(line string) {
	if s.opts.Log != nil {
		s.opts.Log(line)
	}
}
