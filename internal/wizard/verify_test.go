package wizard

// S5/S6's rules (swarm-erj.61). The bead's acceptance list, as tests.

import (
	"strings"
	"testing"
	"time"
)

// regReady is the one facts set that may be ready.
func regReady() RegistrationFacts {
	return RegistrationFacts{Transport: "real", Paired: true, Registered: true, NodeID: "homelink-a1b2c3"}
}

// Only all four facts yield ready; each missing fact yields its named state.
func TestRegistrationTable(t *testing.T) {
	cases := []struct {
		name    string
		facts   RegistrationFacts
		phase   RegPhase
		ready   bool
		missing string
	}{
		{"all four", regReady(), RegReady, true, ""},
		{"no transport", RegistrationFacts{Paired: true, Registered: true, NodeID: "n"}, RegBlocked, false, "a live link to Muse"},
		{"mock transport", RegistrationFacts{Transport: "mock", Paired: true, Registered: true, NodeID: "n"}, RegBlocked, false, "a live link to Muse"},
		{"not paired", RegistrationFacts{Transport: "real", Registered: true, NodeID: "n"}, RegBlocked, false, "a pairing"},
		{"not registered", RegistrationFacts{Transport: "real", Paired: true, NodeID: "n"}, RegRegistering, false, "registration"},
		{"no node id", RegistrationFacts{Transport: "real", Paired: true, Registered: true}, RegBlocked, false, "a node id"},
	}
	for _, c := range cases {
		got := RegistrationOf(c.facts)
		if got.Phase != c.phase {
			t.Errorf("%s: phase %v, want %v", c.name, got.Phase, c.phase)
		}
		if got.Ready != c.ready {
			t.Errorf("%s: ready %v, want %v", c.name, got.Ready, c.ready)
		}
		if c.missing != "" && !strings.Contains(strings.Join(got.Missing, " "), c.missing) {
			t.Errorf("%s: missing %v does not name %q", c.name, got.Missing, c.missing)
		}
	}
}

// A mock status that claims everything still cannot be ready, and its reason says
// why in words a person can act on.
func TestAMockStatusIsNeverReady(t *testing.T) {
	facts := RegistrationFacts{Transport: "mock", Paired: true, Registered: true, NodeID: "n", Mock: true}
	got := RegistrationOf(facts)
	if got.Ready {
		t.Fatal("a mock status was accepted as ready")
	}
	if !strings.Contains(got.Blocked, "mock") {
		t.Fatalf("the block sentence does not say mock: %q", got.Blocked)
	}
}

// The service's own reason survives verbatim: the durable-state read that fails for
// this account is the case the bead names, and paraphrasing it would lose the one
// detail a person can act on.
func TestBlockedCarriesTheServiceDetail(t *testing.T) {
	facts := RegistrationFacts{
		Transport: "real",
		Detail:    "Can't access /var/lib/musegadget/pairing.json; run this with sudo.",
	}
	got := RegistrationOf(facts)
	if got.Blocked != facts.Detail {
		t.Fatalf("blocked %q, want the service's own sentence", got.Blocked)
	}
}

// A reply that says it is not paired is a failure, never a reply.
func TestAReplySayingNotPairedIsAFailure(t *testing.T) {
	for _, body := range []string{
		"I'm not paired to a Muse yet.",
		"This machine is not linked.",
		"there is no link here",
	} {
		got := CheckVerify(VerifyReply{Body: body, StopReason: "end_turn", Facts: regReady()})
		if got != VerifySaysNotPaired {
			t.Errorf("%q: outcome %v, want %v", body, got, VerifySaysNotPaired)
		}
		words := SentenceFor(got, len(body))
		if !words.Failure {
			t.Errorf("%q: the sentence is not a failure", body)
		}
		if !strings.Contains(words.Do, "p") {
			t.Errorf("%q: the next action does not offer p: %q", body, words.Do)
		}
	}
}

// A partial stream is reported with its character count.
func TestAPartialStreamCarriesTheCount(t *testing.T) {
	got := CheckVerify(VerifyReply{Body: "hello", StopReason: "cancelled", Chars: 5, Facts: regReady()})
	if got != VerifyDropped {
		t.Fatalf("outcome %v, want dropped", got)
	}
	words := SentenceFor(got, 5)
	if !strings.Contains(words.What, "5 characters") {
		t.Fatalf("the sentence does not carry the count: %q", words.What)
	}
	if !words.Failure || strings.Contains(words.Kept, "verified on") {
		t.Fatalf("a dropped stream was not kept as unverified: %+v", words)
	}
}

// No reply inside the bound is the timeout sentence, not a silent success.
func TestNoReplyIsATimeout(t *testing.T) {
	got := CheckVerify(VerifyReply{Elapsed: VerifyBound})
	if got != VerifyNoReply {
		t.Fatalf("outcome %v, want no-reply", got)
	}
	words := SentenceFor(got, 0)
	if !strings.Contains(words.What, "60 seconds") {
		t.Fatalf("the timeout sentence does not name the bound: %q", words.What)
	}
	if !strings.Contains(words.Do, "network") || !strings.Contains(words.Do, "not a pairing problem") {
		t.Fatalf("the timeout sentence misdiagnoses the cause: %q", words.Do)
	}
}

// An empty turn, a lost fact and a clean success are three different outcomes.
func TestVerifyOutcomeOrder(t *testing.T) {
	cases := []struct {
		name  string
		reply VerifyReply
		want  VerifyOutcome
	}{
		{"clean success", VerifyReply{Body: "hello back", StopReason: "end_turn", Facts: regReady()}, VerifyOk},
		{"empty body, end_turn", VerifyReply{StopReason: "end_turn", Facts: regReady()}, VerifyEmpty},
		{"fact lost after the reply", VerifyReply{Body: "hi", StopReason: "end_turn"}, VerifyFactsLost},
		{"not paired wins over end_turn", VerifyReply{Body: "not paired", StopReason: "end_turn", Facts: regReady()}, VerifySaysNotPaired},
		{"cancelled with text", VerifyReply{Body: "hel", StopReason: "cancelled", Chars: 3, Facts: regReady()}, VerifyDropped},
		{"no stop reason and no text", VerifyReply{}, VerifyNoReply},
	}
	for _, c := range cases {
		if got := CheckVerify(c.reply); got != c.want {
			t.Errorf("%s: outcome %v, want %v", c.name, got, c.want)
		}
	}
}

// The recorded evidence is the timestamp plus the four facts, and nothing else.
func TestVerifiedEvidenceCarriesTheFourFacts(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ev := VerifiedEvidence(at, regReady())
	if ev.VerifiedAt == nil || !ev.VerifiedAt.Equal(at) {
		t.Fatalf("verified timestamp %v", ev.VerifiedAt)
	}
	if ev.Transport != "real" || !ev.Registered || ev.NodeID != "homelink-a1b2c3" {
		t.Fatalf("evidence lost a fact: %+v", ev)
	}
	if strings.Contains(strings.Join([]string{ev.NodeID, ev.Transport, ev.Fingerprint}, " "), TokenPrefix) {
		t.Fatal("the evidence carries token material")
	}
}

// A timeout is a sentence about time, not a verdict (swarm-utk1).
func TestTheBoundSaysTimeAndNotVerdict(t *testing.T) {
	words := SentenceFor(VerifyStillWaiting, 0)
	if !words.Failure {
		t.Fatal("still-waiting must still be drawn as a problem, not as success")
	}
	if words.Do == "" || words.Kept == "" {
		t.Fatalf("still-waiting has no next action or kept line: %+v", words)
	}
	if !strings.Contains(words.What, "60 seconds") {
		t.Fatalf("the sentence does not name the bound: %q", words.What)
	}
	// Every phrasing that would turn the clock into a verdict. "nothing was verified"
	// was missing from this list on the first run, and the mutation that put it in the
	// kept line survived - so the list is now the phrases, not the one I remembered.
	for _, verdict := range []string{
		"not verified", "not linked", "nothing was verified", "nothing is verified",
		"unverified", "is not paired", "was not verified",
	} {
		if strings.Contains(strings.ToLower(words.What+" "+words.Kept), verdict) {
			t.Fatalf("the bound carries the verdict %q: %+v", verdict, words)
		}
	}
	// And it is distinct from the no-reply sentence, because the two facts differ: one
	// is "we could not ask", the other is "we asked and have not heard back".
	if words.What == SentenceFor(VerifyNoReply, 0).What {
		t.Fatal("the bound and the no-reply case share a sentence")
	}
}

// A reply that arrives after the bound is judged on its content: the clock does not
// get a vote once the answer is in.
func TestALateReplyStillDecides(t *testing.T) {
	late := VerifyReply{
		Body: "hello back", StopReason: "end_turn",
		Elapsed: VerifyBound + 30*time.Second, Facts: regReady(),
	}
	if got := CheckVerify(late); got != VerifyOk {
		t.Fatalf("a late reply was judged %v, want verified", got)
	}
}

// swarm-jrzb: the refusal may not name a transport the product no longer uses as its
// default.
//
// "the transport is not real" was true of the code and false of the product: service
// is the flagless default, so a working install was told to look for the developer
// fallback. The assertion is over the SET rather than one literal, and it holds for
// values outside the set too, because an unknown or empty transport must also fail
// without claiming "real" is the answer.
func TestTheRefusalDoesNotNameTheDeveloperFallback(t *testing.T) {
	cases := append([]string{""}, Transports()...)
	for _, transport := range cases {
		if Live(transport) {
			continue
		}
		facts := RegistrationFacts{Transport: transport, Paired: true, Registered: true, NodeID: "n"}
		reg := RegistrationOf(facts)
		if reg.Ready {
			t.Errorf("transport %q is not live and registration is ready", transport)
		}
		lower := strings.ToLower(reg.Blocked)
		if strings.Contains(lower, "not real") || strings.Contains(lower, "a real transport") {
			t.Errorf("transport %q: the refusal says %q, which names the developer fallback rather "+
				"than what is missing (a live link)", transport, reg.Blocked)
		}
		if !strings.Contains(strings.Join(reg.Missing, " "), "live") {
			t.Errorf("transport %q: the missing-list entry %q does not say the link must be live",
				transport, reg.Missing)
		}
	}
	// And the mock keeps its own reason, which is a different fact from "not live":
	// a rehearsal is not a broken link, it is a deliberate one.
	mock := RegistrationOf(RegistrationFacts{Transport: TransportMock, Paired: true, Registered: true, NodeID: "n"})
	if !strings.Contains(strings.ToLower(mock.Blocked), "mock") {
		t.Errorf("the mock refusal is %q; it must name the mock link", mock.Blocked)
	}
}

// The set itself: a transport added to the product must be classified here, and the
// set the product launches with is the set this package knows (swarm-jrzb).
func TestTheTransportSetIsClassified(t *testing.T) {
	want := map[string]bool{TransportMock: false, TransportService: true, TransportReal: true}
	got := Transports()
	if len(got) != len(want) {
		t.Fatalf("Transports() is %v; the product launches %d transports", got, len(want))
	}
	for _, transport := range got {
		live, known := want[transport]
		if !known {
			t.Errorf("Transports() declares %q, which this guard has no expectation for: classify it", transport)
			continue
		}
		if Live(transport) != live {
			t.Errorf("Live(%q) = %v, want %v", transport, Live(transport), live)
		}
	}
	// The default is live. This is the promise swarm-erj.45 made and swarm-jrzb broke:
	// the flagless path must be able to reach the linked state.
	if !Live(TransportService) {
		t.Fatal("the flagless default transport is not live, so the ordinary path can never register")
	}
}
