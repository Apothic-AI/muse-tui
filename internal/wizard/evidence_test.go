package wizard

// The ladder (swarm-erj.57). Every combination the status call can produce is in
// the table, because this decision is the one that either nags a linked person or
// strands an unlinked one.

import (
	"errors"
	"strings"
	"testing"
)

func TestClassifyEveryStatusCombination(t *testing.T) {
	failed := errors.New("connection refused")
	cases := []struct {
		name   string
		status Status
		want   Level
		open   StepID
	}{
		{
			name:   "real, paired, registered, node id",
			status: Status{Transport: "real", Paired: true, Registered: true, NodeID: "a1b2c3"},
			want:   LevelLinked,
			open:   "", // nothing to open
		},
		{
			name:   "real, paired, registered, no node id",
			status: Status{Transport: "real", Paired: true, Registered: true},
			want:   LevelPairedNotRegistered,
			open:   Register,
		},
		{
			name:   "real, paired, not registered",
			status: Status{Transport: "real", Paired: true, Registered: false},
			want:   LevelPairedNotRegistered,
			open:   Register,
		},
		{
			name:   "real, paired, transport not started",
			status: Status{Transport: "real", Paired: true, Detail: "real transport, not started"},
			want:   LevelTransportNotStarted,
			open:   Register,
		},
		{
			name:   "real, not paired",
			status: Status{Transport: "real"},
			want:   LevelUnlinked,
			open:   Readiness,
		},
		{
			name:   "real, not paired, service says not connected",
			status: Status{Transport: "real", Detail: "service reports not connected"},
			want:   LevelUnlinked,
			open:   Readiness,
		},
		{
			name:   "status call failed",
			status: Status{Transport: "real", Err: failed},
			want:   LevelUnlinked,
			open:   Readiness,
		},
		{
			name:   "status call failed while the launch mode is real",
			status: Status{Mode: "real", Err: failed},
			want:   LevelUnlinked,
			open:   Readiness,
		},
		{
			name:   "mock transport, whatever it claims",
			status: Status{Transport: "mock", Paired: true, Registered: true, NodeID: "x"},
			want:   LevelMock,
			open:   Readiness,
		},
		{
			name:   "mock announced by the launch mode only",
			status: Status{Mode: "mock"},
			want:   LevelMock,
			open:   Readiness,
		},
		{
			name:   "no answer at all",
			status: Status{},
			want:   LevelUnlinked,
			open:   Readiness,
		},
	}
	for _, tc := range cases {
		got := Classify(tc.status)
		if got != tc.want {
			t.Errorf("%s: Classify = %s, want %s", tc.name, got, tc.want)
			continue
		}
		step, ok := OpeningStep(got)
		if tc.open == "" {
			if ok {
				t.Errorf("%s: OpeningStep = %s, true; a linked machine opens nothing", tc.name, step)
			}
			continue
		}
		if !ok || step != tc.open {
			t.Errorf("%s: OpeningStep = %s, %t; want %s, true", tc.name, step, ok, tc.open)
		}
	}
}

// Only L3 may be called linked, and only L3 says so in words.
func TestOnlyL3IsCalledLinked(t *testing.T) {
	for _, l := range []Level{LevelUnlinked, LevelTransportNotStarted, LevelPairedNotRegistered, LevelMock} {
		if l.Linked() {
			t.Fatalf("%s reports Linked", l)
		}
		// The word, not the substring: "unlinked" is the honest word for L0 and it
		// contains "linked". What may not appear is a claim.
		if hasWord(l.LinkWords(), "linked") {
			t.Fatalf("%s claims to be linked: %q", l, l.LinkWords())
		}
	}
	if !LevelLinked.Linked() {
		t.Fatal("L3 is not Linked")
	}
	if got := LevelLinked.LinkWords(); !strings.Contains(got, "registered") {
		t.Fatalf("L3's header %q does not name the fact that makes it L3", got)
	}
}

// hasWord reports whether s carries word as a whole word.
func hasWord(s, word string) bool {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z')
	})
	for _, f := range fields {
		if f == word {
			return true
		}
	}
	return false
}

// The startup rule: below L3 in real mode it opens; in mock it never does; and it
// never opens twice.
func TestAutoOpenRules(t *testing.T) {
	if step, open := ShouldAutoOpen(LevelMock, false); open {
		t.Fatalf("mock auto-opened at %s: mock is the developer path and would trap them", step)
	}
	if step, open := ShouldAutoOpen(LevelLinked, false); open {
		t.Fatalf("a linked machine auto-opened at %s: that is the nag", step)
	}
	for _, l := range []Level{LevelUnlinked, LevelTransportNotStarted, LevelPairedNotRegistered} {
		if _, open := ShouldAutoOpen(l, false); !open {
			t.Fatalf("%s did not auto-open in real mode", l)
		}
		if step, open := ShouldAutoOpen(l, true); open {
			t.Fatalf("%s auto-opened twice (at %s)", l, step)
		}
	}
}

// A finished turn that says "not paired" is a failure, not an answer: muse-core
// streams that message and still answers end_turn.
func TestNotPairedReplyIsAFailure(t *testing.T) {
	yes := []struct{ stop, body string }{
		{"end_turn", "This machine is not paired with Muse."},
		{"end_turn", "NOT PAIRED"},
		{" end_turn ", "link: not paired"},
	}
	for _, c := range yes {
		if !NotPairedReply(c.stop, c.body) {
			t.Errorf("%q/%q was not treated as a not-paired failure", c.stop, c.body)
		}
	}
	no := []struct{ stop, body string }{
		{"end_turn", "Hello back from the mock."},
		{"cancelled", "not paired"},
		{"", "not paired"},
		{"end_turn", "the phrase does not appear"},
	}
	for _, c := range no {
		if NotPairedReply(c.stop, c.body) {
			t.Errorf("%q/%q was treated as a not-paired failure", c.stop, c.body)
		}
	}
}
