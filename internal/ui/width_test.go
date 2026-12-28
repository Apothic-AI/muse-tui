package ui

// Tests for the width contract (width.go, design-system section 9): body text
// wraps instead of clipping, unbreakable tokens break rather than disappear,
// labels keep both ends, and no rendered line is ever wider than the terminal.

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/Apothic-AI/muse-tui/internal/chats"
)

// longReply is one 2,000-character paragraph with no author line breaks: the
// case two lanes reported as clipped.
func longReply() string {
	var b strings.Builder
	for b.Len() < 2000 {
		b.WriteString("the quick brown fox jumps over the lazy dog and keeps running ")
	}
	return b.String()[:2000]
}

// longToken is one 500-character unbreakable token: the URL/hash/base64 case.
func longToken() string {
	return "https://example.invalid/" + strings.Repeat("a1b2c3d4", 60) + "/file.txt"
}

// replyModel is a shell holding one long message.
func replyModel(t *testing.T, body string) Model {
	t.Helper()
	return replyModelTier(t, Tier256, body)
}

// replyModelTier is replyModel at the tier asked for, so a frame's model and the
// frame's tier are the same thing.
func replyModelTier(t *testing.T, tier Tier, body string) Model {
	t.Helper()
	m := fixtureTier(t, tier, "chat-1", []chats.Entry{
		{ID: "chat-1", Title: "Width", Created: at(1), Updated: at(2), Main: true},
	})
	m.messages = append(m.messages, userStyle.Render("you")+"  "+body)
	return m
}

// TestWrapBodyPreservesAuthorBreaksAndBlankLines: a paragraph is re-wrapped, a
// poem is not.
func TestWrapBodyPreservesAuthorBreaksAndBlankLines(t *testing.T) {
	in := "first line\n\nsecond paragraph that is definitely much longer than the width we ask for\nthird"
	got := WrapBody(in, 24)
	lines := strings.Split(got, "\n")
	if lines[0] != "first line" {
		t.Fatalf("first line = %q, want it untouched", lines[0])
	}
	if len(lines) < 2 || strings.TrimSpace(lines[1]) != "" {
		t.Fatalf("the blank line between paragraphs was not preserved:\n%s", got)
	}
	if !strings.HasSuffix(strings.TrimSpace(got), "third") {
		t.Fatalf("the final author line was merged or lost:\n%s", got)
	}
	for i, ln := range lines {
		if w := ansi.StringWidth(ln); w > 24 {
			t.Errorf("line %d is %d columns wide, want <= 24: %q", i, w, ln)
		}
	}
	// The words survive in order, which is what "re-wrap, don't drop" means.
	if !containsWordRun(strings.Fields(got), strings.Fields(in)) {
		t.Fatalf("wrapping lost words:\n%s", got)
	}
}

// TestWrapBodyHardBreaksLongTokens: a token longer than the width is broken at
// the edge, not clipped and not ellipsised.
func TestWrapBodyHardBreaksLongTokens(t *testing.T) {
	token := longToken()
	if w := ansi.StringWidth(token); w < 400 {
		t.Fatalf("fixture URL is only %d cells; it has to be longer than any pane", w)
	}
	got := WrapBody(token, 40)
	lines := strings.Split(got, "\n")
	if want := (ansi.StringWidth(token) + 39) / 40; len(lines) != want {
		t.Errorf("%d cells at 40 columns wrapped into %d lines, want %d", ansi.StringWidth(token), len(lines), want)
	}
	for i, ln := range lines {
		if w := ansi.StringWidth(ln); w > 40 {
			t.Errorf("line %d is %d cells wide: %q", i, w, ln)
		}
		if strings.ContainsRune(ln, '…') {
			t.Errorf("line %d was ellipsised; body text must hard-break instead: %q", i, ln)
		}
	}
	if joined := strings.Join(lines, ""); joined != token {
		t.Fatalf("hard-breaking lost %d characters", len(token)-len(joined))
	}
}

// TestTruncateLabelKeepsStartAndEnd: a label clips in the middle, so a narrow
// column still distinguishes two titles that start the same way.
func TestTruncateLabelKeepsStartAndEnd(t *testing.T) {
	label := "/a/very/long/path/to/some/deeply/nested/file.txt"
	got := TruncateLabel(label, 24)
	if w := ansi.StringWidth(got); w > 24 {
		t.Fatalf("%q is %d cells wide, want <= 24", got, w)
	}
	if !strings.Contains(got, "…") {
		t.Fatalf("%q has no ellipsis", got)
	}
	if strings.Trim(got, "…") == "" {
		t.Fatalf("%q is a bare ellipsis", got)
	}
	if !strings.HasPrefix(got, "/a/very") {
		t.Errorf("%q does not keep the start of the path", got)
	}
	if !strings.HasSuffix(got, "file.txt") {
		t.Errorf("%q does not keep the file name", got)
	}
	// The mono tier passes its own mark, so no unicode reaches a dumb terminal.
	mono := truncateLabel(label, 24, "...")
	if strings.ContainsRune(mono, '…') {
		t.Errorf("mono label used the unicode ellipsis: %q", mono)
	}
	if w := ansi.StringWidth(mono); w > 24 {
		t.Errorf("mono label is %d cells wide: %q", w, mono)
	}
	if !strings.HasPrefix(mono, "/a/very") || !strings.HasSuffix(mono, "file.txt") {
		t.Errorf("mono label lost an end: %q", mono)
	}
}

// TestLongChatTitleShowsBothEndsAtFortyColumns is the acceptance case: a 40-column
// terminal, a title too long for the chats column, both ends visible.
func TestLongChatTitleShowsBothEndsAtFortyColumns(t *testing.T) {
	title := "Debug the flaky streaming test that only fails on Tuesdays"
	m := fixture(t, "chat-1", []chats.Entry{
		{ID: "chat-1", Title: title, Created: at(1), Updated: at(2), Main: true},
	})
	m = sized(t, m, 40, 16)
	block := plain(m.View())
	var row string
	for _, ln := range strings.Split(block, "\n") {
		if strings.Contains(ln, "Debug") || strings.Contains(ln, "days") {
			row = ln
			break
		}
	}
	if row == "" {
		t.Fatalf("no chats row held the title:\n%s", block)
	}
	if !strings.Contains(row, "Debug") {
		t.Errorf("row does not show the start of the title: %q", row)
	}
	if !strings.Contains(row, "days") {
		t.Errorf("row does not show the end of the title: %q", row)
	}
	if !strings.Contains(row, m.ell()) {
		t.Errorf("row does not say it was clipped with the tier's own mark %q: %q", m.ell(), row)
	}
}

// TestAdvertisingWidth is the guard the design asks for: at every advertised
// size, no line of the frame is wider than the terminal.
func TestAdvertisingWidth(t *testing.T) {
	sizes := [][2]int{{60, 18}, {80, 24}, {100, 30}, {120, 40}, {200, 60}}
	for _, size := range sizes {
		w, h := size[0], size[1]
		m := replyModel(t, longReply()+" "+longToken())
		m.messages = append(m.messages, "   out: "+strings.Repeat("0123456789abcdef", 40))
		m = sized(t, m, w, h)
		for i, ln := range strings.Split(plain(m.View()), "\n") {
			if got := ansi.StringWidth(ln); got > w {
				t.Fatalf("%dx%d: line %d is %d cells wide: %q", w, h, i, got, ln)
			}
		}
	}
}

// TestLongReplyGolden pins the rendered transcript of a 2,000-character
// single-line reply at two sizes. The golden itself is a test: every line is
// measured before it is compared, so a golden that clips a sentence fails.
func TestLongReplyGolden(t *testing.T) {
	for _, tier := range allTiers {
		for _, size := range [][2]int{{80, 24}, {120, 40}} {
			m := sized(t, replyModelTier(t, tier, longReply()), size[0], size[1])
			content := plain(m.transcript(m.viewport.Width))
			lines := strings.Split(content, "\n")
			for i, ln := range lines {
				if got := ansi.StringWidth(ln); got > size[0] {
					t.Fatalf("%v %dx%d reply: line %d is %d cells wide", tier, size[0], size[1], i, got)
				}
			}
			if !containsWordRun(strings.Fields(content), strings.Fields(longReply())) {
				t.Fatalf("%v %dx%d reply: the message is not fully present after wrapping", tier, size[0], size[1])
			}
			// The frame is the stripped transcript, so the tier is the one the model
			// was built at; the width it claims is the size under test.
			draw := func(Tokens, Glyphs, Motion) []string { return splitView(content) }
			frame(t, tier, size[0], "reply-"+itoa(size[0])+"x"+itoa(size[1]), draw)
		}
	}
}

// TestLongTokenGolden pins the same for one 500-character unbreakable token.
func TestLongTokenGolden(t *testing.T) {
	for _, tier := range allTiers {
		for _, size := range [][2]int{{80, 24}, {120, 40}} {
			m := sized(t, replyModelTier(t, tier, longToken()), size[0], size[1])
			content := plain(m.transcript(m.viewport.Width))
			for i, ln := range strings.Split(content, "\n") {
				if got := ansi.StringWidth(ln); got > size[0] {
					t.Fatalf("%v %dx%d token: line %d is %d cells wide", tier, size[0], size[1], i, got)
				}
			}
			// No character of the token may be lost: joining the lines gets it back.
			joined := strings.ReplaceAll(content, "\n", "")
			if !strings.Contains(joined, longToken()) {
				t.Fatalf("%v %dx%d token: the URL is not recoverable by joining the lines", tier, size[0], size[1])
			}
			draw := func(Tokens, Glyphs, Motion) []string { return splitView(content) }
			frame(t, tier, size[0], "token-"+itoa(size[0])+"x"+itoa(size[1]), draw)
		}
	}
}

// TestResizeKeepsNewestMessageVisible: reflowing a 120-column frame down to 80
// must not lose the newest message at the bottom of the transcript.
func TestResizeKeepsNewestMessageVisible(t *testing.T) {
	const marker = "NEWEST-MESSAGE-MARKER"
	m := replyModel(t, longReply())
	m.messages = append(m.messages, userStyle.Render("you")+"  "+marker+" survives the resize")
	m = sized(t, m, 120, 40)
	if !strings.Contains(plain(m.View()), marker) {
		t.Fatal("the newest message was not visible before the resize")
	}
	m = sized(t, m, 80, 24)
	if !strings.Contains(plain(m.View()), marker) {
		t.Fatalf("the newest message went off-screen after reflow:\n%s", plain(m.View()))
	}
}

// itoa is strconv.Itoa without the import churn in every fixture name.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// TestWrapBodyHyphenAtBoundaryNeverOverflows is the wrap-level regression for
// swarm-2yq99: ansi.Wrap overflowed a line when an ASCII hyphen landed on the
// width boundary, and the frame clipped the dash off the row.
func TestWrapBodyHyphenAtBoundaryNeverOverflows(t *testing.T) {
	const body = "queued (1): Steering: if you replace the pad, make it gritty - a gritty pad is fine, clean pad is not. — sent when this turn ends"
	cases := []struct {
		in   string
		minW int
	}{
		{body, 24},
		{"\x1b[38;5;240m" + body + "\x1b[0m", 24},
		{"aaaa bbbb cccc - dddd", 8},
		{"aaaa bbbb cccc- dddd", 8},
		{"aaaa bbbb cccc -- dddd", 8},
	}
	for _, c := range cases {
		for w := c.minW; w <= 90; w++ {
			got := WrapBody(c.in, w)
			for i, ln := range strings.Split(got, "\n") {
				if lw := ansi.StringWidth(ln); lw > w {
					t.Fatalf("width %d: line %d is %d cells wide: %q", w, i, lw, ln)
				}
			}
			// A hyphen is a legal break, so a run like "--" may split across
			// lines; compare the non-space content to prove nothing was lost.
			gotNoSpace := strings.Join(strings.Fields(ansi.Strip(got)), "")
			wantNoSpace := strings.Join(strings.Fields(ansi.Strip(c.in)), "")
			if gotNoSpace != wantNoSpace {
				t.Fatalf("width %d: wrapping changed the text:\n got %q\nwant %q", w, gotNoSpace, wantNoSpace)
			}
			if c.in == body {
				// The queued notice has only space-separated words, so its word
				// sequence must survive intact as well.
				want := strings.Join(strings.Fields(body), " ")
				if gotWords := strings.Join(strings.Fields(ansi.Strip(got)), " "); gotWords != want {
					t.Fatalf("width %d: wrapping changed the words:\n got %q\nwant %q", w, gotWords, want)
				}
			}
		}
	}
}

// TestQueuedNoticeKeepsItsDashOnScreen is the frame-level regression for
// swarm-2yq99: at a 92-column terminal the conversation pane is 61 columns and
// the queued steering notice's dash sat on the boundary. The pane clipped it,
// so the sentence ran into the notice tail without its dash. The rendered
// frame must hold the whole sentence and stay inside the terminal.
func TestQueuedNoticeKeepsItsDashOnScreen(t *testing.T) {
	const msg = "Steering: if you replace the pad, make it gritty - a gritty pad is fine, clean pad is not."
	const notice = "queued (1): " + msg + " — sent when this turn ends"
	for _, tw := range []int{91, 92, 93, 100} {
		m := fixtureTier(t, Tier256, "chat-1", []chats.Entry{
			{ID: "chat-1", Title: "Fix the build", Created: at(1), Updated: at(2), Main: true},
		})
		m = sized(t, m, tw, 30)
		m.working = true
		m.queueMessage(msg)
		rows := strings.Split(plain(m.View()), "\n")
		var conv []string
		for i, row := range rows {
			if got := ansi.StringWidth(row); got > tw {
				t.Fatalf("%d columns: row %d is %d cells wide: %q", tw, i, got, row)
			}
			part := ansi.TruncateLeft(row, m.layout.Column+1, "")
			conv = append(conv, strings.Fields(part)...)
		}
		got := strings.Join(conv, " ")
		if !strings.Contains(got, notice) {
			t.Errorf("%d columns (conversation %d): the queued notice was clipped or lost its dash:\n%s",
				tw, m.layout.Conversation, got)
		}
	}
}
