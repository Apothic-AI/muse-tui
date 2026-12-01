package ui

// The model's small render helpers. They are methods because the separator, the
// ellipsis and the paint all come from the model's own tokens and glyphs: two
// models at two tiers may draw the same line differently and must never consult
// a process global to decide.

// sep is the tier's separator between the parts of a line.
func (m Model) sep() string { return m.glyphsFor().Text(GlyphSep) }

// ell is the tier's truncation mark.
func (m Model) ell() string { return m.glyphsFor().Text(GlyphEllipsis) }

// dim is the quiet paint used for secondary text.
func (m Model) dim(s string) string { return m.styles.muted.Render(s) }

// userSay is a line the person typed, with its author named.
func (m Model) userSay(text string) string { return m.styles.user.Render("you") + "  " + text }

// museSay is a line the agent said, with its author named.
func (m Model) museSay(text string) string { return m.styles.assistant.Render("Muse") + "  " + text }
