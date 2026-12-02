package ui

// swarm-6kcu's clause: a REAL cancelled stream, so the dropped count is measured
// from a stream that actually stopped rather than from a producer a test wrote.
//
// Promoted to the default suite rather than parked behind -tags wall: it is green
// today, and the tag means "unmet assertions" - a passing clause belongs where it
// runs. Two mutations prove it guards rather than decorates: counting from the
// message length instead of the stream fails it ("the count is 10 but 16 runes were
// handed to the model"), and a core that acknowledges the cancel but keeps writing
// fails it ("the core sent 304 runes after the cancel arrived").
//
// What this deliberately does NOT do: it does not prove a dropped stream by
// asserting the reply is empty. A zero is also what a first run, a panic-recover and
// a skipped step look like, so every assertion here is a positive artifact - a
// non-zero count, a count that equals what was handed over, and a core that recorded
// receiving the cancel.
//
// Mock Link against a real process: the double really streams, the TUI really sends
// session/cancel, and the core really stops because of it. Not a live-Link result.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// cancelArrived is how long the test waits for the core's own record of the cancel.
const cancelArrived = 15 * time.Second

// flatScreen joins a frame's lines and collapses whitespace, so a sentence the
// renderer wraps still matches as the sentence the person reads.
func flatScreen(lines []string) string {
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// chunksLog is the core's account of what it put on the wire.
func chunksLog(t *testing.T, stateDir string) (sent int, stopped bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stateDir, "fake-core-chunks.log"))
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if rest, ok := strings.CutPrefix(line, "stopped "); ok {
			n, err := strconv.Atoi(strings.TrimSpace(rest))
			if err == nil {
				return n, true
			}
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
			sent = n
		}
	}
	return sent, false
}

// TestCancelledStreamCountsWhatArrived stops a real stream mid-flight and reads the
// count the screen reports.
func TestCancelledStreamCountsWhatArrived(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: this clause drives a real stream and waits for a real cancel")
	}
	core := buildDouble(t, "slow_stream")
	stateDir := t.TempDir()
	client, err := acp.Spawn([]string{core, "--transport", "mock", "--state-dir", stateDir},
		[]string{"HOME=" + stateDir, "PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatalf("spawning the streaming core: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Initialize(); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	session, err := client.NewSession("")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}

	m := convModel(t, false)
	m.client = client
	m.sessionID = session
	m.transport = "real"
	m.stateDir = stateDir
	m.openWizard(wizard.Verify)
	// The same wiring the product gives a live client (model.go's attach path), so
	// esc reaches the real session/cancel rather than a stand-in.
	m.cancelTurn = func() error { return client.Cancel(session) }

	cmd := m.startVerify()
	if cmd == nil {
		t.Fatalf("startVerify sent nothing with a client attached")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()

	// Fold the real stream through the model's own update handler until enough has
	// arrived that a cancel has something to interrupt. delivered is exactly what the
	// model was handed, and it is the number the count must equal.
	const enough = 16
	delivered := 0
	deadline := time.After(30 * time.Second)
	for delivered < enough {
		select {
		case u := <-client.Updates():
			if u.Kind == "agent_message_chunk" {
				delivered += len([]rune(u.Text))
			}
			next, _ := m.Update(updateMsg{u: u})
			m = next.(Model)
		case <-deadline:
			t.Fatalf("the core streamed only %d runes in 30s, fewer than the %d this clause needs", delivered, enough)
		}
	}

	// The person presses esc. The model's own key handler must stop the turn and
	// report what had arrived by then.
	handled, cancelCmd := m.handleVerifyKey(tea.KeyMsg{Type: tea.KeyEsc})
	if !handled {
		t.Fatalf("S6 did not handle esc")
	}
	if cancelCmd != nil {
		_ = cancelCmd()
	}
	counted := m.verifyChars
	outcome := m.verifyOutcome
	t.Logf("esc pressed: delivered=%d counted=%d outcome=%q frame=%q", delivered, counted, outcome, flatScreen(m.verifyFrame()))

	// 1. Positive artifact, and the count is the stream's: exactly what arrived.
	if counted == 0 {
		t.Fatalf("swarm-6kcu: the dropped screen reports 0 characters although %d arrived - a zero is also what a skipped step looks like, so this cannot be read as a count", delivered)
	}
	if counted != delivered {
		t.Errorf("the count is %d but %d runes were handed to the model: the sentence must report how much arrived, not some other number", counted, delivered)
	}
	if outcome != wizard.VerifyDropped {
		t.Fatalf("esc during a live turn left the outcome at %q, want %q", outcome, wizard.VerifyDropped)
	}
	// The arrived characters themselves, not only the sentence counting them: a count
	// naming text the screen does not draw is a number the reader cannot act on. This
	// is swarm-9x62's fix, asserted here at the moment the count first appears.
	drawn := flatScreen(m.verifyFrame())
	arrived := strings.TrimSpace(m.pending)
	if arrived == "" {
		t.Fatalf("the model holds no arrived text, so this clause cannot check that the frame draws it")
	}
	if !strings.Contains(drawn, strings.Join(strings.Fields(arrived), " ")) {
		t.Errorf("the frame does not draw the text it counted (%q characters); frame:\n%s", arrived, drawn)
	}

	// 2. The core was really told, and really stopped. Both records are the core's.
	waitBy := time.Now().Add(cancelArrived)
	var sent int
	for {
		s, stopped := chunksLog(t, stateDir)
		sent = s
		if stopped {
			break
		}
		if time.Now().After(waitBy) {
			t.Fatalf("the core never recorded stopping: no cancel reached it, or it streamed past %s", cancelArrived)
		}
		time.Sleep(20 * time.Millisecond)
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "fake-core-cancel.log"))
	if err != nil || !strings.Contains(string(raw), "cancel-received") {
		t.Fatalf("the core has no record of receiving session/cancel, so this measured a local stop rather than a cancelled stream: %v", err)
	}
	// The bound the bead asks for: what the core had sent when it was told to stop.
	// A core that keeps writing after the cancel makes its own count untrustworthy,
	// and no local measurement can see that.
	atCancel := -1
	for _, field := range strings.Fields(string(raw)) {
		if rest, ok := strings.CutPrefix(field, "sent="); ok {
			if n, err := strconv.Atoi(rest); err == nil {
				atCancel = n
			}
		}
	}
	if atCancel < 0 {
		t.Fatalf("the cancel record does not say how much had been sent: %q", string(raw))
	}
	// Three chunks of slack: a chunk can be in flight when the cancel is read.
	if slack := sent - atCancel; slack > 24 {
		t.Errorf("the core sent %d runes after the cancel arrived (%d before, %d in total): it kept writing past the stop it acknowledged", slack, atCancel, sent)
	}
	// The bead's own bound, stated exactly: the count cannot exceed what the core had
	// put on the wire when the stop reached it.
	if counted > atCancel {
		t.Errorf("the screen counts %d characters but the core had sent only %d when the cancel reached it: the count is bounded by the stream, and it is not", counted, atCancel)
	}
	if counted > sent {
		t.Errorf("the screen counts %d characters but the core only ever sent %d: the count exceeds the stream that produced it", counted, sent)
	}

	// 3. The turn's own ending arrives and must not move the count.
	var finished tea.Msg
	select {
	case finished = <-done:
	case <-time.After(cancelArrived):
		t.Fatalf("the cancelled turn never returned a stop reason")
	}
	next, _ := m.Update(finished)
	m = next.(Model)
	// Anything the core had already written before the cancel took effect may still
	// be in the queue: folding it must not grow the number on screen.
	for drained := false; !drained; {
		select {
		case u := <-client.Updates():
			n, _ := m.Update(updateMsg{u: u})
			m = n.(Model)
		default:
			drained = true
		}
	}
	next, _ = m.Update(turnTickMsg{})
	m = next.(Model)
	// MEASURED, NOT ASSERTED - and reported to the bead rather than papered over: once
	// the cancelled turn returns, the model moves pending into the chat and clears it,
	// so the frame stops drawing the characters its own notice counts. That is the same
	// defect class 9x62 fixed, one event later, and it belongs to the frame's owner.
	t.Logf("after the cancelled turn: counted=%d sent=%d outcome=%q arrived_on_screen=%v", m.verifyChars, sent, m.verifyOutcome,
		strings.Contains(flatScreen(m.verifyFrame()), strings.Join(strings.Fields(arrived), " ")))
	if m.verifyChars != counted {
		t.Errorf("the count moved from %d to %d after the cancel returned: runes were counted after the stream stopped", counted, m.verifyChars)
	}
	if m.verifyOutcome != wizard.VerifyDropped {
		t.Errorf("the outcome changed from %q to %q after the cancel returned", wizard.VerifyDropped, m.verifyOutcome)
	}

	// 4. The screen names the number it shows.
	words := wizard.SentenceFor(wizard.VerifyDropped, m.verifyChars)
	flat := flatScreen(m.verifyFrame())
	if !strings.Contains(flat, words.What) {
		t.Errorf("the frame does not draw the sentence for the count it holds (%q -> %q); frame:\n%s", m.verifyOutcome, words.What, flat)
	}
	if !strings.Contains(words.What, strconv.Itoa(m.verifyChars)) {
		t.Errorf("the dropped sentence %q does not name the %d characters it reports", words.What, m.verifyChars)
	}
	t.Logf("frame sentence: %q", words.What)
}
