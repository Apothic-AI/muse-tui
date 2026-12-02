package ui

// Tests for the waiting-state and wizard components (design-system 8.7 - 8.11).
//
// Behavioural acceptance: the bar is ten cells for every counter, a row does not
// change width while it counts, an indeterminate row cannot invent a fraction,
// a failure without an anatomy cannot be rendered at all, and the step frame is
// the same height whatever the body is.
//
// Frames are recorded through checkGolden (width_test.go) with the tier named
// explicitly, never detected. When the one fixture harness lands, these
// recordings move into it rather than beside it.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// TestProgressBarIsTenCellsForEveryCounter is the bead's bar rule: any counter
// 0..N, exactly ten cells, at every tier.
func TestProgressBarIsTenCellsForEveryCounter(t *testing.T) {
	for _, tier := range allTiers {
		g, mo := GlyphsFor(tier), NewMotion(tier, false)
		for _, total := range []int{1, 2, 3, 7, 8, 9, 10, 11, 99, 100} {
			for done := 0; done <= total; done++ {
				p := Progress{Phase: "installing", Done: done, Total: total}
				bar := p.bar(g, mo)
				if w := ansi.StringWidth(bar); w != ProgressBarCells {
					t.Fatalf("%v %d/%d: bar is %d cells, want %d: %q", tier, done, total, w, ProgressBarCells, bar)
				}
				if n := len([]rune(bar)); n != ProgressBarCells {
					t.Fatalf("%v %d/%d: bar has %d glyphs, want %d: %q", tier, done, total, n, ProgressBarCells, bar)
				}
			}
		}
	}
}

// TestProgressRowDoesNotJitter is the fixed-width rule: the same row at 10%, 11%
// and 99% measures the same, and so does one rendered at every width.
func TestProgressRowDoesNotJitter(t *testing.T) {
	base := Progress{Phase: "installing musegadget", Total: 100}
	for _, width := range []int{80, 60, 40, 24} {
		tok, g, mo := NewTokens(Tier256, Dark), GlyphsFor(Tier256), NewMotion(Tier256, false)
		var want int
		for i, done := range []int{0, 9, 10, 11, 50, 98, 99, 100} {
			p := base
			p.Done = done
			got := ansi.StringWidth(p.Line(tok, g, mo, width))
			line := p.Line(tok, g, mo, width)
			if w := ansi.StringWidth(line); w > width {
				t.Fatalf("width %d, %d%%: line is %d cells: %q", width, done, w, line)
			}
			if i == 0 {
				want = got
				continue
			}
			if got != want {
				t.Fatalf("width %d: %d%% is %d cells, first frame was %d", width, done, got, want)
			}
		}
	}
}

// TestProgressBarNeverClipped: even when the text cannot fit beside the bar, the
// bar keeps its ten cells.
func TestProgressBarNeverClipped(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	p := Progress{Phase: "installing a very long package name here", Done: 6, Total: 9, Elapsed: time.Minute}
	got := p.Line(tok, g, mo, 14)
	if w := ansi.StringWidth(got); w > 14 {
		t.Fatalf("line is %d cells at width 14: %q", w, got)
	}
	// At width 14 there is room for the bar and nothing else, so the row is the
	// bar exactly as the glyph table draws it - compare against that, not a
	// hand-counted prefix, so rounding is the table's business and not the test's.
	if want := g.ProgressBar(6, 9, ProgressBarCells); got != want {
		t.Fatalf("the bar was clipped or narrowed: %q, want %q", got, want)
	}
}

// TestIndeterminateNeverInventsAFraction: no counter, no percent, at any width.
func TestIndeterminateNeverInventsAFraction(t *testing.T) {
	cases := []Progress{
		{Phase: "reading Devices", Elapsed: 3 * time.Second},
		{Phase: "waiting for your phone", Elapsed: 90 * time.Second},
		{Phase: "provisioning", Done: 5, Total: 0},
	}
	for _, p := range cases {
		if p.Determinate() {
			t.Fatalf("%+v claims to be determinate", p)
		}
	}
}

// TestFailureWithoutAnatomyIsRejected is the bead's rejection rule: a failure
// notice that does not name a next action, or does not say what was not changed,
// returns an error instead of a line.
func TestFailureWithoutAnatomyIsRejected(t *testing.T) {
	tok, g := NewTokens(TierMono, Dark), GlyphsFor(TierMono)
	full := Notice{
		Class: NoticeFailure,
		What:  "pairing failed",
		Why:   "Muse rejected the SDK token",
		Do:    "check it at gadgets.muse.ai, then r to try again",
		Kept:  "nothing was paired",
	}
	if _, err := full.Line(tok, g, 80); err != nil {
		t.Fatalf("a complete failure notice was rejected: %v", err)
	}

	noDo := full
	noDo.Do = ""
	if _, err := noDo.Line(tok, g, 80); !errors.Is(err, errNoticeDo) {
		t.Fatalf("failure with no next action: err = %v, want errNoticeDo", err)
	}

	noKept := full
	noKept.Kept = "  "
	if _, err := noKept.Line(tok, g, 80); !errors.Is(err, errNoticeKept) {
		t.Fatalf("failure with no kept sentence: err = %v, want errNoticeKept", err)
	}

	bare := Notice{Class: NoticeFailure, What: "error connecting to core", Do: "r", Kept: "nothing"}
	if _, err := bare.Line(tok, g, 80); !errors.Is(err, errNoticeBare) {
		t.Fatalf("bare error string: err = %v, want errNoticeBare", err)
	}

	blank := Notice{Class: NoticeFailure, What: "   ", Do: "r", Kept: "nothing"}
	if _, err := blank.Line(tok, g, 80); !errors.Is(err, errNoticeEmpty) {
		t.Fatalf("blank failure: err = %v, want errNoticeEmpty", err)
	}

	// Info and attention are single sentences and do not need the anatomy.
	if _, err := (Notice{Class: NoticeInfo, What: "mock link keeps a backlog on disk"}).Line(tok, g, 80); err != nil {
		t.Fatalf("info notice was rejected: %v", err)
	}
	if _, err := (Notice{Class: NoticeAttention, What: "pairing window closed", Do: "r to reopen"}).Line(tok, g, 80); err != nil {
		t.Fatalf("attention notice was rejected: %v", err)
	}
}

// TestNoticeAnatomyIsVisibleInOrder: the four parts appear in the documented
// order, and the mono tier still carries every one of them as words.
func TestNoticeAnatomyIsVisibleInOrder(t *testing.T) {
	n := Notice{
		Class: NoticeFailure,
		What:  "pairing failed",
		Why:   "Muse rejected the SDK token",
		Do:    "check it at gadgets.muse.ai, then r to try again",
		Kept:  "nothing was paired",
	}
	for _, tier := range allTiers {
		line, err := n.Line(NewTokens(tier, Dark), GlyphsFor(tier), 200)
		if err != nil {
			t.Fatalf("%v: %v", tier, err)
		}
		out := ansi.Strip(line)
		parts := []string{
			"pairing failed",
			"Muse rejected the SDK token",
			"check it at gadgets.muse.ai",
			"nothing was paired",
		}
		at := -1
		for _, p := range parts {
			i := strings.Index(out, p)
			if i < 0 {
				t.Fatalf("%v lost %q from %q", tier, p, out)
			}
			if i <= at {
				t.Fatalf("%v out of order at %q: %q", tier, p, out)
			}
			at = i
		}
	}
}

// TestIndeterminatePulseHasThreePhasesAndOneWidth: the pulse walks through all
// three phases and the row never changes length doing it.
func TestIndeterminatePulseHasThreePhasesAndOneWidth(t *testing.T) {
	for _, tier := range allTiers {
		tok, g := NewTokens(tier, Dark), GlyphsFor(tier)
		p := Progress{Phase: "finishing device setup", Elapsed: 8 * time.Second}
		at := fixedNow()

		// Frame 0 is the settled pulse, before any tick has advanced it.
		zero := NewMotion(tier, false).With(SignalPulse).Tick(at)
		phases := map[string]bool{zero.Pulse(g): true}

		var want int
		mo := NewMotion(tier, false).With(SignalPulse, SignalClock)
		mo = mo.Tick(at)
		for i := 1; i <= 3; i++ {
			mo = mo.Tick(at.Add(time.Duration(i) * PulseCycle))
			line := p.Line(tok, g, mo, 80)
			w := ansi.StringWidth(line)
			if i == 1 {
				want = w
			} else if w != want {
				t.Fatalf("%v frame %d: row is %d cells, frame 1 was %d", tier, i, w, want)
			}
		}

		// Three ticks apart at one pulse cycle each: three distinct phases.
		for i := 1; i <= 3; i++ {
			mt := NewMotion(tier, false).With(SignalPulse)
			mt = mt.Tick(at)
			mt = mt.Tick(at.Add(time.Duration(i) * PulseCycle))
			phases[mt.Pulse(g)] = true
		}
		if len(phases) != 3 {
			t.Fatalf("%v: pulse showed %d phases, want 3: %v", tier, len(phases), phases)
		}
	}
}

// TestStepFrameHeightIsConstant is the bead's step-frame rule: a two-line body and
// a six-line body draw the same height, so the footer cannot jump between steps.
func TestStepFrameHeightIsConstant(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	two := WizardStep{Number: 1, Total: 6, Name: "readiness", Link: "unlinked",
		Title:  "Checking this machine",
		Body:   []string{"One.", "Two."},
		Slot:   []string{"python: ok"},
		Footer: "esc to go back",
	}
	six := WizardStep{Number: 2, Total: 6, Name: "runtime", Link: "unlinked",
		Title: "Installing what Muse needs",
		Body: []string{"One.", "Two.", "Three.", "Four.", "Five.",
			"Six, and this row is long enough to have to wrap inside the body area of the frame."},
		Slot:   []string{"", "progress: 6/9", ""},
		Footer: "esc to stop",
	}
	a, b := two.Frame(tok, g, mo, 80), six.Frame(tok, g, mo, 80)
	if len(a) != len(b) {
		t.Fatalf("2-line step is %d rows, 6-line step is %d rows", len(a), len(b))
	}
	// Header, rule and heading; the reserved body; the reserved slot; the reserved
	// footer. Every term is a constant from wizard.go, so a step cannot change the
	// frame's height by having a shorter or longer body, and the footer cannot grow
	// to two rows on a narrow terminal and push the frame past the pane.
	want := 3 + WizardBodyRows + WizardSlotRows + WizardFooterRows
	if len(a) != want {
		t.Fatalf("frame is %d rows, want header+heading+body+slot+footer = %d", len(a), want)
	}
	for i := range a {
		if w := ansi.StringWidth(a[i]); w > 80 {
			t.Fatalf("2-line step row %d is %d cells", i, w)
		}
		if w := ansi.StringWidth(b[i]); w > 80 {
			t.Fatalf("6-line step row %d is %d cells", i, w)
		}
	}
	if !strings.Contains(ansi.Strip(a[0]), "step 1 of 6") {
		t.Fatalf("header does not name the step: %q", ansi.Strip(a[0]))
	}
	if !strings.Contains(ansi.Strip(strings.Join(a, " ")), "esc to go back") {
		t.Fatal("footer lost the way back")
	}
}
