package ui

// The wait line: one grammar for every state a wait can be in.
//
// Implements docs/design/waiting-states.md sections 4 and 5 (W-08 .. W-16). The
// status line is the only place in the shell that answers three questions at
// once, and it answers them in the same order every time:
//
//	<marker> <what is happening> - <how long / how far> - <what you can do>
//
// A chat row, a wizard step and a tool chip reuse the same Wait value, so the
// same moment is never described two ways. The engine in motion.go supplies the
// marker and the time; this file supplies the words.
//
// The copy decisions that used to be scattered (when to show elapsed, what "slow"
// sounds like, what a person can do while a tool runs) live here as constants and
// one switch each, so there is exactly one sentence per state. Every separator
// comes from the glyph table, so the mono tier reads "working - 4s - esc to stop"
// rather than inheriting a "·" it may not draw.

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// WaitKind names the state a wait is in. These are details of the seven-state
// palette (states.go), not extra states: every kind maps to one palette row, and
// cancelled maps to idle because nothing is running any more.
type WaitKind int

const (
	// WaitIdle: nothing runs. The line says what the person can do next.
	WaitIdle WaitKind = iota
	// WaitThinking: the prompt is with Muse and no text has arrived yet.
	WaitThinking
	// WaitStreaming: text is arriving; Count is characters received.
	WaitStreaming
	// WaitTool: a tool call is running; Detail names it.
	WaitTool
	// WaitRestoring: session/load is replaying history; Count/Total is progress.
	WaitRestoring
	// WaitReconnecting: muse-core exited and the supervisor is retrying.
	WaitReconnecting
	// WaitStopping: cancel was sent and the turn has not ended yet.
	WaitStopping
	// WaitCancelled: the turn ended because the person stopped it.
	WaitCancelled
	// WaitFailed: something failed; Detail is the sentence.
	WaitFailed
	// WaitNeedsYou: the system is waiting on the person to decide or answer.
	WaitNeedsYou
	// WaitVoice: a voice note is uploading; Count is bytes.
	WaitVoice
	// WaitSurface: a replica surface (Devices today) is reading from the core.
	// Detail names what is being read. It reuses this grammar rather than
	// growing a second one: a panel that is waiting and a panel that is empty
	// must not look the same, and the difference is this line.
	WaitSurface
	// WaitWizard: a wizard step is running something (probing the machine,
	// installing the runtime, waiting for an approval dialog, opening the pairing
	// window, registering). HeadOverride carries the step's own words. It is a
	// kind rather than a second line builder because a wizard wait is still an
	// active wait: it pulses, it shows elapsed time, it names one action, and it
	// carries the mock tag by the same rule as every other line.
	WaitWizard
	// WaitCall: a live voice call is up (swarm-rcmc.2). Elapsed carries the
	// core elapsed_ms counter, never this process clock; Detail carries the
	// short state label so user mute and provider hold stay distinct.
	// WaitVoice above keeps meaning a voice-note upload, unchanged.
	WaitCall
)

// Copy thresholds. These are the documented slow-state points, in one place so a
// test can pin them and a future surface reuses them instead of inventing a
// second definition.
//
//	ElapsedShownAfter — a wait shows elapsed time only once it is long enough to
//	  be worth reading (W-08: "2 s").
//	SlowToolA / SlowToolB — the two sentences a running tool earns (W-10: "30 s"
//	  and "2 min", the second naming the waiting-for-input case).
//	SlowThinking — the thinking wait's own sentence (W-09).
//	SlowRestore — when a restore says it is a big one (W-11).
//
// The kind decides which applies: a 40 s thinking wait is not slow, it is an
// ordinary answer to a long question.
const (
	ElapsedShownAfter = 2 * time.Second
	SlowToolA         = 30 * time.Second
	SlowToolB         = 2 * time.Minute
	SlowThinking      = 60 * time.Second
	SlowRestore       = 2 * time.Second
)

// Wait is one moment in a wait. It is a value: build it, render it, discard it.
type Wait struct {
	Kind    WaitKind
	Detail  string        // step, command, path, failure sentence, question title
	Elapsed time.Duration // how long this moment has been going
	Count   int           // characters received, bytes posted, events restored
	Total   int           // events to restore or attempts to make, when known
	Unit    string        // "chars", "KiB" — empty means the default for the kind
	// Remaining is a countdown the system owns (an approval window, a pairing
	// window). It is never invented: a wait that does not know leaves it zero.
	HaveRemaining  bool
	Remaining      time.Duration
	Attempt        int           // reconnect attempt number, 1-based
	Backoff        time.Duration // wait before that attempt
	ActionOverride string        // a caller's own wording for "what you can do"
	// HeadOverride and SlowOverride are the caller's own words for the
	// actor-and-action and for the slow sentence. They exist for the wizard,
	// whose states are named by the step ("starting muse-core", "installing
	// musegadget") rather than by the conversation's vocabulary. They change the
	// words only: the segment order, the drop order when the line is narrow, the
	// marker, the elapsed rule and the mock tag stay this file's, so a wizard
	// line cannot be fitted differently from a conversation line.
	HeadOverride string
	SlowOverride string
	// PulseCadence is the cadence the marker moves at; zero means PulseCycle.
	// A wait that slows on purpose (the pairing window at five minutes left)
	// names a slower cadence instead of drawing its own marker.
	PulseCadence time.Duration
	Mock         bool // append the mock tag: this line proves nothing about Muse
}

// pulseCadence is the marker's cadence, defaulted.
func (w Wait) pulseCadence() time.Duration {
	if w.PulseCadence <= 0 {
		return PulseCycle
	}
	return w.PulseCadence
}

// Active reports whether something is still running, which is what the marker
// animates on. Terminal states (idle, cancelled, failed) are static: a failure
// that keeps pulsing reads as progress, which it is not.
func (w Wait) Active() bool {
	switch w.Kind {
	case WaitThinking, WaitStreaming, WaitTool, WaitRestoring, WaitReconnecting, WaitStopping, WaitVoice, WaitSurface, WaitWizard, WaitCall:
		return true
	}
	return false
}

// State maps the kind onto the seven-state palette.
func (w Wait) State() StateID {
	switch w.Kind {
	case WaitThinking, WaitStreaming, WaitTool, WaitRestoring, WaitReconnecting, WaitStopping, WaitVoice, WaitSurface, WaitWizard, WaitCall:
		return StateWorking
	case WaitNeedsYou:
		return StateBlocked
	case WaitFailed:
		return StateFailed
	}
	return StateIdle
}

// Slow is the one sentence this wait has earned, if any. It is separate from the
// head so it can be dropped first when the terminal is narrow; it never repeats
// what the head already says.
func (w Wait) Slow() string {
	if strings.TrimSpace(w.SlowOverride) != "" {
		return w.SlowOverride
	}
	switch w.Kind {
	case WaitTool:
		if w.Elapsed >= SlowToolB {
			return "it may be waiting for input"
		}
		if w.Elapsed >= SlowToolA {
			return "this one takes a while"
		}
	case WaitThinking:
		if w.Elapsed >= SlowThinking {
			return "long questions take longer"
		}
	case WaitSurface:
		// The same threshold a running tool earns: past thirty seconds the read
		// is not slow, it is stuck, and the panel says so.
		if w.Elapsed >= SlowToolA {
			return "muse-core has not answered yet"
		}
	case WaitRestoring:
		if w.Elapsed >= SlowRestore {
			return "large chat: you can keep typing"
		}
	}
	return ""
}

// segment is one piece of the line and the role that paints it.
type segment struct {
	text string
	role Role
}

// head is the actor-and-action part: what is happening, in words.
func (w Wait) head() []segment {
	if strings.TrimSpace(w.HeadOverride) != "" {
		return []segment{{w.HeadOverride, RoleInk}}
	}
	switch w.Kind {
	case WaitThinking:
		// No ellipsis glyph here: the head is plain words, so the mono tier never
		// inherits a character a dumb terminal cannot draw.
		segs := []segment{{"Muse is thinking", RoleInk}}
		if w.Detail != "" {
			segs = append(segs, segment{w.Detail, RoleInkDim})
		}
		return segs
	case WaitStreaming:
		return []segment{{"Muse is replying", RoleInk}}
	case WaitTool:
		if w.Detail == "" {
			return []segment{{"running a tool", RoleInk}}
		}
		return []segment{{"running " + w.Detail, RoleInk}}
	case WaitRestoring:
		if w.Total > 0 {
			return []segment{{fmt.Sprintf("restoring %d events", w.Total), RoleInk}}
		}
		return []segment{{"restoring history", RoleInk}}
	case WaitReconnecting:
		// The attempt cap is lifecycle's policy, not this file's: the caller
		// supplies the total it works against, and a caller that does not know
		// one says only which attempt this is. Before the first attempt is
		// announced there is no number to print, and inventing "(0/5)" would
		// read as a restart that had already failed.
		if w.Attempt <= 0 {
			return []segment{{"muse-core stopped", RoleInk}}
		}
		if w.Total > 0 {
			return []segment{
				{"muse-core stopped", RoleInk},
				{fmt.Sprintf("restarting (%d/%d)", w.Attempt, w.Total), RoleInk},
			}
		}
		return []segment{
			{"muse-core stopped", RoleInk},
			{fmt.Sprintf("restarting (%d)", w.Attempt), RoleInk},
		}
	case WaitStopping:
		return []segment{{"stopping", RoleInk}}
	case WaitCancelled:
		segs := []segment{{"reply cancelled", RoleInk}}
		if w.Detail != "" {
			segs = append(segs, segment{w.Detail, RoleInkDim})
		}
		return segs
	case WaitFailed:
		segs := []segment{{"failed", RoleError}}
		if w.Detail != "" {
			segs = append(segs, segment{w.Detail, RoleError})
		}
		return segs
	case WaitNeedsYou:
		segs := []segment{{"needs you", RoleWarn}}
		if w.Detail != "" {
			segs = append(segs, segment{w.Detail, RoleInk})
		}
		return segs
	case WaitVoice:
		return []segment{{"posting voice note", RoleInk}}
	case WaitCall:
		if w.Detail != "" {
			return []segment{{"voice call " + w.Detail, RoleInk}}
		}
		return []segment{{"voice call", RoleInk}}
	case WaitSurface:
		if w.Detail == "" {
			return []segment{{"reading from muse-core", RoleInk}}
		}
		return []segment{{"reading " + w.Detail, RoleInk}}
	}
	if w.Detail != "" {
		return []segment{{"ready", RoleInkDim}, {w.Detail, RoleInkDim}}
	}
	return []segment{{"ready", RoleInkDim}}
}

// progress is the how-long-or-how-far part. It is empty when the wait has nothing
// honest to say: a thinking wait under two seconds shows nothing rather than
// "0s", and an indeterminate step never shows a percentage.
func (w Wait) progress() string {
	switch w.Kind {
	case WaitWizard:
		// A wizard wait may own a countdown (the pairing window) or nothing. It
		// never invents a percentage: a step with no denominator shows elapsed
		// time, and a step with a real one carries it in Progress.
		if w.HaveRemaining {
			if w.Remaining <= 0 {
				return "window closed"
			}
			return ShortDuration(w.Remaining) + " left"
		}
		if w.Elapsed >= ElapsedShownAfter {
			return ShortDuration(w.Elapsed)
		}
		return ""
	case WaitStreaming:
		if w.Count > 0 {
			return fmt.Sprintf("%d %s", w.Count, defaultUnit(w.Unit, "chars"))
		}
		return ""
	case WaitRestoring:
		if w.Total > 0 {
			return fmt.Sprintf("%d/%d", w.Count, w.Total)
		}
		return ""
	case WaitVoice:
		if w.Count > 0 {
			return fmt.Sprintf("%d %s", w.Count, defaultUnit(w.Unit, "KiB"))
		}
		return ""
	case WaitCall:
		// Duration from core counters: waitNow copies the driver elapsed_ms
		// into Elapsed, so this segment never reads the wall clock.
		return callDurationText(int64(w.Elapsed / time.Millisecond))
	case WaitReconnecting:
		// A retry counts down: the supervisor owns the deadline, so the caller
		// supplies what is left of it and the line moves while it waits.
		if w.HaveRemaining {
			return "retry in " + ShortDuration(w.Remaining)
		}
		if w.Backoff > 0 {
			return "retry in " + ShortDuration(w.Backoff)
		}
		return ""
	case WaitStopping:
		// Stopping shows its time at once: the point of the line is that the
		// stop was heard and how long it is taking to land.
		return ShortDuration(w.Elapsed)
	case WaitNeedsYou:
		if w.HaveRemaining {
			if w.Remaining <= 0 {
				return "window closed"
			}
			return ShortDuration(w.Remaining) + " left"
		}
		return ""
	case WaitIdle, WaitCancelled, WaitFailed:
		return ""
	}
	if w.Elapsed >= ElapsedShownAfter {
		return ShortDuration(w.Elapsed)
	}
	return ""
}

// Action is the what-you-can-do part. It is never empty for a wait that is
// running or blocked, because "nothing to do" is a sentence a person deserves to
// read rather than an empty gap (the property test enforces it).
func (w Wait) Action() string {
	if w.ActionOverride != "" {
		return w.ActionOverride
	}
	switch w.Kind {
	case WaitThinking, WaitStreaming, WaitTool, WaitRestoring, WaitVoice, WaitWizard:
		return "esc to stop"
	case WaitCall:
		return "/call end to hang up"
	case WaitSurface:
		return "esc to leave"
	case WaitStopping:
		return "nothing to do: the stop is already sent"
	case WaitReconnecting:
		return "chats are kept"
	case WaitNeedsYou:
		return "answer in the composer"
	case WaitFailed, WaitCancelled:
		return "type a message to continue"
	}
	return "enter to send"
}

// segments assembles the line in reading order. Fitting drops from the end of
// this list, which is why progress comes before the slow sentence and the action
// comes last.
func (w Wait) segments() []segment {
	segs := w.head()
	if p := w.progress(); p != "" {
		segs = append(segs, segment{p, RoleInkDim})
	}
	if s := w.Slow(); s != "" {
		segs = append(segs, segment{s, RoleWarn})
	}
	if a := w.Action(); a != "" {
		segs = append(segs, segment{a, RoleInkDim})
	}
	return segs
}

// Head renders the actor-and-action part alone: the marker and the head
// segments, with no elapsed time, no slow sentence and no action. A card whose
// own footer names the keys uses this, so its first row is the same grammar with
// the segments a card has no room for left out - rather than a second phrasing
// of the same state that could drift from the status line.
func (w Wait) Head(t Tokens, g Glyphs, mo Motion, width int) string {
	sep := " " + t.Style(RoleInkDim).Render(g.Text(GlyphSep)) + " "
	marker := w.Marker(t, g, mo) + " "
	parts := make([]string, 0, 2)
	for _, s := range w.head() {
		parts = append(parts, t.Style(s.role).Render(s.text))
	}
	line := marker + strings.Join(parts, sep)
	if width > 0 && ansi.StringWidth(line) > width {
		return ansi.Truncate(line, width, g.Text(GlyphEllipsis))
	}
	return line
}

// Marker is the glyph the line starts with. A running wait pulses; everything
// else is static, so "still doing something" is never claimed by a stopped
// process.
func (w Wait) Marker(t Tokens, g Glyphs, mo Motion) string {
	role := RoleInkDim
	if state, ok := StateOf(w.State()); ok {
		role = state.Role
	}
	switch w.Kind {
	case WaitCancelled, WaitStopping:
		return t.EmphasisStyle(RoleWarn).Render(g.Text(GlyphStop))
	case WaitWizard:
		return t.EmphasisStyle(role).Render(mo.PulseEvery(w.pulseCadence(), g))
	case WaitCall:
		// Muted is still (design section 6); ringing/connecting/live pulse.
		if strings.HasPrefix(w.Detail, "muted") {
			return t.EmphasisStyle(role).Render(g.Text(GlyphWorkingHollow))
		}
		return t.EmphasisStyle(role).Render(mo.Pulse(g))
	case WaitNeedsYou:
		return t.EmphasisStyle(RoleWarn).Render(g.Text(GlyphBlocked))
	case WaitFailed:
		return t.EmphasisStyle(RoleError).Render(g.Text(GlyphFailed))
	case WaitIdle:
		return t.EmphasisStyle(RoleInkDim).Render(g.Text(GlyphNone))
	}
	return t.EmphasisStyle(role).Render(mo.Pulse(g))
}

// Line renders the whole status line, fitted to width. It is exactly one row at
// every width: when the words do not fit, the action goes first (you learn what
// is happening before you learn the key), then the slow sentence, then the
// progress, and only then is the head truncated. The mock tag is never dropped —
// a line that hid "mock" would be the one dishonest line in the app.
func (w Wait) Line(t Tokens, g Glyphs, mo Motion, width int) string {
	sep := " " + t.Style(RoleInkDim).Render(g.Text(GlyphSep)) + " "
	marker := w.Marker(t, g, mo) + " "
	tag := ""
	if w.Mock {
		tag = t.Style(RoleInkDim).Render(g.Text(GlyphMock) + " mock link")
	}

	build := func(segs []segment, tag string) string {
		parts := make([]string, 0, len(segs)+1)
		for _, s := range segs {
			parts = append(parts, t.Style(s.role).Render(s.text))
		}
		line := marker + strings.Join(parts, sep)
		if tag != "" {
			line += sep + tag
		}
		return line
	}

	segs := w.segments()
	line := build(segs, tag)
	if width <= 0 || ansi.StringWidth(line) <= width {
		return line
	}
	// Drop the action, then the slow sentence, then the progress, then the
	// detail segments — never the first head segment or the tag.
	for cut := len(segs) - 1; cut >= 1; cut-- {
		line = build(segs[:cut], tag)
		if ansi.StringWidth(line) <= width {
			return line
		}
	}
	// Only the marker and the first head segment remain: truncate that segment,
	// keeping the tag.
	room := width - ansi.StringWidth(marker) - ansi.StringWidth(sep) - ansi.StringWidth(tag)
	if room < 4 {
		// Not even a stub of the head fits beside the tag. The tag wins: a line
		// that hid "mock" would claim something this build cannot do.
		if tag != "" && ansi.StringWidth(tag) <= width {
			return tag
		}
		return ansi.Truncate(build(segs[:1], ""), width, g.Text(GlyphEllipsis))
	}
	// A head that has to be clipped is a label, so it clips through the width
	// contract (middle ellipsis, start and end kept) with the tier's mark.
	first := t.Style(segs[0].role).Render(truncateLabel(segs[0].text, room, g.Text(GlyphEllipsis)))
	line = marker + first
	if tag != "" {
		line += sep + tag
	}
	return ansi.Truncate(line, width, g.Text(GlyphEllipsis))
}

// defaultUnit is the label for a count when the caller does not name one.
func defaultUnit(given, fallback string) string {
	if given != "" {
		return given
	}
	return fallback
}

// ShortDuration is the one duration format in the status line: a decimal below
// ten seconds, whole seconds up to a minute, then minutes. It is exported so a
// card or a wizard frame shows a duration the same way the status line does.
func ShortDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < 100*time.Millisecond {
		// A sub-tenth-of-a-second duration is a measurement, not a time: "12ms"
		// says what happened, and "0.0s" reads as a rounded-away nothing.
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	switch {
	case d < 10*time.Second:
		// Whole seconds stay whole: "4s" reads as a time, "4.0s" reads as a
		// measurement. Only a real fraction earns a decimal.
		if d%time.Second == 0 {
			return fmt.Sprintf("%ds", int(d.Seconds()))
		}
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%.0fs", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}
