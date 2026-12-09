package wizard

// S5 and S6: registration and live verification (docs/design/wizard.md section 4;
// swarm-erj.61).
//
// This is the step that makes the wizard's promise real, so the rules are the
// strict kind: a success requires all four facts, a reply that says it is not
// paired is a failure rather than a reply, and a stream that stopped mid-sentence
// is reported with how much arrived instead of being presented as an answer.
//
// Everything here is a pure function over facts and reply text. The screen draws
// it; nothing in this file knows what a terminal is.

import (
	"strings"
	"time"
)

// RegistrationFacts is what link/status said, plus why it said nothing when it
// could not be read.
type RegistrationFacts struct {
	Transport  string // "real" / "mock"
	Paired     bool
	Registered bool
	NodeID     string
	MuseName   string
	// Detail is the service's own explanation when it has one - the read that
	// failed, or the durable state this account cannot read.
	Detail string
	// ReadErr is why the link could not be read, when the status call failed.
	// It is NOT "not paired": a failed read says nothing about pairing, and a
	// screen that turned it into "Missing: a pairing" sent people to re-pair a
	// machine whose only problem was that nothing answered (swarm-c8b4).
	ReadErr string
	// Mock is true when the transport is the rehearsal, whatever Paired claims: a
	// mock status that reports a pairing is a mock status, not a link.
	Mock bool
}

// RegPhase is where registration stands, in the order the screen lists it.
type RegPhase int

const (
	// RegTalking: the status call has not answered yet.
	RegTalking RegPhase = iota
	// RegRegistering: paired, waiting for the service to register this machine.
	RegRegistering
	// RegReady: all four facts hold, so the session is opening now.
	RegReady
	// RegBlocked: something is missing that waiting will not fix.
	RegBlocked
)

// Registration is S5's data: the phase, what is missing, and the words for both.
type Registration struct {
	Phase   RegPhase
	Missing []string // each absent fact, in the design's own words
	Ready   bool
	Node    string
	Muse    string
	// Blocked is why no amount of waiting will help, when that is the case.
	Blocked string
}

// The transport vocabulary, declared once so a rule can be asserted over the SET
// rather than over one spelling (swarm-jrzb).
//
// "service" is the flagless default since swarm-erj.45: the core answers real Muse
// over the musegadget service socket, and the direct Link ("real") is the developer
// fallback a person asks for with a flag. A qualification that tested for "real"
// therefore denied the ordinary production path - the app answered Muse and its own
// wizard said Muse could not see the machine.
const (
	TransportMock    = "mock"
	TransportService = "service"
	TransportReal    = "real"
)

// Transports is the set the product can launch with, in one place. A guard walks it,
// so adding a transport to the app fails a test until it is classified here.
func Transports() []string {
	return []string{TransportMock, TransportService, TransportReal}
}

// Live reports whether a transport is a live link to Muse: the service socket or the
// direct Link, never the mock and never an empty or unknown value. "Live" is the
// word the product uses for this (see the resume checks and the live tag), and it is
// the qualification registration needs - not "real", which names one of the two.
func Live(transport string) bool {
	switch strings.ToLower(strings.TrimSpace(transport)) {
	case TransportService, TransportReal:
		return true
	}
	return false
}

// RegistrationOf decides the phase from the four facts, and never upgrades a
// missing one. A mock status is never ready: mock reports paired:false by
// construction, and a rehearsal that "registered" would be the exact claim .62
// exists to prevent.
func RegistrationOf(f RegistrationFacts) Registration {
	r := Registration{Node: f.NodeID, Muse: f.MuseName}
	if f.Mock || strings.EqualFold(strings.TrimSpace(f.Transport), TransportMock) {
		r.Phase = RegBlocked
		r.Blocked = "this is a mock link, so registration cannot happen here"
		r.Missing = []string{"a live link to Muse"}
		return r
	}
	if !Live(f.Transport) {
		// "A live link to Muse", not "a real transport": the service socket is the
		// flagless default and it IS live, so naming "real" would send a person
		// looking for a flag that is now the developer fallback.
		r.Phase = RegBlocked
		r.Missing = append(r.Missing, "a live link to Muse")
		r.Blocked = "the link is not live, so Muse cannot see this machine"
		return r
	}
	if strings.TrimSpace(f.ReadErr) != "" {
		// No answer is not a negative answer. The reason is carried verbatim so
		// the screen can say what failed instead of guessing at a pairing.
		r.Phase = RegBlocked
		r.Missing = append(r.Missing, "a reading of this machine's link")
		r.Blocked = "the link status could not be read: " + strings.TrimSpace(f.ReadErr)
		return r
	}
	if !f.Paired {
		r.Phase = RegBlocked
		r.Missing = append(r.Missing, "a pairing")
		if d := strings.TrimSpace(f.Detail); d != "" {
			// The service's own reason, verbatim: the durable-state read that fails
			// for this account is the case the bead names, and paraphrasing it would
			// lose the one detail a person can act on.
			r.Blocked = d
		} else {
			r.Blocked = "this machine is not paired yet"
		}
		return r
	}
	if !f.Registered {
		r.Phase = RegRegistering
		r.Missing = append(r.Missing, "registration")
		return r
	}
	if strings.TrimSpace(f.NodeID) == "" {
		// Registered without a node id is a defect to show, not a success to claim:
		// the id is what Muse knows this machine by.
		r.Phase = RegBlocked
		r.Missing = append(r.Missing, "a node id")
		r.Blocked = "the service says this machine is registered but gave no node id"
		return r
	}
	r.Phase = RegReady
	r.Ready = true
	return r
}

// RegisterBound is the SDK's own registration deadline (ten seconds). It is a
// fact about the service, which is why it lives here rather than in a frame.
const RegisterBound = 10 * time.Second

// hello is the fixed message verification sends. It is not configurable: a
// verification whose text the caller chose is a verification of the caller.
const HelloMessage = "hello Muse"

// VerifyOutcome is how one verification attempt ended.
type VerifyOutcome string

const (
	// VerifyOk: a non-empty reply, end_turn, and the four facts still true.
	VerifyOk VerifyOutcome = "verified"
	// VerifyNoReply: nothing arrived inside the bound.
	VerifyNoReply VerifyOutcome = "no-reply"
	// VerifySaysNotPaired: the reply itself says the link is not paired.
	VerifySaysNotPaired VerifyOutcome = "says-not-paired"
	// VerifyDropped: the stream stopped before the turn ended.
	VerifyDropped VerifyOutcome = "stream-dropped"
	// VerifyEmpty: the turn ended with no text at all.
	VerifyEmpty VerifyOutcome = "empty-reply"
	// VerifyFactsLost: the reply arrived but a fact stopped holding afterwards.
	VerifyFactsLost VerifyOutcome = "facts-lost"
	// VerifyStillWaiting: the bound expired and nothing has arrived - yet. It is
	// deliberately NOT a verdict: a timeout is the absence of an answer, and saying
	// "not verified" would turn "I have not heard back" into "it is broken". A reply
	// that arrives later replaces this outcome with whatever it actually proves
	// (swarm-utk1).
	VerifyStillWaiting VerifyOutcome = "still-waiting"
)

// VerifyVocabulary is every outcome, next to the sentences that describe them.
//
// It exists so a caller can iterate the vocabulary instead of remembering it: the
// guard that keeps a frame's promises tied to its sentence reads THIS list, so an
// outcome added here without a frame that draws what its sentence claims fails there
// rather than shipping (swarm-9x62).
func VerifyVocabulary() []VerifyOutcome {
	return []VerifyOutcome{
		VerifyOk, VerifyNoReply, VerifySaysNotPaired, VerifyDropped,
		VerifyEmpty, VerifyFactsLost, VerifyStillWaiting,
	}
}

// VerifyReply is what one attempt produced.
type VerifyReply struct {
	Body       string
	StopReason string
	Chars      int
	Elapsed    time.Duration
	Facts      RegistrationFacts
}

// CheckVerify decides the outcome. The order matters: a body that says it is not
// paired is a failure even when the turn ended cleanly, because a Muse that says
// "not paired" answered a different question than the one asked.
//
// A reply that arrives AFTER the bound is judged on what it says, not on when it
// arrived: the bound exists to stop the app waiting, and the attempt's outcome is
// the reply's to decide (swarm-utk1). Elapsed is deliberately not consulted here.
func CheckVerify(r VerifyReply) VerifyOutcome {
	body := strings.ToLower(strings.TrimSpace(r.Body))
	if body != "" && (strings.Contains(body, "not paired") ||
		strings.Contains(body, "is not linked") ||
		strings.Contains(body, "no link")) {
		return VerifySaysNotPaired
	}
	if strings.EqualFold(strings.TrimSpace(r.StopReason), "cancelled") {
		return VerifyDropped
	}
	if body == "" {
		if strings.TrimSpace(r.StopReason) == "" {
			return VerifyNoReply
		}
		return VerifyEmpty
	}
	if !strings.EqualFold(strings.TrimSpace(r.StopReason), "end_turn") {
		return VerifyDropped
	}
	if RegistrationOf(r.Facts).Phase != RegReady {
		return VerifyFactsLost
	}
	return VerifyOk
}

// VerifyWords is one sentence per outcome, as parts: what happened, what to do,
// and what was kept. The screen joins them with its tier's separator, so a mono
// frame stays ASCII without this file knowing about tiers.
type VerifyWords struct {
	What string
	Do   string
	Kept string
	// Failure is false for the success outcome, which is drawn as evidence rather
	// than as a problem.
	Failure bool
}

// SentenceFor is the wording for an outcome. chars is the character count that
// arrived, used only by the dropped-stream case because "how much made it" is the
// one fact that tells a person whether to look at the network or at Muse.
func SentenceFor(outcome VerifyOutcome, chars int) VerifyWords {
	switch outcome {
	case VerifyOk:
		return VerifyWords{What: "Muse answered on this machine's own link"}
	case VerifyNoReply:
		return VerifyWords{
			What: "Muse did not answer in 60 seconds", Failure: true,
			Do:   "this is a network or firewall problem, not a pairing problem; check that HTTPS to Muse is allowed, then press r",
			Kept: "nothing was verified and the chat stays open in the shell",
		}
	case VerifySaysNotPaired:
		return VerifyWords{
			What: "Muse answered that this machine is not paired", Failure: true,
			Do:   "press p to pair again with the current token",
			Kept: "nothing was verified",
		}
	case VerifyDropped:
		// "arrived", not "of the reply": the count is of the text that reached the
		// screen, which can include a thought the core sent before the answer. The
		// number and the sentence have to name the same thing (swarm-v869).
		return VerifyWords{
			What: itoa(chars) + " characters arrived before the stream stopped", Failure: true,
			Do:   "press r to send the hello again",
			Kept: "nothing was verified and the partial text is still in the chat",
		}
	case VerifyEmpty:
		return VerifyWords{
			What: "Muse ended the turn without saying anything", Failure: true,
			Do:   "press r to send the hello again",
			Kept: "nothing was verified",
		}
	case VerifyFactsLost:
		return VerifyWords{
			What: "the reply arrived but this machine's link is no longer fully up", Failure: true,
			Do:   "press r to check the link again",
			Kept: "nothing was verified",
		}
	case VerifyStillWaiting:
		// A sentence about TIME. No verdict, no kept-nothing claim: the message may
		// still be answered, and the screen keeps the attempt where the person can see
		// it. Attention rather than failure, for the same reason.
		return VerifyWords{
			Failure: true,
			What:    "the reply had not arrived within " + itoa(int(VerifyBound/time.Second)) + " seconds",
			Do:      "the message may still be answered; press r to send the hello again, or keep waiting",
			Kept:    "the message is still in the chat and the attempt is still here",
		}
	}
	return VerifyWords{
		What: "verification did not run", Failure: true,
		Do:   "press r to send the hello",
		Kept: "nothing was verified",
	}
}

// VerifiedEvidence is the fact a successful verification records: when, and the
// four facts it held at the time. The timestamp is what the seven-day expiry in
// resume.go counts from.
func VerifiedEvidence(at time.Time, f RegistrationFacts) StepEvidence {
	return StepEvidence{
		At:         at,
		VerifiedAt: &at,
		Transport:  "real",
		Registered: f.Registered,
		NodeID:     f.NodeID,
	}
}
