package ui

// S5 and S6 on screen (docs/design/wizard.md section 4; swarm-erj.61). The rules
// themselves are tested in internal/wizard; these tests are about what a person
// sees and about the one guarantee the leader asked for in the strongest form:
// a mock frame must not be ABLE to draw the verified mark.

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// verifiedGlyph is the mark, in both tier forms, so a test cannot miss it by
// looking in the wrong alphabet.
func verifiedGlyph() []string {
	return []string{GlyphsFor(TierMono).Text(GlyphVerified), GlyphsFor(Tier256).Text(GlyphVerified)}
}

// noVerifiedMark fails when any form of the glyph appears.
func noVerifiedMark(t *testing.T, where, body string) {
	t.Helper()
	for _, mark := range verifiedGlyph() {
		if strings.Contains(body, mark) {
			t.Fatalf("%s drew the verified mark %q:\n%s", where, mark, body)
		}
	}
}

// A mock frame cannot draw the verified mark, for any outcome and any phase -
// and the same frame in real mode does, so the guard cannot pass on nothing.
func TestMockFramesCannotDrawTheVerifiedMark(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	// Every verify outcome, including the success one.
	for _, outcome := range []wizard.VerifyOutcome{
		wizard.VerifyOk, wizard.VerifyNoReply, wizard.VerifySaysNotPaired,
		wizard.VerifyDropped, wizard.VerifyEmpty, wizard.VerifyFactsLost,
	} {
		mock := plain(strings.Join(WizardVerifyOutcomeScreen(tok, g, mo, 80, outcome, 12, fixedNow(), verifyAttempt{}, true), "\n"))
		noVerifiedMark(t, "mock verify "+string(outcome), mock)
	}
	// Every registration phase, including the ready one.
	for _, facts := range []wizard.RegistrationFacts{
		{},
		{Transport: "real", Paired: true, Registered: true, NodeID: "homelink-a1b2c3"},
		{Transport: "mock", Paired: true, Registered: true, NodeID: "n", Mock: true},
	} {
		screen := RegisterScreen{Facts: facts, Elapsed: time.Second, Mock: true}
		mock := plain(strings.Join(WizardRegisterScreen(tok, g, mo, 80, screen), "\n"))
		noVerifiedMark(t, "mock register "+facts.Transport, mock)
	}

	// Anti-vacuity: the real success frame does carry it.
	real := plain(strings.Join(WizardVerifyOutcomeScreen(tok, g, mo, 80, wizard.VerifyOk, 12, fixedNow(), verifyAttempt{}, false), "\n"))
	if !strings.Contains(real, g.Text(GlyphVerified)) {
		t.Fatalf("the real verified frame does not draw the mark, so the guard proves nothing:\n%s", real)
	}
}

// The guard is structural: the only place a wizard frame names GlyphVerified is
// the helper that refuses it in mock mode.
func TestOnlyTheVerifiedHelperNamesTheMark(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	scanned := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if !strings.HasPrefix(name, "wizard_") {
			continue
		}
		if name == "wizard_register.go" {
			continue // the helper lives here
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		if strings.Contains(string(src), "GlyphVerified") {
			t.Errorf("%s names GlyphVerified; a wizard frame must ask verifiedMark instead", name)
		}
	}
	if scanned == 0 {
		t.Fatal("no wizard frame was scanned")
	}
	src, err := os.ReadFile("wizard_register.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(src), "GlyphVerified") != 1 {
		t.Fatalf("wizard_register.go names GlyphVerified %d times, want exactly the helper's one", strings.Count(string(src), "GlyphVerified"))
	}
}

// The header carries the four facts, and a missing one blocks rather than greens.
func TestRegisterScreenShowsThePhaseAndTheMissingFact(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	ready := plain(strings.Join(WizardRegisterScreen(tok, g, mo, 80, RegisterScreen{
		Facts: wizard.RegistrationFacts{Transport: "real", Paired: true, Registered: true, NodeID: "homelink-a1b2c3", MuseName: "vici"},
	}), "\n"))
	for _, want := range []string{"ready", "homelink-a1b2c3", "Muse: vici"} {
		if !strings.Contains(ready, want) {
			t.Fatalf("the ready screen does not show %q:\n%s", want, ready)
		}
	}
	blocked := plain(strings.Join(WizardRegisterBlockedScreen(tok, g, mo, 80, RegisterScreen{
		Facts: wizard.RegistrationFacts{Transport: "real", Detail: "Cannot read the saved pairing."},
	}), "\n"))
	if !strings.Contains(blocked, "Missing: a pairing") {
		t.Fatalf("the blocked screen does not name the missing fact:\n%s", blocked)
	}
	if !strings.Contains(blocked, "Cannot read the saved pairing.") {
		t.Fatalf("the blocked screen lost the service's own reason:\n%s", blocked)
	}
}

// The ten-second bound is visible as a sentence, not as an animation that stops.
func TestRegisterTimeoutIsAVisibleSentence(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	body := plain(strings.Join(WizardRegisterScreen(tok, g, mo, 80, RegisterScreen{
		Facts:   wizard.RegistrationFacts{Transport: "real", Paired: true},
		Elapsed: wizard.RegisterBound,
	}), "\n"))
	if !strings.Contains(body, "10 seconds") {
		t.Fatalf("the timeout sentence is not on screen:\n%s", body)
	}
	if !strings.Contains(body, "not a pairing problem") {
		t.Fatalf("the timeout sentence does not rule pairing out:\n%s", body)
	}
}

// A reply that says it is not paired is drawn as a failure with the next action.
func TestAReplySayingNotPairedIsDrawnAsFailure(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	body := plain(strings.Join(WizardVerifyOutcomeScreen(tok, g, mo, 80, wizard.VerifySaysNotPaired, 0, fixedNow(), verifyAttempt{}, false), "\n"))
	if !strings.Contains(strings.ToLower(body), "not paired") {
		t.Fatalf("the failure does not say what Muse said:\n%s", body)
	}
	if !strings.Contains(body, "press p") {
		t.Fatalf("the failure offers no pairing action:\n%s", body)
	}
}

// The success screen carries the timestamp and the four facts, and says nothing
// about a device it did not observe.
func TestVerifySuccessCarriesTheEvidence(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	at := fixedNow()
	// The evidence is the attempt itself (swarm-9x62): the message that was sent and
	// the reply that came back, next to the stamp.
	body := plain(strings.Join(WizardVerifyOutcomeScreen(tok, g, mo, 80, wizard.VerifyOk, 12, at,
		verifyAttempt{Hello: attemptHello(), Arrived: "hello back"}, false), "\n"))
	if !strings.Contains(body, "09:00 UTC") {
		t.Fatalf("the success screen does not carry the timestamp:\n%s", body)
	}
	if !strings.Contains(body, attemptHello()) {
		t.Fatalf("the success screen does not draw the message it sent:\n%s", body)
	}
	if !strings.Contains(body, "hello back") {
		t.Fatalf("the success screen does not draw the reply:\n%s", body)
	}
}

// Cancel at S6 leaves the chat open and marks the attempt unverified.
func TestCancelAtVerifyMarksNotVerified(t *testing.T) {
	m := launchModel(t, "real", false)
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Verify)
	m.startVerify()
	m.pending = "hello ba"
	m.recordVerifyArrival(m.pending)
	m.setVerifyOutcome(wizard.VerifyDropped)
	body := squash(plain(strings.Join(m.verifyFrame(), "\n")))
	if !strings.Contains(body, "8 characters arrived before the stream stopped") {
		t.Fatalf("the cancelled attempt does not carry its count:\n%s", body)
	}
	if strings.Contains(body, "Verified.") {
		t.Fatalf("a cancelled attempt is drawn as verified:\n%s", body)
	}
	if m.working == false && m.wizard == nil {
		t.Fatal("cancelling closed the shell")
	}
}

// S5 and S6 at every tier.
func TestRegisterVerifyGoldens(t *testing.T) {
	ready := wizard.RegistrationFacts{Transport: "real", Paired: true, Registered: true, NodeID: "homelink-a1b2c3", MuseName: "vici"}
	fixtures := []struct {
		name string
		draw func(t Tokens, g Glyphs, mo Motion, w int) []string
	}{
		{"wizard_register_ready", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRegisterScreen(t, g, mo, w, RegisterScreen{Facts: ready, Elapsed: 2 * time.Second})
		}},
		{"wizard_register_registered_waiting", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRegisterScreen(t, g, mo, w, RegisterScreen{
				Facts: wizard.RegistrationFacts{Transport: "real", Paired: true}, Elapsed: 4 * time.Second,
			})
		}},
		{"wizard_register_blocked", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRegisterBlockedScreen(t, g, mo, w, RegisterScreen{
				Facts: wizard.RegistrationFacts{Transport: "real", Detail: "Cannot read the saved pairing."},
			})
		}},
		{"wizard_register_install_waiting", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRegisterWaitingOnInstallScreen(t, g, mo, w, provision.SDKToken, "waiting for the SDK token", false)
		}},
		{"wizard_register_timeout", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRegisterScreen(t, g, mo, w, RegisterScreen{
				Facts: wizard.RegistrationFacts{Transport: "real", Paired: true}, Elapsed: wizard.RegisterBound,
			})
		}},
		{"wizard_verify_streaming", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyScreen(t, g, mo, w, 3*time.Second, "Muse heard: hello Muse", false)
		}},
		{"wizard_verify_ok", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyOutcomeScreen(t, g, mo, w, wizard.VerifyOk, 34, fixedNow(), verifyAttempt{}, false)
		}},
		{"wizard_verify_still_waiting", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyOutcomeScreen(t, g, mo, w, wizard.VerifyStillWaiting, 0, fixedNow(), verifyAttempt{}, false)
		}},
		{"wizard_verify_no_reply", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyOutcomeScreen(t, g, mo, w, wizard.VerifyNoReply, 0, fixedNow(), verifyAttempt{}, false)
		}},
		{"wizard_verify_dropped", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyOutcomeScreen(t, g, mo, w, wizard.VerifyDropped, 128, fixedNow(), verifyAttempt{}, false)
		}},
		{"wizard_verify_not_paired", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyOutcomeScreen(t, g, mo, w, wizard.VerifySaysNotPaired, 24, fixedNow(), verifyAttempt{}, false)
		}},
		{"wizard_verify_rehearsal", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyOutcomeScreen(t, g, mo, w, wizard.VerifyOk, 12, fixedNow(), verifyAttempt{}, true)
		}},
	}
	for _, tier := range allTiers {
		for _, f := range fixtures {
			f := f
			frame(t, tier, 80, f.name, func(t Tokens, g Glyphs, mo Motion) []string {
				return f.draw(t, g, mo, 80)
			})
		}
	}
}

// The dropped-stream count is the count of what the screen drew, not of what the
// model wishes it drew (swarm-v869): the core can send a thought before the answer,
// the model renders it, and a number that excluded it would disagree with the frame
// a person is looking at.
func TestTheDroppedCountIsWhatTheFrameDrew(t *testing.T) {
	m := launchModel(t, "real", false)
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Verify)
	m.verifyStarted = fixedNow()
	m.sendVerifyHello = true // the turn this screen is waiting for
	// A thought plus an answer, the way the core can send it.
	m.pending = "thinking about it: hello back"
	streaming := plain(strings.Join(m.verifyFrame(), "\n"))
	if !strings.Contains(squash(streaming), squash(m.pending)) {
		t.Fatalf("the stream frame does not draw the text it is counting:\n%s", streaming)
	}
	// The turn ends cancelled, which is the dropped case.
	body := m.pending
	m, _ = press(t, m, promptDoneMsg{stopReason: "cancelled"})
	if m.verifyOutcome != wizard.VerifyDropped {
		t.Fatalf("outcome %v, want dropped", m.verifyOutcome)
	}
	if m.verifyChars != len([]rune(body)) {
		t.Fatalf("the count is %d and the frame drew %d runes", m.verifyChars, len([]rune(body)))
	}
	frame := squash(plain(strings.Join(m.verifyFrame(), "\n")))
	want := itoaPlain(len([]rune(body))) + " characters arrived before the stream stopped"
	if !strings.Contains(frame, want) {
		t.Fatalf("the sentence does not carry the drawn count %q:\n%s", want, frame)
	}
}

// The bound expires into "still waiting", and a late reply still decides - the
// screen's state changes without anything being recorded (swarm-utk1).
func TestABoundExpiryIsWaitingAndALateReplyStillCounts(t *testing.T) {
	m := launchModel(t, "real", false)
	m.stateDir = t.TempDir()
	m.surfaces.devices = DeviceStatus{read: true, transport: "real", paired: true, registered: true, nodeID: "homelink-a1b2c3"}
	m.openWizard(wizard.Verify)
	m.verifyStarted = fixedNow()
	m.pending = "hello"
	m.sendVerifyHello = true
	// Move the clock past the bound and tick.
	m.now = func() time.Time { return fixedNow().Add(wizard.VerifyBound + time.Second) }
	m.verifyTick()
	if m.verifyOutcome != wizard.VerifyStillWaiting {
		t.Fatalf("the bound produced %q, want still-waiting", m.verifyOutcome)
	}
	body := squash(plain(strings.Join(m.verifyFrame(), "\n")))
	if !strings.Contains(body, "had not arrived within 60 seconds") {
		t.Fatalf("the bound does not say what happened to the time:\n%s", body)
	}
	if strings.Contains(strings.ToLower(body), "not verified") && !strings.Contains(strings.ToLower(body), "still") {
		t.Fatalf("the bound is drawn as a verdict:\n%s", body)
	}
	// The reply arrives after the bound: it is judged on its content.
	m.pending = "hello back"
	m, _ = press(t, m, promptDoneMsg{stopReason: "end_turn"})
	if m.verifyOutcome != wizard.VerifyOk {
		t.Fatalf("a late reply was judged %q, want verified", m.verifyOutcome)
	}
}

// The frame keeps the promises its sentence makes (swarm-9x62).
//
// The guard is tied to the SENTENCE TABLE, not to a list of outcomes: it asks
// wizard.SentenceFor what each outcome claims, and then requires the frame to draw
// what that claim needs. A new outcome added to wizard.VerifyVocabulary is checked
// without anybody remembering to add it here, and an outcome whose sentence says the
// attempt is kept while the frame draws none of it fails by name.
func TestEveryOutcomeDrawsWhatItsSentenceClaims(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	const arrived = "muse said: the link is up, and this reply is long enough to wrap at eighty columns"
	vocabulary := wizard.VerifyVocabulary()
	if len(vocabulary) < 5 {
		t.Fatalf("the vocabulary has %d outcomes; the guard would pass on an empty set", len(vocabulary))
	}
	for _, outcome := range vocabulary {
		words := wizard.SentenceFor(outcome, len([]rune(arrived)))
		if strings.TrimSpace(words.What) == "" {
			t.Fatalf("%s has no sentence, so this guard cannot read its claim", outcome)
		}
		frame := plain(strings.Join(WizardVerifyOutcomeScreen(tok, g, mo, 80, outcome, len([]rune(arrived)), fixedNow(),
			verifyAttempt{Hello: attemptHello(), Arrived: arrived}, false), "\n"))
		flat := squash(frame)
		lowered := strings.ToLower(words.What + " " + words.Kept)

		// 1. A sentence that says the attempt is still here has to be next to it.
		keepsAttempt := strings.Contains(lowered, "attempt is still here") ||
			strings.Contains(lowered, "still in the chat")
		if keepsAttempt && !strings.Contains(flat, attemptHello()) {
			t.Fatalf("%s: the sentence says the attempt is still here and the frame does not draw the message:\n%s", outcome, flat)
		}
		if keepsAttempt && !strings.Contains(flat, squash(arrived)) {
			t.Fatalf("%s: the sentence says the attempt is still here and the frame does not draw what arrived:\n%s", outcome, flat)
		}

		// 2. A sentence that counts characters has to show some of them.
		counts := strings.Contains(strings.ToLower(words.What), "characters arrived")
		if counts {
			firstLine := strings.Split(arrived, ",")[0]
			if !strings.Contains(flat, firstLine) {
				t.Fatalf("%s: the sentence counts characters and the frame shows none of them:\n%s", outcome, flat)
			}
		}

		// 3. Every outcome names the message that was sent: verification is of THAT
		// hello, and a frame that does not say so is a frame about nothing in particular.
		if !strings.Contains(flat, attemptHello()) {
			t.Fatalf("%s: the frame does not say which message was sent:\n%s", outcome, flat)
		}
	}
}
