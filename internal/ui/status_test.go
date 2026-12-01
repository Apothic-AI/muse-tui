package ui

// Tests for the wait line: the ten states a person can be in, rendered at both
// tiers, plus the properties the design makes promises about — an action always
// present, elapsed after two seconds, one row at any width, the mock tag never
// dropped, and slow/cancelled/failed told apart by words rather than colour.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ta "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// waitFixtures is the whole vocabulary in one table, in the order a turn moves
// through it. Every fixture is a mock fixture, because that is the only transport
// this lane can produce, and the mock tag is part of what is being tested.
func waitFixtures() []struct {
	name string
	w    Wait
} {
	tool := func(name string, d time.Duration) Wait {
		return Wait{Kind: WaitTool, Detail: name, Elapsed: d, Mock: true}
	}
	return []struct {
		name string
		w    Wait
	}{
		{"idle", Wait{Kind: WaitIdle, Mock: true}},
		{"thinking", Wait{Kind: WaitThinking, Elapsed: 4 * time.Second, Mock: true}},
		{"streaming", Wait{Kind: WaitStreaming, Count: 128, Unit: "chars", Elapsed: 9 * time.Second, Mock: true}},
		{"tool", tool("read_file", 12*time.Second)},
		{"tool-slow", tool("system.run", 35*time.Second)},
		{"tool-stuck", tool("system.run", 2*time.Minute+5*time.Second)},
		{"stopping", Wait{Kind: WaitStopping, Elapsed: 400 * time.Millisecond, Mock: true}},
		{"cancelled", Wait{Kind: WaitCancelled, Detail: "stopReason: cancelled", Elapsed: 400 * time.Millisecond, Mock: true}},
		{"restore", Wait{Kind: WaitRestoring, Count: 3, Total: 12, Elapsed: 3 * time.Second, Mock: true}},
		{"reconnect", Wait{Kind: WaitReconnecting, Attempt: 2, Total: 5, Backoff: time.Second, Mock: true}},
		{"needs-you", Wait{Kind: WaitNeedsYou, Detail: "approval: read_file", HaveRemaining: true, Remaining: 45 * time.Second, ActionOverride: "y or n", Mock: true}},
		{"voice", Wait{Kind: WaitVoice, Count: 412, Unit: "KiB", Mock: true}},
		{"failed", Wait{Kind: WaitFailed, Detail: "core exited", Mock: true}},
	}
}

// waitLine renders a fixture the way the shell does, at one tier.
func waitLine(w Wait, tier Tier, width int) string {
	return w.Line(NewTokens(tier, Dark), GlyphsFor(tier), NewMotion(tier, false), width)
}

// TestWaitGolden renders every fixture at mono and 256 and compares it to a
// checked-in golden. The goldens are the reviewable record of the copy: if a
// sentence changes, the diff says which state changed and how.
func TestWaitGolden(t *testing.T) {
	for _, tier := range []Tier{TierMono, Tier256} {
		var b strings.Builder
		for _, f := range waitFixtures() {
			b.WriteString(waitLine(f.w, tier, 80))
			b.WriteString("\n")
		}
		got := b.String()
		path := filepath.Join("testdata", "wait", tier.String()+".golden")
		if os.Getenv("UPDATE_GOLDEN") != "" {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s (run with UPDATE_GOLDEN=1 to create it): %v", path, err)
		}
		if got != string(want) {
			t.Errorf("%s wait lines do not match the golden:\n--- got ---\n%s\n--- want ---\n%s", tier, got, want)
		}
		if tier != TierMono {
			continue
		}
		// The mono golden is also a property: plain text a dumb terminal can draw.
		if strings.ContainsRune(got, 0x1b) {
			t.Error("mono wait lines contain escape sequences")
		}
		for _, r := range got {
			if r > 0x7f && r != '\n' {
				t.Errorf("mono wait lines contain a non-ASCII character %q", r)
			}
		}
	}
}

// TestEveryActiveWaitCarriesAnAction is the design's own promise: a wait that is
// running always tells you what you can do, or says there is nothing to do.
func TestEveryActiveWaitCarriesAnAction(t *testing.T) {
	for _, f := range waitFixtures() {
		if !f.w.Active() {
			continue
		}
		if strings.TrimSpace(f.w.Action()) == "" {
			t.Errorf("%s: an active wait has no action segment", f.name)
		}
	}
}

// TestElapsedAppearsAfterTwoSeconds pins the one threshold that decides whether a
// wait shows a time at all.
func TestElapsedAppearsAfterTwoSeconds(t *testing.T) {
	before := Wait{Kind: WaitThinking, Elapsed: ElapsedShownAfter - time.Millisecond}
	after := Wait{Kind: WaitThinking, Elapsed: ElapsedShownAfter}
	if got := before.progress(); got != "" {
		t.Fatalf("a 1.9s wait already shows %q", got)
	}
	if got := after.progress(); got != "2s" {
		t.Fatalf("a 2s wait shows %q, want 2s", got)
	}
}

// TestSlowCopyAtDocumentedThresholds pins the three slow sentences to the
// thresholds the design names, using the Wait's own elapsed (injected by the
// caller), so there is no clock to sleep on.
func TestSlowCopyAtDocumentedThresholds(t *testing.T) {
	cases := []struct {
		name  string
		w     Wait
		under string
		over  string
		point time.Duration
	}{
		{"tool", Wait{Kind: WaitTool, Detail: "read_file"}, "", "this one takes a while", SlowToolA},
		{"tool-stuck", Wait{Kind: WaitTool, Detail: "system.run"}, "this one takes a while", "it may be waiting for input", SlowToolB},
		{"thinking", Wait{Kind: WaitThinking}, "", "long questions take longer", SlowThinking},
		{"restore", Wait{Kind: WaitRestoring, Count: 1, Total: 4}, "", "large chat: you can keep typing", SlowRestore},
	}
	for _, c := range cases {
		under := c.w
		under.Elapsed = c.point - time.Millisecond
		if got := under.Slow(); got != c.under {
			t.Errorf("%s at %v: slow copy = %q, want %q", c.name, under.Elapsed, got, c.under)
		}
		over := c.w
		over.Elapsed = c.point
		if got := over.Slow(); got != c.over {
			t.Errorf("%s at %v: slow copy = %q, want %q", c.name, over.Elapsed, got, c.over)
		}
	}
}

// TestTroubleStatesAreDistinguishableByText is the mono bar: cancelled, failed
// and slow must be told apart by their words, not by colour or a log. It checks
// every pair, so a future reword that makes two of them identical fails here.
func TestTroubleStatesAreDistinguishableByText(t *testing.T) {
	slow := Wait{Kind: WaitTool, Detail: "system.run", Elapsed: SlowToolB}
	cancelled := Wait{Kind: WaitCancelled, Detail: "stopReason: cancelled"}
	failed := Wait{Kind: WaitFailed, Detail: "core exited"}
	lines := map[string]string{
		"slow":      waitLine(slow, TierMono, 80),
		"cancelled": waitLine(cancelled, TierMono, 80),
		"failed":    waitLine(failed, TierMono, 80),
	}
	names := []string{"slow", "cancelled", "failed"}
	for i, a := range names {
		for _, b := range names[i+1:] {
			if lines[a] == lines[b] {
				t.Errorf("%s and %s render identically: %q", a, b, lines[a])
			}
			// Sharing the whole line is not enough: the words have to differ, so
			// strip the shared marker and separators first.
			if simplify(lines[a]) == simplify(lines[b]) {
				t.Errorf("%s and %s differ only in punctuation: %q vs %q", a, b, lines[a], lines[b])
			}
		}
	}
	if !strings.Contains(lines["cancelled"], "cancel") {
		t.Error("the cancelled line does not say cancelled")
	}
	if !strings.Contains(lines["failed"], "fail") {
		t.Error("the failed line does not say failed")
	}
	if !strings.Contains(lines["slow"], "waiting for input") {
		t.Error("the stuck line does not say the tool may be waiting for input")
	}
}

// TestDeterminateNeverFakesProgress: a wait that does not know a total shows no
// fraction, and nothing shows a percentage it was not given.
func TestDeterminateNeverFakesProgress(t *testing.T) {
	for _, f := range waitFixtures() {
		if f.w.Kind == WaitRestoring && f.w.Total > 0 {
			continue
		}
		if p := f.w.progress(); strings.Contains(p, "%") || strings.Contains(p, "/") {
			t.Errorf("%s invents progress: %q", f.name, p)
		}
	}
	if got := (Wait{Kind: WaitRestoring, Count: 3, Total: 12}).progress(); got != "3/12" {
		t.Errorf("restore progress = %q, want 3/12", got)
	}
	if got := (Wait{Kind: WaitRestoring}).progress(); got != "" {
		t.Errorf("a restore with no total shows %q", got)
	}
}

// TestStatusLineIsOneRowAtEveryWidth: the shell keeps two header rows, so the
// status line must fit whatever width it is given, keep saying what is
// happening, and never drop the mock tag.
func TestStatusLineIsOneRowAtEveryWidth(t *testing.T) {
	for _, f := range waitFixtures() {
		// 24 is the shell's own floor: below it the rail is the whole window and
		// no status line is drawn, so a narrower line has nothing to fit into.
		for _, width := range []int{80, 60, 40, 30, 24} {
			got := waitLine(f.w, TierMono, width)
			if strings.Contains(got, "\n") {
				t.Errorf("%s at %d: wrapped", f.name, width)
			}
			if w := ansiWidth(got); w > width {
				t.Errorf("%s at %d: %d cells wide", f.name, width, w)
			}
			if !strings.Contains(got, "mock") {
				t.Errorf("%s at %d: dropped the mock tag: %q", f.name, width, got)
			}
		}
	}
}

// TestEveryWaitSaysSomethingAtMono: at the narrow, no-colour tier a waiting
// state still says what is happening and that time is passing, which is the bar
// the design sets for mono.
func TestEveryWaitSaysSomethingAtMono(t *testing.T) {
	for _, f := range waitFixtures() {
		got := waitLine(f.w, TierMono, 80)
		if got == "" {
			t.Errorf("%s renders nothing at mono", f.name)
		}
		if !f.w.Active() {
			continue
		}
		// An active wait has to carry either a time or a count, so the line
		// visibly changes while the person waits.
		if f.w.progress() == "" && f.w.Count == 0 {
			t.Errorf("%s is active but says nothing about time or progress", f.name)
		}
	}
}

// TestWaitLineChangesWhileWaiting: two renders of the same active wait, a second
// apart on the injected clock, are never byte-identical. That is what "not
// frozen" means, and at mono it has to hold without colour.
func TestWaitLineChangesWhileWaiting(t *testing.T) {
	for _, f := range waitFixtures() {
		if !f.w.Active() {
			continue
		}
		later := f.w
		later.Elapsed += time.Second
		later.Count += 7
		later.Attempt++
		later.Remaining -= time.Second
		if waitLine(f.w, TierMono, 80) == waitLine(later, TierMono, 80) {
			t.Errorf("%s does not change while waiting", f.name)
		}
	}
}

// TestNeedsYouIsStatic: an approval's line does not animate. Only the countdown
// moves, and it moves because the deadline does, not because a ticker ran.
func TestNeedsYouIsStatic(t *testing.T) {
	w := Wait{Kind: WaitNeedsYou, Detail: "approval: read_file", HaveRemaining: true, Remaining: 45 * time.Second}
	mo := NewMotion(TierMono, false)
	tok, g := NewTokens(TierMono, Dark), GlyphsFor(TierMono)
	first := w.Line(tok, g, mo, 80)
	// Advance the engine hard: five seconds of ticks.
	at := fixedNow()
	for i := 0; i < 50; i++ {
		mo = mo.Tick(at.Add(time.Duration(i) * TickInterval))
	}
	if got := w.Line(tok, g, mo, 80); got != first {
		t.Errorf("the approval line moved without its deadline moving: %q -> %q", first, got)
	}
}

// TestMockTagIsAppendedInMock is the honest-line rule: every wait fixture in mock
// says so, so no screenshot of this build can be mistaken for a live run.
func TestMockTagIsAppendedInMock(t *testing.T) {
	for _, f := range waitFixtures() {
		if got := waitLine(f.w, TierMono, 80); !strings.Contains(got, "mock link") {
			t.Errorf("%s: no mock tag: %q", f.name, got)
		}
		live := f.w
		live.Mock = false
		if got := waitLine(live, TierMono, 80); strings.Contains(got, "mock") {
			t.Errorf("%s: mock tag leaked into a non-mock line: %q", f.name, got)
		}
	}
}

// TestWaitSeparatorComesFromTheGlyphTable: mono must not inherit the "·" the
// unicode tier draws.
func TestWaitSeparatorComesFromTheGlyphTable(t *testing.T) {
	w := Wait{Kind: WaitThinking, Elapsed: 4 * time.Second}
	mono := waitLine(w, TierMono, 80)
	if strings.ContainsRune(mono, '·') {
		t.Errorf("mono line contains a unicode separator: %q", mono)
	}
	if !strings.Contains(mono, " - ") {
		t.Errorf("mono line does not use the ASCII separator: %q", mono)
	}
	if rich := waitLine(w, Tier256, 80); !strings.ContainsRune(rich, '·') {
		t.Errorf("256 line does not use the unicode separator: %q", rich)
	}
}

// simplify strips everything but letters and digits, so two lines that differ
// only in glyphs, punctuation or spacing compare equal.
func simplify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ansiWidth is the visible width of a rendered line, ignoring styling.
func ansiWidth(s string) int { return ansi.StringWidth(s) }

// TestInputIsNeverBlockedDuringAnyWait is the bead's own bar: whatever the
// person is waiting on, Esc reaches the cancel path and Ctrl+C quits. A wait
// that swallowed a keystroke would be a hang with a nice status line.
func TestInputIsNeverBlockedDuringAnyWait(t *testing.T) {
	states := []struct {
		name  string
		setup func(*Model)
	}{
		{"thinking", func(m *Model) { m.working = true }},
		{"streaming", func(m *Model) { m.working = true; m.pending = "partial reply" }},
		{"tool", func(m *Model) {
			m.working = true
			m.toolCalls = []*toolCard{{call: acp.ToolCall{Status: "in_progress", Title: "read_file"}}}
		}},
		{"needs-you", func(m *Model) {
			m.working = true
			m.permission = &permissionCard{req: approvalRequest(), deadline: fixedNow().Add(30 * time.Second)}
		}},
	}
	for _, s := range states {
		m := convModel(t, false)
		s.setup(&m)
		var cancels int
		m.cancelTurn = func() error { cancels++; return nil }
		m.answerRequest = func(int, string) error { return nil }
		if _, cmd := m.Update(ta.KeyMsg{Type: ta.KeyEsc}); cmd != nil {
			runCmd(t, cmd)
		}
		if cancels == 0 {
			t.Errorf("%s: esc did not reach the cancel path", s.name)
		}

		q := convModel(t, false)
		s.setup(&q)
		next, cmd := q.Update(ta.KeyMsg{Type: ta.KeyCtrlC})
		if cmd == nil {
			t.Fatalf("%s: ctrl+c produced no command", s.name)
		}
		if !next.(Model).quitting {
			t.Errorf("%s: ctrl+c did not set quitting", s.name)
		}
	}
}
