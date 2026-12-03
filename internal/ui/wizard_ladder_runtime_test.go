package ui

// The root-sourced half of swarm-anau: the WIZARD's fields that come from the state root
// must hold what the root says after the startup the app actually runs - not a zero value,
// and not whatever some other path happened to leave in the struct.
//
// The enumeration guard (wizard_ladder_fields_test.go) says stateDir, provJournal and
// wizardDoc come from the root. This holds the wiring to that claim, driving the sequences
// main runs: SetStateDir(root), then openWizard(Readiness) - where the document is loaded -
// and enterProvision() - where the journal is loaded (swarm-xnpp's seam).
//
// WHAT IT DELIBERATELY DOES NOT DO: no pairing, no sending, no gadget. The model is built
// with a nil ACP client and transport "mock", so this is a MOCK-MODE measurement of a
// state-root read, not a live-Link result, and it says nothing about what the terminal
// draws - the frame clauses own that.
//
// THE /link PATH IS ASSERTED TOO, after being red first. When this file was written,
// openWizard(Register) - the /link path at LevelPairedNotRegistered - drew registerFrame
// from an unloaded journal, measured 0 of 7 against a root holding 1 of 7. That was
// swarm-4o3a, carried behind -tags wall. It turned out to be already fixed upstream by
// swarm-xnpp (81f5e49), which loads the install record from openWizard; this branch was
// simply stale when it was measured. The clause was then MOVED here from the wall and the
// wall file DELETED, so that -tags wall keeps meaning unmet assertions and the empty set
// is the success state.

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

func plantStateRoot(t *testing.T) (root string, stepsDone int) {
	t.Helper()
	root = t.TempDir()

	journal := provision.NewJournal()
	journal.Finish(provision.Preflight, time.Unix(1_700_000_000, 0), "planted by the ladder clause")
	done, total := journal.Progress()
	if done == 0 {
		t.Fatalf("the planted journal reports 0 of %d steps done, indistinguishable from the default: the clause would pass while reading nothing", total)
	}
	if err := provision.Save(root, journal); err != nil {
		t.Fatalf("planting the journal: %v", err)
	}

	// A real step id: the store refuses an unknown one. Any real step differs from the
	// empty value a launch that never loaded a document shows.
	doc := wizard.NewDocument()
	doc.Step = wizard.Pairing
	store := wizard.Store{Path: filepath.Join(root, wizard.FileName)}
	if err := store.Save(doc); err != nil {
		t.Fatalf("planting the document: %v", err)
	}
	return root, done
}

func TestRootSourcedWizardFieldsHoldWhatTheRootContains(t *testing.T) {
	root, plantedSteps := plantStateRoot(t)

	m := New(nil, Start{Transport: "mock"})
	// Before the root is set, nothing may have been read: a launch that never opens the
	// wizard must not touch the state root.
	if done, _ := m.provJournal.Progress(); done != 0 {
		t.Fatalf("the journal was read before a state root was set: %d steps done", done)
	}

	m.SetStateDir(root)
	m.openWizard(wizard.Readiness)

	if m.stateDir != root {
		t.Fatalf("stateDir is %q, and the root this launch was given is %q", m.stateDir, root)
	}
	if got := m.wizardDocument().Step; got != wizard.Pairing {
		t.Fatalf("the wizard's document says step %q, and the state root holds %q", got, wizard.Pairing)
	}

	// The provision step's own entry point is where the journal is read.
	provisioning := New(nil, Start{Transport: "mock"})
	provisioning.SetStateDir(root)
	provisioning.enterProvision()
	if done, _ := provisioning.provJournal.Progress(); done != plantedSteps {
		t.Fatalf("after enterProvision the journal reports %d steps done, and the state root holds %d", done, plantedSteps)
	}
}

// The negative control: the same clause against an EMPTY root must show nothing, or the
// assertions above are proving that a value exists rather than that the root supplies it.
func TestRootSourcedWizardFieldsAreEmptyWhenTheRootIs(t *testing.T) {
	empty := t.TempDir()

	m := New(nil, Start{Transport: "mock"})
	m.SetStateDir(empty)
	m.openWizard(wizard.Readiness)
	// A fresh document is NOT empty: it starts at the first step. So an empty root is
	// told apart from a planted one by the step it claims, not by an absent value - and
	// this asserts the fresh default rather than the string "", which would have failed
	// for the right reason but named the wrong fact.
	if got := m.wizardDocument().Step; got != wizard.Readiness {
		t.Fatalf("an empty state root produced a document claiming step %q, and a fresh document starts at %q", got, wizard.Readiness)
	}

	provisioning := New(nil, Start{Transport: "mock"})
	provisioning.SetStateDir(empty)
	provisioning.enterProvision()
	if done, total := provisioning.provJournal.Progress(); done != 0 {
		t.Fatalf("an empty state root produced a journal reporting %d of %d steps done", done, total)
	}
}

// TestLinkOnAPairedMachineDrawsTheRootsJournal is the /link path: OpeningStep on a
// paired-not-registered machine returns Register (evidence.go:137), linkCmd delivers it
// as openWizardMsg, and the model answers with openWizard(msg.step). The screen's own
// entry point must therefore have read the record - not the caller before it.
func TestLinkOnAPairedMachineDrawsTheRootsJournal(t *testing.T) {
	root, planted := plantStateRoot(t)

	step, ok := wizard.OpeningStep(wizard.LevelPairedNotRegistered)
	if !ok || step != wizard.Register {
		t.Fatalf("OpeningStep on a paired-not-registered machine returns %q (ok=%v), and this clause is about the Register screen; update the clause rather than the assertion", step, ok)
	}

	m := New(nil, Start{Transport: "mock"})
	m.SetStateDir(root)
	// Exactly what openWizardMsg does.
	m.openWizard(step)

	if got, _ := m.provJournal.Progress(); got != planted {
		t.Fatalf("/link opened %q and its frame reads the provision journal, which reports %d steps done, and the state root at %s holds %d",
			step, got, filepath.Join(root, provision.JournalName), planted)
	}
}
