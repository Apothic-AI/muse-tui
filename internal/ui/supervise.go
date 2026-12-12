package ui

// Supervision: what the conversation says when muse-core is not there.
//
// docs/design/lifecycle.md section 3, TUI half. The supervisor owns the
// process; this file owns the sentences. A dead core is never a frozen screen:
// the transcript says the core stopped and what its own words were, the status
// line carries the restart countdown in the wait grammar, and a restart that
// gives up ends as a failure notice with all four fields, not as a bar that ran
// out.
//
// The attempt count is never a progress bar. A bar may only measure something
// the reader wants to be closer to; attempts consumed are the opposite, and a
// near-full bar would read as optimism at the exact moment of giving up.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/supervisor"
)

// coreRef is where every reader of the live client reads it from. A restart
// swaps one pointer instead of leaving the pumps, the diagnostics panel and the
// extension seam holding a closed client.
type coreRef struct {
	mu sync.Mutex
	c  *acp.Client
}

func (r *coreRef) get() *acp.Client {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.c
}

func (r *coreRef) set(c *acp.Client) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.c = c
	r.mu.Unlock()
}

// restart is the restart the supervisor has announced and not finished.
type restart struct {
	attempt, max int
	delay        time.Duration
	deadline     time.Time
}

// supervisionMsg is one supervision event on its way to the transcript.
type supervisionMsg struct{ ev supervisor.Event }

// supervisionEndedMsg is a closed supervision stream: whatever was watching
// this core has stopped, so nothing is going to restart it.
type supervisionEndedMsg struct{}

// waitSupervision delivers the next supervision event. A closed stream is
// reported as ended and then not re-armed, so the pump cannot spin on it.
func (m Model) waitSupervision() tea.Msg {
	if m.events == nil {
		return nil
	}
	ev, ok := <-m.events
	if !ok {
		return supervisionEndedMsg{}
	}
	return supervisionMsg{ev: ev}
}

// restarting reports a restart in flight: the core is down and the supervisor
// says it is coming back.
func (m Model) restarting() bool { return m.restart != nil }

// waiting reports whether any wait is alive. The motion engine is stopped only
// when this is false, so the restart countdown keeps its clock while everything
// else is quiet.
//
// A down core counts as waiting until supervision says it gave up: between the
// stop and the restart announcement the honest state is "gone, coming back",
// and a clock that stopped there would draw a dead app.
func (m Model) waiting() bool {
	// An open wizard is a wait with a clock, even when the conversation is idle:
	// S5's registration tick is what re-reads the link and lets the step advance
	// or close. Without this, an auto-opened wizard never ticks, never re-reads
	// and can never finish - the "registering this machine" screen Tom had to
	// escape by hand (swarm-c8b4).
	return m.busy() || m.surfacesLoading() || m.restarting() || m.resuming || m.wizard != nil || m.callActive() || (m.down && !m.gaveUp)
}

// applySupervision folds one event into the model and says what it changes. The
// events arrive in the order the reader should hear them, so each branch may
// assume the ones before it have already been applied.
func (m Model) applySupervision(ev supervisor.Event) (Model, tea.Cmd) {
	switch ev.Kind {
	case supervisor.Stopped:
		m.down = true
		m.messages = append(m.messages, m.stoppedSentence(ev))
		m.interruptTurn()
		// A card can outlive the core that asked: an approval whose agent is
		// gone cannot be answered, and leaving it up would hold a decision that
		// nothing is waiting on.
		if m.permission != nil {
			m.permission = nil
			m.messages = append(m.messages, m.dim("the approval card went with muse-core - nothing is waiting on an answer"))
		}
		m.err = ""
		m.motion = m.motion.With(SignalPulse, SignalClock)
		m.render()
		return m, tea.Batch(m.waitSupervision, m.tickCmd())

	case supervisor.Restarting:
		m.restart = &restart{
			attempt:  ev.Attempt,
			max:      ev.Max,
			delay:    ev.Delay,
			deadline: m.nowFunc().Add(ev.Delay),
		}
		m.messages = append(m.messages, m.dim(fmt.Sprintf(
			"restarting (%d/%d) - %s", ev.Attempt, ev.Max, restartDelaySentence(ev.Delay))))
		m.motion = m.motion.With(SignalPulse, SignalClock)
		m.render()
		return m, tea.Batch(m.waitSupervision, m.tickCmd())

	case supervisor.Recovered:
		m.adopt(ev.Client)
		m.restart = nil
		m.down = false
		m.err = ""
		m.gaveUp = false
		m.messages = append(m.messages, m.dim(fmt.Sprintf(
			"%s muse-core is back - attempt %d of %d, same chat %s%s",
			m.glyphsFor().Text(GlyphVerified), ev.Attempt, ev.Max, shortID(m.sessionID), m.ell())))
		m.render()
		// The pumps of the dead client are finished; these read the new one.
		return m, tea.Batch(m.waitSupervision, m.waitUpdate, m.waitRequest, m.tickCmd())

	case supervisor.GaveUp:
		m.restart = nil
		m.gaveUp = true
		m.motion = m.motion.Settled()
		m.messages = append(m.messages, m.gaveUpNotice(ev))
		m.err = "muse-core stopped and will not be restarted"
		m.render()
		// No further spawn is coming, so there is nothing left to watch.
		return m, nil
	}
	// An unknown kind is a programming error, not something to draw: keep the
	// stream moving rather than freezing on an event this build cannot name.
	return m, m.waitSupervision
}

// adopt points every client reader at the client a restart produced.
func (m *Model) adopt(c *acp.Client) {
	if c == nil {
		return
	}
	m.client = c
	m.core.set(c)
	if m.sendFromClient {
		m.send = c.Extension
	}
	m.answerRequest = c.RespondPermission
	m.cancelTurn = func() error { return c.Cancel(m.sessionID) }
}

// stoppedSentence says what the core did, in the core's own terms: the exit
// status, and the last line it wrote to stderr before it went.
func (m Model) stoppedSentence(ev supervisor.Event) string {
	cause := "stopped answering"
	if ev.WaitErr != nil {
		cause = "exited (" + ev.WaitErr.Error() + ")"
	} else if ev.Reaped {
		cause = "exited (status 0)"
	}
	line := m.styles.failure.Render(
		m.glyphsFor().Text(GlyphFailed) + " muse-core " + cause)
	if words := lastWords(ev.Stderr); words != "" {
		line += m.dim(" - its last words: " + words)
	}
	return line
}

// lastWords is the last non-empty stderr line the dead core wrote. The ring is
// already bounded; this only drops the blank tail a traceback leaves behind.
func lastWords(stderr []string) string {
	for i := len(stderr) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(stderr[i]); s != "" {
			return s
		}
	}
	return ""
}

// restartDelaySentence names the pause before the next spawn.
func restartDelaySentence(d time.Duration) string {
	if d <= 0 {
		return "spawning muse-core again"
	}
	return "spawning muse-core again in " + ShortDuration(d)
}

// interruptTurn reports a turn the crash cut in half. The partial reply is kept
// and labelled: deleting text Muse really said would be a different lie than
// presenting it as a finished answer, and neither is acceptable.
func (m *Model) interruptTurn() {
	if !m.working && m.pending == "" {
		return
	}
	if m.pending != "" {
		m.messages = append(m.messages, m.museSay(m.pending))
		m.pending = ""
		m.messages = append(m.messages, m.dim(
			"the reply above stops where muse-core did - that turn did not finish"))
	} else {
		m.messages = append(m.messages, m.dim(
			"that turn was interrupted before Muse replied - it did not finish"))
	}
	m.working = false
	m.step = ""
	m.stepIndex, m.stepTotal = 0, 0
	m.turnStopReason = ""
	m.input.Placeholder = inputHint
	if len(m.queued) > 0 {
		m.messages = append(m.messages, m.dim(fmt.Sprintf(
			"queued message still held (%d) - enter on an empty box sends it", len(m.queued))))
	}
}

// gaveUpNotice is the end of the line: the four fields a failure owes the
// reader. It is a notice, not a wait, because nothing is going to change on its
// own - the person has to do something.
func (m Model) gaveUpNotice(ev supervisor.Event) string {
	why := "the restart budget is spent"
	if ev.Permanent {
		why = "retrying cannot fix it"
	}
	if ev.Err != nil {
		why += ": " + ev.Err.Error()
	}
	n := Notice{
		Class: NoticeFailure,
		What:  "muse-core stopped and will not be restarted",
		Why:   why,
		Do:    "read /logs, repair the core, or press ctrl+c to quit",
		Kept:  "the transcript above and this chat are kept",
	}
	// Width 0: the transcript wraps body text at draw time, so a notice stored
	// pre-wrapped would keep the break from the moment of the crash and could
	// not re-flow when the window changes size.
	line, err := n.Line(m.tokens(), m.glyphsFor(), 0)
	if err != nil {
		// Copy that fails validation is still a fact the reader needs; say it
		// plainly rather than dropping the only report of a dead core.
		return m.styles.failure.Render(
			m.glyphsFor().Text(GlyphFailed) + " muse-core stopped and will not be restarted: " + err.Error())
	}
	return line
}

// coreExitError reports whether err is the typed "the core is gone" cause. The
// transcript paints those through the supervision sentence, not as a second
// error line for one exit.
func coreExitError(err error) bool { return errors.Is(err, acp.ErrCoreExited) }
