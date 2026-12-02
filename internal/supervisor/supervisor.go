package supervisor

// The supervisor owns the muse-core process for the life of the app.
//
// docs/design/lifecycle.md section 3, TUI half. A dead core is a sentence,
// never a frozen screen: the conversation says the core stopped, says why
// around the exit status and its last stderr line, then says which
// restart attempt is running, and the restarted core re-opens the same chat id.
//
// Exit detection is not duplicated here. acp.Client already closes Exited from
// either source (stdout EOF and the reaper's wait result), so this package
// watches that one channel, copies the wait result and the stderr tail while the
// client still holds them, and moves on.
//
// The health ping of section 3.2 is not sent: muse-core has no core/ping method
// in this tree, and asking a core a question it must answer "method not found"
// and counting that answer as a miss would report a healthy core as dead. That
// gap is recorded in the bead.

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// ErrBudget is what the last event reports when restarts are exhausted.
var ErrBudget = errors.New("too many restarts")

// SpawnFunc resolves, spawns, handshakes and re-opens sessionID.
//
// sessionID is never empty: the supervisor only spawns for a chat that already
// exists. An error marked acp.Permanent stops the loop: a missing entry point or
// a protocol this app cannot speak will not fix itself on the sixth try.
type SpawnFunc func(ctx context.Context, sessionID string) (c *acp.Client, version string, err error)

// Options are the launch facts and the test seams.
type Options struct {
	Spawn  SpawnFunc
	Policy Policy

	// Sleep waits d and reports whether it completed. Injected so a backoff
	// test does not spend sixteen seconds asleep.
	Sleep func(ctx context.Context, d time.Duration) bool
	Now   func() time.Time
	// Log receives one line per decision the screen does not carry: a spawn
	// that failed before there was a client to report it on. nil discards.
	Log func(string)
}

// Supervisor is one supervised core.
type Supervisor struct {
	opts Options
	ctx  context.Context
	kill context.CancelFunc

	events chan Event
	done   chan struct{}

	stopOnce sync.Once
	// started records that Attach launched the loop, so Stop can close the
	// streams itself when nobody ever attached (Done must not wait forever).
	started bool

	mu        sync.Mutex
	client    *acp.Client
	sessionID string
	version   string
	crashes   []time.Time
}

// New prepares a supervisor. Attach starts it.
func New(opts Options) *Supervisor {
	if opts.Spawn == nil {
		panic("supervisor: Spawn is required")
	}
	if len(opts.Policy.Pauses) == 0 {
		opts.Policy = DefaultPolicy()
	}
	if opts.Sleep == nil {
		opts.Sleep = wait
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	ctx, kill := context.WithCancel(context.Background())
	return &Supervisor{
		opts:   opts,
		ctx:    ctx,
		kill:   kill,
		events: make(chan Event, 64),
		done:   make(chan struct{}),
	}
}
