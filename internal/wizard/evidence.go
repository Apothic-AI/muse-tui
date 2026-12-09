package wizard

// The linked-state decision (docs/design/wizard.md section 2; swarm-erj.57).
//
// A wizard that guesses wrong either nags a linked person or strands an unlinked
// one, so the ladder is data and every rung is a fact muse-core reported - never a
// file that happens to exist. /var/lib/musegadget is root-owned and has exactly
// one reader (the musegadget service), so the status answer is the only evidence;
// a pairing file on disk proves nothing this client can see.
//
// This file decides; it does not render and does not probe. The probe supplies a
// Status, the shell supplies the mode, and the answer is a Level plus the step the
// wizard should open at.

import (
	"strings"
)

// Level is where this machine sits on the evidence ladder.
type Level int

const (
	// LevelUnlinked is L0: no pairing this client can see, or no answer at all.
	LevelUnlinked Level = iota
	// LevelTransportNotStarted is L1: a pairing exists, the live transport has
	// not started yet. It is the same screen as L2, one step earlier.
	LevelTransportNotStarted
	// LevelPairedNotRegistered is L2: the service reports a pairing; the Link
	// session has not registered.
	LevelPairedNotRegistered
	// LevelLinked is L3: a live transport (service or real, never mock), paired,
	// registered, and a node id. The only level that may be called linked.
	LevelLinked
	// LevelMock is M: the mock transport. Not a rung on the way up - a different
	// world, with no gadget by design.
	LevelMock
)

// String names the level the way the design does.
func (l Level) String() string {
	switch l {
	case LevelLinked:
		return "L3 linked-live"
	case LevelPairedNotRegistered:
		return "L2 paired, not registered"
	case LevelTransportNotStarted:
		return "L1 transport not started"
	case LevelMock:
		return "M mock"
	}
	return "L0 unlinked"
}

// Linked reports the one thing the word may be used for.
func (l Level) Linked() bool { return l == LevelLinked }

// Status is the evidence this client actually holds. Every field is something
// muse-core answered or the launch decided; nothing here is inferred from the
// filesystem.
type Status struct {
	// Transport is link/status's transport: "real", "mock", or empty when the
	// call did not answer.
	Transport string
	Paired    bool
	// Registered and NodeID are what complete L3.
	Registered bool
	NodeID     string
	// Detail is the status reply's own sentence. L1 is recognised by it.
	Detail string
	// Err is the status call's failure, if it failed. A failed call is L0: this
	// client has no evidence, and absence of evidence is not a pairing.
	Err error
	// Mode is the launch's transport mode ("real"/"mock") when it differs from
	// what the status reported, which happens when the core never answered.
	Mode string
}

// Classify puts the evidence on the ladder. The order is the design's: the
// strongest rung that the facts support, checked from L3 down.
func Classify(s Status) Level {
	mode := strings.ToLower(strings.TrimSpace(s.Transport))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(s.Mode))
	}
	if mode == "mock" {
		// Mock is decided before anything else: nothing observable in a mock run
		// is a fact about a device, so no rung above M can be reached from it.
		return LevelMock
	}
	if s.Err != nil {
		// The call failed. A pairing may well exist behind it, but this client
		// cannot see one, and "probably linked" is the guess that strands people.
		return LevelUnlinked
	}
	switch {
	case s.Paired && s.Registered && strings.TrimSpace(s.NodeID) != "":
		return LevelLinked
	case s.Paired && s.Registered:
		// Registered without a node id is not L3: the design's four facts are the
		// definition, and a registration with no identity is a defect to show,
		// not a success to claim.
		return LevelPairedNotRegistered
	case s.Paired:
		if strings.Contains(strings.ToLower(s.Detail), "not started") {
			return LevelTransportNotStarted
		}
		return LevelPairedNotRegistered
	}
	return LevelUnlinked
}

// Registered reports whether the service says this machine is registered over a
// live link - the wizard's exit condition.
//
// It is deliberately weaker than LevelLinked: L3 also requires a node id, and a
// service that answers registered:true with node_id:null (measured on this
// machine, 2026-12-09) would otherwise keep an auto-opened wizard on screen
// forever over a machine that is already talking to Muse. Registration is what
// the wizard exists to obtain; a missing node id is a fact to say, not a reason
// to hold the person inside a wizard (swarm-c8b4).
func Registered(s Status) bool {
	mode := strings.ToLower(strings.TrimSpace(s.Transport))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(s.Mode))
	}
	if s.Err != nil || !Live(mode) {
		return false
	}
	return s.Paired && s.Registered
}

// LinkWords is the header's own wording for a level. It is the only place the
// shell asks "what do I call this", so the header, the status line and the
// wizard cannot disagree.
func (l Level) LinkWords() string {
	switch l {
	case LevelLinked:
		return "real - paired - registered"
	case LevelPairedNotRegistered:
		return "real - paired - not registered"
	case LevelTransportNotStarted:
		return "real - not started"
	case LevelMock:
		return "mock"
	}
	return "unlinked"
}

// OpeningStep is where the wizard opens for a level. A level that needs no wizard
// reports false, so "the wizard did not open" and "it opened at step 1" can never
// be confused.
func OpeningStep(l Level) (StepID, bool) {
	switch l {
	case LevelLinked:
		// Nothing to do: opening a wizard over a working pairing is the nag.
		return "", false
	case LevelPairedNotRegistered, LevelTransportNotStarted:
		// Skip token and pairing: the service already reports a pairing, and
		// re-entering the token would risk replacing a working one.
		return Register, true
	case LevelMock:
		// Reachable from the rail, never on its own. It starts at the beginning
		// when a person asks for it: a rehearsal has nothing to skip.
		return Readiness, true
	}
	return Readiness, true
}

// ShouldAutoOpen is the startup rule: below L3 in real mode the wizard opens by
// itself; in mock it never does, because mock is the default developer path and
// everything is unlinked there - auto-opening would trap every developer in a
// flow they cannot complete. alreadyOpened makes it once per session: a wizard
// that reopens after a dismiss is a wizard nobody can dismiss.
func ShouldAutoOpen(l Level, alreadyOpened bool) (StepID, bool) {
	if alreadyOpened {
		return "", false
	}
	if l == LevelMock {
		return "", false
	}
	if l == LevelLinked {
		return "", false
	}
	return OpeningStep(l)
}

// NotPairedReply reports whether a finished turn is the link's own "not paired"
// message rather than an answer. muse-core streams LinkNotPaired as an agent
// message and still answers end_turn, so a caller that trusted the stop reason
// would present a failure as a success. The wizard must downgrade it to L0.
func NotPairedReply(stopReason, body string) bool {
	if !strings.EqualFold(strings.TrimSpace(stopReason), "end_turn") {
		return false
	}
	return strings.Contains(strings.ToLower(body), "not paired")
}
