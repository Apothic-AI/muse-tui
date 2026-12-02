//go:build wall

package wizard

// swarm-z1hj: a verification timestamped in the FUTURE is trusted.
//
// This is a debt ledger, not a slow test. It is RED today against the shipped code and
// it names the bead it is waiting on. When swarm-z1hj is fixed this file is DELETED and
// its assertion moves into resume_expiry_test.go in the same commit, so there is never
// a moment with two copies.

import (
	"testing"
	"time"
)

// TestAVerificationFromTheFutureIsNotFresh is the boundary IsZero does not cover: a
// clock skew, a restored backup, or a document copied from another machine.
//
// The seven-day boundary in resume_expiry_test.go treats "how old is it" as a
// comparison in one direction. A timestamp in the future is negative age, so it is
// never older than the window and reads as trusted - in the dangerous direction.
func TestAVerificationFromTheFutureIsNotFresh(t *testing.T) {
	base := at(3)
	future := base.Add(24 * time.Hour)
	d := freshDoc(&future, "real", "real")

	ok, issue := d.Trusted(Verify, factsOK(base))
	if ok {
		t.Fatalf("swarm-z1hj owes this: a verification timestamped %s in the FUTURE is trusted, so a skewed clock or a copied document reads as verified",
			future.Sub(base))
	}
	if issue == nil {
		t.Fatalf("the future-dated record was refused with no explanation")
	}
	if issue.Step != Verify {
		t.Errorf("the refusal names step %q, want %q", issue.Step, Verify)
	}
	// The week-old sentence would be false here: nothing is known about the record's
	// age, it is simply not a record this clock could have written.
	if contains(issue.Sentence, "more than a week old") {
		t.Errorf("the refusal reuses the week-old sentence (%q) for a record that is not old at all", issue.Sentence)
	}
	t.Logf("refusal sentence: %q", issue.Sentence)
}

// contains is strings.Contains under a name that does not earn an import in a file
// that otherwise needs none.
func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
