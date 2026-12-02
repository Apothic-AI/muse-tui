package ui

// The door to the linking wizard, and the sign on it (swarm-od3y).
//
// The wizard has one entry point - openWizard - reached by /link, ctrl+l and the
// startup rule. What was missing is discovery: nothing on screen said how to get
// there. This bead adds the sign, not a second door, and the tests below hold both
// halves of that: the sentence names a key, and the key really opens the wizard.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// TestTheDevicesPanelOffersTheLinkingEntry: the panel a person opens when they are
// asking "is a gadget linked?" carries the answer to "then how do I link one?".
func TestTheDevicesPanelOffersTheLinkingEntry(t *testing.T) {
	for _, tier := range allTiers {
		s := testSurfacesTier(tier, mockFacts())
		s.Open(SurfaceDevices)
		flat := flatten(s.View())
		if !strings.Contains(flat, "links a gadget") {
			t.Fatalf("%v: the Devices panel does not offer the linking entry:\n%s", tier, s.View())
		}
		if !strings.Contains(flat, "ctrl+l") {
			t.Fatalf("%v: the entry does not name the key that opens it:\n%s", tier, s.View())
		}
	}
}

// TestTheEntryIsAbsentNotDeadWhileTheWizardIsOpen: an entry that would do nothing
// is not drawn; the sentence says why it is gone.
func TestTheEntryIsAbsentNotDeadWhileTheWizardIsOpen(t *testing.T) {
	s := testSurfacesTier(TierMono, mockFacts())
	s.Open(SurfaceDevices)
	s.SetWizardOpen(true)
	flat := flatten(s.View())
	if strings.Contains(flat, "ctrl+l links") {
		t.Fatalf("the panel still offers the key while the wizard is open:\n%s", s.View())
	}
	if !strings.Contains(flat, "wizard open") {
		t.Fatalf("the panel does not say why the entry is gone:\n%s", s.View())
	}
}

// TestCtrlLOpensTheWizard: the sentence points at a real door. If this fails, the
// panel is advertising a key that does nothing.
func TestCtrlLOpensTheWizard(t *testing.T) {
	m := sized(t, fixtureTier(t, Tier256, "chat-main-1", goldenEntries()), 100, 28)
	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyCtrlL})
	m = deliver(t, m, cmd)
	if m.wizard == nil {
		t.Fatal("ctrl+l did not open the linking wizard, so the panel's sentence names a dead key")
	}
	if got := m.wizard.step; got != wizard.Readiness {
		t.Fatalf("ctrl+l opened step %v, want the first step %v", got, wizard.Readiness)
	}
}
