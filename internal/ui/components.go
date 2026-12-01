package ui

// The waiting-state and wizard components (design-system 8.7 - 8.11).
//
// These are the pieces every wait is assembled from: a progress row that cannot
// jitter, a notice line that cannot show a bare error string, an empty state that
// teaches the next action, the tags that qualify a row, and the wizard's step
// frame. The states that use them (WT-2, WT-3, the wizard beads) compose these
// rather than each drawing its own rows.
//
// Three rules are load-bearing, and each has a test:
//
//  1. There is no percentage API. A determinate row is drawn from a real counter
//     held as Done/Total, or not at all; an indeterminate row animates the dots
//     and never a number. Nothing here can turn elapsed time into progress.
//  2. Width comes from width.go. Nothing here does its own clipping arithmetic, so
//     one change to ContentWidth moves every component.
//  3. A failure has an anatomy: what failed, why, what to do, what was not
//     changed. Validate refuses the rest, which is why Line returns an error.
//
// The source is deliberately ASCII-only: every symbol the components draw comes
// from the glyph table in glyphs.go, so the mono tier is a table decision and not
// a second string literal to remember.

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// ProgressBarCells is the determinate bar's width: fixed at every tier and for
// every counter, so a row cannot change shape while it counts.
const ProgressBarCells = 10

// progressGap separates the bar or pulse from the text. It is fixed so a
// determinate row and an indeterminate row start their words in the same column.
const progressGap = 2

// Progress is one progress row: a real counter (Done of Total) where one exists,
// or an indeterminate pulse where none does.
type Progress struct {
	Phase string
	// Done and Total are the real counter. Total <= 0, or Done < 0, means the
	// work has no denominator to show and the row is indeterminate until it does.
	Done      int
	Total     int
	Elapsed   time.Duration
	Meanwhile string // what the person can do; empty renders "nothing to do"
}

// Determinate reports whether a real counter exists.
func (p Progress) Determinate() bool { return p.Total > 0 && p.Done >= 0 }

// Fraction is Done/Total, clamped. It is meaningful only when Determinate.
func (p Progress) Fraction() float64 {
	if !p.Determinate() {
		return 0
	}
	f := float64(p.Done) / float64(p.Total)
	switch {
	case f < 0:
		return 0
	case f > 1:
		return 1
	}
	return f
}

// Counter is the progress text, "5/8"; empty when the row is indeterminate.
// It is fixed-width for a given Total (see padProgressCounter).
func (p Progress) Counter() string {
	if !p.Determinate() {
		return ""
	}
	return padProgressCounter(p.Done, p.Total)
}

// MeanwhileText is the action segment. A wait with nothing to offer says so
// explicitly rather than leaving the row without one (waiting-states R5).
func (p Progress) MeanwhileText() string {
	if strings.TrimSpace(p.Meanwhile) != "" {
		return p.Meanwhile
	}
	return "nothing to do"
}

// bar is exactly ProgressBarCells visible cells, determinate or not. The pulse
// is three marks wide, so it is padded to the bar width: the phase keeps its
// column while the dots move.
func (p Progress) bar(g Glyphs, mo Motion) string {
	if !p.Determinate() {
		pulse := mo.Pulse(g)
		return pulse + strings.Repeat(" ", max(ProgressBarCells-ansi.StringWidth(pulse), 0))
	}
	return g.ProgressBar(p.Done, p.Total, ProgressBarCells)
}

// padProgressCounter right-aligns "5/8" to the width of the widest counter the
// same Total can produce ("12/12"), so the phase column holds still while the
// counter advances.
func padProgressCounter(done, total int) string {
	s := fmt.Sprintf("%d/%d", done, total)
	w := len(fmt.Sprintf("%d/%d", total, total))
	for len(s) < w {
		s = " " + s
	}
	return s
}

// Line renders the row at width. The bar keeps its ten cells and the text drops
// from the end (meanwhile, then elapsed, then phase), so the row stays one row
// without ever shortening the bar and without reordering itself between frames.
func (p Progress) Line(t Tokens, g Glyphs, mo Motion, width int) string {
	sep := " " + t.Style(RoleInkDim).Render(g.Text(GlyphSep)) + " "
	bar := t.Style(RoleAccent).Render(p.bar(g, mo))

	segs := make([]string, 0, 4)
	if p.Determinate() {
		segs = append(segs, t.Style(RoleInk).Render(p.Counter()))
	}
	segs = append(segs, t.Style(RoleInk).Render(p.Phase))
	segs = append(segs, t.Style(RoleInkDim).Render(ShortDuration(p.Elapsed)))
	segs = append(segs, t.Style(RoleInkDim).Render(p.MeanwhileText()))

	build := func(n int) string {
		return bar + strings.Repeat(" ", progressGap) + strings.Join(segs[:n], sep)
	}
	line := build(len(segs))
	if width <= 0 || ansi.StringWidth(line) <= width {
		return line
	}
	// Drop the text from the end, never the bar: the bar is the shape of the row
	// and has to stay ten cells wide so consecutive rows line up.
	for n := len(segs) - 1; n >= 1; n-- {
		if trimmed := build(n); ansi.StringWidth(trimmed) <= width {
			return trimmed
		}
	}
	// Not even one segment fits beside the bar. The bar is the row then, and it is
	// never clipped: a half-drawn ten-cell bar would read as a different, smaller
	// counter. A row narrower than the bar itself carries no bar at all, because
	// there is no honest way to draw one.
	if ansi.StringWidth(bar) <= width {
		return bar
	}
	return ""
}
