package ui

// The outcome's count and the outcome's text live and die together (swarm-lrhq).
//
// 9x62 made the esc frame honest: the notice counted the characters that reached the
// screen, and the frame drew them underneath. But the count was an argument to
// setVerifyOutcome while the text lived in m.pending, and the turn's own return moves
// m.pending into the transcript and clears it - so the frame immediately after the
// return kept the count and lost the text. The person who pressed esc looks at THAT
// frame first.
//
// The property, not the case: the count is derived from the text the outcome holds,
// so a frame that says "16 characters arrived" can always draw them, and every route
// to an outcome is held to it here rather than the one route we remembered.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// verifyModel is a model sitting at S6 with a real client, mid-verification.
func verifyModel(t *testing.T) Model {
	t.Helper()
	m := launchModel(t, "real", false)
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Verify)
	m.startVerify()
	return m
}

// firstLine is what a reader can act on: the frame has to draw at least this much of
// the text the count refers to.
func firstLine(s string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(s), "\n", 2)[0])
	if fields := strings.Fields(line); len(fields) > 3 {
		return strings.Join(fields[:3], " ")
	}
	return line
}

// TestEveryOutcomeKeepsItsTextThroughTheTurnReturn: for EVERY outcome the route can
// reach, the frame drawn after the turn return must still draw the text its sentence
// counts. The return is the event that clears m.pending, so running each outcome
// through it is what makes this a property rather than the one case that broke.
func TestEveryOutcomeKeepsItsTextThroughTheTurnReturn(t *testing.T) {
	const arrived = "hello from Muse, this is the reply"
	for _, outcome := range wizard.VerifyVocabulary() {
		outcome := outcome
		t.Run(string(outcome), func(t *testing.T) {
			m := verifyModel(t)
			m.working = true
			m.sendVerifyHello = false
			m.pending = arrived
			m.recordVerifyArrival(m.pending)
			m.setVerifyOutcome(outcome)
			// The turn returns and takes m.pending into the transcript, as production does.
			next, _ := m.Update(promptDoneMsg{stopReason: "end_turn"})
			m = next.(Model)
			if m.pending != "" {
				t.Fatalf("the turn return left the arrival in m.pending: %q", m.pending)
			}
			if want := len([]rune(m.verifyReply)); m.verifyChars != want {
				t.Fatalf("%s: verifyChars=%d but the outcome holds %d runes - the count and "+
					"the text are two values again", outcome, m.verifyChars, want)
			}
			body := verifyBody(m)
			// The route's own sentence says which outcomes count, so the test does not
			// list them: if it names characters, the frame must draw them.
			words := wizard.SentenceFor(outcome, m.verifyChars)
			if !strings.Contains(words.What, wizardCountWord) {
				return
			}
			if !strings.Contains(m.verifyReply, arrived) {
				t.Fatalf("%s: the sentence says %q but the outcome holds no arrived text",
					outcome, words.What)
			}
			if !strings.Contains(body, firstLine(arrived)) {
				t.Fatalf("%s: the frame says %q but draws none of the text it counts:\n%s",
					outcome, words.What, body)
			}
		})
	}
}

// wizardCountWord is the word the counting sentence is built from. It is one word
// rather than a phrase list because a phrase list measures what I remembered; the
// route's own sentence is checked against it once, below.
const wizardCountWord = "characters arrived"

// TestTheCountingSentenceStillSaysCharacters fails when the route's counting sentence
// stops containing wizardCountWord, so the guard above cannot pass vacuously.
func TestTheCountingSentenceStillSaysCharacters(t *testing.T) {
	if what := wizard.SentenceFor(wizard.VerifyDropped, 16).What; !strings.Contains(what, wizardCountWord) {
		t.Fatalf("the dropped outcome no longer says %q, so the guard above tests nothing: %q",
			wizardCountWord, what)
	}
}

// TestTheOutcomeFrameSurvivesTheTurnReturn is the defect itself: esc during the
// verify turn, then the cancelled turn returns and clears m.pending. The frame after
// that return must still draw the text its notice counts.
func TestTheOutcomeFrameSurvivesTheTurnReturn(t *testing.T) {
	m := verifyModel(t)
	m.working = true
	m.sendVerifyHello = true
	m.pending = "abcdefghabcdefgh"
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.verifyOutcome != wizard.VerifyDropped {
		t.Fatalf("esc did not mark the attempt dropped: %q", m.verifyOutcome)
	}
	if m.verifyChars != 16 {
		t.Fatalf("esc counted %d characters, want 16", m.verifyChars)
	}
	// The turn returns: production moves the arrived text into the chat and clears it.
	next, _ := m.Update(promptDoneMsg{stopReason: "cancelled"})
	m = next.(Model)
	if m.pending != "" {
		t.Fatalf("the turn return left the arrival in m.pending: %q", m.pending)
	}
	body := verifyBody(m)
	if !strings.Contains(body, "16 characters arrived before the stream stopped") {
		t.Fatalf("the post-return frame does not carry its count:\n%s", body)
	}
	if !strings.Contains(body, firstLine("abcdefghabcdefgh")) {
		t.Fatalf("the post-return frame counts 16 characters and draws none of them:\n%s", body)
	}
}

// verifyBody is the S6 frame as one plain line.
func verifyBody(m Model) string {
	return squash(plain(strings.Join(m.verifyFrame(), "\n")))
}
