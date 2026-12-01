package ui

// Tags (design-system 8.10). A tag qualifies the row it sits at the end of,
// once, and never stands alone.

import (
	"strings"

	tw "github.com/charmbracelet/x/ansi"
)

// TagKind is one of the three words that may qualify a row.
type TagKind int

const (
	// TagMock qualifies anything produced by the mock transport.
	TagMock TagKind = iota
	// TagLive qualifies a real transport, not a verified device.
	TagLive
	// TagRestored qualifies replayed history, not output received now.
	TagRestored
)

// Word is the tag's text.
func (k TagKind) Word() string {
	switch k {
	case TagLive:
		return "live"
	case TagRestored:
		return "restored"
	}
	return "mock"
}

// Glyph is the tag's mark.
func (k TagKind) Glyph() GlyphID {
	switch k {
	case TagLive:
		return GlyphLive
	case TagRestored:
		return GlyphRestored
	}
	return GlyphMock
}

// Role is the tag's colour role; mono ignores it and the word still says it.
func (k TagKind) Role() Role {
	switch k {
	case TagLive:
		return RoleOK
	case TagRestored:
		return RoleRestored
	}
	return RoleMock
}

// Render is the tag as it appears at the end of a row.
func (k TagKind) Render(t Tokens, g Glyphs) string {
	return t.Style(k.Role()).Render(g.Text(k.Glyph())) + " " + t.Style(k.Role()).Render(k.Word())
}

// AppendTag qualifies one row with one tag, at its end, once.
//
// A row that already ends in the tag is returned unchanged: a tag never repeats.
// When the row and the tag cannot both fit, the row is clipped and the tag is
// kept, because hiding "mock" to show more of a sentence would make the row claim
// something the app cannot.
func AppendTag(row string, k TagKind, t Tokens, g Glyphs, width int) string {
	tag := k.Render(t, g)
	plain := strings.TrimSpace(tw.Strip(tag))
	if strings.HasSuffix(strings.TrimRight(tw.Strip(row), " "), plain) {
		return row
	}
	sep := " " + t.Style(RoleInkDim).Render(g.Text(GlyphSep)) + " "
	joined := row + sep + tag
	if width <= 0 || tw.StringWidth(joined) <= width {
		return joined
	}
	room := width - tw.StringWidth(sep+tag)
	if room <= 0 {
		return tag
	}
	return truncateLabel(tw.Strip(row), room, g.Text(GlyphEllipsis)) + sep + tag
}
