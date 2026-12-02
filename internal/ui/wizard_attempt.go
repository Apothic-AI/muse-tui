package ui

// The attempt itself, drawn (swarm-9x62).
//
// S6's outcome frame used to talk about the attempt without showing it, which made
// two shipped sentences false at the moment they appeared: still-waiting's kept line
// said the attempt was "still here" while the frame drew none of it, and dropped
// counted characters it did not show. A count naming text the screen does not draw
// is a number the reader cannot act on.
//
// So the attempt is part of the frame: the message that was sent, and whatever
// arrived. Where width forces a choice the reply outranks the app talking about
// itself, because the fixed body is commentary and the reply is the evidence.

import (
	"strings"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// AttemptRows is the attempt as rows: the hello, then the reply that arrived.
//
// rows is how many rows the caller can afford; the reply is drawn first and the
// hello last, so a narrow frame loses the commentary before it loses the evidence.
// Both are capped so a long stream cannot push the sentence off the screen.
func AttemptRows(t Tokens, width int, hello, arrived string, rows int) []string {
	if rows <= 0 {
		return nil
	}
	inner := max(ContentWidth(width)-2, 1)
	var out []string
	appendWrapped := func(label, text string, limit int) int {
		text = strings.TrimSpace(text)
		if text == "" || len(out) >= rows || limit <= 0 {
			return 0
		}
		wrapped := strings.Split(WrapBody(text, inner), "\n")
		added := 0
		for i, row := range wrapped {
			if len(out) >= rows || added >= limit {
				break
			}
			prefix := label
			if i > 0 {
				prefix = strings.Repeat(" ", len(label))
			}
			out = append(out, t.Style(RoleInkDim).Render(prefix)+t.Style(RoleInk).Render(row))
			added++
		}
		return added
	}
	// The reply first, and at most half the rows: it is what the person asked for.
	replyRows := (rows + 1) / 2
	appendWrapped("muse  ", arrived, replyRows)
	appendWrapped("sent  ", hello, rows-len(out))
	return out
}

// attemptHello is the message S6 sends. It is the route package's constant so the
// frame cannot describe a different message than the one on the wire.
func attemptHello() string { return wizard.HelloMessage }
