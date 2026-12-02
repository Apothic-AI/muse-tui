package wizard

// The seven-day window (wizard.md section 3): an outside acceptance wall.
//
// VerifiedFreshFor is read in resume.go's Verify case and, before this file, appeared
// in no test anywhere in the repo; the sentence "The last live check is more than a
// week old" was asserted nowhere. A shipped safety promise with no assertion is a
// promise nobody can tell is still kept. What it promises: a verification a week old
// stops being trusted, and the person is TOLD why rather than silently demoted.
//
// What this deliberately does NOT do: it does not read a real clock or open a socket.
// The decision is a pure function of (recorded evidence, facts) - the package says so
// in its own header - so the wall writes the facts down, including a clock it
// controls. That is the only way to stand on both sides of a seven-day boundary in one
// run without waiting a week or shaving the window. Nothing here claims a device was
// verified; every case is about what happens when the record cannot be trusted.
//
// "The screen" here is Outcome.Sentence, the sentence a session hands the screen. This
// package never renders a frame, so the clause asserts the words and not the layout.
//
// The other side of "fresh" is asserted here too, since swarm-z1hj closed: a timestamp
// in the FUTURE is not fresh either. It arrived from resume_expiry_wall_test.go by
// MOVING, in the commit that fixed it, so there was never a moment with two copies.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// freshDoc is a document whose verification was recorded at verifiedAt, with the
// transport and mode the caller names. It walks the route like the wizard would, so
// the document is one the app could actually have written.
func freshDoc(verifiedAt *time.Time, transport, mode string) Document {
	d := docThrough(Verify)
	ev := StepEvidence{Transport: transport}
	if verifiedAt != nil {
		ev.At = *verifiedAt
		ev.VerifiedAt = verifiedAt
	}
	d.Evidence[Verify] = ev
	// docThrough(Verify) stops BEFORE recording the step, so the document would not
	// claim it at all and Resume would skip the step it is meant to re-check. A
	// fixture that never claims the step measures nothing.
	if verifiedAt != nil {
		d.Complete(Verify, *verifiedAt)
	}
	d.Mode = mode
	return d
}

// TestVerificationIsTrustedForSevenDaysAndNotAfter walks both sides of the boundary the
// promise is stated over, then checks that the demotion is explained and recorded.
func TestVerificationIsTrustedForSevenDaysAndNotAfter(t *testing.T) {
	// The window is written here as a NUMBER, not read from the product, and compared
	// once - the same shape as the future tolerance below, for the same reason: a
	// clause that reads the boundary cannot notice the boundary moving. This one is the
	// promise the whole file exists for, and its own name says "SevenDays", so reading
	// the constant made the file contradict itself.
	const sevenDays = 7 * 24 * time.Hour
	if VerifiedFreshFor != sevenDays {
		t.Fatalf("VerifiedFreshFor is %s, and this clause asserts the promise of %s: "+
			"changing the window is a product decision, so the number here has to move with it",
			VerifiedFreshFor, sevenDays)
	}
	base := at(3)
	stale := base.Add(sevenDays + time.Nanosecond)

	// The boundary, in nanoseconds: the window is "at most seven days", so exactly
	// seven days is inside it and a nanosecond past is not.
	cases := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"one nanosecond inside the window", base.Add(sevenDays - time.Nanosecond), true},
		{"exactly seven days", base.Add(sevenDays), true},
		{"one nanosecond past seven days", stale, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := freshDoc(&base, "real", "real")
			ok, issue := d.Trusted(Verify, factsOK(c.now))
			if ok != c.want {
				if c.want {
					t.Fatalf("a verification %s old was not trusted: %q", c.now.Sub(base), issue.Sentence)
				}
				t.Fatalf("a verification %s old is still trusted, so the seven day window is not enforced", c.now.Sub(base))
			}
		})
	}

	// What the person is told when it expires: a sentence about the time, naming the
	// step, not a silent demotion.
	d := freshDoc(&base, "real", "real")
	ok, issue := d.Trusted(Verify, factsOK(stale))
	if ok || issue == nil {
		t.Fatalf("the stale verification was trusted, or refused with no explanation")
	}
	if !strings.Contains(issue.Sentence, "more than a week old") {
		t.Errorf("the refusal says %q; the promise is that the person is told the check is more than a week old", issue.Sentence)
	}
	if issue.Step != Verify {
		t.Errorf("the refusal names step %q, want %q: the person needs to know which step to repeat", issue.Step, Verify)
	}

	// A mock reply is never verification, however fresh. This is the contrast that
	// keeps the window honest: time is not what makes evidence good.
	mock := freshDoc(&base, "real", "mock")
	if ok, issue := mock.Trusted(Verify, factsOK(base)); ok {
		t.Fatalf("a fresh mock verification was trusted, so a rehearsal would read as a device check")
	} else if !strings.Contains(strings.ToLower(issue.Sentence), "mock") {
		t.Errorf("the mock refusal says %q; it must name the mock reply as the reason", issue.Sentence)
	}
	// Same for a record whose transport was not the live link.
	notLive := freshDoc(&base, "mock", "real")
	if ok, _ := notLive.Trusted(Verify, factsOK(base)); ok {
		t.Fatalf("evidence recorded on a mock transport was trusted")
	}

	// Resume: the losing steps leave Completed, so what is saved is what was verified.
	// A demotion that leaves the record claiming completion is the .47-class bug one
	// layer up.
	staleDoc := freshDoc(&base, "real", "real")
	out, exp := staleDoc.Resume(factsOK(stale))
	if exp.Step != Verify {
		t.Errorf("resume starts at %q, want %q: a stale verification sends the person back to the check", exp.Step, Verify)
	}
	if exp.Issue == nil || !strings.Contains(exp.Issue.Sentence, "more than a week old") {
		t.Errorf("resume carries no week-old explanation for the screen: %+v", exp.Issue)
	}
	for _, id := range out.Completed {
		if id == Verify {
			t.Errorf("the demoted document still claims %q is completed, so a save would record a verification that no longer holds", id)
		}
	}
	// The steps that still hold are kept: a demotion is a cut, not a wipe.
	if !out.Has(Bluetooth) || !out.Has(Register) {
		t.Errorf("the demotion discarded steps whose evidence still holds: completed=%v", out.Completed)
	}

	// And the screen: what a session hands the person when they reopen a stale wizard.
	store := Store{Path: filepath.Join(t.TempDir(), "wizard.json")}
	if err := store.Save(freshDoc(&base, "real", "real")); err != nil {
		t.Fatalf("saving the stale document: %v", err)
	}
	_, outcome, err := Open(store, factsOK(stale))
	if err != nil {
		t.Fatalf("opening the stale document: %v", err)
	}
	if outcome.Step != Verify {
		t.Errorf("the reopened wizard starts at %q, want %q", outcome.Step, Verify)
	}
	if !strings.Contains(outcome.Sentence, "more than a week old") {
		t.Errorf("the reopened wizard tells the person %q; the promise is that the reason survives to the screen", outcome.Sentence)
	}
}

// A verification timestamped in the FUTURE is not fresh (swarm-z1hj).
//
// The week-long window asks "how old is it", which is a comparison in one direction: a
// future timestamp has negative age, so it was never older than the window and read as
// trusted - in the dangerous direction. A document copied from another machine,
// restored from a backup, or written by a clock that ran ahead proved a device check
// that never happened.
//
// The tolerance is 60 seconds of skew, because that is clock slew between two readings
// of one machine's clock; beyond it the record cannot have come from this clock doing
// that check. The boundary is asserted in both directions, to the nanosecond.
func TestAFutureVerificationIsNotFresh(t *testing.T) {
	// The tolerance is written here as a NUMBER, not read from the product, and then
	// compared once. A clause that reads the boundary cannot notice the boundary
	// moving: widening VerifiedFutureTolerance to a week would keep every case below
	// green while the promise silently swallowed a copied record from last Tuesday.
	// The number has to move deliberately, in the open, and in two files.
	const tolerance = 60 * time.Second
	if VerifiedFutureTolerance != tolerance {
		t.Fatalf("VerifiedFutureTolerance is %s, and this clause asserts the ruling of %s: "+
			"widening it is a product decision, so the number here has to move with it",
			VerifiedFutureTolerance, tolerance)
	}
	base := at(3)
	// The record is stamped `base`; `now` is the clock reading it. A clock EARLIER than
	// the record is what makes the record future-dated.
	cases := []struct {
		name  string
		now   time.Time
		want  bool
		issue string
	}{
		{"a day in the future", base.Add(-24 * time.Hour), false, "in the future"},
		{"one nanosecond past the tolerance", base.Add(-tolerance - time.Nanosecond), false, "in the future"},
		{"exactly the tolerance ahead", base.Add(-tolerance), true, ""},
		{"a second ahead (clock slew)", base.Add(-time.Second), true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := freshDoc(&base, "real", "real")
			ok, issue := d.Trusted(Verify, factsOK(c.now))
			if ok != c.want {
				if c.want {
					t.Fatalf("a record %s ahead of the clock was refused: %q", c.now.Sub(base).Abs(), issue.Sentence)
				}
				t.Fatalf("a record stamped %s in the FUTURE is trusted, so a copied document or a skewed clock reads as a verified device", c.now.Sub(base).Abs())
			}
			if c.want {
				return
			}
			if issue == nil {
				t.Fatal("the future-dated record was refused with no explanation")
			}
			if issue.Step != Verify {
				t.Errorf("the refusal names step %q, want %q: the person needs to know which step to repeat", issue.Step, Verify)
			}
			// Its own reason: nothing is known about this record's age, so the week-old
			// sentence would be false. What the person can act on is the clock.
			if strings.Contains(issue.Sentence, "more than a week old") {
				t.Errorf("the refusal reuses the week-old sentence (%q) for a record that is not old at all", issue.Sentence)
			}
			if !strings.Contains(issue.Sentence, c.issue) {
				t.Errorf("the refusal says %q; the promise is that it names the timestamp being in the future", issue.Sentence)
			}
			if !strings.Contains(issue.Sentence, "clock") {
				t.Errorf("the refusal says %q; the thing the person can act on is this machine's clock", issue.Sentence)
			}
		})
	}

	// A record with no time on it is its own case too, and not "a week old".
	{
		d := freshDoc(nil, "real", "real")
		d.Complete(Verify, base) // Complete stamps At, so strip the time afterwards
		d.Evidence[Verify] = StepEvidence{Transport: "real"}
		ok, issue := d.Trusted(Verify, factsOK(base))
		if ok {
			t.Fatal("a verification with no timestamp was trusted")
		}
		if issue == nil || strings.Contains(issue.Sentence, "more than a week old") {
			t.Errorf("an undated record is refused as a week old: %+v", issue)
		}
	}

	// The demotion is the same cut expiry makes: Resume drops the losing step from
	// Completed, keeps the steps whose evidence holds, and hands the reason to the
	// screen. A future timestamp must not be able to leave Completed claiming a check
	// it cannot support.
	future := base.Add(24 * time.Hour)
	saved := freshDoc(&future, "real", "real")
	out, exp := saved.Resume(factsOK(base))
	if exp.Step != Verify {
		t.Errorf("resume starts at %q, want %q", exp.Step, Verify)
	}
	if exp.Issue == nil || !strings.Contains(exp.Issue.Sentence, "in the future") {
		t.Errorf("resume carries no future-clock explanation for the screen: %+v", exp.Issue)
	}
	for _, id := range out.Completed {
		if id == Verify {
			t.Errorf("the demoted document still claims %q is completed, so a save would record a verification the timestamp cannot support", id)
		}
	}
	if !out.Has(Bluetooth) || !out.Has(Register) {
		t.Errorf("the demotion discarded steps whose evidence still holds: completed=%v", out.Completed)
	}

	// And the screen: the reason survives to a person reopening the wizard.
	store := Store{Path: filepath.Join(t.TempDir(), "wizard.json")}
	if err := store.Save(freshDoc(&future, "real", "real")); err != nil {
		t.Fatalf("saving the future-dated document: %v", err)
	}
	_, outcome, err := Open(store, factsOK(base))
	if err != nil {
		t.Fatalf("opening the future-dated document: %v", err)
	}
	if outcome.Step != Verify {
		t.Errorf("the reopened wizard starts at %q, want %q", outcome.Step, Verify)
	}
	if !strings.Contains(outcome.Sentence, "in the future") {
		t.Errorf("the reopened wizard tells the person %q; the sentence must name the timestamp, not the record's age", outcome.Sentence)
	}
}
