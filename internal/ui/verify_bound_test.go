package ui

// ww00's clause (promoted from -tags wall when swarm-9x62 landed): a REAL core that
// answers SLOWLY, so the bound's behaviour is measured from a process rather than
// invented by a clock.
//
// Promoted by MOVING, not copying: the tagged file was deleted in the same commit, so
// there is no moment with two copies.
//
// Mock Link against a real process. The TUI's transport field is set to real because
// S6 refuses to send the hello in mock by design (asserted in verify_realcore_test.go);
// the S6 frame's mock tag is therefore NOT asserted here, because a mock-tagged frame
// is the rehearsal and the rehearsal never sends, so the two cannot both hold.
//
// It pays the real 60 seconds on purpose. A test that shrinks the bound proves the
// shrunken bound.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// slowReplyGrace is how far past the bound the test drives the clock before letting
// the real reply land.
const slowReplyGrace = 61 * time.Second

// flatFrame joins a frame's lines and collapses whitespace, so a sentence the
// renderer wraps still matches as the sentence the person reads.
func flatFrame(lines []string) string {
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// TestSlowReplyDoesNotBecomeAVerdict drives the model's own verification path against
// a core that answers after the bound.
func TestSlowReplyDoesNotBecomeAVerdict(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: this clause pays the real 60 second bound")
	}
	core := buildDouble(t, "slow_success")
	stateDir := t.TempDir()
	client, err := acp.Spawn([]string{core, "--transport", "mock", "--state-dir", stateDir},
		[]string{"HOME=" + stateDir, "PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatalf("spawning the slow core: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	session, err := client.NewSession("")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}

	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	elapsed := time.Duration(0)
	m := convModel(t, false)
	m.client = client
	m.sessionID = session
	m.transport = "real"
	m.stateDir = stateDir
	m.now = func() time.Time { return base.Add(elapsed) }
	m.openWizard(wizard.Verify)

	cmd := m.startVerify()
	if cmd == nil {
		t.Fatalf("startVerify sent nothing with a client attached")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()

	// Drive the model's own clock past the bound. Nothing is invented here except the
	// passing of time.
	elapsed = slowReplyGrace
	next, _ := m.Update(turnTickMsg{})
	m = next.(Model)

	frame := m.verifyFrame()
	if strings.TrimSpace(flatFrame(frame)) == "" {
		frame = []string{screen(m)}
	}
	flat := flatFrame(frame)
	if m.verifyOutcome == "" {
		t.Fatalf("the bound did not expire after %s; frame:\n%s", elapsed, flat)
	}

	// What the product says THIS outcome means, derived from the outcome the model
	// recorded rather than named here. Naming an outcome lets a frame draw a different
	// outcome's words and still pass, which is the defect this clause exists to catch.
	outcome := m.verifyOutcome
	words := wizard.SentenceFor(outcome, m.verifyChars)
	seconds := fmt.Sprint(int(wizard.VerifyBound.Seconds()))
	showsMessage := strings.Contains(flat, wizard.HelloMessage)
	t.Logf("at the bound: outcome=%q showsMessage=%v frame=%q", outcome, showsMessage, flat)

	// 1. A sentence about TIME, naming the bound, and never a verdict: at expiry the
	// app has an absence of an answer, not an answer.
	if outcome == wizard.VerifyNoReply {
		t.Errorf("the bound expired into %q - a verdict about a reply the app has not heard, decided at the moment it had only an absence of an answer", outcome)
	}
	if !strings.Contains(words.What, seconds) {
		t.Errorf("the sentence for %q (%q) does not name the %s second bound", outcome, words.What, seconds)
	}
	if !strings.Contains(flat, words.What) {
		t.Errorf("the frame does not draw the sentence belonging to the outcome it recorded (%q -> %q); frame:\n%s", outcome, words.What, flat)
	}

	// 2. The attempt survives and is visible: the message being verified stays on
	// screen, so still-waiting's kept line is what the person actually sees.
	if !showsMessage {
		t.Errorf("the frame does not draw the message being verified (%q), so its kept line (%q) is not what the screen shows; frame:\n%s", wizard.HelloMessage, words.Kept, flat)
	}

	// The real reply now lands, after the bound.
	var finished tea.Msg
	deadline := time.After(90 * time.Second)
	for finished == nil {
		select {
		case u := <-client.Updates():
			next, _ := m.Update(updateMsg{u: u})
			m = next.(Model)
		case msg := <-done:
			finished = msg
		case <-deadline:
			t.Fatalf("the slow core never returned after the bound")
		}
	}
	next, _ = m.Update(finished)
	m = next.(Model)
	// Chunks can still be buffered behind the completion; drain what is there.
	for drained := false; !drained; {
		select {
		case u := <-client.Updates():
			n, _ := m.Update(updateMsg{u: u})
			m = n.(Model)
		default:
			drained = true
		}
	}

	transcript := join(m)
	lateOutcome := m.verifyOutcome
	t.Logf("after the late reply: outcome=%q chars=%d transcript=%q", lateOutcome, m.verifyChars, strings.TrimSpace(transcript))
	if lateOutcome == outcome {
		t.Errorf("the reply arrived after the bound and the outcome is still %q (%q) - the late answer never reached the screen", outcome, words.What)
	}
	if !strings.Contains(strings.ToLower(transcript), "mock") {
		t.Errorf("the late reply is not visible in the transcript; transcript:\n%s", transcript)
	}
}
