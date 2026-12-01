package ui

// The width contract (design-system section 9). One module decides how text is
// fitted to a terminal, so a second surface cannot invent its own exception —
// which is how two lanes independently ended up clipping long replies.
//
// WrapBody      body text: word wrap, hard-break unbreakable tokens, author line
//               breaks and blank lines preserved, re-wrapped on resize.
// TruncateLabel single-line labels only: middle ellipsis keeping the start and
//               the end, never a bare "…".
// ContentWidth  the one place the pane-to-text-width arithmetic lives.
//
// Everything that is not a single-line label wraps. A sentence, a failure, a
// command and tool output are never truncated: a clipped sentence is a failing
// golden (TestAdvertisingWidth), not a cosmetic bug.

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	// MinContent is the narrowest width the shell draws body text at. Below the
	// rail-only threshold the conversation pane is not rendered at all.
	MinContent = 24
	// Ellipsis is the only truncation mark, and it is only for labels.
	Ellipsis = "…"
)

// ContentWidth is the text width inside a pane of width pane. The shell draws no
// role gutter today, so this is the pane width itself; it exists so an inset is
// one number in one place instead of arithmetic scattered through callers.
func ContentWidth(pane int) int {
	if pane <= 0 {
		return 0
	}
	return pane
}

// WrapBody wraps body text to width. Author line breaks and blank lines are
// preserved; a paragraph longer than the width is re-wrapped; a token longer than
// the width (a URL, a hash, a path, base64) is hard-broken at the edge rather than
// clipped and rather than given an ellipsis. A width of zero or less leaves the
// text unchanged, so a caller that does not know its width cannot lose content.
func WrapBody(s string, width int) string {
	if width <= 0 || s == "" {
		return s
	}
	return ansi.Wrap(s, width, "")
}

// WrapLines wraps each line of an already-rendered block, keeping the block's own
// empty lines. It is the form a card, chip or notice uses when it holds a
// []string rather than one paragraph.
func WrapLines(lines []string, width int) []string {
	if width <= 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l == "" {
			out = append(out, "")
			continue
		}
		out = append(out, strings.Split(WrapBody(l, width), "\n")...)
	}
	return out
}

// TruncateLabel clips a single-line label to width with a middle ellipsis,
// keeping both the start and the end of the string ("long chat ab…the build").
// It is for labels only: a chat title, a chip title, a rail label.
func TruncateLabel(s string, width int) string {
	return truncateLabel(s, width, Ellipsis)
}

// truncateLabel is TruncateLabel with the mark as a parameter, because the mono
// tier draws "..." where a colour tier draws "…".
func truncateLabel(s string, width int, mark string) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if mark == "" {
		mark = Ellipsis
	}
	ew := ansi.StringWidth(mark)
	if width <= ew {
		// Only the mark fits. Keep a character of the label rather than emit a
		// bare ellipsis, which tells the reader nothing.
		return ansi.Truncate(s, width, "")
	}
	keep := width - ew
	head := (keep + 1) / 2
	tail := keep - head
	// The mark sits in the middle: the start says which thing this is, the end
	// says which file or phrase it is, and a mark at either end would drop one.
	out := ansi.Truncate(s, head, "") + mark
	if tail > 0 {
		out += ansi.TruncateLeft(s, ansi.StringWidth(s)-tail, "")
	}
	return out
}
