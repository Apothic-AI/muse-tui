//go:build wall

package ui

// UNMET ASSERTIONS - swarm-4o3a, filed and open. This file is the debt, not the net:
// when the defect is fixed this clause goes green, and it is then MOVED into
// wizard_ladder_runtime_test.go and this file is DELETED, so that -tags wall keeps
// meaning "unmet assertions" and an empty tagged set is the SUCCESS state.
//
// The property asserted is the one the green clause relies on and does not get on this
// path: a frame that reads a root-sourced field is drawn only after that field has been
// read from the root.

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// TestLinkOnAPairedMachineDrawsTheRootsJournal is the /link path:
// OpeningStep(LevelPairedNotRegistered) returns Register (evidence.go:137), linkCmd
// delivers it as openWizardMsg, and the model answers with openWizard(msg.step) - no
// enterRegister, so no loadJournal.
func TestLinkOnAPairedMachineDrawsTheRootsJournal(t *testing.T) {
	root := t.TempDir()
	journal := provision.NewJournal()
	journal.Finish(provision.Preflight, time.Unix(1_700_000_000, 0), "planted by the wall clause")
	planted, _ := journal.Progress()
	if planted == 0 {
		t.Fatalf("the planted journal reports nothing done: this clause could not tell a loaded journal from an unloaded one")
	}
	if err := provision.Save(root, journal); err != nil {
		t.Fatalf("planting the journal: %v", err)
	}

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
