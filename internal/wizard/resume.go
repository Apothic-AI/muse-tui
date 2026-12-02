package wizard

// Resume: wizard.md section 3's evidence re-check.
//
// The document's Step is a hint. Before trusting the step it recorded, resume
// re-verifies that step's evidence against the machine as it is NOW, and a failed
// re-check demotes the start point to the step that produced the evidence. This
// is what stops a stale wizard.json from claiming a machine is paired when the
// pair was removed, or that an adapter is powered when the radio is off.
//
// The checks are expressed over Facts, which the caller supplies. This package
// never opens D-Bus, never reads a socket and never shells out: .57/.60 own the
// real probes, and a mock run supplies mock facts. A resume decision can
// therefore be tested by writing the facts down, which is the only way to test
// every branch of a table like this one without a gadget.

import "time"

// VerifiedFreshFor is the wizard.md section 3 window: a live verification may be
// trusted for seven days.
const VerifiedFreshFor = 7 * 24 * time.Hour

// VerifiedFutureTolerance is how far a record's timestamp may be AHEAD of this
// machine's clock and still count as a record this clock could have written
// (swarm-z1hj).
//
// The window above asks "how old is it", which is a comparison in one direction: a
// timestamp in the future has a negative age, so it was never older than the window
// and read as trusted - in the dangerous direction, because a document copied from
// another machine, restored from a backup, or written by a clock that ran ahead
// defeats the freshness promise entirely.
//
// Small skew is clock slew between two readings of one machine's clock and stays
// trusted; beyond it the record cannot have come from this machine doing that check,
// which is exactly the case to refuse. An hour, not a nanosecond: a laptop that
// resumed from suspend, or NTP stepping the clock between the check and the save, can
// put a correct record slightly ahead of a later reading.
const VerifiedFutureTolerance = 60 * time.Second

// Facts is the machine as the caller observed it, at resume time.
//
// Every field is optional and its zero value means "could not be read", which the
// checks treat as a failed re-check, never as a pass: an unreadable adapter is not
// a powered one, and an unanswerable service is not a paired one.
type Facts struct {
	Now time.Time

	// S1.
	Adapter string
	Powered bool

	// S2.
	ManifestVersion string
	ServiceActive   bool

	// S3. The fingerprint the privileged step reports for the token it saved. The
	// app keeps no copy of the token, so this is the only thing to compare with.
	TokenFingerprint string

	// S4.
	Paired bool

	// S5.
	Registered bool

	// S6.
	VerifiedAt *time.Time
	Transport  string
}

// Issue is one failed re-check: the step that must run again, and the sentence a
// person reads. It is data so resume can be tested without a screen.
type Issue struct {
	Step     StepID
	Sentence string
}

// Expectation is one fully re-verified document: the step to start at, and the
// evidence that is still trusted.
type Expectation struct {
	Step    StepID
	Trusted []StepID
	Issue   *Issue
}

// Trusted reports whether id's recorded evidence still holds now.
//
// It is a pure function of (recorded evidence, facts), so a test can walk the
// whole truth table, and a resume can explain itself: the Issue it returns is
// the sentence the person will read.
func (d Document) Trusted(id StepID, f Facts) (bool, *Issue) {
	ev := d.Evidence[id]
	switch id {
	case Readiness, Done:
		return true, nil
	case Bluetooth:
		if f.Adapter != "" && f.Powered {
			return true, nil
		}
		return false, &Issue{id, "Bluetooth is not on: the adapter is not present or not powered"}
	case Provision:
		if f.ManifestVersion != "" && f.ManifestVersion == ev.ManifestVersion && f.ServiceActive {
			return true, nil
		}
		return false, &Issue{id, "The runtime changed or its service is not running"}
	case Token:
		// No token is kept, so the only re-check is the fingerprint the privileged
		// step reports for what it saved.
		if ev.Fingerprint != "" && f.TokenFingerprint != "" && ev.Fingerprint == f.TokenFingerprint {
			return true, nil
		}
		return false, &Issue{id, "The saved token does not match this pairing"}
	case Pairing:
		if f.Paired {
			return true, nil
		}
		return false, &Issue{id, "No pairing is present any more"}
	case Register:
		if f.Registered {
			return true, nil
		}
		return false, &Issue{id, "This machine is not registered with Muse any more"}
	case Verify:
		// A mock reply is never verification: it proves the app works, not the device.
		if d.Mode == "mock" || (ev.Transport != "" && ev.Transport != "real") {
			return false, &Issue{id, "The last check was a mock reply, so nothing was verified on a device"}
		}
		at := ev.At
		if ev.VerifiedAt != nil {
			at = *ev.VerifiedAt
		}
		if at.IsZero() {
			// A record with no time on it is not fresh either, and "a week old" would
			// be a claim about a number that is not there.
			return false, &Issue{id, "The last check has no time recorded, so this screen cannot tell how old it is"}
		}
		if f.Now.Sub(at) > VerifiedFreshFor {
			return false, &Issue{id, "The last live check is more than a week old"}
		}
		if ahead := at.Sub(f.Now); ahead > VerifiedFutureTolerance {
			// Its own reason, because the remedy is the same (check again) but the
			// thing to act on is different: this clock or this record is wrong, and
			// nothing is known about the check's age.
			return false, &Issue{id,
				"The last check is stamped " + ahead.Round(time.Second).String() +
					" in the future, so it did not come from this machine's clock; check this machine's clock and run the check again"}
		}
		if f.Transport != "" && f.Transport != "real" {
			return false, &Issue{id, "The link is not live, so a new check is needed"}
		}
		return true, nil
	}
	return false, nil
}

// Resume is the start point for this document. For an empty document that is S0.
//
// It walks the completed steps in route order and stops at the first one whose
// evidence no longer holds, returning that step and the sentence explaining why.
// Every later step is then not trusted either: a document cannot prove a pairing
// if it cannot prove the adapter it paired from. The returned document has the
// losing steps removed from Completed, so what is saved is what was verified.
func (d Document) Resume(f Facts) (Document, Expectation) {
	exp := Expectation{Step: NextUncompleted(d)}
	for _, s := range route {
		if !d.Has(s.ID) || s.Gate {
			continue
		}
		ok, issue := d.Trusted(s.ID, f)
		if !ok {
			exp.Step = s.ID
			exp.Issue = issue
			out := d.trustedUpTo(s.ID)
			return out, exp
		}
		exp.Trusted = append(exp.Trusted, s.ID)
	}
	// A cancellation is a fact, not an absence. Resume starts at the step the
	// person cancelled on and carries the sentence naming what was left, so a
	// cancelled wizard never looks like a first run.
	//
	// But the cancellation only decides the start point while it is the furthest
	// thing that is true. If the document also proves a later step, the person
	// picked the wizard up again after cancelling; starting them at the old cancel
	// point would repeat work they already did, and saying "nothing was paired"
	// would be false. History is not a place to stand.
	//
	// "Later" is measured against the steps actually completed, not against the
	// next uncompleted one. The distinction is the internal gate: a gate records no
	// completion of its own, so comparing with NextUncompleted would skip over it
	// and let a cancel at G1 be superseded by a Token step the gate never granted.
	if d.Cancel == nil || d.Cancel.Step == Done {
		return d, exp
	}
	if _, ok := StepFor(d.Cancel.Step); !ok {
		d.Cancel = nil
		return d, exp
	}
	furthest := -1
	for _, id := range d.Completed {
		if i := routeIndex(id); i > furthest {
			furthest = i
		}
	}
	if furthest >= routeIndex(d.Cancel.Step) {
		return d, exp
	}
	out := d.trustedUpTo(d.Cancel.Step)
	exp.Step = d.Cancel.Step
	exp.Issue = &Issue{Step: d.Cancel.Step, Sentence: d.Cancel.ResumeSentence()}
	return out, exp
}

// trustedUpTo copies d keeping only completed steps before id.
func (d Document) trustedUpTo(id StepID) Document {
	out := d
	out.Completed = nil
	for _, s := range route {
		if s.ID == id {
			out.Step = id
			break
		}
		if d.Has(s.ID) {
			out.Completed = append(out.Completed, s.ID)
		}
	}
	return out
}

// NextUncompleted is the first numbered step in the route that has no record of
// completion, or Done when every one of them does.
func NextUncompleted(d Document) StepID {
	for _, s := range route {
		if s.Gate || s.Terminal {
			continue
		}
		if !d.Has(s.ID) {
			return s.ID
		}
	}
	return Done
}

// routeIndex is a step's position in the route, or len(route) for an id that is
// not in it. It orders a cancel against the steps whose evidence holds: a cancel
// on an earlier step says nothing about a later one that is proven.
func routeIndex(id StepID) int {
	for i, s := range route {
		if s.ID == id {
			return i
		}
	}
	return len(route)
}
