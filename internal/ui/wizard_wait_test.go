package ui

// The wizard's waiting states (swarm-erj.65). Every fixture is data: a step, an
// elapsed time, a deadline and a mock flag. Nothing reads the clock, the
// environment or a file, so a golden here pins the copy and the moment it
// changes rather than the machine it was recorded on.

import (
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// wizardFixture is one named wizard screen.
type wizardFixture struct {
	name string
	draw func(t Tokens, g Glyphs, mo Motion, width int) []string
}

// wizardNow is the fixtures' clock: fixedNow plus however long the state has run.
func wizardNow(elapsed time.Duration) time.Time { return fixedNow().Add(elapsed) }

// wizardFixtures are the bead's sixteen named frames.
func wizardFixtures() []wizardFixture {
	pairOpened := fixedNow()
	return []wizardFixture{
		{"wait_start", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardStartFrame(t, g, mo, w, 500*time.Millisecond, false)
		}},
		{"wait_start_slow_3s", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardStartFrame(t, g, mo, w, 3*time.Second, false)
		}},
		{"wait_start_failed_15s", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardStartFrame(t, g, mo, w, 15*time.Second, false)
		}},
		{"wait_provision_phase6", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionFrame(t, g, mo, w, 6, 9, "installing musegadget", 72*time.Second, provisionPhases(), false)
		}},
		{"wait_provision_slow", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionFrame(t, g, mo, w, 6, 9, "installing musegadget", 2*time.Minute+10*time.Second, provisionPhases(), false)
		}},
		{"wait_elevation", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardElevationScreen(t, g, mo, w, ElevationScreen{
				Plan:    provision.PlanElevation(provision.ElevationFacts{PkexecPresent: true, AgentPresent: true}, ""),
				Elapsed: 8 * time.Second,
			}, false)
		}},
		{"wait_pairing_90s", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: pairOpened, Now: wizardNow(90 * time.Second),
				Window: provision.PairWindowDuration, Device: "MuseGadgetA1B2C3",
			})
		}},
		{"wait_pairing_5min", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: pairOpened, Now: pairOpened.Add(5 * time.Minute),
				Window: provision.PairWindowDuration, Device: "MuseGadgetA1B2C3",
			})
		}},
		{"wait_pairing_60s_left", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: pairOpened, Now: pairOpened.Add(provision.PairWindowDuration - time.Minute),
				Window: provision.PairWindowDuration, Device: "MuseGadgetA1B2C3",
			})
		}},
		{"wait_pairing_closed", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairWindowClosed, provision.WindowState{}, false)
		}},
		{"wait_pairing_finishing_90s", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardFinishingFrame(t, g, mo, w, 90*time.Second, false)
		}},
		{"wait_registering", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRegisteringFrame(t, g, mo, w, 6*time.Second, false)
		}},
		{"wait_registering_timeout", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRegisterTimeoutFrame(t, g, mo, w, false)
		}},
		{"wait_verify_streaming", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyFrame(t, g, mo, w, 3*time.Second, "", false)
		}},
		{"wait_verify_timeout", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardVerifyFrame(t, g, mo, w, WizardVerifyBound, "", false)
		}},
		{"wait_mock_tagged", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: pairOpened, Now: wizardNow(90 * time.Second),
				Window: provision.PairWindowDuration / wizard.RehearsalSpeed,
				Device: "MuseGadgetA1B2C3", Mock: true,
			})
		}},
	}
}

// provisionPhases is the documented phase list (wizard.md S2).
func provisionPhases() []WizardPhase {
	return []WizardPhase{
		{Name: "python environment", Done: true},
		{Name: "musegadget package and wheels", Done: true},
		{Name: "Bluetooth service settings", Done: true},
		{Name: "system service unit", Done: true},
		{Name: "SDK token location", Done: false},
		{Name: "pairing", Done: false},
		{Name: "connecting to Muse", Done: false},
	}
}

// TestWizardWaitGoldens records all sixteen at every tier, 80 columns. A frame
// recorded at one tier only is a tier nobody has looked at (the four-tier
// invariant), and .65's families carry the same colour roles as .52's.
func TestWizardWaitGoldens(t *testing.T) {
	for _, tier := range allTiers {
		for _, f := range wizardFixtures() {
			f := f
			frame(t, tier, 80, f.name, func(t Tokens, g Glyphs, mo Motion) []string {
				return f.draw(t, g, mo, 80)
			})
		}
	}
}

// waitRowOf is the frame's wait row, the one row that carries the countdown.
func waitRowOf(rows []string) string {
	for _, r := range rows {
		if strings.Contains(r, "waiting for your phone") {
			return r
		}
	}
	return ""
}

// pulseOf is the marker at the start of a row: the five cells the pulse occupies
// in every frame, so a comparison is about the mark and not the sentence.
func pulseOf(row string) string {
	plain := []rune(plain(row))
	if len(plain) < 5 {
		return string(plain)
	}
	return string(plain[:5])
}

// The countdown moves once per second while the pulse moves at its own cadence:
// the pairing window must not flicker its time with every frame.
func TestCountdownMovesOncePerSecondWhileThePulseCycles(t *testing.T) {
	tok, g := NewTokens(TierMono, Dark), GlyphsFor(TierMono)
	mo := NewMotion(TierMono, false).With(SignalPulse, SignalClock)
	opened := fixedNow()
	base := opened
	mo = mo.Tick(base)

	// Seed both measurements at the opening instant, so the twenty seconds that
	// follow contain exactly twenty one-second boundaries.
	pairAt := func(at time.Time) []string {
		return WizardPairingWindowFrame(tok, g, mo, 80, PairingScreen{
			Open: true, OpenedAt: opened, Now: at,
			Window: provision.PairWindowDuration, Device: "MuseGadgetA1B2C3",
		})
	}
	seed := pairAt(base)
	prevPulse, prevRemain := pulseOf(waitRowOf(seed)), rowOfTime(waitRowOf(seed))
	pulseMoves, remainMoves := 0, 0
	for i := 1; i <= 200; i++ { // twenty seconds of a hundred-millisecond ticker
		at := base.Add(time.Duration(i) * TickInterval)
		mo = mo.Tick(at)
		rows := pairAt(at)
		row := waitRowOf(rows)
		if row == "" {
			t.Fatalf("no wait row at tick %d:\n%s", i, strings.Join(rows, "\n"))
		}
		pulse := pulseOf(row)
		remain := rowOfTime(row)
		if pulse != prevPulse {
			pulseMoves++
		}
		if remain != prevRemain {
			remainMoves++
		}
		prevPulse, prevRemain = pulse, remain
	}
	if remainMoves != 20 {
		t.Fatalf("the countdown moved %d times in twenty seconds, want 20", remainMoves)
	}
	if pulseMoves != 50 {
		t.Fatalf("the pulse moved %d times in twenty seconds, want 50 (400 ms)", pulseMoves)
	}
}

// rowOfTime pulls the "XmYYs left" part out of a row, so a change can be counted
// without pinning the sentence around it.
func rowOfTime(row string) string {
	fields := strings.Fields(row)
	for i, f := range fields {
		if f == "left" && i > 0 {
			return fields[i-1]
		}
	}
	return ""
}

// The pulse halves its cadence at five minutes left: fewer moves over the same
// four seconds, with the same three frames.
func TestPairingPulseSlowsAtFiveMinutesLeft(t *testing.T) {
	tok, g := NewTokens(TierMono, Dark), GlyphsFor(TierMono)
	opened := fixedNow()
	count := func(offset time.Duration) int {
		mo := NewMotion(TierMono, false).With(SignalPulse, SignalClock)
		mo = mo.Tick(opened)
		prev, moves := "", 0
		for i := 1; i <= 40; i++ { // four seconds
			now := opened.Add(offset + time.Duration(i)*TickInterval)
			mo = mo.Tick(now)
			row := waitRowOf(WizardPairingWindowFrame(tok, g, mo, 80, PairingScreen{
				Open: true, OpenedAt: opened, Now: now,
				Window: provision.PairWindowDuration, Device: "MuseGadget",
			}))
			p := pulseOf(row)
			if prev != "" && p != prev {
				moves++
			}
			prev = p
		}
		return moves
	}
	fast := count(2 * time.Minute)                  // more than five minutes left
	slow := count(WizardPairWindow - 4*time.Minute) // under five minutes left
	if slow >= fast {
		t.Fatalf("the pulse did not slow: %d moves under five minutes, %d above", slow, fast)
	}
	if slow < 4 || slow > 6 {
		t.Fatalf("the slowed pulse moved %d times in four seconds, want about 5 (800 ms)", slow)
	}
}

// Every threshold that changes the copy has a fixture at the moment it changes.
func TestThresholdsChangeTheCopy(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	cases := []struct {
		name             string
		before, after    []string
		wantAfter        string
		unwantedInBefore string
	}{
		{
			name:             "start admits it is slow at three seconds",
			before:           WizardStartFrame(tok, g, mo, 80, WizardStartSlow-TickInterval, false),
			after:            WizardStartFrame(tok, g, mo, 80, WizardStartSlow, false),
			wantAfter:        "first run may take longer",
			unwantedInBefore: "first run may take longer",
		},
		{
			name:             "start gives up at fifteen seconds",
			before:           WizardStartFrame(tok, g, mo, 80, WizardStartGiveUp-TickInterval, false),
			after:            WizardStartFrame(tok, g, mo, 80, WizardStartGiveUp, false),
			wantAfter:        "muse-core did not start",
			unwantedInBefore: "muse-core did not start",
		},
		{
			name:             "provisioning explains itself after two minutes",
			before:           WizardProvisionFrame(tok, g, mo, 80, 6, 9, "installing musegadget", WizardProvisionSlow-TickInterval, provisionPhases(), false),
			after:            WizardProvisionFrame(tok, g, mo, 80, 6, 9, "installing musegadget", WizardProvisionSlow, provisionPhases(), false),
			wantAfter:        "this is one large download",
			unwantedInBefore: "this is one large download",
		},
		{
			name:             "finishing setup escalates at ninety seconds",
			before:           WizardFinishingFrame(tok, g, mo, 80, WizardFinishSlow-TickInterval, false),
			after:            WizardFinishingFrame(tok, g, mo, 80, WizardFinishSlow, false),
			wantAfter:        "Check the phone screen.",
			unwantedInBefore: "Check the phone screen.",
		},
		{
			name:             "finishing setup offers a restart at five minutes",
			before:           WizardFinishingFrame(tok, g, mo, 80, WizardFinishGiveUp-TickInterval, false),
			after:            WizardFinishingFrame(tok, g, mo, 80, WizardFinishGiveUp, false),
			wantAfter:        "r to start over",
			unwantedInBefore: "r to start over",
		},
		{
			name:             "the pairing window warns at one minute",
			before:           pairingAt(tok, g, mo, fixedNow().Add(WizardPairWindow-WizardPairWarn-TickInterval)),
			after:            pairingAt(tok, g, mo, fixedNow().Add(WizardPairWindow-WizardPairWarn)),
			wantAfter:        "pairing closes in 1 minute",
			unwantedInBefore: "pairing closes in 1 minute",
		},
		{
			name:             "verification times out at sixty seconds",
			before:           WizardVerifyFrame(tok, g, mo, 80, WizardVerifyBound-TickInterval, "", false),
			after:            WizardVerifyFrame(tok, g, mo, 80, WizardVerifyBound, "", false),
			wantAfter:        "Muse did not answer in 60 seconds",
			unwantedInBefore: "Muse did not answer in 60 seconds",
		},
	}
	for _, tc := range cases {
		before, after := squash(strings.Join(tc.before, "\n")), squash(strings.Join(tc.after, "\n"))
		if !strings.Contains(after, tc.wantAfter) {
			t.Errorf("%s: the escalated frame does not say %q:\n%s", tc.name, tc.wantAfter, after)
		}
		if strings.Contains(before, tc.unwantedInBefore) {
			t.Errorf("%s: the frame says %q before the threshold:\n%s", tc.name, tc.unwantedInBefore, before)
		}
	}
}

// In mock mode every frame carries the mock tag and the rehearsal line, so no
// wizard screen can be read as a device result.
func TestEveryMockFrameCarriesTheTagAndTheRehearsal(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	opened := fixedNow()
	frames := map[string][]string{
		"start":     WizardStartFrame(tok, g, mo, 80, time.Second, true),
		"failed":    WizardStartFrame(tok, g, mo, 80, WizardStartGiveUp, true),
		"provision": WizardProvisionFrame(tok, g, mo, 80, 1, 9, "python environment", time.Second, provisionPhases(), true),
		"elevation": WizardElevationScreen(tok, g, mo, 80, ElevationScreen{Plan: provision.PlanElevation(provision.ElevationFacts{PkexecPresent: true, AgentPresent: true}, ""), Elapsed: time.Second}, true),
		"pairing": WizardPairingWindowFrame(tok, g, mo, 80, PairingScreen{
			Open: true, OpenedAt: opened, Now: opened.Add(time.Minute),
			Window: provision.PairWindowDuration, Device: "MuseGadget", Mock: true,
		}),
		"closed":     WizardPairingOutcomeFrame(tok, g, mo, 80, provision.PairWindowClosed, provision.WindowState{}, true),
		"finishing":  WizardFinishingFrame(tok, g, mo, 80, time.Second, true),
		"register":   WizardRegisteringFrame(tok, g, mo, 80, time.Second, true),
		"regtimeout": WizardRegisterTimeoutFrame(tok, g, mo, 80, true),
		"verify":     WizardVerifyFrame(tok, g, mo, 80, time.Second, "", true),
		"verifyout":  WizardVerifyFrame(tok, g, mo, 80, WizardVerifyBound, "", true),
		"cancelled":  WizardCancelledFrame(tok, g, mo, 80, wizard.Pairing, true),
	}
	for name, rows := range frames {
		body := squash(strings.Join(rows, "\n"))
		if !strings.Contains(body, "rehearsal") {
			t.Errorf("%s: the mock frame carries no rehearsal line:\n%s", name, body)
		}
		if !strings.Contains(body, "mock") {
			t.Errorf("%s: the mock frame carries no mock tag:\n%s", name, body)
		}
		if strings.Contains(body, "link: unlinked") {
			t.Errorf("%s: a mock frame claims to be unlinked rather than mock:\n%s", name, body)
		}
	}
}

// A real-mode frame never claims mock, and a mock frame never claims a device.
func TestRealFramesDoNotClaimMock(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	for _, f := range wizardFixtures() {
		if f.name == "wait_mock_tagged" {
			continue
		}
		body := squash(strings.Join(f.draw(tok, g, mo, 80), "\n"))
		if strings.Contains(body, "rehearsal") || strings.Contains(body, "link: mock") {
			t.Fatalf("%s claims mock in a real frame:\n%s", f.name, body)
		}
	}
}

// Esc during every wizard wait leaves the route's own terminal sentence, not a
// blank step: the table in wizard.md section 8 is the source, so this cannot
// drift from the key handler that will use it.
func TestEscEveryWaitHasItsDocumentedSentence(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	for _, step := range []wizard.StepID{
		wizard.Readiness, wizard.Provision, wizard.Elevation,
		wizard.Pairing, wizard.Register, wizard.Verify,
	} {
		want, ok := wizard.CancelOutcomes[step]
		if !ok {
			t.Fatalf("%s has no cancel outcome", step)
		}
		body := squash(strings.Join(WizardCancelledFrame(tok, g, mo, 80, step, false), "\n"))
		if !strings.Contains(body, want.Sentence) {
			t.Fatalf("%s: the stopped frame does not say %q:\n%s", step, want.Sentence, body)
		}
		if want.Landed != "" && !strings.Contains(body, want.Landed) {
			t.Fatalf("%s: the stopped frame does not say what was left (%q):\n%s", step, want.Landed, body)
		}
	}
}

// Every wizard frame is mono-safe: no byte above 0x7F at the ASCII tier, the
// rule swarm-mueb made a harness failure.
func TestWizardFramesAreMonoSafe(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	opened := fixedNow()
	extra := [][]string{
		WizardStartFrame(tok, g, mo, 80, WizardStartGiveUp, false),
		WizardProvisionFrame(tok, g, mo, 80, 6, 9, "installing musegadget", 72*time.Second, provisionPhases(), false),
		WizardPairingOutcomeFrame(tok, g, mo, 80, provision.PairWindowClosed, provision.WindowState{}, false),
		WizardRegisterTimeoutFrame(tok, g, mo, 80, false),
		WizardVerifyFrame(tok, g, mo, 80, WizardVerifyBound, "", false),
		WizardCancelledFrame(tok, g, mo, 80, wizard.Provision, false),
		pairingAt(tok, g, mo, opened.Add(WizardPairWindow+time.Minute)),
	}
	for _, f := range wizardFixtures() {
		extra = append(extra, f.draw(tok, g, mo, 80))
	}
	for i, rows := range extra {
		for _, row := range rows {
			for _, r := range row {
				if r > 0x7F {
					t.Fatalf("frame %d carries %q, above 0x7F at the mono tier:\n%s", i, r, strings.Join(rows, "\n"))
				}
			}
		}
	}
}

// A clipped label must clip with the tier's mark. Three sites used the package
// default ("...") and would put U+2026 in a mono frame: the artifact card's path,
// the wizard step's heading and the agent header's chat title. This asserts the
// tier, not just the shape, because a mono frame that clips "correctly" with the
// wrong character is exactly what swarm-mueb made a harness failure.
func TestNarrowLabelsClipWithTheTierMark(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	longPath := "/home/vici/a/very/long/directory/name/that/does/not/fit/anywhere/at/forty/notes.md"
	frames := map[string][]string{
		"artifact": Artifact{Verb: "read", Path: longPath, Size: 2048, Preview: []string{"vici"}}.Lines(tok, g, 40),
		"step": WizardStep{
			Number: 4, Total: 6, Name: "token", Link: "unlinked",
			Title: "Paste the SDK token from gadgets.muse.ai - it stays on this machine",
			Body:  []string{"one"},
		}.Frame(tok, g, mo, 30),
		"header": convModel(t, false).agentHeaderLines(30),
	}
	for name, rows := range frames {
		body := strings.Join(rows, "\n")
		for _, r := range body {
			if r > 0x7F {
				t.Fatalf("%s clipped with %q, above 0x7F at the mono tier:\n%s", name, r, body)
			}
		}
		if !strings.Contains(body, "...") && strings.Contains(body, "not fit") {
			// The path is the one label long enough to be clipped; if it was not,
			// this test would pass without exercising anything.
			t.Fatalf("%s did not clip at all:\n%s", name, body)
		}
	}
}

// pairingAt is S4 at a moment, for the tests that only need a frame.
func pairingAt(tok Tokens, g Glyphs, mo Motion, now time.Time) []string {
	return WizardPairingWindowFrame(tok, g, mo, 80, PairingScreen{
		Open: true, OpenedAt: fixedNow(), Now: now,
		Window: provision.PairWindowDuration, Device: "MuseGadget",
	})
}
