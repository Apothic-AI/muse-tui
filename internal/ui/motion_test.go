package ui

// The motion engine's contract, pinned: one tick, no tick when idle, frames that
// never change a line's width, a clock that is the only thing moving under
// reduced motion, and a wait too short to see that does not animate at all.
//
// These are the checks docs/design/waiting-states.md section 7 asks for, at the
// engine rather than at a component: every later waiting state inherits them.

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// runTicks advances a motion by n ticks, starting at at. The first tick starts
// the clock (so elapsed after n ticks is (n-1) * TickInterval), which is how the
// model drives it.
func runTicks(m Motion, at time.Time, n int) (Motion, time.Time) {
	for i := 0; i < n; i++ {
		m = m.Tick(at)
		at = at.Add(TickInterval)
	}
	return m, at
}

func TestIdleSchedulesNoTick(t *testing.T) {
	idle := NewMotion(Tier256, false)
	if !idle.Idle() {
		t.Fatal("a fresh engine is not idle")
	}
	if cmd := idle.Next(); cmd != nil {
		t.Fatal("an idle engine scheduled a tick")
	}

	running := idle.With(SignalPulse, SignalClock)
	if running.Idle() {
		t.Fatal("a demanded signal did not start the engine")
	}
	cmd := running.Next()
	if cmd == nil {
		t.Fatal("a running engine scheduled no tick")
	}
	// Exactly one tick: one message, not a chain of them.
	msg := cmd()
	if _, ok := msg.(motionTickMsg); !ok {
		t.Fatalf("tick produced %T, want motionTickMsg", msg)
	}
}

// TestOneTickType proves the conversation's old one-second clock is the engine's
// tick rather than a second timer beside it.
func TestOneTickType(t *testing.T) {
	var msg any = turnTickMsg{}
	if _, ok := msg.(motionTickMsg); !ok {
		t.Fatal("turnTickMsg is not the motion engine's tick")
	}
}

func TestBusySchedulesOneTickAndIdleSchedulesNone(t *testing.T) {
	busy := convModel(t, true)
	if cmd := busy.tickCmd(); cmd == nil {
		t.Fatal("a running turn scheduled no tick")
	}
	idle := convModel(t, false)
	if cmd := idle.tickCmd(); cmd != nil {
		t.Fatal("an idle model scheduled a tick")
	}
	// A tick that arrives after the wait ended re-arms nothing and resets.
	done := convModel(t, true)
	done.motion = done.motion.With(SignalPulse, SignalClock)
	if _, cmd := done.Update(turnTickMsg{}); cmd == nil {
		t.Fatal("a busy model did not re-arm the tick")
	}
	done.working = false
	next, cmd := done.Update(turnTickMsg{})
	if cmd != nil {
		t.Fatal("a finished wait re-armed the tick")
	}
	if m, ok := next.(Model); ok && !m.motion.Idle() {
		t.Fatal("a finished wait left the engine running")
	}
}

func TestFrameCadences(t *testing.T) {
	g := GlyphsFor(Tier256)
	start := fixedNow()
	m := NewMotion(Tier256, false).With(SignalPulse, SignalClock, SignalBar, SignalCaret, SignalBusyDot)

	// Before any tick nothing has happened: frame 0, elapsed 0, nothing animates.
	if m.Elapsed() != 0 || m.Frame(SignalPulse) != 0 {
		t.Fatalf("fresh engine: elapsed %v frame %d", m.Elapsed(), m.Frame(SignalPulse))
	}
	if m.Animating(SignalPulse) {
		t.Fatal("an unstarted wait animated")
	}

	// Five ticks: four intervals of 100 ms = one pulse step (400 ms).
	m, at := runTicks(m, start, 5)
	if m.Elapsed() != PulseCycle {
		t.Fatalf("elapsed after five ticks = %v, want %v", m.Elapsed(), PulseCycle)
	}
	if got := m.Frame(SignalPulse); got != 1 {
		t.Fatalf("pulse frame at 400ms = %d, want 1", got)
	}
	if got := m.Frame(SignalCaret); got != 0 {
		t.Fatalf("caret frame at 400ms = %d, want 0", got)
	}

	// One clock second is ten intervals after the first tick.
	ten, _ := runTicks(m, at, 6)
	if ten.Elapsed() != time.Second {
		t.Fatalf("elapsed after a second = %v", ten.Elapsed())
	}
	if got := ten.Frame(SignalClock); got != 1 {
		t.Fatalf("clock frame at 1s = %d, want 1", got)
	}
	if !ten.Animating(SignalClock) {
		t.Fatal("the clock stopped at one second")
	}

	// Caret (500 ms) and busy dot (800 ms) have their own cadence.
	caret, _ := runTicks(m, at, 1)
	if got := caret.Frame(SignalCaret); got != 1 {
		t.Fatalf("caret frame at 500ms = %d, want 1", got)
	}
	if ansi.StringWidth(caret.Caret(g)) != ansi.StringWidth(g.Text(GlyphCaret)) {
		t.Fatal("the caret changed the line width")
	}
	busyDot, _ := runTicks(m, at, 4)
	if got := busyDot.Frame(SignalBusyDot); got != 1 {
		t.Fatalf("busy dot frame at 800ms = %d, want 1", got)
	}
}

// TestPulseFramesKeepWidth is the layout guarantee: an animation may not change
// how wide the line is, at any tier, or a status line reflows while it waits.
func TestPulseFramesKeepWidth(t *testing.T) {
	for _, tier := range []Tier{TierMono, Tier256} {
		g := GlyphsFor(tier)
		widths := map[int]int{}
		for frame := 0; frame < 3; frame++ {
			m := NewMotion(tier, false).With(SignalPulse)
			// Reach the frame: one pulse step is four intervals, and the first
			// tick only starts the clock.
			ticks := frame*int(PulseCycle/TickInterval) + 1
			m, _ = runTicks(m, fixedNow(), ticks)
			if got := m.Frame(SignalPulse) % 3; got != frame {
				t.Fatalf("%s: wanted frame %d, engine says %d", tier, frame, got)
			}
			widths[frame] = ansi.StringWidth(m.Pulse(g))
		}
		if widths[0] != widths[1] || widths[1] != widths[2] {
			t.Fatalf("%s: pulse frames differ in width: %v", tier, widths)
		}
		if widths[0] == 0 {
			t.Fatalf("%s: pulse frame is empty", tier)
		}
	}

	// And the mono and colour pulses are the same width, so a tier switch does
	// not move anything either.
	mono := NewMotion(TierMono, false).With(SignalPulse)
	colour := NewMotion(Tier256, false).With(SignalPulse)
	if a, b := ansi.StringWidth(mono.Pulse(GlyphsFor(TierMono))), ansi.StringWidth(colour.Pulse(GlyphsFor(Tier256))); a != b {
		t.Fatalf("mono pulse width %d, colour pulse width %d", a, b)
	}
}

// TestReducedMotionOnlyTheClockMoves: under reduced motion the marker freezes at
// frame 0 and the only thing that changes between one second and the next is the
// clock text.
func TestReducedMotionOnlyTheClockMoves(t *testing.T) {
	g := GlyphsFor(Tier256)
	m := NewMotion(Tier256, true).With(SignalPulse, SignalClock)
	m, at := runTicks(m, fixedNow(), 5)

	if m.Animating(SignalPulse) {
		t.Fatal("the pulse animated under reduced motion")
	}
	if !m.Animating(SignalClock) {
		t.Fatal("the clock stopped under reduced motion")
	}
	first := m.Pulse(g)
	if first != pulseFramesUnicode[0] {
		t.Fatalf("reduced-motion pulse is %q, want frame 0 %q", first, pulseFramesUnicode[0])
	}

	line := func(m Motion) string {
		return m.Pulse(g) + " waiting · " + humanDuration(m.Elapsed())
	}
	oneSecondLater, _ := runTicks(m, at, 10)
	if got := oneSecondLater.Pulse(g); got != first {
		t.Fatalf("pulse moved under reduced motion: %q then %q", first, got)
	}
	if line(m) == line(oneSecondLater) {
		t.Fatal("nothing changed in a second under reduced motion")
	}
	// Strip the clock and the two renders are identical: the clock is the only
	// text allowed to move.
	strip := func(s string) string {
		if i := strings.LastIndex(s, " · "); i >= 0 {
			return s[:i]
		}
		return s
	}
	if strip(line(m)) != strip(line(oneSecondLater)) {
		t.Fatalf("reduced motion changed more than the clock: %q vs %q", line(m), line(oneSecondLater))
	}
}

// TestSubPerceptualWaitDoesNotAnimate: a wait that finishes inside one frame must
// not flash a marker. Under 200 ms the engine reports no animation at all.
func TestSubPerceptualWaitDoesNotAnimate(t *testing.T) {
	m := NewMotion(Tier256, false).With(SignalPulse)
	if m.Animating(SignalPulse) {
		t.Fatal("a wait that has not ticked yet animated")
	}
	m, at := runTicks(m, fixedNow(), 2) // 100 ms of elapsed time
	if m.Elapsed() != TickInterval {
		t.Fatalf("elapsed = %v, want %v", m.Elapsed(), TickInterval)
	}
	if m.Animating(SignalPulse) {
		t.Fatal("a 100ms wait animated")
	}
	// The same wait, finished inside one update: nothing was ever shown moving,
	// and the engine starts clean next time.
	done := m.Stop()
	if !done.Idle() || done.Elapsed() != 0 {
		t.Fatalf("a settled engine is not clean: idle=%v elapsed=%v", done.Idle(), done.Elapsed())
	}
	// Once it outlives the threshold, it animates.
	m, _ = runTicks(m, at, 2) // 300 ms
	if !m.Animating(SignalPulse) {
		t.Fatal("a 300ms wait did not animate")
	}
}

// TestFramesAreDeterministic: frames come from the tick count, so the same
// sequence renders identically regardless of when it ran.
func TestFramesAreDeterministic(t *testing.T) {
	g := GlyphsFor(Tier256)
	a, _ := runTicks(NewMotion(Tier256, false).With(SignalPulse), fixedNow(), 7)
	b, _ := runTicks(NewMotion(Tier256, false).With(SignalPulse), fixedNow(), 7)
	c, _ := runTicks(NewMotion(Tier256, false).With(SignalPulse), fixedNow().Add(3*time.Hour), 7)
	if a.Pulse(g) != b.Pulse(g) || b.Pulse(g) != c.Pulse(g) {
		t.Fatalf("same ticks rendered differently: %q %q %q", a.Pulse(g), b.Pulse(g), c.Pulse(g))
	}
	if a.Elapsed() != b.Elapsed() {
		t.Fatalf("same ticks gave different elapsed: %v vs %v", a.Elapsed(), b.Elapsed())
	}
}

// TestAnimationDoesNotBlockInput: a running animation must never swallow a key.
func TestAnimationDoesNotBlockInput(t *testing.T) {
	m := convModel(t, true)
	m.motion = m.motion.With(SignalPulse, SignalClock)
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	got, ok := next.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", next)
	}
	if got.input.Value() != "x" {
		t.Fatalf("a key pressed during an animation was lost: %q", got.input.Value())
	}
	// And the tick handler does not consume keys: it returns control with the
	// tick re-armed.
	if _, cmd := got.Update(turnTickMsg{}); cmd == nil {
		t.Fatal("the running animation stopped ticking after a key press")
	}
}

// TestOnlyReplacesTheSet: a signal left over from an earlier state must not keep
// the ticker alive.
func TestOnlyReplacesTheSet(t *testing.T) {
	m := NewMotion(Tier256, false).With(SignalPulse, SignalCaret)
	m = m.Only(SignalClock)
	if m.signals.has(SignalPulse) || m.signals.has(SignalCaret) {
		t.Fatal("Only kept signals from the previous state")
	}
	if m.Idle() {
		t.Fatal("Only dropped the signal it was given")
	}
	if got := m.Only(); !got.Idle() {
		t.Fatal("Only with no signals did not stop the engine")
	}
}
