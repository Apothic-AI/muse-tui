package supervisor

import (
	"time"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// Event is one supervision fact, in the order the reader should hear it.
type Event struct {
	Kind    Kind
	Attempt int
	Max     int
	Delay   time.Duration

	Err       error
	Permanent bool
	// WaitErr is the reaped child's wait result for Stopped: nil for an orderly
	// exit, an ExitError for a non-zero one, a signal when it was killed. Reaped
	// is false when the exit status was not yet available.
	WaitErr error
	Reaped  bool

	// Client is the live client for Started and Recovered; nil otherwise.
	Client *acp.Client
	// SessionID is the chat this event concerns.
	SessionID string
	// Version is the core's --version line, as the spawner observed it.
	Version string
	// Stderr is the dead client's last stderr lines, captured before Close().
	Stderr []string
}
