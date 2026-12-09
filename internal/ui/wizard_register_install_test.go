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
	"errors"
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

// The guard that cannot pass while the field is empty (swarm-xnpp).
//
// bl5y's test constructed the journal it handed to the frame, so it proved the frame
// reads a journal correctly and not that the app ever fills one. This one writes the
// record to a TEMP ROOT, builds the model against that root and nothing else, and opens
// the wizard through its one entry point: if nothing loads the record, the frame has a
// zero Journal and the assertion fails by construction.
func TestTheLadderReadsTheRecordFromDisk(t *testing.T) {
	root := t.TempDir()
	const why = "waiting for the SDK token"
	journal := provision.NewJournal()
	journal.Block(provision.SDKToken, fixedNow(), why)
	if err := provision.Save(root, journal); err != nil {
		t.Fatalf("writing the record: %v", err)
	}

	m := launchModel(t, wizard.TransportService, true)
	m = sized(t, m, 100, 40)
	// Only the root: no journal is handed to the model.
	m.SetStateDir(root)
	if len(m.provJournal.Records) != 0 {
		t.Fatalf("the model starts with a record the test did not give it: %+v", m.provJournal)
	}
	m.openWizard(wizard.Register)

	body := registerFrameText(m)
	if strings.Contains(body, "esc stops waiting") {
		t.Fatalf("the wizard waits on the registration while provision.json at %s says %q is blocked - "+
			"the record on disk was never loaded into the model:\n%s",
			provision.Path(root), provision.StepName(provision.SDKToken), body)
	}
	if !strings.Contains(body, provision.StepName(provision.SDKToken)) {
		t.Fatalf("the frame does not name the step the record says is blocked (%q):\n%s",
			provision.StepName(provision.SDKToken), body)
	}

	// The other direction: the same model against a root whose record is finished must
	// wait again, so the guard cannot pass by always claiming a blocked install.
	other := t.TempDir()
	done := provision.NewJournal()
	for _, step := range provision.Steps {
		done.Finish(step, fixedNow(), "")
	}
	if err := provision.Save(other, done); err != nil {
		t.Fatalf("writing the finished record: %v", err)
	}
	m2 := launchModel(t, wizard.TransportService, true)
	m2 = sized(t, m2, 100, 40)
	m2.SetStateDir(other)
	m2.openWizard(wizard.Register)
	if body := registerFrameText(m2); !isWaitingRegisterFrame(body) {
		t.Fatalf("a finished record on disk and the frame does not wait on the registration:\n%s", body)
	}
}

// skippedJournal is the shape Tom's provision.json has: the install is COMPLETE and
// the four live steps that would register this machine were SKIPPED. A complete
// record with skipped live steps is not "still working on it" - it is "this install
// will never register this machine", and S5 must not wait on it (swarm-c8b4).
func skippedJournal() provision.Journal {
	journal := provision.NewJournal()
	for _, step := range []provision.Step{provision.Preflight, provision.CoreArtifact, provision.Finalize} {
		journal.Finish(step, fixedNow(), "")
	}
	for _, step := range []provision.Step{provision.SDKService, provision.SDKToken, provision.Pairing, provision.Verify} {
		journal.Skip(step, fixedNow(), "provision: skipped")
	}
	journal.Complete = true
	return journal
}

// The registration wait with no producer: the record says P3-P6 were skipped, so
// nothing will register the machine. The frame must say that and offer the install
// step, never sit on "registering this machine".
func TestASkippedRegistrationDoesNotWait(t *testing.T) {
	m := registerAt(t, skippedJournal())
	body := registerFrameText(m)
	if isWaitingRegisterFrame(body) {
		t.Fatalf("S5 waits for a registration its own record says was skipped:\n%s", body)
	}
	if !strings.Contains(body, "skipped") {
		t.Fatalf("the frame does not say the registering steps were skipped:\n%s", body)
	}
	if !strings.Contains(body, "enter to the install step") {
		t.Fatalf("the frame does not offer the step that fixes it:\n%s", body)
	}
	// The key the copy names must do what the copy says.
	next, _ := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if next.wizard == nil || next.wizard.step != wizard.Provision {
		t.Fatalf("enter on the unfunded screen went to %+v, want the install step", next.wizard)
	}
}

// A failed status read is not a pairing problem, and the screen must not send a
// person to re-pair a machine when the only fault is that nothing answered.
func TestAFailedStatusReadIsNotAPairing(t *testing.T) {
	m := launchModel(t, wizard.TransportService, false)
	m = sized(t, m, 100, 40)
	m.surfaces = NewSurfaces(100, 20, SessionFacts{Transport: wizard.TransportService}, nil)
	m.surfaces.devices.read = true
	m.surfaces.devices.statusErr = errors.New("muse-core closed the connection")
	m.openWizard(wizard.Register)
	body := registerFrameText(m)
	if !strings.Contains(body, "could not be read") {
		t.Fatalf("a failed read is not named as a read failure:\n%s", body)
	}
	if strings.Contains(body, "Missing: a pairing") {
		t.Fatalf("a failed read is reported as a missing pairing:\n%s", body)
	}
}
