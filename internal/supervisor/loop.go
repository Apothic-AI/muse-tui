package supervisor

import (
	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// Attach supervises c, the client the launch already connected and greeted, on
// behalf of the chat sessionID, and announces nothing for it: the caller has it
// on screen already. The session id is passed here rather than to New because a
// launch may mint it (session/new) after the supervisor exists, and every restart
// must re-open the chat the person is actually in.
func (s *Supervisor) Attach(c *acp.Client, sessionID, version string) {
	s.mu.Lock()
	if s.ctx.Err() != nil {
		// Stopped before it ever started: do not launch a loop that would
		// close the streams a second time.
		s.mu.Unlock()
		_ = c.Close()
		return
	}
	s.client, s.sessionID, s.version, s.started = c, sessionID, version, true
	s.mu.Unlock()
	go s.loop(c)
}

// Events is the supervision stream; closed when the loop returns.
func (s *Supervisor) Events() <-chan Event { return s.events }

// Client is the connected client, nil while a restart is pending and after the
// loop gave up.
func (s *Supervisor) Client() *acp.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// SessionID is the chat the supervisor keeps re-opening. It is empty until
// Attach, and it never changes across a restart: that is the point.
func (s *Supervisor) SessionID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionID
}

// Version is the --version line of the connected core, as the spawner saw it.
func (s *Supervisor) Version() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Done is closed when supervision has finished, for any reason.
func (s *Supervisor) Done() <-chan struct{} { return s.done }

// Stop ends supervision, interrupts a pending backoff, and closes the connected
// client. Idempotent.
func (s *Supervisor) Stop() {
	s.stopOnce.Do(func() {
		s.kill()
		s.mu.Lock()
		c, started := s.client, s.started
		s.client = nil
		if !started {
			// No loop will ever close these, and a caller waiting on Done
			// must not wait for a supervisor that never began.
			close(s.done)
			close(s.events)
		}
		s.mu.Unlock()
		if c != nil {
			_ = c.Close()
		}
	})
}
