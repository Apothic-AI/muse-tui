package ui

// Notice and Empty: the two ways a region tells the person something without
// being a wait. Design-system 8.8 and 8.9.
//
// A notice is never a bare error string. The failure class has a fixed anatomy
// and Validate refuses the rest, so the only way to put a failure on the screen
// is to say what failed, what to do, and what was not changed.

import (
	"errors"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// NoticeClass is the three notice classes, in the design system's order.
type NoticeClass int

// NoticeInfo is a dim sentence that states a fact.
const NoticeInfo NoticeClass = 0

// NoticeAttention is a warning plus the action that resolves it.
const NoticeAttention NoticeClass = 1

// NoticeFailure is a failure with the full anatomy.
const NoticeFailure NoticeClass = 2

// Notice is one notice line.
type Notice struct {
	Class NoticeClass
	What  string
	Why   string
	Do    string
	Kept  string
}

// The refusal sentences are values so a test can name the reason it expects
// rather than matching a string it re-types.
var (
	errNoticeEmpty = errors.New("notice: no sentence saying what happened")
	errNoticeBare  = errors.New("notice: a bare error string is not a notice")
	errNoticeDo    = errors.New("notice: failure names no next action")
	errNoticeKept  = errors.New("notice: failure does not say what was not changed")
)

// Validate enforces the failure anatomy. A failure that does not say what to do
// next leaves the reader stuck; a failure that does not say what was not changed
// leaves them afraid. Either omission is an error, not a rendered line.
func (n Notice) Validate() error {
	what := strings.TrimSpace(n.What)
	if what == "" {
		return errNoticeEmpty
	}
	if strings.ContainsRune(what, 10) {
		return errors.New("notice: what happened must be one sentence, not a block")
	}
	low := strings.ToLower(what)
	for _, bad := range []string{"error", "failed:", "panic", "traceback"} {
		if strings.HasPrefix(low, bad) {
			return errNoticeBare
		}
	}
	if n.Class != NoticeFailure {
		return nil
	}
	if strings.TrimSpace(n.Do) == "" {
		return errNoticeDo
	}
	if strings.TrimSpace(n.Kept) == "" {
		return errNoticeKept
	}
	return nil
}

// Line renders the notice at width and returns an error when the copy is not fit
// to show. It returns (string, error) rather than a styled token so a caller
// cannot accidentally bypass Validate: there is no branch that draws bad copy.
func (n Notice) Line(t Tokens, g Glyphs, width int) (string, error) {
	if err := n.Validate(); err != nil {
		return "", err
	}
	sep := " " + t.Style(RoleInkDim).Render(g.Text(GlyphSep)) + " "
	mark := g.Text(GlyphAttention) + " "
	role := RoleWarn
	if n.Class == NoticeFailure {
		mark = g.Text(GlyphFailed) + " "
		role = RoleError
	}
	line := t.EmphasisStyle(role).Render(mark + strings.TrimSpace(n.What))
	if why := strings.TrimSpace(n.Why); why != "" {
		line += sep + t.Style(RoleInkDim).Render(why)
	}
	if do := strings.TrimSpace(n.Do); do != "" {
		line += sep + t.Style(RoleInk).Render(do)
	}
	if kept := strings.TrimSpace(n.Kept); kept != "" {
		line += sep + t.Style(RoleInkDim).Render(kept)
	}
	if width > 0 && ansi.StringWidth(line) > width {
		return WrapBody(line, ContentWidth(width)), nil
	}
	return line, nil
}

// Empty is an empty region's teaching state: at most three lines that say what
// this is, the one thing to do, and the key that does it. Never a blank pane
// inside a frame (design-system 8.9).
type Empty struct {
	What string // what this region is
	Do   string // the one thing to do, naming the key
}

// Lines renders the empty state at width, capped at three rows.
func (e Empty) Lines(t Tokens, g Glyphs, width int) []string {
	what := strings.TrimSpace(e.What)
	do := strings.TrimSpace(e.Do)
	if what == "" && do == "" {
		return nil
	}
	out := make([]string, 0, 3)
	if what != "" {
		out = append(out, t.Style(RoleInk).Render(what))
	}
	for _, ln := range strings.Split(WrapBody(do, ContentWidth(width)), "\n") {
		if len(out) == 3 {
			break
		}
		if strings.TrimSpace(ln) != "" {
			out = append(out, t.Style(RoleInkDim).Render(ln))
		}
	}
	return out
}
