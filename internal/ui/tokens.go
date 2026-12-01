package ui

// Design tokens: the one vocabulary every surface paints with.
//
// Implements docs/design/design-system.md sections 2, 5, 6, 7, 11 and 13.
//
// Three rules make this file what it is:
//
//  1. Colour is expressed as a ROLE (ink, accent, ok, warn, error, ...), never
//     as a number at a call site. A call site asks for the role and the tier
//     decides what the role becomes on this terminal. Changing a palette must
//     never require reading a component.
//  2. The no-colour tier is a first-class tier, not a broken one. In mono no
//     style carries colour or weight, and every meaning is carried by words and
//     ASCII glyphs. TestDetectTier, TestMonoRendersNoStyling and
//     TestMonoStateIsDistinguishableByText pin that.
//  3. There is exactly one place a palette number may live: here, plus the
//     shell palette in theme.go, which this file wraps rather than copies. The
//     roles that theme.go already carries (ink, ink-dim, accent, ok/running,
//     warn/waiting) read theme.go's fields directly, so the numbers cannot
//     drift; TestStateRolesMatchShellPalette proves it.

import (
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// Tier is the colour capability of the terminal we are drawing into. It is
// decided once, at startup, and threaded through the UI; nothing else sniffs
// the environment.
type Tier int

const (
	// TierMono: no colour at all. NO_COLOR set, TERM=dumb, TERM empty, or
	// stdout is not a terminal. Every state must still be readable from text
	// and ASCII glyphs alone.
	TierMono Tier = iota
	// Tier16: a plain ANSI terminal. Roles fall back to the 16 base colours;
	// there is no meaningful "one step from its neighbour" between surfaces, so
	// backgrounds are left at the terminal default.
	Tier16
	// Tier256: the tier the design system's palette is written in.
	Tier256
	// TierTruecolor: a 24-bit terminal. The 256-colour indices are exact here,
	// so there is no second hex table to keep in sync.
	TierTruecolor
)

// String names the tier the way docs/design/design-system.md does.
func (t Tier) String() string {
	switch t {
	case TierMono:
		return "mono"
	case Tier16:
		return "16"
	case Tier256:
		return "256"
	case TierTruecolor:
		return "truecolor"
	}
	return "mono"
}

// HasColour reports whether this tier may use colour at all.
func (t Tier) HasColour() bool { return t != TierMono }

// DetectTier decides the tier from the environment. It takes the environment as
// a function so the decision is testable without mutating the process, and a
// separate isTerminal flag because a pipe is never a colour terminal even when
// TERM claims otherwise.
//
// The order matters, and it is the order a person would expect:
//
//	NO_COLOR set             -> mono  (the user asked for no colour)
//	stdout not a terminal    -> mono  (escape codes would be garbage in a file)
//	TERM empty or "dumb"     -> mono  (nothing to emit safely)
//	COLORTERM=truecolor/24bit-> truecolor
//	TERM contains 256color   -> 256
//	anything else (a TTY)    -> 16
func DetectTier(getenv func(string) string, isTerminal bool) Tier {
	if strings.TrimSpace(getenv("NO_COLOR")) != "" {
		return TierMono
	}
	if !isTerminal {
		return TierMono
	}
	term := strings.ToLower(strings.TrimSpace(getenv("TERM")))
	if term == "" || term == "dumb" {
		return TierMono
	}
	switch strings.ToLower(strings.TrimSpace(getenv("COLORTERM"))) {
	case "truecolor", "24bit":
		return TierTruecolor
	}
	if strings.Contains(term, "256color") {
		return Tier256
	}
	return Tier16
}

// stdoutIsTerminal reports whether stdout is a character device. This is the
// stdlib test for "a person is looking at it"; it deliberately errs towards mono.
func stdoutIsTerminal() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// DetectTierFromEnv is the startup call: this process's environment and stdout.
func DetectTierFromEnv() Tier {
	return DetectTier(os.Getenv, stdoutIsTerminal())
}

// Role is a semantic colour slot. Components name roles; palettes name numbers.
type Role int

const (
	// RoleInk is body text.
	RoleInk Role = iota
	// RoleInkDim is meta text: labels, places where the eye should rest second.
	RoleInkDim
	// RoleInkFaint is the quietest text: rules, disabled content.
	RoleInkFaint
	// RoleAccent is Muse's own name and face, focus, and selection.
	RoleAccent
	// RoleAccentSoft is the app title bar's background: an accent you can sit on.
	RoleAccentSoft
	// RoleOK is reserved for something that was actually verified.
	RoleOK
	// RoleWarn is attention that is not a failure.
	RoleWarn
	// RoleError is failure.
	RoleError
	// RoleRestored marks replayed history, which was not received now.
	RoleRestored
	// RoleMock marks the mock transport, which is neither success nor failure.
	RoleMock
	// RoleSurface is a card or chip background: one step from the pane it sits on.
	RoleSurface
	// RoleSurfaceEdge is a card edge or a divider.
	RoleSurfaceEdge
)

// AllRoles is every role, in table order. Tests walk it so a new role cannot be
// added without a mono rendering.
func AllRoles() []Role {
	return []Role{
		RoleInk, RoleInkDim, RoleInkFaint, RoleAccent, RoleAccentSoft,
		RoleOK, RoleWarn, RoleError, RoleRestored, RoleMock,
		RoleSurface, RoleSurfaceEdge,
	}
}

// String names the role, for diagnostics and test failures.
func (r Role) String() string {
	switch r {
	case RoleInk:
		return "ink"
	case RoleInkDim:
		return "ink-dim"
	case RoleInkFaint:
		return "ink-faint"
	case RoleAccent:
		return "accent"
	case RoleAccentSoft:
		return "accent-soft"
	case RoleOK:
		return "ok"
	case RoleWarn:
		return "warn"
	case RoleError:
		return "error"
	case RoleRestored:
		return "restored"
	case RoleMock:
		return "mock"
	case RoleSurface:
		return "surface"
	case RoleSurfaceEdge:
		return "surface-edge"
	}
	return "ink"
}

// stateInk is the part of the state palette that theme.go does not carry yet.
// theme.go (the shell's palette) has chrome steps plus Running, Waiting and
// Accent; the design system also needs error, restored, mock and an accent
// background. Those live here, beside the chrome values, in the same 256-colour
// space. When the shell palette is folded into this file, these move with it.
type stateInk struct {
	accentSoft lipgloss.Color
	error      lipgloss.Color
	restored   lipgloss.Color
	mock       lipgloss.Color
}

var (
	// darkStateInk keeps the title bar's existing 53 so the chrome looks the
	// same as it did before roles existed; the rest are the design system's
	// picks, measured against theme.go's 232/234/236 surface steps.
	darkStateInk  = stateInk{accentSoft: "53", error: "203", restored: "109", mock: "108"}
	lightStateInk = stateInk{accentSoft: "225", error: "160", restored: "31", mock: "65"}
)

// Tokens resolves roles for one tier and one palette. It is created once per
// app (or once per test) and passed down; it is a value, so copying it is free
// and there is no global to get out of sync.
type Tokens struct {
	tier    Tier
	palette Palette
	states  stateInk
}

// NewTokens builds the resolver for a tier and a palette.
func NewTokens(tier Tier, palette Palette) Tokens {
	states := darkStateInk
	if !palette.Dark {
		states = lightStateInk
	}
	return Tokens{tier: tier, palette: palette, states: states}
}

// Tier is the tier this resolver draws for.
func (t Tokens) Tier() Tier { return t.tier }

// Palette is the palette this resolver draws from.
func (t Tokens) Palette() Palette { return t.palette }

// Bolds reports whether emphasis (bold) is available. In mono it is not: the
// design system's mono contract drops weight as well as colour, because a
// terminal that cannot do colour often renders bold as "bright colour".
func (t Tokens) Bolds() bool { return t.tier.HasColour() }

// Colour resolves a role to a terminal colour. Mono returns NoColor, and the
// 16-colour tier maps each role onto one of the sixteen base colours; surface
// roles have no meaningful 16-colour step, so they return NoColor and the
// terminal default shows through.
func (t Tokens) Colour(r Role) lipgloss.TerminalColor {
	switch t.tier {
	case TierMono:
		return lipgloss.NoColor{}
	case Tier16:
		return colour16(r)
	default:
		return t.colour256(r)
	}
}

// colour256 is the palette lookup. Chrome roles read theme.go's fields; the
// state roles theme.go lacks read stateInk.
func (t Tokens) colour256(r Role) lipgloss.Color {
	p := t.palette
	switch r {
	case RoleInk:
		return p.PaneFG
	case RoleInkDim:
		return p.PaneMuted
	case RoleInkFaint:
		return p.Rule
	case RoleAccent:
		return p.Accent
	case RoleAccentSoft:
		return t.states.accentSoft
	case RoleOK:
		return p.Running
	case RoleWarn:
		return p.Waiting
	case RoleError:
		return t.states.error
	case RoleRestored:
		return t.states.restored
	case RoleMock:
		return t.states.mock
	case RoleSurface:
		return p.PaneBG
	case RoleSurfaceEdge:
		return p.Rule
	}
	return p.PaneFG
}

// colour16 maps a role onto the ANSI base colours. The mapping is by meaning,
// not by nearest 256 match: "ok is green, error is red" survives even though
// hue 114 does not exist here.
func colour16(r Role) lipgloss.TerminalColor {
	switch r {
	case RoleInk:
		return lipgloss.Color("7")
	case RoleInkDim:
		return lipgloss.Color("8")
	case RoleInkFaint:
		return lipgloss.Color("8")
	case RoleAccent:
		return lipgloss.Color("13")
	case RoleAccentSoft:
		return lipgloss.Color("8")
	case RoleOK:
		return lipgloss.Color("2")
	case RoleWarn:
		return lipgloss.Color("3")
	case RoleError:
		return lipgloss.Color("1")
	case RoleRestored:
		return lipgloss.Color("6")
	case RoleMock:
		return lipgloss.Color("4")
	case RoleSurface, RoleSurfaceEdge:
		// No usable surface step in 16 colours: leave the terminal default.
		return lipgloss.NoColor{}
	}
	return lipgloss.NoColor{}
}

// Style is the colour half of a role: no weight, no borders. In mono it is the
// empty style, so Style(r).Render(s) is exactly s.
func (t Tokens) Style(r Role) lipgloss.Style {
	s := lipgloss.NewStyle()
	if !t.tier.HasColour() {
		return s
	}
	return s.Foreground(t.Colour(r))
}

// EmphasisStyle is Style plus bold, for the one span per row that is the
// subject of that row. In mono bold is dropped, never faked.
func (t Tokens) EmphasisStyle(r Role) lipgloss.Style {
	s := t.Style(r)
	if t.Bolds() {
		s = s.Bold(true)
	}
	return s
}

// Render paints s with the role, or returns it untouched in mono.
func (t Tokens) Render(r Role, s string) string { return t.Style(r).Render(s) }

// Emphasise paints s with the role and bold, or returns it untouched in mono.
func (t Tokens) Emphasise(r Role, s string) string { return t.EmphasisStyle(r).Render(s) }

// defaultTokens is what the existing single-column chrome paints with. It is
// resolved once from the process environment; components that need a different
// tier (tests, fixtures) build their own Tokens rather than mutating this.
var defaultTokens = NewTokens(DetectTierFromEnv(), Dark)

// Layout thresholds.
//
// These are aliases, not new numbers: shell.go owns the layout split and its
// exported constants are the single source of truth while that file is being
// reworked (swarm-erj.30). The design doc's 120/100/80/60 were proposals; the
// shell adopted 80 for the full layout and 24 for rail-only, and a second set of
// breakpoints is how a layout drifts. TestThresholdsAreAdoptedFromShell pins the
// values, so changing the shell's numbers fails here and forces a conscious
// decision instead of a quiet drift.
const (
	ThresholdRailOnlyFrom = RailOnlyFrom // 24: below this the rail collapses too
	ThresholdFullFrom     = FullFrom     // 80: rail + chats column + conversation
	ThresholdRailWidth    = RailWidth    // 9: the rail's own columns
	ThresholdChatsWidth   = ChatsWidth   // 30: the chats column's own columns
)

// Motion vocabulary: the cadences docs/design/waiting-states.md section 2 names.
// swarm-erj.63 drives these from one ticker; nothing in this package may own a
// timer of its own.
const (
	// TickInterval is the one animation clock: 10 frames a second.
	TickInterval = 100 * time.Millisecond
	// PulseCycle is one full indeterminate pulse (three dots).
	PulseCycle = 400 * time.Millisecond
	// BarSmooth is how often a determinate bar may redraw between real counter
	// updates; a bar never moves without its counter moving.
	BarSmooth = 250 * time.Millisecond
	// CaretBlink is the streaming caret's cadence.
	CaretBlink = 500 * time.Millisecond
	// BusyDotPulse is the rail/chat-row busy dot: slower, because it is a
	// different scope from the status line.
	BusyDotPulse = 800 * time.Millisecond
	// CountdownTick is how often a countdown may change: once a second, so it
	// cannot flicker.
	CountdownTick = time.Second
	// ElapsedTick is how often an elapsed counter may change.
	ElapsedTick = time.Second
	// SubPerceptual is the threshold below which a wait must not animate at all.
	// A spinner that appears and vanishes within one frame is noise.
	SubPerceptual = 200 * time.Millisecond
)

// ReducedMotion reports whether animation must be stilled. NO_MOTION=1 and
// TERM=dumb turn it off; `mono` does not, because a monochrome terminal can
// still animate text.
func ReducedMotion(getenv func(string) string) bool {
	if strings.TrimSpace(getenv("NO_MOTION")) != "" {
		return true
	}
	return strings.ToLower(strings.TrimSpace(getenv("TERM"))) == "dumb"
}

// ReducedMotionFromEnv is ReducedMotion for this process.
func ReducedMotionFromEnv() bool { return ReducedMotion(os.Getenv) }
