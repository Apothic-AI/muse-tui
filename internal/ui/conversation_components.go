package ui

// The conversation components (design-system 8.1 - 8.6).
//
// A bubble, a tool chip and its card, an artifact card, an approval card and a
// question card. Each is a value that renders itself from (Tokens, Glyphs,
// Motion, width): no component here carries a colour literal, a glyph literal,
// or its own clipping arithmetic, so the mono tier and the width contract stay
// decisions the shared layers already made.
//
// Two rules are load-bearing.
//
//  1. Nothing is unbounded. A tool card stops at ChipCardRows and says how much
//     it did not show; an artifact preview stops at ArtifactPreviewRows. A card
//     that grew without a cap would push the composer off the screen while
//     calling itself a summary (design-system 8.2).
//  2. No component owns the keyboard. These render; the model decides which key
//     answers a card, and ctrl+c is handled before any card sees a key. That
//     ordering is the defect swarm-erj.64 fixed, and nothing here can undo it
//     because nothing here can observe a key.

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	// BubbleGutter is the role column: "Muse  ", "you   ". The gutter widens
	// for a failure, whose word is longer than the column, because the state
	// word is the fact and the alignment is decoration.
	BubbleGutter = 6
	// ChipCardRows is how many rows an expanded tool card may draw before it
	// says how many it did not draw (design-system 8.2).
	ChipCardRows = 200
	// ArtifactPreviewRows is the read preview's cap (design-system 8.3).
	ArtifactPreviewRows = 12
)

// sep is the tier's separator with the spaces around it, the same one every
// other component uses, so a mono frame reads "-" everywhere.
func sep(t Tokens, g Glyphs) string {
	return " " + t.Style(RoleInkDim).Render(g.Text(GlyphSep)) + " "
}

// -- 8.1 message bubble -----------------------------------------------------

// Bubble is one turn of the conversation, or a note that belongs to neither
// speaker.
type Bubble struct {
	// Who is the author: "Muse" or "you". Empty draws an unattributed note,
	// which is what a system line is.
	Who  string
	Body string
	// Meta is the dim row under the body: a time, a duration, a tag. Empty for
	// none.
	Meta string
	// Streaming keeps a caret at the end of the body while chunks still arrive.
	// The caller clears it when stopReason arrives, so "done" is visible.
	Streaming bool
	// Failed draws the failure word in the gutter and the body in the error
	// role: a failed turn is never styled like a reply.
	Failed bool
}

// gutter is the plain role word and the column width it needs.
func (b Bubble) gutter(g Glyphs) (string, int) {
	word := b.Who
	role := RoleAccent
	if strings.EqualFold(b.Who, "you") {
		role = RoleInkDim
	}
	if b.Failed {
		word, role = g.Text(GlyphFailed)+" failed", RoleError
	}
	_ = role
	if word == "" {
		return "", BubbleGutter
	}
	return word, max(BubbleGutter, len([]rune(word))+1)
}

// Lines renders the bubble at width: role gutter, wrapped body, optional meta.
func (b Bubble) Lines(t Tokens, g Glyphs, mo Motion, width int) []string {
	word, gutter := b.gutter(g)
	bodyRole := RoleInk
	if b.Failed {
		bodyRole = RoleError
	}
	// The body wraps first and is styled per row afterwards, so a wrap can never
	// land inside an escape sequence.
	body := WrapBody(b.Body, max(width-gutter, 1))
	rows := strings.Split(body, "\n")
	out := make([]string, 0, len(rows)+1)
	for i, row := range rows {
		lead := strings.Repeat(" ", gutter)
		if i == 0 && word != "" {
			lead = t.Style(RoleAccent).Render(word) + strings.Repeat(" ", gutter-len([]rune(word)))
			if b.Failed || strings.EqualFold(b.Who, "you") {
				role := RoleInkDim
				if b.Failed {
					role = RoleError
				}
				lead = t.Style(role).Render(word) + strings.Repeat(" ", gutter-len([]rune(word)))
			}
		}
		if strings.TrimSpace(row) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, lead+t.Style(bodyRole).Render(row))
	}
	if b.Streaming {
		out[len(out)-1] += mo.Caret(g)
	}
	if b.Meta != "" {
		out = append(out, strings.Repeat(" ", gutter)+
			t.Style(RoleInkDim).Render(g.Text(GlyphSep)+" "+b.Meta))
	}
	return out
}

// -- 8.2 tool chip ----------------------------------------------------------

// Chip is one tool call. Collapsed it is a single scannable row; expanded it is
// a card with the arguments and the output, bounded.
type Chip struct {
	Verb   string // "system.run", the call's title
	Kind   string // "read", "edit": what sort of call it is
	Status string // "ok", "running", "failed"
	Where  string // the path or location the call points at
	// Duration is the elapsed time, when the caller has one. It is the last
	// segment so a chip reads verb, sort, status, place, time.
	Duration string
	// Args is the call's own arguments, shown on the card's first row.
	Args string
	// Rows is the output. It is truncated to ChipCardRows with a count of what
	// was left out.
	Rows []string
	// Note is the sentence a failed call carries on its card.
	Note     string
	Expanded bool
}

// Collapsed is the one-line form: the mark, the verb, the status, the detail.
func (c Chip) Collapsed(t Tokens, g Glyphs) string {
	role := RoleInkDim
	if c.Status == "failed" {
		role = RoleError
	}
	parts := make([]string, 0, 5)
	for _, p := range []string{c.Verb, c.Kind, c.Status, c.Where, c.Duration} {
		if strings.TrimSpace(p) != "" {
			parts = append(parts, p)
		}
	}
	line := t.Style(role).Render(g.Text(GlyphMenu) + " " + strings.Join(parts, sep(t, g)))
	if c.Verb == "" && len(parts) == 0 {
		line = t.Style(role).Render(g.Text(GlyphMenu) + " tool call")
	}
	return line
}

// Lines renders the chip, expanded or not.
func (c Chip) Lines(t Tokens, g Glyphs, width int) []string {
	out := []string{c.Collapsed(t, g)}
	if !c.Expanded {
		return out
	}
	rows := make([]string, 0, len(c.Rows)+2)
	if strings.TrimSpace(c.Args) != "" {
		rows = append(rows, "args: "+c.Args)
	}
	rows = append(rows, c.Rows...)
	if strings.TrimSpace(c.Note) != "" {
		rows = append(rows, c.Note)
	}
	// The card is bounded, and it says how much it did not show: a silent cut
	// would read as "that was all of it".
	if len(rows) > ChipCardRows {
		more := len(rows) - ChipCardRows
		rows = append(rows[:ChipCardRows:ChipCardRows],
			fmt.Sprintf("%s %d more lines", g.Text(GlyphEllipsis), more))
	}
	for _, r := range rows {
		out = append(out, "  "+t.Style(RoleInkDim).Render(clipRow(r, max(width-2, 1), g)))
	}
	return out
}

// clipRow keeps one row inside width without wrapping it: tool output is already
// broken into rows by the tool, and re-wrapping a log line invents a shape it
// did not have.
func clipRow(s string, width int, g Glyphs) string {
	if width <= 0 || ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, g.Text(GlyphEllipsis))
}

// -- 8.3 artifact card ------------------------------------------------------

// Artifact is a file the agent read or wrote.
type Artifact struct {
	Verb string // "read" or "write"
	Path string
	// Size is the file's size in bytes; zero means the reply did not carry one.
	Size    int64
	Preview []string
	// PreviewMore is how many preview lines were left out.
	PreviewMore int
	Bytes       int
	SHA         string
	Chunks      int
	Duration    time.Duration
	Failed      bool
	// Detail is the one dim row under the header: who wrote it, how many lines
	// changed. Empty for none.
	Detail string
	// Why is the failure sentence, in the design's words.
	Why string
	// Kept says what was not changed. A failed card without it is incomplete.
	Kept string
}

// header is the box's top row: verb, path, size.
func (a Artifact) header(t Tokens, g Glyphs, width int) string {
	verb := padLabel(a.Verb, 6)
	// The header carries the file's size; the summary carries what the write
	// moved. They are different numbers, and printing one as the other would
	// claim a size the reply did not report.
	size := ""
	if a.Size > 0 {
		size = humanBytes(int(a.Size))
	}
	role := RoleInk
	if a.Failed {
		role = RoleError
	}
	pathRoom := max(width-6-1-ansi.StringWidth(size)-1, 8)
	// The mark is the tier's, not the package default: a mono frame may not carry
	// U+2026 (swarm-mueb), and a long path is exactly when this clips.
	path := truncateLabel(a.Path, pathRoom, g.Text(GlyphEllipsis))
	left := " " + t.Style(role).Render(verb) + t.Style(RoleInk).Render(path)
	if size == "" {
		return left
	}
	return styledRow(left, t.Style(RoleInkDim).Render(size), width)
}

// Lines renders the card at width.
func (a Artifact) Lines(t Tokens, g Glyphs, width int) []string {
	out := []string{a.header(t, g, width)}
	if a.Failed {
		out = append(out, "  "+t.Style(RoleError).Render(clipRow(a.Why, max(width-2, 1), g)))
		if a.Detail != "" {
			out = append(out, "  "+t.Style(RoleInkDim).Render(a.Detail))
		}
		if a.Kept != "" {
			out = append(out, "  "+t.Style(RoleInkDim).Render(a.Kept))
		}
		return out
	}
	if a.Detail != "" {
		out = append(out, "  "+t.Style(RoleInkDim).Render(clipRow(a.Detail, max(width-2, 1), g)))
	}
	for i, row := range a.Preview {
		if i >= ArtifactPreviewRows {
			more := len(a.Preview) - ArtifactPreviewRows + a.PreviewMore
			out = append(out, "  "+t.Style(RoleInkDim).Render(
				fmt.Sprintf("%s %d more lines", g.Text(GlyphEllipsis), more)))
			break
		}
		out = append(out, "  "+t.Style(RoleInk).Render(clipRow(row, max(width-2, 1), g)))
	}
	summary := make([]string, 0, 3)
	if a.Verb == "write" {
		if a.Bytes > 0 {
			summary = append(summary, humanBytes(a.Bytes))
		}
		if a.SHA != "" {
			summary = append(summary, "sha256 "+shortSHA(a.SHA))
		}
	}
	if a.Chunks > 0 {
		summary = append(summary, fmt.Sprintf("%d %s", a.Chunks, plural(a.Chunks, "chunk")))
	}
	if a.Duration > 0 {
		summary = append(summary, ShortDuration(a.Duration))
	}
	if len(summary) > 0 {
		out = append(out, "  "+t.Style(RoleInkDim).Render(strings.Join(summary, sep(t, g))))
	}
	return out
}

// shortSHA is the first eight hex digits of a digest: the part a person can
// compare, without a wall of hex.
func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// -- 8.4 approval card ------------------------------------------------------

// ApprovalOption is one answer the person can give.
type ApprovalOption struct {
	Text string // "yes, replace the file"
	Kind string // "allow_once", "reject_once"; empty when the card has no kinds
}

// Approval is a decision the agent is waiting on. It renders the same frame as
// the question card: a needs-you row, the question, the answers, the
// consequence. It does not read keys.
type Approval struct {
	Subject     string // "file.write"
	Detail      string // the path, or what the call would run
	Question    string // "Replace /home/vici/notes.md (1.2 KiB -> 1.4 KiB)?"
	Options     []ApprovalOption
	Cursor      int
	Consequence string // "nothing is written until you answer"
	// Footer is the countdown and key line, composed by the caller because only
	// it knows the deadline.
	Footer string
}

// Lines renders the card at width.
func (a Approval) Lines(t Tokens, g Glyphs, mo Motion, width int) []string {
	out := []string{"", needsYouRow(t, g, mo, a.Subject, width)}
	if a.Detail != "" {
		out = append(out, "  "+t.Style(RoleInkDim).Render(clipRow(a.Detail, max(width-2, 1), g)))
	}
	if a.Question != "" {
		out = append(out, "  "+t.Style(RoleInk).Render(WrapBody(a.Question, max(width-2, 1))))
	}
	for i, o := range a.Options {
		marker := "  "
		role := RoleInkDim
		if i == a.Cursor {
			marker, role = "> ", RoleAccent
		}
		line := fmt.Sprintf("%s%d) %s", marker, i+1, o.Text)
		if o.Kind != "" {
			line += " (" + o.Kind + ")"
		}
		out = append(out, "  "+t.Style(role).Render(line))
	}
	// The footer wraps rather than clipping: it carries the keys, and keys are
	// always discoverable (design-system 13). A cut "esc stops" would remove the
	// only way out of the card.
	if a.Footer != "" {
		for _, row := range strings.Split(WrapBody(a.Footer, max(width-2, 1)), "\n") {
			out = append(out, "  "+t.Style(RoleInkDim).Render(row))
		}
	}
	if a.Consequence != "" {
		out = append(out, "  "+t.Style(RoleInkDim).Render(WrapBody(a.Consequence, max(width-2, 1))))
	}
	return out
}

// needsYouRow is the card's first row, drawn through the wait grammar so the
// card and the status line cannot describe the same moment differently.
func needsYouRow(t Tokens, g Glyphs, mo Motion, subject string, width int) string {
	// The head alone: the card's own footer names the keys, so the grammar's
	// action segment would only repeat it.
	return Wait{Kind: WaitNeedsYou, Detail: subject}.Head(t, g, mo, width)
}

// -- 8.5 question card ------------------------------------------------------

// Question is a card the agent needs an answer to. Same frame as the approval
// card, with a free-text answer typed in the composer.
type Question struct {
	Subject string // "question"
	Prompt  string
	// Hint is the keys line: what to type and what dismisses.
	Hint string
}

// Lines renders the card at width.
func (q Question) Lines(t Tokens, g Glyphs, mo Motion, width int) []string {
	out := []string{"", needsYouRow(t, g, mo, q.Subject, width)}
	if q.Prompt != "" {
		out = append(out, "  "+t.Style(RoleInk).Render(WrapBody(q.Prompt, max(width-2, 1))))
	}
	if q.Hint != "" {
		for _, row := range strings.Split(WrapBody(q.Hint, max(width-2, 1)), "\n") {
			out = append(out, "  "+t.Style(RoleInkDim).Render(row))
		}
	}
	return out
}
