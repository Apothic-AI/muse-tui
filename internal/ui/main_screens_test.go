package ui

// The main screens at the three widths the design advertises (swarm-erj.33
// acceptance: golden fixtures at 200, 120 and 80 columns).
//
// All four tiers are recorded. The mono frames are the no-colour fixtures: they are
// rendered with no colour, no weight and ASCII glyphs, so a state word that only
// survived as a colour disappears from the frame and the diff says so.

import (
	"fmt"
	"testing"
)

// threeWidths are 200, 120 and 80 columns with a height that keeps the shell's
// proportions: the design's own advertised sizes.
var threeWidths = [][2]int{{200, 60}, {120, 40}, {80, 24}}

func TestMainScreensAtTheThreeWidths(t *testing.T) {
	for _, tier := range allTiers {
		for _, size := range threeWidths {
			w, h := size[0], size[1]
			m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), w, h)
			name := fmt.Sprintf("main-%dx%d", w, h)
			frame(t, tier, w, name, func(Tokens, Glyphs, Motion) []string {
				return splitView(m.View())
			})
		}
	}
}
