package wizard

// The route: the wizard's steps as data (docs/design/wizard.md section 3).
//
// This package decides which step the person is on and what survives a kill
// between steps. It draws nothing. The .53 components in internal/ui draw a
// step and .65 composes them; keeping the route free of rendering is what stops
// a second renderer, with a second set of heights, growing beside the components.
//
// The numbers in a step header are derived from this table and never typed into
// a screen: adding a step renumbers the wizard, and a test asserts that a
// header's total equals the number of steps a person actually walks through.

import (
	"errors"
	"fmt"
)

// RouteID is the shell route this wizard is drawn on: a route in the replica
// shell, inside the conversation pane, not a second binary and not a modal
// takeover. The rail and the chats column stay on screen beside it (wizard.md
// section 1). .57 opens the route and .65 composes its frames; the name lives
// here so neither has to invent a second spelling of it.
const RouteID = "chats/link-wizard"

// StepID is a step's stable name. wizard.json records these, so an id is never
// renamed without a schema version bump: a renamed id would resume an older file
// at the wrong screen.
type StepID string

const (
	Readiness StepID = "S0" // readiness scan
	Bluetooth StepID = "S1" // bluetooth adapter check
	Provision StepID = "S2" // runtime and SDK provisioning
	Elevation StepID = "G1" // elevation grant: an internal gate, never numbered
	Token     StepID = "S3" // SDK token entry
	Pairing   StepID = "S4" // pairing window
	Register  StepID = "S5" // Link registration
	Verify    StepID = "S6" // live verification: one message, one real reply
	Done      StepID = "S7" // handoff: the terminal step
)

// ErrNoSuchStep is returned for an id that is not in the route, including the
// empty id. Callers never guess a default from it: an unknown id means the
// document is corrupt, which is a discard (store.go), not a start.
var ErrNoSuchStep = errors.New("wizard: no such step")

// Step is one row of the route.
type Step struct {
	ID   StepID
	Name string // what the header calls it: "step 4 of 6 - token"
	// Gate marks the internal elevation gate: entered from a step that needs a
	// privileged write, never walked through in the linear route.
	Gate bool
	// Terminal marks the last state. Nothing runs there to cancel.
	Terminal bool
	// Final marks a step after the numbered route: verification and done. Its
	// header names the step rather than counting it, because the design's screens
	// say "of 6" and a person should not be renumbered at the end.
	Final bool
}

// route is the order the wizard walks, and the only source of it. Gates are
// rows so the machine can enter them; Number and Total skip them.
var route = []Step{
	{ID: Readiness, Name: "readiness"},
	{ID: Bluetooth, Name: "bluetooth"},
	{ID: Provision, Name: "installing runtime"},
	{ID: Elevation, Name: "elevation", Gate: true},
	{ID: Token, Name: "token"},
	{ID: Pairing, Name: "pairing"},
	{ID: Register, Name: "connecting"},
	{ID: Verify, Name: "first message", Final: true},
	{ID: Done, Name: "done", Final: true, Terminal: true},
}

// Route returns the steps in walking order. The caller copies rather than
// assuming a length, so a later bead can add a step without hunting callers.
func Route() []Step {
	out := make([]Step, len(route))
	copy(out, route)
	return out
}

// StepFor looks an id up in the route.
func StepFor(id StepID) (Step, bool) {
	for _, s := range route {
		if s.ID == id {
			return s, true
		}
	}
	return Step{}, false
}

// Numbered reports whether a step appears in the header's count: the internal
// gate and the two steps after the route (verification, done) do not.
func (s Step) Numbered() bool { return !s.Gate && !s.Terminal && !s.Final }

// Number is the step's position among numbered steps, 1-based. A gate or Done
// has no number and reports false.
func (s Step) Number() (int, bool) {
	if !s.Numbered() {
		return 0, false
	}
	n := 0
	for _, r := range route {
		if !r.Numbered() {
			continue
		}
		n++
		if r.ID == s.ID {
			return n, true
		}
	}
	return 0, false
}

// Total is the number of numbered steps, derived from the route rather than
// written down beside it.
func Total() int {
	n := 0
	for _, s := range route {
		if s.Numbered() {
			n++
		}
	}
	return n
}

// Header is the status-line form, "step 4 of 6 - token". sep is the tier's
// separator glyph, so mono draws "-" without a second format string.
func (s Step) Header(sep string) string {
	if n, ok := s.Number(); ok {
		return fmt.Sprintf("step %d of %d %s %s", n, Total(), sep, s.Name)
	}
	return s.Name
}

// Next is the numbered step after id. It skips gates and reports false at Done.
func Next(id StepID) (Step, bool) {
	seen := false
	for _, s := range route {
		if s.Gate {
			continue
		}
		if seen {
			return s, true
		}
		if s.ID == id {
			seen = true
		}
	}
	return Step{}, false
}

// Prev is the numbered step before id. It skips gates and reports false at the
// start.
func Prev(id StepID) (Step, bool) {
	var prev Step
	in := false
	for _, s := range route {
		if s.Gate {
			continue
		}
		if s.ID == id {
			return prev, in
		}
		prev, in = s, true
	}
	return Step{}, false
}
