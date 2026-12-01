package ui

// The wizard step frame (design-system 8.11).
//
// A step is data: its number, its name, the heading, two to six body lines, the
// slot that holds the field or the progress row, and the footer. The frame
// reserves a fixed body and slot height, so the footer cannot move between a
// two-line step and a six-line step.

import (
	"strconv"
	"strings"
)

// newline is the contract's line break. It is named because a component writes
// breaks at this level, not because it is ever drawn.
const newline = "\n"

// Frame heights. Reserved, not computed from the content.
const (
	// WizardBodyRows is the height reserved for a step's body rows.
	WizardBodyRows = 6
	// WizardSlotRows is the height reserved for the step's field, device name or
	// progress row.
	WizardSlotRows = 3
)

// WizardStep is one step of the first-run wizard, as data.
type WizardStep struct {
	Number int
	Total  int
	Name   string   // "token"
	Link   string   // "unlinked", "mock", "paired"
	Title  string   // the heading: what this step needs
	Body   []string // one fact per line
	Slot   []string // field, device name or progress row
	Footer string   // what happens next; empty uses the documented default
}

// StepHeader is "step 4 of 6 - token".
func (w WizardStep) StepHeader(g Glyphs) string {
	return "step " + strconv.Itoa(w.Number) + " of " + strconv.Itoa(w.Total) + " " + g.Text(GlyphSep) + " " + w.Name
}

// BodyRows pads the body to the reserved height. A body longer than the area is
// clipped by row, never mid-row: each row wraps through the width contract first.
func (w WizardStep) BodyRows(width int) []string {
	rows := make([]string, 0, WizardBodyRows)
	for _, b := range w.Body {
		if len(rows) >= WizardBodyRows {
			break
		}
		if strings.TrimSpace(b) == "" {
			rows = append(rows, "")
			continue
		}
		rows = append(rows, strings.Split(WrapBody(b, ContentWidth(width)), newline)...)
	}
	if len(rows) > WizardBodyRows {
		rows = rows[:WizardBodyRows]
	}
	for len(rows) < WizardBodyRows {
		rows = append(rows, "")
	}
	return rows
}

// Frame renders the step at width: header, rule, heading, body area, slot,
// footer. The body and slot areas are fixed height, so the frame has the same
// height for every step.
func (w WizardStep) Frame(t Tokens, g Glyphs, mo Motion, width int) []string {
	inner := max(ContentWidth(width), 1)
	mark := t.Style(RoleAccent).Render(g.Text(GlyphMuse))
	left := mark + " " + t.Style(RoleInk).Render("muse") + "   " + t.Style(RoleInkDim).Render("link: "+w.Link)
	right := t.Style(RoleInkDim).Render(w.StepHeader(g))
	out := []string{styledRow(left, right, inner)}
	out = append(out, t.Style(RoleInkFaint).Render(strings.Repeat(g.Text(GlyphSep), inner)))
	out = append(out, "  "+t.Emphasise(RoleInk, w.Title))
	for _, b := range w.BodyRows(inner - 2) {
		if b == "" {
			out = append(out, "")
			continue
		}
		out = append(out, "  "+t.Style(RoleInk).Render(b))
	}
	slot := make([]string, 0, WizardSlotRows)
	for _, s := range w.Slot {
		for _, ln := range strings.Split(WrapBody(s, max(inner-2, 1)), newline) {
			slot = append(slot, ln)
		}
	}
	if len(slot) > WizardSlotRows {
		slot = slot[:WizardSlotRows]
	}
	for len(slot) < WizardSlotRows {
		slot = append(slot, "")
	}
	for _, s := range slot {
		if s == "" {
			out = append(out, "")
			continue
		}
		out = append(out, "  "+t.Style(RoleInk).Render(s))
	}
	footer := strings.TrimSpace(w.Footer)
	if footer == "" {
		footer = "esc to go back " + g.Text(GlyphSep) + " ctrl+c to quit"
	}
	out = append(out, "  "+t.Style(RoleInkDim).Render(footer))
	return out
}
