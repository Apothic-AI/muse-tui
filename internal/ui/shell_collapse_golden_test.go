package ui

// The collapse, recorded (swarm-erj.69).
//
// The shell has three shapes and each one is a claim about what survives when the
// terminal narrows: rail + chats + conversation, then the rail alone, then the
// conversation alone. A golden per shape, at two tiers, is what keeps "the
// collapse still says the same things" checkable instead of remembered.
//
// Two rules are enforced by the recorder rather than by this test:
//
//   - a mono frame must be ASCII with no escape sequences (swarm-mueb), so a
//     mono recording proves the fallbacks are real rather than assumed;
//   - a frame may not be wider than the pane it claims, so a collapse that
//     silently clips is a red rather than a pretty picture.

import (
	"strings"
	"testing"
)

// collapseDraw renders the whole shell at one tier and one size, as lines.
func collapseDraw(t *testing.T, level Tier, width, height int) func(Tokens, Glyphs, Motion) []string {
	t.Helper()
	return func(Tokens, Glyphs, Motion) []string {
		m := sized(t, fixtureTier(t, level, "chat-main-1", goldenEntries()), width, height)
		return strings.Split(strings.TrimSuffix(m.View(), "\n"), "\n")
	}
}

// The middle shape: below the full-layout threshold the chats column folds into
// the rail, and everything the rail names is still named.
func TestGoldenCollapsedRailAtTwoTiers(t *testing.T) {
	for _, level := range []Tier{TierMono, Tier256} {
		level := level
		t.Run(level.String(), func(t *testing.T) {
			frame(t, level, 40, "shell-collapsed-40x12", collapseDraw(t, level, 40, 12))
		})
	}
}

// The narrowest shape: the rail folds too, and the conversation keeps the frame.
// This is where a "clip by model" regression would show up first, because there
// is no second pane to absorb the overflow.
func TestGoldenRailGoneAtTwoTiers(t *testing.T) {
	for _, level := range []Tier{TierMono, Tier256} {
		level := level
		t.Run(level.String(), func(t *testing.T) {
			frame(t, level, 20, "shell-rail-gone-20x10", collapseDraw(t, level, 20, 10))
		})
	}
}
