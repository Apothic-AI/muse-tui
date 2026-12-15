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
//  3. There is exactly one place a palette number may live: this file. The
//     chrome palette (Dark/Light) is data here, the roles resolve through it,
//     and no component names a colour or a surface step. TestStateRolesMatch-
//     ShellPalette proves the roles read the palette rather than a copy.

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

// themeNameFromEnv resolves MUSE_TUI_THEME, defaulting to dark. It is the one
// place the environment names a theme, so a process default and a Model cannot
// disagree about it.
func themeNameFromEnv() string {
	switch t := ThemeName(strings.ToLower(strings.TrimSpace(os.Getenv("MUSE_TUI_THEME")))); t {
	case ThemeDark, ThemeLight, ThemeSystem:
		return string(t)
	}
	return string(ThemeDark)
}

// defaultTokens is the process-wide token set, for the one file that still has
// no Model to ask (surfaces.go does not carry a tier yet; .70 threads it). The
// shell, conversation and model all use their own Tokens, resolved per launch.
var defaultTokens = NewTokens(DetectTierFromEnv(), resolveTheme(themeNameFromEnv(), os.Getenv("COLORFGBG")))

// DetectTierFromEnv is the startup call: this process's environment and stdout.
func DetectTierFromEnv() Tier {
	return DetectTier(os.Getenv, stdoutIsTerminal())
}

// ParseTier turns a --tier value into a tier. It accepts the names Tier.String()
// prints plus the two spellings people and fixtures actually use. An unknown
// name reports false so the caller can say so rather than silently picking one.
func ParseTier(name string) (Tier, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "mono", "none", "nocolor", "no-colour":
		return TierMono, true
	case "16", "ansi":
		return Tier16, true
	case "256":
		return Tier256, true
	case "truecolor", "true-colour", "24bit":
		return TierTruecolor, true
	}
	return TierMono, false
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

// stateInk is the part of the state palette the chrome palette does not carry.
// The chrome palette (below, in this file since swarm-erj.70) has chrome steps plus
// Running, Waiting and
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
	// picks, measured against the chrome palette's 232/234/236 surface steps.
	darkStateInk  = stateInk{accentSoft: "53", error: "203", restored: "109", mock: "108"}
	lightStateInk = stateInk{accentSoft: "225", error: "160", restored: "31", mock: "65"}
)

// Palette is one theme's chrome steps as 256-colour indices. It is data: only
// this file and the role resolver may read the numbers. It carries the surfaces
// the shell draws on plus the three state inks the design system adds to them.
type Palette struct {
	Name string
	Dark bool

	RailBG       lipgloss.Color
	RailFG       lipgloss.Color
	RailActiveBG lipgloss.Color
	RailActiveFG lipgloss.Color

	ColumnBG       lipgloss.Color
	ColumnFG       lipgloss.Color
	ColumnMuted    lipgloss.Color
	ColumnActiveBG lipgloss.Color
	ColumnActiveFG lipgloss.Color

	PaneBG    lipgloss.Color
	PaneFG    lipgloss.Color
	PaneMuted lipgloss.Color

	Rule lipgloss.Color

	Running lipgloss.Color
	Waiting lipgloss.Color
	Accent  lipgloss.Color
}

// Dark is the default: neutral greys with a single accent, flat steps between
// rail (236), column (234) and pane (232).
var Dark = Palette{
	Name: "dark", Dark: true,
	RailBG: "236", RailFG: "252", RailActiveBG: "238", RailActiveFG: "255",
	ColumnBG: "234", ColumnFG: "252", ColumnMuted: "245",
	ColumnActiveBG: "236", ColumnActiveFG: "255",
	PaneBG: "232", PaneFG: "252", PaneMuted: "245",
	Rule: "238", Running: "114", Waiting: "221", Accent: "111",
}

// Light mirrors the dark set one step at a time in the other direction: rail
// 253, column 254, pane 255.
var Light = Palette{
	Name: "light", Dark: false,
	RailBG: "253", RailFG: "238", RailActiveBG: "251", RailActiveFG: "232",
	ColumnBG: "254", ColumnFG: "238", ColumnMuted: "244",
	ColumnActiveBG: "252", ColumnActiveFG: "232",
	PaneBG: "255", PaneFG: "236", PaneMuted: "244",
	Rule: "250", Running: "28", Waiting: "130", Accent: "62",
}

// resolveTheme turns a theme name into a palette. "system" reads the terminal's
// own light/dark answer from COLORFGBG (the last field is the background index;
// >= 7 is light) and otherwise stays on dark, which is this app's default. An
// unknown name is dark, and never an empty palette.
func resolveTheme(name, colorfgbg string) Palette {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "light":
		return Light
	case "system":
		if strings.TrimSpace(colorfgbg) != "" {
			fields := strings.Split(colorfgbg, ";")
			if bg := strings.TrimSpace(fields[len(fields)-1]); bg != "" {
				switch bg {
				case "7", "8", "9", "10", "11", "12", "13", "14", "15":
					return Light
				}
			}
		}
		return Dark
	default:
		return Dark
	}
}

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

// colour256 is the palette lookup. Chrome roles read the Palette's fields; the
// state roles the palette lacks read stateInk. Both tables are in this file.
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

// Surface names a background step. A component asks for the surface it sits
// on; the palette owns the number and mono paints none, so the terminal default
// shows through. The chrome's steps are one apart by design (rail/column/pane),
// which is why they are a vocabulary and not three ad-hoc backgrounds.
type Surface int

const (
	// SurfacePane is the conversation pane: the base step.
	SurfacePane Surface = iota
	// SurfaceRail is the icon rail, one step up from the pane.
	SurfaceRail
	// SurfaceColumn is the chats column, one step up from the pane.
	SurfaceColumn
	// SurfaceRailActive is the selected rail row.
	SurfaceRailActive
	// SurfaceColumnActive is the selected chat row.
	SurfaceColumnActive
	// SurfaceAccent is the one accent surface: the app's title bar.
	SurfaceAccent
)

// surfaceColour resolves a surface step. Mono and the 16-colour tier have no
// meaningful surface steps, so both leave the terminal default in place.
func (t Tokens) surfaceColour(s Surface) lipgloss.TerminalColor {
	if t.tier != Tier256 && t.tier != TierTruecolor {
		return lipgloss.NoColor{}
	}
	p := t.palette
	switch s {
	case SurfaceRail:
		return p.RailBG
	case SurfaceColumn:
		return p.ColumnBG
	case SurfaceRailActive:
		return p.RailActiveBG
	case SurfaceColumnActive:
		return p.ColumnActiveBG
	case SurfaceAccent:
		return t.states.accentSoft
	}
	return p.PaneBG
}

// SurfaceStyle paints fg on the named surface. In mono it is the empty style, so
// the same call renders plain text.
func (t Tokens) SurfaceStyle(fg Role, bg Surface) lipgloss.Style {
	if !t.tier.HasColour() {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Foreground(t.Colour(fg)).Background(t.surfaceColour(bg))
}

// EmphasisSurfaceStyle is SurfaceStyle plus bold where the tier has weight.
func (t Tokens) EmphasisSurfaceStyle(fg Role, bg Surface) lipgloss.Style {
	s := t.SurfaceStyle(fg, bg)
	if t.Bolds() {
		s = s.Bold(true)
	}
	return s
}

// InputStyle is the composer's box. Its shape is chrome, not a state marker, so
// the box stays at every tier — ASCII borders in mono, rounded elsewhere — and
// only the border's colour follows the role.
func (t Tokens) InputStyle() lipgloss.Style {
	s := lipgloss.NewStyle().Border(borderFor(t.tier)).Padding(0, 1)
	if t.tier.HasColour() {
		s = s.BorderForeground(t.Colour(RoleAccent))
	}
	return s
}

// borderFor picks the box-drawing border. Mono gets pure ASCII so a dumb
// terminal is never handed bytes it would mangle; the cell shape is identical.
func borderFor(tier Tier) lipgloss.Border {
	if tier == TierMono {
		return lipgloss.Border{
			Top: "-", Bottom: "-", Left: "|", Right: "|",
			TopLeft: "+", TopRight: "+", BottomLeft: "+", BottomRight: "+",
		}
	}
	return lipgloss.RoundedBorder()
}

// Layout thresholds, and this is where they are DEFINED (swarm-erj.70).
//
// They used to be aliases onto shell.go's constants, which made the token file a
// second reader of a number it claimed to own. The values moved here and shell.go
// re-exports them, so there is one definition and one place to change it; the
// names the design system uses (Threshold*) stay exported so the doc's vocabulary
// does not move with the code.
//
// The design doc's 120/100/80/60 were proposals: the shell adopted 80 for the full
// layout and 24 for rail-only, and these are the adopted values.
const (
	// ThresholdRailOnlyFrom: 24, below which the rail collapses too.
	ThresholdRailOnlyFrom = 24
	// ThresholdFullFrom: 80, rail + chats column + conversation.
	ThresholdFullFrom = 80
	// ThresholdRailWidth: the rail's own columns (9).
	ThresholdRailWidth = 9
	// ThresholdChatsWidth: the chats column's own columns (30).
	ThresholdChatsWidth = 30
	// ThresholdColumnWidth: the single left column's width (30, the old chats
	// column's width, now carrying nav+spaces+chats+foot).
	ThresholdColumnWidth = 30
	// ThresholdMiniColumnWidth: nav+foot only, below the full threshold.
	ThresholdMiniColumnWidth = 18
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

// ThemeName is which palette the app draws with. It is a launch choice, not a
// capability: the tier decides what the palette can render.
type ThemeName string

const (
	ThemeDark   ThemeName = "dark"
	ThemeLight  ThemeName = "light"
	ThemeSystem ThemeName = "system"
)
