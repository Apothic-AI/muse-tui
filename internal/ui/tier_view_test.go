package ui

// The four tiers, rendered from the real view rather than from a helper: mono
// must lose colour and weight and keep every word, and the colour tiers must
// resolve a colour. If a view changes shape between tiers, that is a bug — the
// information has to be the same at 1 colour as at 16 million.

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
)

// tierModel is one busy chat with a finished tool chip, an open approval and a
// queued message, so the frame exercises every render path at once. The tier is
// carried by the motion engine, which is where the model reads it from.
func tierModel(t *testing.T, tier Tier) Model {
	t.Helper()
	m := fixture(t, "chat-1", []chats.Entry{
		{ID: "chat-1", Title: "Fix the build", Created: at(1), Updated: at(2), Main: true},
	})
	m.palette = Dark
	m.motion = NewMotion(tier, false)
	m.styles = stylesForTokens(m.tokens())
	m.now = fixedNow
	m.working = true
	m.turnStart = fixedNow().Add(-12 * time.Second)
	m.step = "read_file"
	m.stepIndex, m.stepTotal = 2, 3
	m = sized(t, m, 100, 24)
	m.applyToolUpdate(&acp.ToolCall{
		ID: "call-1", Title: "read_file", Kind: "read", Status: "completed",
		Locations: []string{"plan.md"},
		Content:   []acp.ToolContent{{Type: "diff", Path: "plan.md", OldText: "a", NewText: "b\nc"}},
	})
	m.permission = &permissionCard{req: approvalRequest(), deadline: fixedNow().Add(45 * time.Second)}
	m.permission.lines = len(m.permissionCardLines())
	m.messages = append(m.messages, m.permissionCardLines()...)
	m.queued = []string{"next"}
	return m
}

var allTiers = []Tier{TierMono, Tier16, Tier256, TierTruecolor}

// Every tier says the same things: the state word, the tool call, the approval
// and its countdown, the stop control and the running legend.
func TestEveryTierSaysTheSameWords(t *testing.T) {
	words := []string{"running", "read_file", "plan.md", "needs you", "approval", "45s left", "stop (esc)"}
	for _, tier := range allTiers {
		out := plain(tierModel(t, tier).View())
		for _, w := range words {
			if !strings.Contains(out, w) {
				t.Fatalf("%v lost the word %q from its frame:\n%s", tier, w, out)
			}
		}
	}
}

// Mono emits no escape sequence at all: not a colour, not a weight, not a reset.
func TestMonoFrameCarriesNoEscapeSequences(t *testing.T) {
	out := tierModel(t, TierMono).View()
	if strings.ContainsRune(out, 0x1b) {
		t.Fatalf("mono frame contains an escape sequence:\n%q", out)
	}
}

// And the colour tiers really do resolve a colour, or the mono assertion above
// would pass for the wrong reason. This is asserted on the token layer, not on
// the rendered frame: lipgloss strips colour when stdout is not a terminal, and
// a test process is not one.
func TestColourTiersResolveAColour(t *testing.T) {
	for _, tier := range []Tier{Tier16, Tier256, TierTruecolor} {
		tk := NewTokens(tier, Dark)
		for _, role := range []Role{RoleInk, RoleAccent, RoleWarn, RoleError} {
			if _, none := tk.Colour(role).(lipgloss.NoColor); none {
				t.Fatalf("%v resolved role %v to no colour", tier, role)
			}
		}
	}
	if _, none := NewTokens(TierMono, Dark).Colour(RoleAccent).(lipgloss.NoColor); !none {
		t.Fatal("mono resolved a colour")
	}
}

// The wait line's marker comes from the motion engine at the model's tier, and
// the line always names the state in words beside it.
func TestWaitLineNamesItsStateAtEveryTier(t *testing.T) {
	for _, tier := range allTiers {
		m := tierModel(t, tier)
		line := plain(m.statusStyled())
		if strings.TrimSpace(line) == "" {
			t.Fatalf("%v drew an empty status line", tier)
		}
		if !strings.Contains(line, "needs you") || !strings.Contains(line, "approval") {
			t.Fatalf("%v status line does not name the state: %q", tier, line)
		}
		// The marker is either the motion engine's pulse (a running wait) or the
		// state glyph (a wait that needs the person); both come from the same two
		// tables and neither is ever the only carrier.
		if strings.HasPrefix(line, " ") {
			t.Fatalf("%v status line starts with padding: %q", tier, line)
		}
		working := tierModel(t, tier)
		working.permission = nil
		wl := plain(working.statusStyled())
		if pulse := working.motion.Pulse(working.glyphsFor()); !strings.HasPrefix(wl, pulse) {
			t.Fatalf("%v working line = %q, want the pulse %q", tier, wl, pulse)
		}
	}
}

// A waiting state carries a clock in every tier, which is what keeps the screen
// changing once a second without a bare spinner.
func TestWaitingLineCountsDownInEveryTier(t *testing.T) {
	for _, tier := range allTiers {
		m := tierModel(t, tier)
		cur := fixedNow()
		m.now = func() time.Time { return cur }
		first := plain(m.statusStyled())
		cur = cur.Add(time.Second)
		second := plain(m.statusStyled())
		if !strings.Contains(first, "45s left") || !strings.Contains(second, "44s left") {
			t.Fatalf("%v waiting line does not count down: %q then %q", tier, first, second)
		}
	}
}
