package ui

// The mono shell, byte by byte (swarm-erj.33 + the call carried in from swarm-mueb).
//
// The tier table says mono is ASCII only. Every panel frame proves it for panels;
// this proves it for the shell a person actually sits in - rail, header,
// transcript and composer - so the composer's box cannot be the last Unicode
// surface in a mono frame.

import (
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/chats"
)

// TestTheMonoShellIsASCIIOnly walks a rendered mono shell and reports the first
// rune a dumb terminal would mangle, with the line it is on.
func TestTheMonoShellIsASCIIOnly(t *testing.T) {
	// Every width the design advertises, because a narrow frame truncates where a
	// wide one does not, and a truncation mark is a rune like any other.
	for _, size := range [][2]int{{60, 18}, {80, 24}, {100, 28}, {120, 40}, {200, 60}} {
		m := sized(t, fixtureTier(t, TierMono, "chat-main-1", goldenEntries()), size[0], size[1])
		view := m.View()
		for i, line := range strings.Split(view, "\n") {
			for _, r := range line {
				if r > 0x7f {
					t.Fatalf("%dx%d: the mono shell draws %q (U+%04X) on line %d: mono is ASCII only, so the box, the rail and the status line all need an ASCII form\n  line: %q",
						size[0], size[1], r, r, i+1, line)
				}
			}
		}
		if strings.ContainsRune(view, 0x1b) {
			t.Fatalf("%dx%d: the mono shell carries an escape sequence", size[0], size[1])
		}
	}
}

// TestTheComposerBoxFollowsTheTier: the composer's box is the one piece of chrome
// that is drawn by a style rather than by a line, so it is the piece a tier can
// silently forget. Its corner says which tier drew it.
func TestTheComposerBoxFollowsTheTier(t *testing.T) {
	mono := NewTokens(TierMono, Dark).InputStyle().Render("")
	rich := NewTokens(Tier256, Dark).InputStyle().Render("")
	if strings.ContainsAny(mono, "╭╮╰╯│─") {
		t.Fatalf("the mono composer box draws a rounded border: %q", mono)
	}
	if !strings.Contains(rich, "╭") {
		t.Fatalf("the 256 composer box lost its rounded corner: %q", rich)
	}
	if !strings.Contains(mono, "+") {
		t.Fatalf("the mono composer box has no ASCII corner: %q", mono)
	}
}

var _ = chats.Entry{}
