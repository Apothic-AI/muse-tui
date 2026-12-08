package ui

// S4 and G1 against the mechanics (docs/design/wizard.md sections 4 and 5;
// swarm-erj.60). Every test here drives lifecycle's own types - PlanElevation,
// PairWindow, PairSentence, DeviceName, PhoneSteps - so what is checked is the
// screen's use of facts rather than a copy of them.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// uiTestEscalation is the stand-in escalation this package's tests inject. The
// real prefix is refused inside a test process (swarm-l47d.11), so no test here
// names the system binary.
var uiTestEscalation = []string{"test-escalation"}

// pairRecorder is provision's Exec for the pairing helper: it records what the
// child was given and reports the code a test asks for.
type pairRecorder struct {
	argv  []string
	env   map[string]string
	code  int
	calls int
}

func (r *pairRecorder) Run(_ context.Context, argv []string, env map[string]string) (int, error) {
	r.calls++
	r.argv = append([]string{}, argv...)
	r.env = env
	return r.code, nil
}

// pairWindow is a real provision.PairWindow over a temp state root, with a fixed
// clock and a recorded helper.
func pairWindow(t *testing.T, rec *pairRecorder) (*provision.PairWindow, time.Time) {
	t.Helper()
	now := fixedNow()
	return &provision.PairWindow{
		StateRoot: t.TempDir(),
		Prefix:    uiTestEscalation,
		Exec:      rec,
		Now:       func() time.Time { return now },
	}, now
}

// pairingModel is a real-mode model on S4 with the mechanics wired.
func pairingModel(t *testing.T, rec *pairRecorder) Model {
	t.Helper()
	m := launchModel(t, "real", false)
	m.stateDir = t.TempDir()
	window, now := pairWindow(t, rec)
	window.StateRoot = m.stateDir
	m.SetPairWindow(window)
	m.SetElevationProbe(func() wizard.ElevationFacts {
		return wizard.ElevationFacts{PkexecPresent: true, AgentPresent: true}
	})
	m.SetAdapterAddressProbe(func() string { return "00:1a:7d:da:71:13" })
	m.now = func() time.Time { return now }
	m.openWizard(wizard.Pairing)
	m.enterPairing()
	return m
}

// G1 states why, what and how to undo BEFORE anything is invoked, and the three
// paths PlanElevation can choose each get their own copy.
func TestElevationSaysWhyWhatAndUndoOnEveryPath(t *testing.T) {
	cases := []struct {
		name  string
		facts provision.ElevationFacts
		path  provision.ElevationPath
		want  string
	}{
		{"pre-authorised", provision.ElevationFacts{PkexecPresent: true, Preauthorised: true}, provision.PathPreauthorised, "opening the pairing window"},
		{"os dialog", provision.ElevationFacts{PkexecPresent: true, AgentPresent: true}, provision.PathDialog, "waiting for system approval"},
		{"no agent", provision.ElevationFacts{PkexecPresent: true}, provision.PathNoAgent, "musegadget pair"},
		{"declined", provision.ElevationFacts{}, provision.PathDeclined, "pairing needs administrator permission"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			plan := provision.PlanElevation(c.facts, "")
			if plan.Path != c.path {
				t.Fatalf("PlanElevation chose %s, want %s", plan.Path, c.path)
			}
			tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
			body := squash(plain(strings.Join(WizardElevationScreen(tok, g, mo, 80, ElevationScreen{
				Plan: plan, Elapsed: 8 * time.Second,
			}, false), "\n")))
			if !strings.Contains(body, c.want) {
				t.Fatalf("the %s path does not say %q:\n%s", c.name, c.want, body)
			}
			for _, required := range []string{"musegadget pair", "musegadget unpair"} {
				if !strings.Contains(body, required) {
					t.Fatalf("the %s path does not say %q:\n%s", c.name, required, body)
				}
			}
		})
	}
}

// The elevation screen never draws a password field: elevation is the privilege
// path, not a credential the TUI collects.
func TestElevationNeverAsksForAPassword(t *testing.T) {
	m := launchModel(t, "real", false)
	m.SetElevationProbe(func() wizard.ElevationFacts {
		return wizard.ElevationFacts{PkexecPresent: true}
	})
	m.openWizard(wizard.Elevation)
	m.enterPairing()
	body := strings.ToLower(squash(plain(strings.Join(m.elevationFrame(), "\n"))))
	if strings.Contains(body, "password") {
		t.Fatalf("the elevation screen mentions a password:\n%s", body)
	}
}

// The device name comes from the mechanics' rule applied to the adapter address -
// one name, and it is the one the phone will look for.
func TestDeviceNameComesFromTheAdapterAddress(t *testing.T) {
	rec := &pairRecorder{}
	m := pairingModel(t, rec)
	want := provision.DeviceName("00:1a:7d:da:71:13")
	if want != "MuseGadgetDA7113" {
		t.Fatalf("the mechanics' rule produced %q", want)
	}
	body := strings.Join(m.pairFrame(), "\n")
	if !strings.Contains(body, want) {
		t.Fatalf("the screen shows a different name than %q:\n%s", want, body)
	}
	// And an unreadable address produces NO name - not a shorter one. The suffix is
	// the discriminator, so "MuseGadget" alone would name a device no phone can show.
	// The probe goes too, because a probe that still answers is a readable address.
	m.adapterAddress = ""
	m.adapterAddressProbe = nil
	m.pairDevice = m.deviceName()
	if m.pairDevice != "" {
		t.Fatalf("an unreadable address produced the name %q", m.pairDevice)
	}
	nameless := strings.Join(m.pairFrame(), "\n")
	if strings.Contains(nameless, "MuseGadgetDA7113") || strings.Contains(nameless, "Choose: MuseGadget") {
		t.Fatalf("the screen kept or invented a name:\n%s", nameless)
	}
	if !strings.Contains(nameless, "Choose: your gadget") {
		t.Fatalf("an unread identity does not render the pronoun after Choose:\n%s", nameless)
	}
}

// Starting the window runs the fixed command with nothing secret in it, and the
// screen counts down from the record's own start time.
func TestStartRunsTheFixedCommandAndCountsFromTheRecord(t *testing.T) {
	rec := &pairRecorder{code: 0}
	m := pairingModel(t, rec)
	if m.pairPlan.Path != provision.PathDialog {
		t.Fatalf("the plan is %s, want dialog", m.pairPlan.Path)
	}
	cmd := m.startPairingCmd()
	if cmd == nil {
		t.Fatal("start returned no command; the helper would never run")
	}
	msg := cmd()
	if rec.calls != 1 {
		t.Fatalf("the helper ran %d times, want 1", rec.calls)
	}
	if got := strings.Join(rec.argv, " "); got != uiTestEscalation[0]+" musegadget pair" {
		t.Fatalf("argv was %q, want the fixed command", got)
	}
	if len(rec.env) != 0 {
		t.Fatalf("pairing passed environment additions: %v", rec.env)
	}
	started, ok := msg.(pairStartMsg)
	if !ok {
		t.Fatalf("start returned %T", msg)
	}
	if started.outcome != provision.PairPaired {
		t.Fatalf("outcome %q, want PAIRED", started.outcome)
	}
	next, _ := press(t, m, msg)
	if next.pairOutcome != provision.PairPaired {
		t.Fatalf("the model recorded %q", next.pairOutcome)
	}
	// The paired screen is S5's finishing state, not an outcome list.
	body := squash(plain(strings.Join(next.pairFrame(), "\n")))
	if !strings.Contains(body, squash(provision.PairSentence(provision.PairPaired))) {
		t.Fatalf("the paired screen does not carry the mechanics' sentence:\n%s", body)
	}
}

// Cancelling draws what the mechanics achieved. A helper that will not stop is
// drawn as still-open with the time it closes, never as "nothing was paired".
func TestCancelDrawsWhatTheMechanicsAchieved(t *testing.T) {
	t.Run("closed", func(t *testing.T) {
		rec := &pairRecorder{code: 0}
		m := pairingModel(t, rec)
		m.pairState = provision.WindowState{Open: true, OpenedAt: fixedNow()}
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
		if m.pairOutcome != provision.PairWindowClosed {
			t.Fatalf("cancel recorded %q", m.pairOutcome)
		}
		body := squash(plain(strings.Join(m.pairFrame(), "\n")))
		if !strings.Contains(body, squash(provision.PairSentence(provision.PairWindowClosed))) {
			t.Fatalf("the closed screen does not carry the mechanics' sentence:\n%s", body)
		}
	})
	t.Run("still open", func(t *testing.T) {
		// A live helper that will not stop: the mechanics keep the record and report
		// WINDOW_STILL_OPEN. This drives the real path - esc, then PairWindow.Cancel -
		// because a test that assigns the outcome itself would prove only that the
		// frame can draw one.
		m := pairingModel(t, &pairRecorder{})
		window := m.pairWindow
		window.Terminate = func(pid int, ticks string) error {
			return errors.New("the helper is still running")
		}
		expires := fixedNow().Add(4 * time.Minute)
		// This test's own pid stands in for a live helper: helperAlive reads
		// /proc/<pid>/stat, so a made-up pid would read as a dead window and the
		// still-open path could never be reached.
		record := `{"started_at":"` + fixedNow().UTC().Format(time.RFC3339) +
			`","expires_at":"` + expires.UTC().Format(time.RFC3339) +
			`","helper_running":true,"pid":` + strconv.Itoa(os.Getpid()) + `}`
		if err := os.WriteFile(filepath.Join(m.stateDir, "pairing-window.json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		m.pairState = window.State()
		if !m.pairState.Open {
			t.Fatal("the record did not describe an open window")
		}
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
		if m.pairOutcome != provision.PairWindowStillOpen {
			t.Fatalf("cancel recorded %q, want WINDOW_STILL_OPEN", m.pairOutcome)
		}
		body := squash(plain(strings.Join(m.pairFrame(), "\n")))
		want := squash(provision.PairSentenceAt(provision.PairWindowStillOpen, expires))
		if !strings.Contains(body, want) {
			t.Fatalf("the still-open screen does not carry %q:\n%s", want, body)
		}
		if strings.Contains(strings.ToLower(body), "nothing was paired") {
			t.Fatalf("the still-open screen claims nothing was paired:\n%s", body)
		}
		if _, err := os.Stat(filepath.Join(m.stateDir, "pairing-window.json")); err != nil {
			t.Fatal("the record was removed even though the helper is still running")
		}
	})
}

// A window already open is reattached, not opened twice: two advertisements is
// how a phone pairs with the wrong instance.
func TestAnOpenWindowIsReattachedNotRestarted(t *testing.T) {
	rec := &pairRecorder{code: 0}
	m := pairingModel(t, rec)
	// Open a window through the mechanics, then re-enter the step.
	if _, _, err := m.pairWindow.Start(context.Background()); err != nil {
		t.Fatalf("opening the window: %v", err)
	}
	// Start recorded the window and then closed it because the helper returned, so
	// write an open record the way a live helper would leave one.
	expires := fixedNow().Add(9 * time.Minute).UTC().Format(time.RFC3339)
	raw := `{"started_at":"` + fixedNow().UTC().Format(time.RFC3339) + `","expires_at":"` + expires + `","helper_running":true}`
	if err := os.WriteFile(filepath.Join(m.stateDir, "pairing-window.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	before := rec.calls
	m.pairOutcome = ""
	m.enterPairing()
	if !m.pairState.Open {
		t.Fatal("the existing window was not picked up")
	}
	if rec.calls != before {
		t.Fatalf("re-entering started a second helper (%d calls)", rec.calls-before)
	}
	body := squash(plain(strings.Join(m.pairFrame(), "\n")))
	if !strings.Contains(body, "waiting for your phone") {
		t.Fatalf("the reattached screen is not the open window:\n%s", body)
	}
}

// The countdown is computed here from times, never from a string the mechanics
// pre-rendered: the same window at two moments reads differently.
func TestTheCountdownIsComputedFromTimes(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	opened := fixedNow()
	at := func(offset time.Duration) string {
		return squash(plain(strings.Join(WizardPairingWindowFrame(tok, g, mo, 80, PairingScreen{
			Open: true, OpenedAt: opened, Now: opened.Add(offset),
			Window: provision.PairWindowDuration, Device: "MuseGadgetDA7113",
		}), "\n")))
	}
	if first, second := at(time.Minute), at(2*time.Minute); first == second {
		t.Fatalf("the screen did not move between one and two minutes:\n%s", first)
	}
	if !strings.Contains(at(9*time.Minute), "1m 00s left") {
		t.Fatalf("nine minutes in, the screen does not say 1m 00s left:\n%s", at(9*time.Minute))
	}
}

// A rehearsal opens no helper, ends at the rehearsal frame, and never reports a
// pairing: mock status answers paired:false by construction.
func TestMockPairingNeverProducesAPairing(t *testing.T) {
	m := launchModel(t, "mock", false)
	m.stateDir = t.TempDir()
	rec := &pairRecorder{code: 0}
	window, now := pairWindow(t, rec)
	window.StateRoot = m.stateDir
	m.SetPairWindow(window)
	m.now = func() time.Time { return now }
	m.openWizard(wizard.Pairing)
	m.enterPairing()
	if rec.calls != 0 {
		t.Fatalf("a mock launch ran the helper %d times", rec.calls)
	}
	if !m.pairState.Open {
		t.Fatal("a rehearsal did not open a simulated window")
	}
	// Run the accelerated window out.
	m.now = func() time.Time { return now.Add(wizard.NewRehearsal("vici").Window() + time.Second) }
	m.pairTick()
	body := squash(plain(strings.Join(m.pairFrame(), "\n")))
	if m.pairOutcome != "" {
		t.Fatalf("a rehearsal produced the outcome %q", m.pairOutcome)
	}
	if !strings.Contains(body, wizard.MockVerified) {
		t.Fatalf("the rehearsal end does not carry its own sentence:\n%s", body)
	}
	for _, word := range claimWords() {
		if hasWordIn(body, word) && !strings.Contains(strings.ToLower(body), "mock") {
			t.Fatalf("the rehearsal frame uses %q with no mock beside it:\n%s", word, body)
		}
	}
}

// S4 and G1 at every tier.
func TestPairingGoldens(t *testing.T) {
	opened := fixedNow()
	plan := func(facts provision.ElevationFacts) provision.ElevationPlan {
		return provision.PlanElevation(facts, "")
	}
	fixtures := []struct {
		name string
		draw func(t Tokens, g Glyphs, mo Motion, w int) []string
	}{
		{"wizard_elevation_dialog", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardElevationScreen(t, g, mo, w, ElevationScreen{
				Plan:    plan(provision.ElevationFacts{PkexecPresent: true, AgentPresent: true}),
				Elapsed: 8 * time.Second,
			}, false)
		}},
		{"wizard_elevation_no_agent", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardElevationScreen(t, g, mo, w, ElevationScreen{
				Plan:    plan(provision.ElevationFacts{PkexecPresent: true}),
				Elapsed: 2 * time.Second, Polling: true,
			}, false)
		}},
		{"wizard_elevation_declined", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardElevationScreen(t, g, mo, w, ElevationScreen{Plan: plan(provision.ElevationFacts{})}, false)
		}},
		{"wizard_pairing_open", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: opened, Now: opened.Add(90 * time.Second),
				Window: provision.PairWindowDuration, Device: "MuseGadgetDA7113",
			})
		}},
		{"wizard_pairing_slow", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: opened, Now: opened.Add(6 * time.Minute),
				Window: provision.PairWindowDuration, Device: "MuseGadgetDA7113",
			})
		}},
		{"wizard_pairing_warn", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: opened, Now: opened.Add(9*time.Minute + 30*time.Second),
				Window: provision.PairWindowDuration, Device: "MuseGadgetDA7113",
			})
		}},
		{"wizard_pairing_no_identity", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: opened, Now: opened.Add(90 * time.Second),
				Window: provision.PairWindowDuration, Device: "",
			})
		}},
		{"wizard_pairing_paired", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairPaired, provision.WindowState{}, false)
		}},
		{"wizard_pairing_closed", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairWindowClosed, provision.WindowState{}, false)
		}},
		{"wizard_pairing_still_open", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairWindowStillOpen,
				provision.WindowState{Open: true, ExpiresAt: opened.Add(4 * time.Minute)}, false)
		}},
		{"wizard_pairing_auth_failed", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairAuthFailed, provision.WindowState{}, false)
		}},
		{"wizard_pairing_storage_error", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairStorageError, provision.WindowState{}, false)
		}},
		{"wizard_pairing_trust_store", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairTrustStore, provision.WindowState{}, false)
		}},
		{"wizard_pairing_unreachable", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairServiceUnreachable, provision.WindowState{}, false)
		}},
		{"wizard_pairing_already", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardPairingOutcomeFrame(t, g, mo, w, provision.PairAlreadyPaired, provision.WindowState{}, false)
		}},
		{"wizard_pairing_rehearsal_done", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardRehearsalDoneFrame(t, g, mo, w)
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

// Every outcome's sentence is the mechanics', and eight distinct outcomes stay
// eight distinct screens.
func TestEveryPairOutcomeUsesTheMechanicsSentence(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	seen := map[string]provision.PairOutcome{}
	for outcome, sentence := range pairingSentenceWords() {
		body := squash(plain(strings.Join(WizardPairingOutcomeFrame(tok, g, mo, 80, outcome,
			provision.WindowState{ExpiresAt: fixedNow().Add(time.Minute)}, false), "\n")))
		if !strings.Contains(body, squash(sentence)) {
			t.Fatalf("%s: the screen does not carry %q:\n%s", outcome, sentence, body)
		}
		if prev, ok := seen[squash(sentence)]; ok {
			t.Fatalf("%s and %s share a sentence", prev, outcome)
		}
		seen[squash(sentence)] = outcome
	}
}
