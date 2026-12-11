package ui

// The model's small render helpers. They are methods because the separator, the
// ellipsis and the paint all come from the model's own tokens and glyphs: two
// models at two tiers may draw the same line differently and must never consult
// a process global to decide.

import "strings"

// sep is the tier's separator between the parts of a line.
func (m Model) sep() string { return m.glyphsFor().Text(GlyphSep) }

// ell is the tier's truncation mark.
func (m Model) ell() string { return m.glyphsFor().Text(GlyphEllipsis) }

// dim is the quiet paint used for secondary text.
func (m Model) dim(s string) string { return m.styles.muted.Render(s) }

// setNotice puts one line outside the transcript: the notice row the shell
// draws above the conversation. The transcript is conversation only
// (swarm-wwad), so a status the reader needs is not appended to the messages.
func (m *Model) setNotice(text string) { m.notice = text }

// userSay is a turn the person typed, drawn as a bubble: role gutter, wrapped
// body, and no meta row (a typed message has no duration to report).
func (m Model) userSay(text string) string {
	return strings.Join(Bubble{Who: "you", Body: text}.
		Lines(m.tokens(), m.glyphsFor(), m.motionFor(), m.contentWidthOr(0)), "\n")
}

// museSay is a turn the agent said, drawn as a bubble.
func (m Model) museSay(text string) string {
	return strings.Join(Bubble{Who: "Muse", Body: text}.
		Lines(m.tokens(), m.glyphsFor(), m.motionFor(), m.contentWidthOr(0)), "\n")
}

// failedSay is a turn that did not complete. The gutter says failed and the body
// carries the sentence, so a failure is never styled like a reply.
func (m Model) failedSay(sentence string) string {
	return strings.Join(Bubble{Who: "Muse", Body: sentence, Failed: true}.
		Lines(m.tokens(), m.glyphsFor(), m.motionFor(), m.contentWidthOr(0)), "\n")
}
