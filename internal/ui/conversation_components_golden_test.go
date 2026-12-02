package ui

// The named conversation frames swarm-erj.52 asks for, recorded in mono and 256
// at 80 columns through the one recorder (swarm-erj.55).
//
// Every fixture is a value with no ambient state: a Bubble, a Chip, an Artifact,
// an Approval, a Question, or a Wait. That is the point of the component layer -
// the frame is renderable from data alone, so a golden pins the copy without
// standing up a model, a core or a clock.

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// tickedMotion is a motion value that has been running long enough to animate,
// so a streaming fixture draws the caret instead of the idle blank.
func tickedMotion(mo Motion) Motion {
	base := fixedNow()
	m := mo.With(SignalCaret, SignalClock, SignalPulse)
	m = m.Tick(base)
	m = m.Tick(base.Add(100 * time.Millisecond))
	m = m.Tick(base.Add(200 * time.Millisecond))
	return m
}

// conversationFixtures are the bead's seventeen named frames.
func conversationFixtures() []componentFixture {
	return []componentFixture{
		{"bubble_user", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Bubble{Who: "you", Body: "Can you check the build log for the failing package?"}.Lines(t, g, mo, w)
		}},
		{"bubble_assistant_streaming", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Bubble{Who: "Muse", Body: "Reading the log now", Streaming: true}.Lines(t, g, tickedMotion(mo), w)
		}},
		{"bubble_failed", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Bubble{
				Who:    "Muse",
				Failed: true,
				Body:   "Muse did not answer in 60 seconds - the link is registered but the VM is not responding - press r to try again - not verified",
			}.Lines(t, g, mo, w)
		}},
		{"chip_collapsed", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Chip{Verb: "system.run", Status: "ok", Duration: "0.4s"}.Lines(t, g, w)
		}},
		{"chip_expanded", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Chip{
				Verb: "system.run", Status: "ok", Duration: "0.4s",
				Args:     `{"command":"go test ./..."}`,
				Rows:     []string{"ok  github.com/Apothic-AI/muse-tui/internal/ui", "exit 0"},
				Expanded: true,
			}.Lines(t, g, w)
		}},
		{"artread", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Artifact{
				Verb: "read", Path: "/etc/hostname", Size: 6,
				Preview: []string{"vici"}, SHA: "9f2c8ab1d4e5f607", Chunks: 1,
				Duration: 12 * time.Millisecond,
			}.Lines(t, g, w)
		}},
		{"artwrite", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Artifact{
				Verb: "write", Path: "/home/vici/notes.md", Size: 1433,
				Bytes: 1433, SHA: "9f2c8ab1d4e5f607", Chunks: 1,
				Duration: 38 * time.Millisecond,
			}.Lines(t, g, w)
		}},
		{"artwrite_failed", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Artifact{
				Verb: "write", Path: "/etc/hostname", Failed: true,
				Why:  "/etc/hostname is not writable by this account",
				Kept: "the file was left as it was",
			}.Lines(t, g, w)
		}},
		{"approval_card", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Approval{
				Subject:  "file.write",
				Detail:   "/home/vici/notes.md",
				Question: "Replace /home/vici/notes.md (1.2 KiB -> 1.4 KiB)?",
				Options: []ApprovalOption{
					{Text: "Allow once", Kind: "allow_once"},
					{Text: "Reject", Kind: "reject_once"},
				},
				Footer:      "y yes - n no - esc cancel",
				Consequence: "nothing is written until you answer",
			}.Lines(t, g, mo, w)
		}},
		{"question_card", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Question{
				Subject: "question",
				Prompt:  "Which file should I update?",
				Hint:    "type your answer in the composer - esc dismisses",
			}.Lines(t, g, mo, w)
		}},
		{"status_idle", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Wait{Kind: WaitIdle}.Line(t, g, mo, w)}
		}},
		{"status_thinking", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Wait{Kind: WaitThinking, Elapsed: 4 * time.Second, Mock: true}.Line(t, g, mo, w)}
		}},
		{"status_tool", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Wait{Kind: WaitTool, Detail: "system.run", Elapsed: 3 * time.Second}.Line(t, g, mo, w)}
		}},
		{"status_needs_you", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Wait{
				Kind: WaitNeedsYou, Detail: "overwrite /home/vici/notes.md?",
				ActionOverride: "y or n",
			}.Line(t, g, mo, w)}
		}},
		{"status_failed", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Wait{
				Kind: WaitFailed, Detail: "Link is not registered",
				ActionOverride: "press r to retry",
			}.Line(t, g, mo, w)}
		}},
		{"status_restored", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Wait{
				Kind: WaitRestoring, Count: 3, Total: 12, Elapsed: 3 * time.Second,
			}.Line(t, g, mo, w)}
		}},
		{"status_mock", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Wait{Kind: WaitIdle, Mock: true}.Line(t, g, mo, w)}
		}},
	}
}

// TestConversationComponentGoldens records all seventeen at every tier. A frame
// that is not recorded at a tier is a tier nobody has looked at, and a component
// that turns out to need a per-tier frame says so in its name.
func TestConversationComponentGoldens(t *testing.T) {
	for _, tier := range allTiers {
		for _, f := range conversationFixtures() {
			f := f
			frame(t, tier, 80, f.name, func(t Tokens, g Glyphs, mo Motion) []string {
				return f.render(t, g, mo, 80)
			})
		}
	}
}

// TestStatusLineIsOneRowAtEverySize: the status line never wraps, at any size
// the design tests at, for every state it can be in.
func TestStatusLineIsOneRowAtEverySize(t *testing.T) {
	sizes := []int{60, 80, 100, 120, 200}
	for _, tier := range allTiers {
		tok, g, mo := NewTokens(tier, Dark), GlyphsFor(tier), NewMotion(tier, false)
		for _, f := range conversationFixtures() {
			if !strings.HasPrefix(f.name, "status_") {
				continue
			}
			// The fixture's own row, before any width is passed, is the row the
			// grammar produces; fit it at each size and hold it to one line.
			for _, w := range sizes {
				rows := f.render(tok, g, mo, w)
				if len(rows) != 1 {
					t.Fatalf("%s/%v at %d drew %d rows, want 1", f.name, tier, w, len(rows))
				}
				if strings.Contains(rows[0], "\n") {
					t.Fatalf("%s/%v at %d wrapped: %q", f.name, tier, w, rows[0])
				}
				if got := ansi.StringWidth(rows[0]); got > w {
					t.Fatalf("%s/%v at %d is %d cells: %q", f.name, tier, w, got, rows[0])
				}
			}
		}
	}
}

// TestExpandedCardIsBounded: five hundred rows render as at most ChipCardRows
// plus the count of what was left out, so a card cannot push the composer off
// the screen.
func TestExpandedCardIsBounded(t *testing.T) {
	rows := make([]string, 500)
	for i := range rows {
		rows[i] = "log line"
	}
	card := Chip{Verb: "system.run", Status: "ok", Rows: rows, Expanded: true}
	tok, g := NewTokens(TierMono, Dark), GlyphsFor(TierMono)
	lines := card.Lines(tok, g, 80)
	// header + at most ChipCardRows rows + the "more" row
	if len(lines) > ChipCardRows+2 {
		t.Fatalf("card drew %d rows, want at most %d", len(lines), ChipCardRows+2)
	}
	last := lines[len(lines)-1]
	if !strings.Contains(last, "300 more lines") {
		t.Fatalf("the card did not say what it left out: %q", last)
	}
	if strings.Contains(strings.Join(lines, "\n"), "map[") {
		t.Fatal("the card rendered payload material")
	}
}

// TestNoComponentShowsPayloadMatter is the bead's raw-JSON guard, over every
// fixture at both tiers.
func TestNoComponentShowsPayloadMatter(t *testing.T) {
	for _, tier := range []Tier{TierMono, Tier256} {
		tok, g, mo := NewTokens(tier, Dark), GlyphsFor(tier), NewMotion(tier, false)
		for _, f := range conversationFixtures() {
			for _, row := range f.render(tok, g, mo, 80) {
				if strings.Contains(row, "map[") {
					t.Fatalf("%s/%v renders a map dump: %q", f.name, tier, row)
				}
				if strings.HasPrefix(strings.TrimSpace(row), "{") {
					t.Fatalf("%s/%v renders a bare brace row: %q", f.name, tier, row)
				}
			}
		}
	}
}
