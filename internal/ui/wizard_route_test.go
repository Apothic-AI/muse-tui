package ui

// The seam between the route (internal/wizard) and the frame (this package):
// the route owns which step a person is on; this package owns the shape of the
// screen. .65 will own nothing except calling the two in order.
//
// If the route gains a step or renames one, these frames follow it and nothing
// here needs an edit. If someone types a count into a frame, this fails.

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// seamBody gives a step a body by name: the first steps are short, the later
// ones are long. Two different sizes are the point of the height test below.
func seamBody(name string) []string {
	short := []string{
		"Checking the core and the app state directory.",
		"Nothing here writes to a device.",
	}
	long := []string{
		"Talking to Muse.",
		"Registering this machine as a Link node.",
		"Opening a session.",
		"The node id is recorded only when Muse answers.",
		"Nothing is removed if this step is cancelled.",
		"Mock link stops at this line and says so.",
	}
	switch name {
	case "readiness", "bluetooth", "installing runtime":
		return short
	}
	return long
}

// seamFrame composes one step's screen from the two packages: the route decides
// the number, the name and the sentences; the component decides the shape.
func seamFrame(t Tokens, g Glyphs, mo Motion, st wizard.Step, width int) []string {
	n, _ := st.Number()
	row := Progress{Phase: st.Name, Elapsed: 5 * time.Second}.
		Line(t, g, mo, max(ContentWidth(width)-2, 1))
	return WizardStep{
		Number: n,
		Total:  wizard.Total(),
		Name:   st.Name,
		Link:   "unlinked",
		Title:  "This step: " + st.Name,
		Body:   seamBody(st.Name),
		Slot:   []string{row},
		Footer: "esc to go back " + g.Text(GlyphSep) + " ctrl+c to quit",
	}.Frame(t, g, mo, width)
}

// TestEveryNumberedRouteStepFrames: every numbered step the route offers composes
// into a frame, the header carries the route's own number and total, and no line
// exceeds the width at any tier or at the narrowest width the shell draws.
func TestEveryNumberedRouteStepFrames(t *testing.T) {
	total := wizard.Total()
	if total != 6 {
		t.Fatalf("route has %d numbered steps, want 6", total)
	}
	for _, tier := range allTiers {
		tok, g, mo := NewTokens(tier, Dark), GlyphsFor(tier), NewMotion(tier, false)
		for _, st := range wizard.Route() {
			n, numbered := st.Number()
			if !numbered {
				continue
			}
			for _, width := range []int{80, 60, 40, 24} {
				lines := seamFrame(tok, g, mo, st, width)
				if len(lines) == 0 {
					t.Fatalf("%s/%v at %d renders nothing", st.ID, tier, width)
				}
				head := ansi.Strip(lines[0])
				want := "step " + itoa(n) + " of " + itoa(total)
				if !strings.Contains(head, want) {
					t.Errorf("%s/%v at %d: header %q lacks %q", st.ID, tier, width, head, want)
				}
				// The name is always there in full when it fits. In a narrow pane the
				// frame clips it through the width contract, which keeps the end - the
				// distinguishing part of "installing runtime" - so the tail must still
				// be readable. A header that kept neither would be the bug.
				if !strings.Contains(head, st.Name) && !strings.Contains(head, lastWord(st.Name)) {
					t.Errorf("%s/%v at %d: header %q carries neither the name nor its end", st.ID, tier, width, head)
				}
				for i, ln := range lines {
					if w := ansi.StringWidth(ln); w > width {
						t.Errorf("%s/%v at %d: line %d is %d cells: %q",
							st.ID, tier, width, i, w, ansi.Strip(ln))
					}
				}
			}
		}
	}
}

// lastWord is the part of a step name a clipped header must keep.
func lastWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return s
	}
	return f[len(f)-1]
}

// TestStepFrameHeightDoesNotDependOnTheStep: a short step and a long one draw the
// same height, or the footer jumps every time a person presses enter.
func TestStepFrameHeightDoesNotDependOnTheStep(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	first, ok := wizard.StepFor(wizard.Readiness)
	if !ok {
		t.Fatal("readiness is not in the route")
	}
	last, ok := wizard.StepFor(wizard.Register)
	if !ok {
		t.Fatal("connecting is not in the route")
	}
	a, b := seamFrame(tok, g, mo, first, 80), seamFrame(tok, g, mo, last, 80)
	if len(a) != len(b) {
		t.Fatalf("first step frames %d rows, last step %d rows", len(a), len(b))
	}
	want := 3 + WizardBodyRows + WizardSlotRows + WizardFooterRows
	if len(a) != want {
		t.Fatalf("frame is %d rows, want %d", len(a), want)
	}
	if len(seamBody(first.Name)) == len(seamBody(last.Name)) {
		t.Fatal("the two fixture bodies are the same length; the height test proves nothing")
	}
}

// TestWizardFrameGolden records the first and last step at all four tiers, so a
// change to either package is reviewable as a diff of the whole screen.
//
// Recording goes through the one recorder (swarm-51sj), so the tier is in the
// path, the header states it, and jrbn's coverage/parity/escape assertions see
// these frames for the first time. The old spelling put the tier in the FILE name
// inside a flat directory, which the golden guard now refuses.
func TestWizardFrameGolden(t *testing.T) {
	steps := []struct {
		id   wizard.StepID
		name string
	}{
		{wizard.Readiness, "wizard-step-1"},
		{wizard.Register, "wizard-step-6"},
	}
	for _, tier := range allTiers {
		for _, step := range steps {
			step, tier := step, tier
			st, ok := wizard.StepFor(step.id)
			if !ok {
				t.Fatalf("%s is not in the route", step.id)
			}
			frame(t, tier, 80, step.name, func(tok Tokens, g Glyphs, mo Motion) []string {
				return seamFrame(tok, g, mo, st, 80)
			})
		}
	}
}
