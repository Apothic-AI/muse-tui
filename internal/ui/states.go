package ui

// The state palette: seven states, one meaning each.
//
// Implements docs/design/design-system.md section 7. Every surface renders a
// state through this table — the status line, a chat row, a card, a wizard
// step — so "working" means one thing everywhere and a new state needs a row
// here before it needs code.
//
// The table is deliberately text-first: each state has a word a person reads and
// a glyph that decorates it. In mono the glyph becomes ASCII and the colour
// disappears, and the word alone still distinguishes all seven
// (TestMonoStateIsDistinguishableByText).

// StateID names one of the seven states. Anything else (a per-step detail, a
// percentage) is a detail *of* one of these, not a new state.
type StateID int

const (
	// StateIdle: nothing is running; the next action is the person's.
	StateIdle StateID = iota
	// StateWorking: the agent, the core, or a provisioner is doing something.
	StateWorking
	// StateBlocked: the system is waiting for the person to decide or answer.
	StateBlocked
	// StateFailed: something failed, and a sentence says what and what next.
	StateFailed
	// StateRestored: this block is replayed history, not output received now.
	StateRestored
	// StateLive: the transport is real, paired and registered. Not a success
	// colour: it states facts.
	StateLive
	// StateMock: the mock transport. Neither success nor failure.
	StateMock
)

// State is one row of the palette.
type State struct {
	ID StateID
	// Name is the internal name ("working"), used in diagnostics and tests.
	Name string
	// Text is the word a person reads. It is never empty and never a glyph.
	Text string
	// Glyph decorates the word. It is never the only carrier of meaning.
	Glyph GlyphID
	// Role is the colour role. Mono ignores it.
	Role Role
}

// stateTable is the whole vocabulary, in StateID order.
var stateTable = []State{
	{StateIdle, "idle", "ready", GlyphNone, RoleInkDim},
	{StateWorking, "working", "working", GlyphWorking, RoleAccent},
	{StateBlocked, "blocked", "needs you", GlyphBlocked, RoleWarn},
	{StateFailed, "failed", "failed", GlyphFailed, RoleError},
	{StateRestored, "restored", "restored history", GlyphRestored, RoleRestored},
	{StateLive, "live", "live", GlyphLive, RoleInk},
	{StateMock, "mock", "mock", GlyphMock, RoleMock},
}

// voiceStateLiveWord is the core voice-call driver's live state word. It
// lives beside StateLive because "live" is a claim word (claims.go): the
// guard allows the literal only in this table's file, so the call code
// compares against this constant instead of typing the word itself.
const voiceStateLiveWord = "live"

// AllStates returns the table in order. Callers copy; it is the source of truth.
func AllStates() []State {
	out := make([]State, len(stateTable))
	copy(out, stateTable)
	return out
}

// StateOf looks a state up. An unknown id is a programming error and reports
// false rather than inventing a state.
func StateOf(id StateID) (State, bool) {
	if id < 0 || int(id) >= len(stateTable) {
		return State{}, false
	}
	if s := stateTable[id]; s.ID == id {
		return s, true
	}
	for _, s := range stateTable {
		if s.ID == id {
			return s, true
		}
	}
	return State{}, false
}

// Render returns the state as "glyph text", painted with its role. In mono the
// glyph is ASCII and no styling is applied, so the result is plain text.
func (s State) Render(t Tokens, g Glyphs) string {
	return t.EmphasisStyle(s.Role).Render(g.Text(s.Glyph) + " " + s.Text)
}

// RenderWith appends a detail after the state's word, as the status line does:
// "working · 4s · esc to stop". The detail is not styled, so colour never leaks
// onto text that carries its own meaning, and the separator comes from the glyph
// table so the mono tier gets "-" instead of "·".
func (s State) RenderWith(t Tokens, g Glyphs, detail string) string {
	line := s.Render(t, g)
	if detail == "" {
		return line
	}
	return line + " " + t.Style(RoleInkDim).Render(g.Text(GlyphSep)+" "+detail)
}
