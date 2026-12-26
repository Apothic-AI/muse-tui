package ui

// The supervision surface's contract, one fact at a time: a dead core is a
// sentence with its own last words, the restart is a wait (never a bar), the
// recovery re-points every reader at the new client, and giving up is a failure
// notice with all four fields rather than a progress bar that ran out.
//
// docs/design/lifecycle.md section 3.

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
	"github.com/Apothic-AI/muse-tui/internal/supervisor"
)

// stopping is the event a killed core produces: the child was reaped with a
// non-zero status and left one line of its own words behind.
func stopping() supervisor.Event {
	return supervisor.Event{
		Kind:      supervisor.Stopped,
		Err:       errors.New("muse-core exited (exit status 17)"),
		WaitErr:   errors.New("exit status 17"),
		Reaped:    true,
		SessionID: "chat-1",
		Stderr:    []string{"Traceback (most recent call last):", "", "  RuntimeError: gadget gone"},
	}
}

func transcript(m Model) string { return plainLines(m.messages) }

func TestStoppedSentenceNamesTheExitAndTheCoresLastWords(t *testing.T) {
	m := convModel(t, false)
	m.down = false
	next, _ := m.applySupervision(stopping())
	m = next

	got := transcript(m)
	for _, want := range []string{
		"muse-core exited (exit status 17)",
		"its last words: RuntimeError: gadget gone",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stopped sentence is missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, m.glyphsFor().Text(GlyphFailed)) {
		t.Fatalf("no failure mark on the stopped sentence:\n%s", got)
	}
	if !m.down {
		t.Fatal("the model does not record that the core is down")
	}
	if m.restarting() {
		t.Fatal("a stop is not a restart in flight")
	}
}

// The turn the crash cut in half is kept and labelled. Deleting text Muse really
// said and presenting it as a finished answer are different lies; neither is
// acceptable, so the partial reply stays with a sentence under it.
func TestInterruptedTurnKeepsThePartialReplyAndSaysItDidNotFinish(t *testing.T) {
	m := convModel(t, true)
	m.pending = "half a sen"
	next, _ := m.applySupervision(stopping())
	m = next

	got := transcript(m)
	if !strings.Contains(got, "half a sen") {
		t.Fatalf("the partial reply was thrown away:\n%s", got)
	}
	if !strings.Contains(got, "that turn did not finish") {
		t.Fatalf("the interrupted turn is not labelled:\n%s", got)
	}
	if m.working {
		t.Fatal("the model still believes a turn is running after the core died")
	}
}

// The interrupted turn is labelled once for the whole crash-and-return cycle.
// Repeating it after the recovery would read as a second, separate loss, and a
// second Stopped event (the restarted core dying with nothing in flight) has no
// turn to interrupt at all.
func TestInterruptedTurnIsLabelledExactlyOnce(t *testing.T) {
	m := convModel(t, true)
	m.pending = "half a sen"
	next, _ := m.applySupervision(stopping())
	m = next
	nf := len(m.messages)

	next, _ = m.applySupervision(supervisor.Event{
		Kind: supervisor.Restarting, Attempt: 1, Max: 5, Delay: 500 * time.Millisecond,
	})
	m = next
	next, _ = m.applySupervision(supervisor.Event{
		Kind: supervisor.Recovered, Attempt: 1, Max: 5, SessionID: "chat-1",
	})
	m = next
	// A later crash with no turn in flight must not claim a reply was cut in half.
	next, _ = m.applySupervision(stopping())
	m = next

	if got := strings.Count(transcript(m), "did not finish"); got != 1 {
		t.Fatalf("interrupted-turn line appears %d times, want exactly 1:\n%s", got, transcript(m))
	}
	if len(m.messages) < nf {
		t.Fatal("the transcript lost lines during the cycle")
	}
	if strings.Contains(transcript(m)[strings.Index(transcript(m), "muse-core is back"):], "did not finish") {
		t.Fatal("the interruption is repeated after the recovery")
	}
}

// An approval card whose agent is gone cannot be answered; leaving it up would
// hold a decision nothing is waiting on.
func TestStoppedDropsAnApprovalNobodyCanAnswer(t *testing.T) {
	m := convModel(t, false)
	m.permission = &permissionCard{req: approvalRequest(), deadline: fixedNow().Add(time.Minute)}
	next, _ := m.applySupervision(stopping())
	m = next

	if m.permission != nil {
		t.Fatal("the approval card outlived the core that asked for it")
	}
	if !strings.Contains(transcript(m), "nothing is waiting on an answer") {
		t.Fatalf("the card's disappearance was not reported:\n%s", transcript(m))
	}
}

// The restart is a state with an action, in the wait grammar the app already
// uses. The attempt count is never a bar: attempts are failures consumed, and a
// bar would read as "almost done" exactly when it is least true.
func TestRestartLineIsWaitShapedAndCarriesNoBar(t *testing.T) {
	// A colour tier, because mono draws the empty bar cell as "-" and the
	// separator as "-" too, so a check for a bar there would accuse the
	// separator. At 256 the two are different characters and the check means
	// what it says.
	m := New(nil, Start{
		SessionID: "chat-1", Transport: "mock", Tier: "256",
		Chats: chats.Index{Entries: []chats.Entry{
			{ID: "chat-1", Title: "Fix the build", Created: at(1), Updated: at(2), Main: true},
		}},
	})
	m = sized(t, m, 80, 20)
	m.now = fixedNow
	next, _ := m.applySupervision(stopping())
	m = next
	next, _ = m.applySupervision(supervisor.Event{
		Kind: supervisor.Restarting, Attempt: 1, Max: 5, Delay: 500 * time.Millisecond,
	})
	m = next

	line := plain(m.statusStyledAt(0))
	for _, want := range []string{"muse-core stopped", "restarting (1/5)", "retry in"} {
		if !strings.Contains(line, want) {
			t.Fatalf("restart line is missing %q: %q", want, line)
		}
	}
	w := m.waitNow()
	if w.Kind != WaitReconnecting {
		t.Fatalf("restart wait kind = %v, want WaitReconnecting", w.Kind)
	}
	if w.Total != 5 || w.Attempt != 1 {
		t.Fatalf("restart progress = %d/%d, want 1/5", w.Attempt, w.Total)
	}
	// A bar is the one thing this line may not show.
	for _, bar := range []string{"▊", "▁"} {
		if strings.Contains(line, bar) {
			t.Fatalf("restart line drew a progress bar: %q", line)
		}
	}
	if !strings.Contains(transcript(m), "restarting (1/5)") {
		t.Fatalf("the transcript does not keep the restart attempt:\n%s", transcript(m))
	}
}

// The motion engine is the one clock: a restart keeps it running, and giving up
// stops it because nothing is waiting any more.
func TestMotionRunsThroughARestartAndStopsWhenItGivesUp(t *testing.T) {
	m := convModel(t, false)
	next, _ := m.applySupervision(stopping())
	m = next
	if cmd := m.tickCmd(); cmd == nil {
		t.Fatal("a retrying core is a wait, but no tick was scheduled")
	}
	next, _ = m.applySupervision(supervisor.Event{
		Kind: supervisor.Restarting, Attempt: 1, Max: 5, Delay: 500 * time.Millisecond,
	})
	m = next

	next, cmd := m.applySupervision(supervisor.Event{
		Kind: supervisor.GaveUp, Err: supervisor.ErrBudget, Attempt: 5, Max: 5, SessionID: "chat-1",
	})
	m = next
	if cmd != nil {
		t.Fatal("the model kept watching a supervisor that gave up")
	}
	if cmd := m.tickCmd(); cmd != nil {
		t.Fatal("the motion engine is still running with nothing waiting")
	}
	if m.restarting() {
		t.Fatal("a restart is still recorded after giving up")
	}
	if !m.gaveUp {
		t.Fatal("the model does not record that no further spawn is coming")
	}
}

// Giving up is a failure notice with the full anatomy: what happened, why, what
// to do, and what was kept. It is not a bar that ran out.
func TestGaveUpIsAFailureNoticeWithAllFourFields(t *testing.T) {
	m := convModel(t, false)
	next, _ := m.applySupervision(supervisor.Event{
		Kind: supervisor.GaveUp, Err: supervisor.ErrBudget, Attempt: 5, Max: 5, SessionID: "chat-1",
	})
	m = next

	got := transcript(m)
	for _, want := range []string{
		"muse-core stopped and will not be restarted",
		"the restart budget is spent",
		"read /logs, repair the core, or press ctrl+c to quit",
		"the transcript above and this chat are kept",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("give-up notice is missing %q:\n%s", want, got)
		}
	}
	if m.err == "" {
		t.Fatal("the status line still says nothing failed")
	}
	if m.waitNow().Kind != WaitFailed {
		t.Fatalf("give-up wait kind = %v, want WaitFailed", m.waitNow().Kind)
	}
}

// A permanent cause is the same shape with a different why: retrying could not
// have helped, and the notice says which sentence was final.
func TestGaveUpForAPermanentCauseSaysRetryingCannotFixIt(t *testing.T) {
	m := convModel(t, false)
	next, _ := m.applySupervision(supervisor.Event{
		Kind:      supervisor.GaveUp,
		Err:       errors.New("muse-core 0.0.9 protocol 0 is older than protocol 1"),
		Permanent: true,
		Attempt:   1, Max: 5, SessionID: "chat-1",
	})
	m = next

	got := transcript(m)
	if !strings.Contains(got, "retrying cannot fix it") {
		t.Fatalf("a permanent cause is not named as permanent:\n%s", got)
	}
	if !strings.Contains(got, "protocol 0") {
		t.Fatalf("the permanent cause's own sentence was dropped:\n%s", got)
	}
}

// Recovery re-points every reader at the new client and says which attempt
// brought it back. The chat id is the same one, which is the whole point.
func TestRecoveredAdoptsTheNewClientAndKeepsTheChat(t *testing.T) {
	// A launch that really had a client: the seam is only rebound when it came
	// from the client, so a hand-built model would not prove anything.
	seed, err := acp.Spawn([]string{"/bin/sh", "-c", "sleep 5"}, nil)
	if err != nil {
		t.Skipf("cannot spawn a stand-in client here: %v", err)
	}
	defer seed.Close()
	m := New(seed, Start{
		SessionID: "chat-1", Transport: "mock",
		Chats: chats.Index{Entries: []chats.Entry{
			{ID: "chat-1", Title: "Fix the build", Created: at(1), Updated: at(2), Main: true},
		}},
	})
	m = sized(t, m, 80, 20)
	m.now = fixedNow
	old := m.client
	next, _ := m.applySupervision(stopping())
	m = next
	next, _ = m.applySupervision(supervisor.Event{
		Kind: supervisor.Restarting, Attempt: 2, Max: 5, Delay: time.Second,
	})
	m = next

	replacement, err := acp.Spawn([]string{"/bin/sh", "-c", "sleep 5"}, nil)
	if err != nil {
		t.Skipf("cannot spawn a stand-in client here: %v", err)
	}
	defer replacement.Close()

	next, cmd := m.applySupervision(supervisor.Event{
		Kind: supervisor.Recovered, Client: replacement, Attempt: 2, Max: 5,
		SessionID: "chat-1", Version: "muse-core 0.1.0 protocol 1",
	})
	m = next

	if m.client != replacement || m.core.get() != replacement {
		t.Fatal("the model did not adopt the restarted client")
	}
	if m.client == old && old != nil {
		t.Fatal("the model still holds the dead client")
	}
	if !m.sendFromClient || m.send == nil {
		t.Fatal("the extension seam was not rebound to the new client")
	}
	if m.answerRequest == nil || m.cancelTurn == nil {
		t.Fatal("the card and cancel seams were not rebound")
	}
	if m.down || m.restarting() {
		t.Fatal("the model still believes the core is down after recovery")
	}
	if cmd == nil {
		t.Fatal("recovery did not re-arm the pumps")
	}
	got := transcript(m)
	if !strings.Contains(got, "muse-core is back") || !strings.Contains(got, "attempt 2 of 5") {
		t.Fatalf("recovery sentence is incomplete:\n%s", got)
	}
	if !strings.Contains(got, "chat-1") {
		t.Fatalf("recovery does not name the chat it kept:\n%s", got)
	}
}

// A message typed while the core is gone is not sent into a dead pipe and not
// thrown away: it stays in the box, and the app says so.
func TestEnterWhileTheCoreIsDownKeepsTheTextInTheBox(t *testing.T) {
	m := convModel(t, false)
	next, _ := m.applySupervision(stopping())
	m = armed(next)
	m.input.SetValue("are you there")

	nextM, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nextM.(Model)
	if cmd != nil {
		t.Fatal("Enter scheduled a prompt against a core that is not there")
	}
	if m.input.Value() != "are you there" {
		t.Fatalf("the typed text was swallowed: %q", m.input.Value())
	}
	if m.working {
		t.Fatal("the model claims a turn started with no core")
	}
	// swarm-wwad: the refusal is explained outside the transcript, on the notice
	// row. The transcript must stay conversation only.
	if !strings.Contains(m.notice, "still in the box, nothing was sent") {
		t.Fatalf("the refusal was not explained:\n%s", m.notice)
	}
	if strings.Contains(transcript(m), "still in the box, nothing was sent") {
		t.Fatalf("the refusal became a transcript line:\n%s", transcript(m))
	}
}

// A closed supervision stream ends the pump instead of spinning on it.
func TestWaitSupervisionEndsWithTheStream(t *testing.T) {
	unwatched := convModel(t, false)
	if msg := unwatched.waitSupervision(); msg != nil {
		t.Fatalf("an unsupervised model produced a supervision event: %#v", msg)
	}
	closed := make(chan supervisor.Event)
	close(closed)
	watched := convModel(t, false)
	watched.events = closed
	if _, ok := watched.waitSupervision().(supervisionEndedMsg); !ok {
		t.Fatalf("a closed stream was not reported as ended: %#v", watched.waitSupervision())
	}
}
