package ui

// The readiness step must not wait on a registration its own install record says cannot
// finish (swarm-bl5y).
//
// `.8jdb` established that a blocked provisioning step is BLOCKED, not skipped: its own
// screen, an attention notice, and a resume. That model existed and had exactly one
// reader - the provisioning screen - so on a run whose record said a step was waiting on
// a person, the readiness step spun "registering this machine" for a registration that
// could not complete until that person acted.
//
// The guard is a same-assertion check across the seam, in the shape ch33 used: the two
// readers of the record - blocked(), which the provisioning screen renders from, and the
// register frame - must agree, and the agreement is walked over provision.Steps so the
// next blocked step is covered without a fixture that names the token step.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// registerAt builds a model sitting on S5 with facts that would otherwise make it wait
// for a registration, and the record the caller supplies.
func registerAt(t *testing.T, journal provision.Journal) Model {
	t.Helper()
	m := launchModel(t, wizard.TransportService, true)
	m = sized(t, m, 100, 40)
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Register)
	// After openWizard: entering the step reads the (empty) record from disk.
	m.provJournal = journal
	return m
}

// blockedJournal is a record whose one blocked step is `step`, with the catalogue's own
// words for why - the sentence the provisioner writes when it stops.
func blockedJournal(step provision.Step, why string) provision.Journal {
	journal := provision.NewJournal()
	journal.Block(step, fixedNow(), why)
	return journal
}

// registerFrameText is S5's frame as one plain line.
func registerFrameText(m Model) string {
	return squash(plain(strings.Join(m.wizardFrame(wizard.Register), "\n")))
}

// isWaitingRegisterFrame reports whether the frame is the indeterminate wait. It keys on
// the footer the waiting screen owns, so the test does not depend on prose that another
// bead may reword.
func isWaitingRegisterFrame(body string) bool { return strings.Contains(body, "esc stops waiting") }

// Every blocked step in the catalogue: the register frame must not wait, must name the
// step from provision.StepName, and must route to it.
func TestAblockedRecordStopsTheRegistrationWait(t *testing.T) {
	for _, step := range provision.Steps {
		step := step
		t.Run(provision.StepName(step), func(t *testing.T) {
			const why = "waiting for the SDK token"
			journal := blockedJournal(step, why)
			m := registerAt(t, journal)
			body := registerFrameText(m)

			// THE SAME ASSERTION ACROSS THE SEAM: the two readers of the record agree.
			if waiting := isWaitingRegisterFrame(body); waiting == blocked(journal) {
				t.Fatalf("the register frame waits=%v while blocked(record)=%v: the two readers "+
					"of one record disagree\n%s", waiting, blocked(journal), body)
			}
			if !strings.Contains(body, provision.StepName(step)) {
				t.Fatalf("the frame does not name the blocked step %q from the catalogue:\n%s",
					provision.StepName(step), body)
			}
			if !strings.Contains(body, "enter to that step") {
				t.Fatalf("the frame does not route to the blocked step:\n%s", body)
			}
			// And the key the copy names does what the copy says.
			next, _ := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
			if next.wizard == nil || next.wizard.step != wizard.Provision {
				t.Fatalf("enter on the blocked-registration frame went to %v, not to the step that is waiting",
					stepOf(next))
			}
		})
	}
}

// The other direction: with nothing blocked, the wait must come back. An always-blocked
// rendering would pass the test above and strand every working machine.
func TestTheRegistrationWaitComesBackWhenNothingIsBlocked(t *testing.T) {
	done := provision.NewJournal()
	for _, step := range provision.Steps {
		done.Finish(step, fixedNow(), "")
	}
	cases := map[string]provision.Journal{
		"an empty record":   provision.NewJournal(),
		"a finished record": done,
		"a running record":  runningJournal(provision.CoreArtifact),
	}
	for name, journal := range cases {
		journal := journal
		t.Run(name, func(t *testing.T) {
			m := registerAt(t, journal)
			body := registerFrameText(m)
			if blocked(journal) {
				t.Fatalf("this fixture is blocked, so it belongs in the other test")
			}
			if !isWaitingRegisterFrame(body) {
				t.Fatalf("nothing is blocked and the frame is not waiting on the registration:\n%s", body)
			}
			if strings.Contains(body, "The install has a step waiting for you") {
				t.Fatalf("the frame claims the install is waiting while the record says nothing is:\n%s", body)
			}
		})
	}
}

// runningJournal is a record that has started a step and finished none of the rest.
func runningJournal(step provision.Step) provision.Journal {
	journal := provision.NewJournal()
	journal.Begin(step, fixedNow(), "")
	return journal
}

// stepOf names the open step, for failure messages.
func stepOf(m Model) string {
	if m.wizard == nil {
		return "no wizard"
	}
	return string(m.wizard.step)
}
