//go:build wall

package ui

// utk1's clause (swarm-ww00): a REAL core that answers SLOWLY, so the bound's
// sentence is measured from a process rather than invented by a clock.
//
// This file is a debt ledger, not a slow-test bucket: it stays tagged and red
// until swarm-utk1's product change lands, and then it is MOVED into the default
// suite, never copied.
//
// Mock Link against a real process. The TUI's transport field is set to real
// because S6 refuses to send the hello in mock by design, and that refusal is
// asserted in verify_realcore_test.go. Because of that the mock tag on the S6 frame
// is NOT asserted here: a frame tagged mock is the rehearsal, and the rehearsal
// never sends, so the two cannot both be true. This clause measures the wiring and
// leaves the tag to the clause that can see it.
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

// slowReplyGrace is how far past the bound the test drives the clock before
// letting the real reply land.
const slowReplyGrace = 61 * time.Second

// flatFrame joins the frame's lines and collapses whitespace, so a sentence the
// renderer wraps still matches as the sentence the person reads.
func flatFrame(lines []string) string {
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// TestWallSlowReplyDoesNotBecomeAVerdict drives the model's own verification path
// against a core that answers after the bound.
func TestWallSlowReplyDoesNotBecomeAVerdict(t *testing.T) {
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

	// Drive the model's own clock past the bound. Nothing is invented here except
	// the passing of time.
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

	timeSentence := wizard.SentenceFor(wizard.VerifyNoReply, m.verifyChars).What
	seconds := fmt.Sprint(int(wizard.VerifyBound.Seconds()))
	showsMessage := strings.Contains(flat, wizard.HelloMessage)
	t.Logf("at the bound: outcome=%q sentence=%q showsMessage=%v", m.verifyOutcome, timeSentence, showsMessage)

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

	// The bead's three items, each decided by what was measured rather than by a
	// paraphrase of it.

	// 1. A sentence about TIME, naming the bound, not a bare verdict.
	if !strings.Contains(flat, timeSentence) || !strings.Contains(timeSentence, seconds) {
		t.Errorf("item 1 FAILS: the expired screen does not carry a time sentence naming the %s second bound; sentence=%q frame:\n%s", seconds, timeSentence, flat)
	}

	// 2. The attempt survives: the message being verified stays inspectable, and a
	// late reply is not frozen into the verdict the app reached before it arrived.
	if !showsMessage {
		t.Errorf("item 2 FAILS: after the bound the screen no longer shows the message being verified (%q), so the attempt is not inspectable; frame:\n%s", wizard.HelloMessage, flat)
	}
	if lateOutcome == wizard.VerifyNoReply {
		t.Errorf("item 2 FAILS: the reply arrived after the bound and the outcome is still %q - a verdict reached when the app had only an absence of an answer", timeSentence)
	}
	if !strings.Contains(strings.ToLower(transcript), "mock") {
		t.Errorf("item 2 FAILS: the late reply is not visible in the transcript; transcript:\n%s", transcript)
	}
}
