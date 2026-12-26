package ui

// The motion engine: one ticker, one schedule, one place that decides whether
// anything should be moving.
//
// Implements docs/design/waiting-states.md sections 1, 2 and 7 (rules R5, R8,
// R10, R12, R13) on top of the cadences in tokens.go.
//
// The problem this replaces: the conversation used to own a one-second tick for
// its clock and the view used a stock spinner that ticked itself at its own
// cadence. Two schedules that can disagree, and no way to stop either from a
// test. Here there is exactly one tick (TickInterval, 100 ms), every animation
// is a named Signal with its own cadence derived from the tick count, and the
// tick is only scheduled while at least one signal is active.
//
// Three properties are deliberate:
//
//  1. Idle is silent. Next() returns nil when nothing is animating, so an idle
//     app wakes for no glyph and burns no CPU.
//  2. Time is injected. Frame indices come from the tick count, not from the
//     wall clock, so a fixture is byte-identical every run; elapsed time comes
//     from the injected clock, so a test can move a minute in a microsecond.
//  3. Reduced motion and mono are renderings, not failures. Under reduced
//     motion the marker freezes at frame 0 and only the clock text changes;
//     in mono the same frames are drawn with ASCII and still change.

import (
	"time"

	"github.com/charmbracelet/bubbletea"
)

// Signal is one thing that can animate. Components ask for signals; they never
// schedule timers.
type Signal int

const (
	// SignalClock is the elapsed/countdown clock: once a second. It is the one
	// signal that keeps moving under reduced motion, because it is text.
	SignalClock Signal = iota
	// SignalPulse is the indeterminate marker: three dots cycling every 400 ms.
	SignalPulse
	// SignalBar is a determinate progress bar's redraw allowance: 250 ms. The
	// bar itself only moves when its real counter moves.
	SignalBar
	// SignalCaret is the streaming caret: 500 ms on, 500 ms off.
	SignalCaret
	// SignalBusyDot is the rail/chat-row dot: 800 ms, slower on purpose because
	// it is a different scope from the status line.
	SignalBusyDot
)

// Cadence is how often a signal's frame may change. It is derived from
// tokens.go so the documented cadence has exactly one definition.
func (s Signal) Cadence() time.Duration {
	switch s {
	case SignalClock:
		return CountdownTick
	case SignalPulse:
		return PulseCycle
	case SignalBar:
		return BarSmooth
	case SignalCaret:
		return CaretBlink
	case SignalBusyDot:
		return BusyDotPulse
	}
	return TickInterval
}

// String names the signal, for diagnostics and test failures.
func (s Signal) String() string {
	switch s {
	case SignalClock:
		return "clock"
	case SignalPulse:
		return "pulse"
	case SignalBar:
		return "bar"
	case SignalCaret:
		return "caret"
	case SignalBusyDot:
		return "busydot"
	}
	return "clock"
}

// AllSignals is every signal, so a test can walk them.
func AllSignals() []Signal {
	return []Signal{SignalClock, SignalPulse, SignalBar, SignalCaret, SignalBusyDot}
}

// signalSet is a bitmask; a set keeps Motion a comparable value.
type signalSet uint8

func (s signalSet) has(sig Signal) bool          { return s&(1<<uint(sig)) != 0 }
func (s signalSet) with(sig Signal) signalSet    { return s | 1<<uint(sig) }
func (s signalSet) without(sig Signal) signalSet { return s &^ (1 << uint(sig)) }

// Motion is the engine's state. It is a value: the model stores it and returns
// an updated copy from each Update, so there is no shared clock to get out of
// sync and no goroutine to leak.
type Motion struct {
	tier    Tier
	reduced bool

	started time.Time
	last    time.Time
	ticks   int64
	signals signalSet
}

// NewMotion builds an idle engine for a tier.
func NewMotion(tier Tier, reduced bool) Motion {
	return Motion{tier: tier, reduced: reduced}
}

// Tier is the tier the engine is drawing for.
func (m Motion) Tier() Tier { return m.tier }

// Reduced reports whether motion is stilled.
func (m Motion) Reduced() bool { return m.reduced }

// Idle reports that nothing is animating and no tick should be scheduled.
func (m Motion) Idle() bool { return m.signals == 0 }

// With starts (or keeps) the named signals. Starting from idle resets the
// clock and the frame count, so every animation begins at frame 0.
func (m Motion) With(signals ...Signal) Motion {
	for _, s := range signals {
		m.signals = m.signals.with(s)
	}
	if m.signals == 0 {
		return m
	}
	if m.started.IsZero() {
		// The clock starts at the first tick, not at the request: a wait that
		// completes inside one frame never accumulates any elapsed time, which
		// is exactly what "do not animate a sub-perceptual wait" needs.
		m.last = time.Time{}
		m.ticks = 0
	}
	return m
}

// Without stops the named signals, and returns to idle when none are left.
func (m Motion) Without(signals ...Signal) Motion {
	for _, s := range signals {
		m.signals = m.signals.without(s)
	}
	return m.Settled()
}

// Only replaces the active set. It is how a caller says "this is everything
// that is waiting now", which is the honest form: a signal left over from an
// earlier state must not keep the ticker alive.
func (m Motion) Only(signals ...Signal) Motion {
	m.signals = 0
	return m.With(signals...)
}

// Settled clears a finished animation's bookkeeping: no start time, no frame
// count, nothing to resume from. It only takes effect once no signal remains, so
// the next animation starts at frame 0 and elapsed 0.
func (m Motion) Settled() Motion {
	if m.signals != 0 {
		return m
	}
	m.started = time.Time{}
	m.last = time.Time{}
	m.ticks = 0
	return m
}

// Stop ends every animation and clears the bookkeeping. This is what a wait that
// finished calls: leaving a signal behind would keep the ticker alive forever,
// which is the bug the engine exists to make impossible.
func (m Motion) Stop() Motion {
	m.signals = 0
	return m.Settled()
}

// tickAt makes one timer command. It is a variable only so a test can count the
// tick commands a model creates under an event flood.
var tickAt = tea.Tick

// Next schedules the one tick, or nothing at all when idle. This is the only
// place in the UI that may create a timer for animation.
func (m Motion) Next() tea.Cmd {
	if m.Idle() {
		return nil
	}
	return tickAt(TickInterval, func(time.Time) tea.Msg { return motionTickMsg{} })
}

// Tick advances the engine by one tick at time at. The tick count, not the wall
// clock, chooses frames; the clock only supplies elapsed time.
func (m Motion) Tick(at time.Time) Motion {
	if m.Idle() {
		return m
	}
	if m.started.IsZero() {
		// The first tick starts the clock; it is not a tick of elapsed time. So
		// after n calls to Tick, elapsed is (n-1) * TickInterval, and the frame
		// index is exactly elapsed/cadence.
		m.started = at
		m.last = at
		m.ticks = 0
		return m
	}
	m.last = at
	m.ticks++
	return m
}

// Elapsed is how long the current animation has been running. It is the number
// the status line shows, and it never goes backwards.
func (m Motion) Elapsed() time.Duration {
	if m.Idle() || m.started.IsZero() {
		return 0
	}
	end := m.last
	if end.IsZero() || m.started.IsZero() {
		return 0
	}
	d := end.Sub(m.started)
	if d < 0 {
		return 0
	}
	return d
}

// SubPerceptual reports that the wait so far is too short to animate: below
// 200 ms a marker would appear and vanish within a frame, which is noise (R13).
func (m Motion) SubPerceptual() bool { return m.Elapsed() < SubPerceptual }

// Animating reports whether a signal may move right now: it must be active, the
// wait must have outlived SubPerceptual, and under reduced motion only the
// clock is allowed to change.
func (m Motion) Animating(s Signal) bool {
	if m.Idle() || !m.signals.has(s) || m.SubPerceptual() {
		return false
	}
	return !m.reduced || s == SignalClock
}

// Frame is a signal's frame index. It comes from elapsed time, which comes from
// the injected tick times, so a fixture rendered twice is identical and the clock
// and every marker always agree about how long the wait has been going.
func (m Motion) Frame(s Signal) int {
	if m.Idle() {
		return 0
	}
	if m.reduced && s != SignalClock {
		return 0
	}
	return int(m.Elapsed() / s.Cadence())
}

// pulseFrames is the indeterminate marker: one dot lit, three positions. Every
// frame is the same width, which is what keeps the status line from shifting.
// The frames are built from the glyph table, not written beside it: the lit and
// hollow marks are table rows, so a tier cannot draw a symbol the table does not
// know, and the tier-parity test can map one tier's frame onto the other's exactly.
var (
	pulseFramesUnicode = pulseFramesFor(Glyphs{})
	pulseFramesASCII   = pulseFramesFor(Glyphs{ascii: true})
)

func pulseFramesFor(g Glyphs) []string {
	full, hollow := g.Text(GlyphWorking), g.Text(GlyphWorkingHollow)
	return []string{
		full + " " + hollow + " " + hollow,
		hollow + " " + full + " " + hollow,
		hollow + " " + hollow + " " + full,
	}
}

// Pulse renders the indeterminate marker for the current frame.
func (m Motion) Pulse(g Glyphs) string { return m.PulseEvery(PulseCycle, g) }

// PulseEvery renders the same marker at a given cadence. The wizard's pairing
// window slows its pulse at five minutes left, and both cadences are already in
// tokens.go (PulseCycle 400 ms, BusyDotPulse 800 ms): the frames are the same
// three, so the marker's shape and width never change when its cadence does -
// only how often it moves. It is a cadence rather than a signal because a
// renderer cannot add a signal to the engine, and a marker that quietly ignored
// the cadence it was given would be worse than one that cannot take it.
func (m Motion) PulseEvery(cadence time.Duration, g Glyphs) string {
	frames := pulseFramesUnicode
	if g.ASCII() {
		frames = pulseFramesASCII
	}
	if m.reduced || m.Idle() || m.SubPerceptual() || cadence <= 0 {
		return frames[0]
	}
	return frames[int(m.Elapsed()/cadence)%len(frames)]
}

// Caret renders the streaming caret: present on even frames, a space on odd
// ones, so the text beside it does not reflow.
func (m Motion) Caret(g Glyphs) string {
	if !m.Animating(SignalCaret) {
		return " "
	}
	if m.Frame(SignalCaret)%2 == 0 {
		return g.Text(GlyphCaret)
	}
	return " "
}

// BusyDot renders the rail/chat-row dot: filled on even frames, hollow on odd.
func (m Motion) BusyDot(g Glyphs) string {
	if !m.Animating(SignalBusyDot) {
		return g.Text(GlyphWorking)
	}
	if m.Frame(SignalBusyDot)%2 == 0 {
		return g.Text(GlyphWorking)
	}
	return g.Text(GlyphWorkingHollow)
}

// motionTickMsg is the engine's tick. turnTickMsg in the conversation is the
// same message under its old name: the clock the turn already had is now one
// cadence of this schedule rather than a second timer beside it.
type motionTickMsg struct{}

// motionFor is the model's current animation demand: a running turn or a
// pending approval needs the pulse and the clock, and nothing else animates in
// the single-column view yet.
func (m Model) motionFor() Motion {
	// A running turn, an open approval, or a panel with a read in flight: these
	// are the same wait seen from different places, so they share the one engine.
	if !m.waiting() {
		return m.motion.Stop()
	}
	return m.motion.With(SignalPulse, SignalClock)
}

// tickArmMsg asks Update to arm the tick chains the model needs. Init sends it
// because Init runs on a copy of the model, so arming there would be lost.
type tickArmMsg struct{}

// armTicksCmd is Init's kick. A wizard opened before the program runs has a clock
// from its first frame, and the kick is what starts it (swarm-c8b4).
func armTicksCmd() tea.Msg { return tickArmMsg{} }

// armTicks starts each tick chain the model needs and does not already have in
// flight: the motion tick while anything waits, and the relay tick while relay
// reads are wanted. Only Update calls it, so an event flood cannot start more
// chains than there are kinds of tick.
func (m Model) armTicks() (Model, tea.Cmd) {
	var cmd tea.Cmd
	if !m.motionArmed && !m.motionFor().Idle() {
		m.motionArmed = true
		cmd = m.tickCmd()
	}
	if !m.relayArmed && m.relayWanted() {
		m.relayArmed = true
		cmd = joinCmds(cmd, relayTick())
	}
	return m, cmd
}

// joinCmds runs two commands together, dropping one that is nil.
func joinCmds(a, b tea.Cmd) tea.Cmd {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return tea.Batch(a, b)
}

// glyphsFor is the model's glyph table, decided by the engine's tier so there is
// one tier decision in the app.
func (m Model) glyphsFor() Glyphs { return GlyphsFor(m.motion.Tier()) }
