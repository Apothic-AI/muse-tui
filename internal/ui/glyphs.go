package ui

// Glyphs: every symbol the UI draws, in one table, with an ASCII fallback.
//
// Implements docs/design/design-system.md section 6. Two rules:
//
//   - One place. A component asks for a glyph by name; no component contains a
//     glyph literal.
//   - Every glyph has an ASCII fallback, and the fallback is never empty. A
//     glyph may decorate a state but may never be the only carrier of it — the
//     state's word is always beside it (see states.go).
//
// TestGlyphTableIsComplete walks the table and fails on a missing or non-ASCII
// fallback, so a new glyph cannot ship without one.

import "strings"

// GlyphID names a symbol.
type GlyphID int

const (
	// GlyphNone is the idle marker: a dash, meaning "nothing is happening".
	GlyphNone GlyphID = iota
	// GlyphMuse is the app/agent mark.
	GlyphMuse
	// GlyphWorking pulses while an agent works.
	GlyphWorking
	// GlyphWorkingHollow is the unlit position of the same pulse: the dot with
	// only its outline, so the marker can move without the line changing width.
	GlyphWorkingHollow
	// GlyphBlocked marks a chat or step waiting for the person.
	GlyphBlocked
	// GlyphVerified marks something that was actually verified.
	GlyphVerified
	// GlyphFailed marks a failure.
	GlyphFailed
	// GlyphAttention marks a non-failure that needs the eye.
	GlyphAttention
	// GlyphRestored marks replayed history.
	GlyphRestored
	// GlyphMock marks the mock transport.
	GlyphMock
	// GlyphLive marks a real transport (not a verification).
	GlyphLive
	// GlyphMenu opens a per-row menu.
	GlyphMenu
	// GlyphStop is the stop control shown while a turn runs.
	GlyphStop
	// GlyphBarFull and GlyphBarEmpty build a determinate progress bar.
	GlyphBarFull
	GlyphBarEmpty
	// GlyphCaret sits at the tail of text that is still arriving.
	GlyphCaret
	// GlyphDown says there is newer text below a scrolled-up view.
	GlyphDown
	// GlyphEllipsis truncates a single-line label.
	GlyphEllipsis
	// GlyphSep separates the parts of a status line: "working · 4s · esc".
	// It needs a fallback like every other glyph, because a mono status line
	// must be pure ASCII too.
	GlyphSep
	// GlyphEdge is the spine of a chat bubble: the one column that says which
	// speaker the block belongs to. It is part of a shape, so it has a fallback
	// like every other symbol - a mono bubble is drawn with an ASCII pipe.
	GlyphEdge
	// GlyphPin marks a pinned space or chat (swarm-pkutq favorites).
	GlyphPin
)

// Glyph is one symbol and its fallback.
type Glyph struct {
	ID    GlyphID
	Name  string
	Text  string // the unicode form: what a capable terminal draws
	ASCII string // the fallback: never empty, always ASCII
}

// glyphTable is the single source of truth for symbols. Keep it in GlyphID
// order; TestGlyphTableIsComplete asserts exactly that.
var glyphTable = []Glyph{
	{GlyphNone, "none", "—", "-"},
	{GlyphMuse, "muse", "✦", "*"},
	{GlyphWorking, "working", "●", "o"},
	{GlyphWorkingHollow, "working-hollow", "○", "."},
	{GlyphBlocked, "blocked", "◐", "~"},
	{GlyphVerified, "verified", "✓", "ok"},
	{GlyphFailed, "failed", "✗", "X"},
	{GlyphAttention, "attention", "!", "!"},
	{GlyphRestored, "restored", "↺", "^"},
	{GlyphMock, "mock", "◇", "m"},
	{GlyphLive, "live", "⇄", "="},
	{GlyphMenu, "menu", "›", ">"},
	{GlyphStop, "stop", "■", "[]"},
	{GlyphBarFull, "bar-full", "▊", "#"},
	{GlyphBarEmpty, "bar-empty", "▁", "-"},
	{GlyphCaret, "caret", "▌", "|"},
	{GlyphDown, "down", "↓", "v"},
	{GlyphEllipsis, "ellipsis", "…", "..."},
	{GlyphSep, "separator", "·", "-"},
	{GlyphEdge, "edge", "┃", "|"},
	{GlyphPin, "pin", "★", "*"},
}

// Glyphs resolves the table for one tier: unicode where the terminal can draw
// it, ASCII in mono. It is a value, so it is cheap to copy and safe to pass on.
type Glyphs struct{ ascii bool }

// GlyphsFor returns the glyph table for a tier. Only mono falls back to ASCII;
// the colour tiers are assumed to be on a UTF-8 terminal, which is the same
// assumption the existing chrome already makes with ✦ and ·.
func GlyphsFor(t Tier) Glyphs { return Glyphs{ascii: t == TierMono} }

// ASCII reports whether this resolver is drawing fallbacks.
func (g Glyphs) ASCII() bool { return g.ascii }

// Text returns the symbol for id, in the form this tier can draw.
func (g Glyphs) Text(id GlyphID) string {
	lookup, ok := glyphByID(id)
	if !ok {
		// An unknown id is a programming error, not a rendering problem: draw
		// nothing rather than a wrong symbol, and let the test catch it.
		return ""
	}
	if g.ascii {
		return lookup.ASCII
	}
	return lookup.Text
}

// Titled returns the symbol and its name, for the one line per run that has to
// explain what a marker means ("● working").
func (g Glyphs) Titled(id GlyphID) string {
	lookup, ok := glyphByID(id)
	if !ok {
		return ""
	}
	return g.Text(id) + " " + lookup.Name
}

// AllGlyphs returns the table in order. Read-only by convention: it is the
// source of truth, so callers copy rather than append.
func AllGlyphs() []Glyph {
	out := make([]Glyph, len(glyphTable))
	copy(out, glyphTable)
	return out
}

// glyphByID looks a symbol up once, by id. The table is small, so a scan is
// cheaper than a map allocation on every frame.
func glyphByID(id GlyphID) (Glyph, bool) {
	if id < 0 || int(id) >= len(glyphTable) {
		return Glyph{}, false
	}
	if g := glyphTable[id]; g.ID == id {
		return g, true
	}
	for _, g := range glyphTable {
		if g.ID == id {
			return g, true
		}
	}
	return Glyph{}, false
}

// ProgressBar draws a determinate bar of width cells: filled for done, empty
// for the rest, using this tier's glyphs. A fraction outside 0..1 is clamped,
// and a zero width draws nothing, so no caller can produce a bar that lies or a
// line that wraps.
func (g Glyphs) ProgressBar(done, total, width int) string {
	if width <= 0 {
		return ""
	}
	frac := 0.0
	if total > 0 {
		frac = float64(done) / float64(total)
	}
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	filled := int(frac*float64(width) + 0.5)
	if filled > width {
		filled = width
	}
	out := ""
	for i := 0; i < width; i++ {
		if i < filled {
			out += g.Text(GlyphBarFull)
		} else {
			out += g.Text(GlyphBarEmpty)
		}
	}
	return out
}

// monoText folds the symbols a panel draws outside the glyph table - surface
// icons, box rules, prose punctuation - to ASCII for the mono tier.
//
// The tier contract is ASCII-only, and that includes prose: on TERM=dumb an em
// dash mangles exactly like a box rule. The colour tiers keep the typographic
// form, so this folds at the mono draw site and never changes the copy itself: a
// 256 frame stays byte-identical. A rune with no entry here is left alone on
// purpose, so the mono golden assertion names it instead of the fold hiding it.
func monoText(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r < 0x7f {
			b.WriteRune(r)
			continue
		}
		if fallback, ok := monoFallback[r]; ok {
			b.WriteString(fallback)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// monoFallback is the ASCII form of everything the panels draw that is not a
// GlyphID: box drawing, the surface icons, and the punctuation the copy uses.
//
// Every entry is ONE cell wide. monoText can run after the layout has chosen where
// lines break - the shell folds its finished view - so a fallback that is wider
// than the rune it replaces would push a fitted line past the width it was fitted
// to. That is why "…" folds to "." and not to the glyph table's "..." : the table
// form is for copy drawn before layout, the one-cell form is for a finished frame.
var monoFallback = map[rune]string{
	'─': "-", '│': "|", '┌': "+", '┐': "+", '└': "+", '┘': "+",
	'├': "+", '┤': "+", '┬': "+", '┴': "+", '┼': "+",
	'╭': "+", '╮': "+", '╰': "+", '╯': "+", '╴': "+", '╵': "+",
	'—': "-", '·': "*", '⚠': "!", '…': ".",
	'●': "*", '○': "o", '◧': "#", '◈': "*", '✧': "*", '◎': "o",
	'▤': "#", '▣': "#", '⌗': "#", '☰': "=", '✦': "*",
}
