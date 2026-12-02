package wizard

// The transition machine (wizard.md sections 3 and 8).
//
// Actions are next, back, retry and cancel. Next only moves forward when the
// current step's evidence holds: there is no forward skip except by evidence.
// Back moves to the previous numbered step and never edits its evidence. Retry
// re-runs the current step. Cancel is a transition, not an absence - it records a
// CancelRow with the sentence the person read and what was left behind, so a
// later resume can say "cancelled at pairing, nothing was paired" instead of
// starting at step 1 as if nothing had happened.
//
// The machine consumes Facts and returns a Document. It probes nothing; .57 and
// .60 supply the facts.

import (
	"fmt"
	"time"
)

// Action is a transition a key asks for.
type Action int

const (
	// ActNext continues to the next numbered step, when this step's evidence holds.
	ActNext Action = iota
	// ActBack returns to the previous numbered step.
	ActBack
	// ActRetry re-runs this step.
	ActRetry
	// ActCancel stops this step, records what was left, and returns to the shell.
	ActCancel
)

// String names the action.
func (a Action) String() string {
	switch a {
	case ActNext:
		return "next"
	case ActBack:
		return "back"
	case ActRetry:
		return "retry"
	case ActCancel:
		return "cancel"
	}
	return "unknown"
}

// Outcome is what a transition did to the document.
type Outcome struct {
	// Doc is the document after the transition.
	Doc Document
	// Step is where the wizard is now.
	Step StepID
	// Sentence is what the person should be told about the transition. Empty
	// means the step's own screen says it; a resume or a cancel fills it in so
	// the reason survives the screen.
	Sentence string
	// Blocked reports that Next was refused because this step's evidence does
	// not hold. It is not an error: a person pressing enter on an unanswered step
	// should read the step's own sentence, not a crash.
	Blocked bool
}

// CancelOutcome is wizard.md section 8 as data: what esc leaves behind at a step.
type CancelOutcome struct {
	Sentence string
	Landed   string
}

// CancelOutcomes is the only source of a cancel sentence, so the key handler and
// the resume screen cannot say different things about the same cancellation.
var CancelOutcomes = map[StepID]CancelOutcome{
	Readiness: {"not linked", "nothing changed"},
	Bluetooth: {"not linked", "nothing changed"},
	Provision: {"stopped, press l to resume, nothing was paired", "installable state recorded"},
	Elevation: {"not elevated", "no grant"},
	Token:     {"not linked", "nothing written"},
	Pairing:   {"pairing window closed", "nothing was paired"},
	Register:  {"connecting stopped, press r to try again", "not linked"},
	Verify:    {"not verified", "chat exists, unverified"},
}

// Advance applies an action at the document's current step.
func Advance(d Document, f Facts, a Action, now time.Time) Outcome {
	cur := d.Step
	if _, ok := StepFor(cur); !ok {
		cur = Readiness
		d.Step = cur
	}

	switch a {
	case ActNext:
		// Readiness is a scan, not a gate: its evidence is the scan itself.
		if cur != Readiness && stepHasEvidence(cur) {
			trusted, issue := d.Trusted(cur, f)
			if !trusted {
				sentence := "This step has not been done yet"
				if issue != nil {
					sentence = issue.Sentence
				}
				return Outcome{Doc: d, Step: cur, Sentence: sentence, Blocked: true}
			}
		}
		next, ok := Next(cur)
		if !ok {
			return Outcome{Doc: d, Step: cur}
		}
		d.Step = next.ID
		return Outcome{Doc: d, Step: next.ID}

	case ActBack:
		prev, ok := Prev(cur)
		if !ok {
			return Outcome{Doc: d, Step: cur}
		}
		d.Step = prev.ID
		return Outcome{Doc: d, Step: prev.ID}

	case ActRetry:
		return Outcome{Doc: d, Step: cur}

	case ActCancel:
		row, ok := CancelOutcomes[cur]
		if !ok {
			return Outcome{Doc: d, Step: cur}
		}
		d.Cancel = &CancelRow{Step: cur, At: now, Sentence: row.Sentence, Landed: row.Landed}
		return Outcome{Doc: d, Step: cur, Sentence: row.Sentence + " - " + row.Landed}
	}
	return Outcome{Doc: d, Step: cur}
}

// stepHasEvidence reports whether a step is gated by evidence at all. The
// readiness scan and the internal gate are not: one always runs, the other is
// entered by the step that needs it.
func stepHasEvidence(id StepID) bool {
	switch id {
	case Readiness, Elevation, Done:
		return false
	}
	return true
}

// ResumeSentence is what a resume says about an earlier cancellation, so a
// cancelled wizard never looks like a fresh one.
func (r CancelRow) ResumeSentence() string {
	return fmt.Sprintf("The wizard was cancelled at %s: %s - %s",
		StepName(r.Step), r.Sentence, r.Landed)
}

// StepName is the display name of an id, or the id itself when it is unknown.
func StepName(id StepID) string {
	if s, ok := StepFor(id); ok {
		return s.Name
	}
	return string(id)
}
