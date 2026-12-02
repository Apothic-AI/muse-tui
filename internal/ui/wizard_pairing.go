package ui

// Elevation and the pairing window: S2's gate (G1) and S4
// (docs/design/wizard.md sections 4 and 5; swarm-erj.60).
//
// The mechanics are lifecycle's (internal/provision, .48/.60): PlanElevation
// decides which path a machine has, PairWindow opens, reattaches and cancels a
// window, PairSentence words every outcome, DeviceName applies the SDK's naming
// rule and PhoneSteps carries the phone wording. This file draws those facts and
// owns nothing they already decide - in particular it never re-derives a device
// name (two derivations eventually disagree and the person reads the wrong name)
// and never renders a countdown from a pre-computed string (a second clock).
//
// Two rules from section 5 that are visible in the shape of this file:
//
//   - there is no password field. Elevation is the provisioning privilege path
//     the person already approved; the TUI never collects a credential for sudo.
//   - the window is a pairing surface, so closing it is a security action: esc
//     stops it, and the sentence that follows is the mechanics' own.

import (
	"context"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// ElevationScreen is G1's state: the plan the mechanics chose, and how long the
// person has been looking at it.
type ElevationScreen struct {
	Plan     provision.ElevationPlan
	Elapsed  time.Duration
	Polling  bool // the no-agent path: the app is watching for the result
	Finished bool // the window opened elsewhere and this screen is leaving
}

// WizardElevationScreen is G1: why, what, and how to undo, before anything is
// invoked. The path only changes what the last two lines say.
func WizardElevationScreen(t Tokens, g Glyphs, mo Motion, width int, s ElevationScreen, mock bool) []string {
	body := []string{
		"Pairing opens a Bluetooth window and saves this device's credentials.",
		"It runs one fixed command: musegadget pair.",
		"Nothing is typed here, and no password is ever asked for in this window.",
		"To undo it later, run: musegadget unpair",
	}
	var slot []string
	switch s.Plan.Path {
	case provision.PathPreauthorised:
		slot = []string{wizardWaitLine(t, g, mo, width, Wait{
			Kind: WaitWizard, HeadOverride: "opening the pairing window", Elapsed: s.Elapsed, Mock: mock,
		})}
	case provision.PathNoAgent:
		body = []string{
			s.Plan.Sentence,
			"This machine has no privilege dialog, so you run it yourself.",
			"Nothing is paired until that command finishes.",
			"To undo it later, run: musegadget unpair",
		}
		slot = []string{
			t.Style(RoleInk).Render("  " + s.Plan.Command),
			wizardWaitLine(t, g, mo, width, Wait{
				Kind: WaitWizard, HeadOverride: "watching for the window", Elapsed: s.Elapsed, Mock: mock,
			}),
		}
	case provision.PathDeclined:
		body = []string{
			s.Plan.Sentence,
			"Pairing is the step that gives this machine its Muse identity.",
			"Without it, chats stay on this machine only.",
			"To undo it later, run: musegadget unpair",
		}
		slot = wizardNotice(t, g, width, Notice{
			Class: NoticeFailure,
			What:  "pairing needs administrator permission",
			Do:    "install polkit, or run musegadget pair yourself and press r",
			Kept:  "nothing was changed and nothing was paired",
		})
	default: // PathDialog
		slot = []string{wizardWaitLine(t, g, mo, width, Wait{
			Kind: WaitWizard, HeadOverride: "waiting for system approval", Elapsed: s.Elapsed, Mock: mock,
		})}
	}
	footer := "esc stops pairing " + g.Text(GlyphSep) + " ctrl+c to quit"
	if s.Plan.Path == provision.PathDeclined {
		footer = "r tries again " + g.Text(GlyphSep) + " esc leaves the wizard"
	}
	return wizardScreen(t, g, mo, width, wizard.Elevation, "One approval, once.", body, slot, footer, mock)
}

// PairingScreen is S4's state, as facts.
//
// Window is the length THIS window is open for, passed in rather than assumed: a
// rehearsal runs the same screen against an accelerated window, and a screen that
// decided its own duration would be the second clock the mechanics refused to
// build.
type PairingScreen struct {
	Open     bool
	OpenedAt time.Time
	Window   time.Duration
	Now      time.Time
	Device   string
	Mock     bool
}

// WizardPairingWindowFrame is S4 with the window open: the device name, the phone
// steps, a countdown from the window's own start, and a marker that slows rather
// than stops when the window has been open a while.
func WizardPairingWindowFrame(t Tokens, g Glyphs, mo Motion, width int, s PairingScreen) []string {
	if s.Window <= 0 {
		s.Window = provision.PairWindowDuration
	}
	remaining := s.OpenedAt.Add(s.Window).Sub(s.Now)
	display := remaining.Truncate(time.Second)
	if display < 0 {
		display = 0
	}
	body := []string{
		"In the Muse app: Developer mode, then Add Device (+).",
		// The pronoun is what an unread identity renders, in the same place a name
		// would go: a blank after "Choose:" would read as a device with no name,
		// which is the defect this line exists to avoid.
		"Choose: " + phoneStepName(s.Device),
	}
	body = append(body, provision.PhoneSteps(phoneStepName(s.Device))...)
	w := Wait{
		Kind:          WaitWizard,
		HeadOverride:  "waiting for your phone",
		Elapsed:       s.Now.Sub(s.OpenedAt),
		HaveRemaining: true,
		Remaining:     display,
		Mock:          s.Mock,
	}
	if remaining <= WizardPairSlowPulse {
		// Not a new marker: the same three frames at a slower cadence, so the row
		// does not change width when it slows down.
		w.PulseCadence = BusyDotPulse
		w.SlowOverride = "if the phone cannot find the device, keep the app open and press r"
	}
	slot := []string{wizardWaitLine(t, g, mo, width, w)}
	if remaining <= WizardPairWarn && remaining > 0 {
		slot = append(wizardNotice(t, g, width, Notice{
			Class: NoticeAttention,
			What:  "pairing closes in 1 minute",
			Do:    "r reopens it for another 10 minutes",
		}), slot...)
	}
	footer := "r reopens it " + g.Text(GlyphSep) + " esc stops it " + g.Text(GlyphSep) + " nothing is paired until your phone confirms"
	if s.Mock {
		footer = "rehearsal - a mock window pairs nothing and proves nothing about a device"
	}
	return wizardScreen(t, g, mo, width, wizard.Pairing, "Pairing is open. Take your phone.", body, slot, footer, s.Mock)
}

// WizardPairingOutcomeFrame is every way the window can end. The sentence is
// provision.PairSentence's, because the mechanics own the vocabulary; what this
// file adds is only the next action, which is a screen's job.
func WizardPairingOutcomeFrame(t Tokens, g Glyphs, mo Motion, width int, outcome provision.PairOutcome, state provision.WindowState, mock bool) []string {
	// PairSentenceAt, not PairSentence: the still-open case's sentence is the one
	// that needs a fact (when the window closes by itself), and a screen that
	// reworded it would be promising a time it does not know.
	sentence := provision.PairSentenceAt(outcome, state.ExpiresAt)
	if mock {
		// A rehearsal never claims an outcome it did not earn: the mechanics'
		// sentence is replaced wholesale, not annotated.
		return WizardRehearsalDoneFrame(t, g, mo, width)
	}
	switch outcome {
	case provision.PairPaired:
		// The window's job is done; S5 takes over with the finishing screen, and the
		// heading carries the mechanics' own sentence rather than a second one.
		return WizardFinishingFrame(t, g, mo, width, 0, false)
	}
	what := sentence
	do := "r opens the window again"
	kept := "nothing was paired"
	class := NoticeFailure
	switch outcome {
	case provision.PairAlreadyPaired:
		what = provision.PairSentence(provision.PairAlreadyPaired)
		do = "press v to verify the live link, or p to pair again with the current token"
		kept = "the existing pairing was left alone"
	case provision.PairInvalidSDKToken:
		do = "esc goes back to the token step and paste it again"
		kept = "nothing was paired and the token was not saved"
	case provision.PairAuthFailed:
		do = "check the token is still listed at gadgets.muse.ai, then press r"
		kept = "nothing was paired"
	case provision.PairStorageError:
		do = "the core's log is in /logs; the device is not linked yet"
		kept = "the pairing finished but its credentials are not on this machine"
	case provision.PairTrustStore:
		do = "fix this machine's CA configuration, then press r"
		kept = "nothing was paired"
	case provision.PairServiceUnreachable:
		do = "the musegadget service needs to run; press r to try again"
		kept = "nothing was paired"
	case provision.PairWindowStillOpen:
		// The window is still advertising. Nothing may claim otherwise: this screen
		// says what the helper reported and what it means for the person holding the
		// phone, which is that the window is a pairing surface until it expires.
		class = NoticeAttention
		do = "keep this machine where it is and let the window expire, or press r to try again"
		kept = "the helper is still advertising, so a phone can still pair until it closes"
	default:
		// An outcome this screen has not been taught - the still-open cancel is the
		// one on its way - is drawn as ATTENTION with the mechanics' own sentence and
		// no claim about what happened to the window: only the helper knows whether it
		// is still advertising, and guessing "nothing was paired" there is exactly the
		// over-claim the still-open case exists to prevent.
		kept = ""
		do = "press r to try again"
		class = NoticeAttention
	}
	if outcome == provision.PairAlreadyPaired {
		class = NoticeAttention
	}
	notice := Notice{Class: class, What: what, Do: do, Kept: kept}
	body := []string{
		"The pairing window is closed.",
		"A closed window advertises nothing, so nothing can pair until you reopen it.",
	}
	return wizardScreen(t, g, mo, width, wizard.Pairing, "The pairing window is closed.", body,
		wizardNotice(t, g, width, notice), "r opens pairing again "+g.Text(GlyphSep)+" esc leaves the wizard", false)
}

// WizardRehearsalDoneFrame is where a mock window ends.
//
// It says what a rehearsal proved and what it did not, and it never uses a
// pairing sentence: there is no device, so there is no outcome. This is the
// frame that keeps a developer from reading a green screen as a paired phone.
func WizardRehearsalDoneFrame(t Tokens, g Glyphs, mo Motion, width int) []string {
	body := []string{
		wizard.MockTerminal,
		wizard.MockVerified,
		"No gadget was found, no window was opened and nothing was paired.",
	}
	return wizardScreen(t, g, mo, width, wizard.Pairing, "Rehearsal pairing finished.", body,
		[]string{wizardWaitLine(t, g, mo, width, Wait{Kind: WaitIdle, Mock: true})},
		"rehearsal - enter to keep going - esc leaves the wizard", true)
}

// pairingSentenceWords is exported for the tests that assert the screen does not
// reword the mechanics: a sentence the screen invented would not be in this list.
// phoneStepName is what the phone instruction calls the device. Until the
// mechanics take a "was a name read" flag (swarm-tugt), "your gadget" is the
// pronoun their !ok branch uses, so this screen already says the right sentence
// and the switch to their signature is mechanical.
func phoneStepName(device string) string {
	if device == "" {
		return "your gadget"
	}
	return device
}

func pairingSentenceWords() map[provision.PairOutcome]string {
	out := map[provision.PairOutcome]string{}
	for _, outcome := range []provision.PairOutcome{
		provision.PairPaired, provision.PairWindowClosed, provision.PairAlreadyPaired,
		provision.PairInvalidSDKToken, provision.PairAuthFailed, provision.PairStorageError,
		provision.PairTrustStore, provision.PairServiceUnreachable,
	} {
		out[outcome] = strings.TrimSpace(provision.PairSentence(outcome))
	}
	return out
}

// -- the model's side -------------------------------------------------------

// SetPairWindow is how a launch hands over the mechanics: lifecycle's PairWindow,
// configured with the state root and the escalation prefix. Nil leaves pairing
// unavailable, and the screen says so rather than drawing a window it cannot open.
func (m *Model) SetPairWindow(w *provision.PairWindow) { m.pairWindow = w }

// SetElevationProbe supplies the three facts PlanElevation decides from. The real
// one is wizard.ReadElevationFacts; a test supplies a machine.
func (m *Model) SetElevationProbe(probe func() wizard.ElevationFacts) { m.elevationProbe = probe }

// pairFacts is the probe's answer translated into the mechanics' shape. The two
// packages deliberately do not import each other: this file is the one place both
// exist, and the translation is three field copies a reader can check at a glance.
//
// A build with no probe is a machine with no dialog: PlanElevation then prints the
// exact command, which is honest, instead of promising a prompt nobody can show.
func (m Model) pairFacts() provision.ElevationFacts {
	if m.elevationProbe == nil {
		return provision.ElevationFacts{}
	}
	facts := m.elevationProbe()
	return provision.ElevationFacts{
		PkexecPresent: facts.PkexecPresent,
		AgentPresent:  facts.AgentPresent,
		Preauthorised: facts.Preauthorised,
	}
}

// deviceName is the name the phone will look for, and "" when there is no name to
// look for. In a rehearsal it is the simulator's own name (a stable fiction, so a
// developer can read the screen); on a real launch it is the mechanics' rule
// applied to the adapter's address.
//
// There is NO fallback: the six trailing hex digits are the discriminator, so a
// name without them names a device that cannot appear on a phone. When the address
// cannot be read this returns "" and the screen says "your gadget" - which is why
// this must stay empty rather than becoming the mechanics' plain prefix.
func (m Model) deviceName() string {
	if m.pairingMock() {
		return wizard.NewRehearsal(hostnameOr("this machine")).DeviceName()
	}
	address := m.adapterAddress
	if address == "" && m.adapterAddressProbe != nil {
		address = m.adapterAddressProbe()
	}
	if strings.TrimSpace(address) == "" {
		return ""
	}
	return provision.DeviceName(address)
}

// pairingMock reports whether this run is a rehearsal.
func (m Model) pairingMock() bool {
	return wizard.Classify(m.wizardStatus()) == wizard.LevelMock
}

// enterPairing opens S4: it reattaches to an open window, or decides how to open
// one. It never starts a second window beside a live one - the mechanics'
// reattach rule is what keeps a phone from pairing with the wrong instance.
func (m *Model) enterPairing() {
	m.pairOutcome = ""
	m.pairDecided = true
	if m.pairingMock() {
		// A rehearsal opens a simulated window for the accelerated length and runs
		// no helper at all. It ends at WizardRehearsalDoneFrame, never at an outcome.
		m.pairState = provision.WindowState{Open: true, OpenedAt: m.nowFunc(), Reattached: false}
		m.pairPlan = provision.ElevationPlan{Path: provision.PathPreauthorised}
		m.motion = m.motion.With(SignalClock, SignalPulse)
		m.refreshWizard()
		return
	}
	if m.pairWindow == nil {
		m.pairPlan = provision.ElevationPlan{
			Path:     provision.PathDeclined,
			Sentence: "This build cannot open a pairing window.",
		}
		m.refreshWizard()
		return
	}
	m.pairDevice = m.deviceName()
	if state := m.pairWindow.State(); state.Open {
		m.pairState = state
		// Reattached: the window is already advertising, so nothing new starts and
		// the countdown continues from the record's own start time.
		m.pairPlan = provision.ElevationPlan{Path: provision.PathPreauthorised}
		m.motion = m.motion.With(SignalClock, SignalPulse)
		m.refreshWizard()
		return
	}
	m.pairPlan = provision.PlanElevation(m.pairFacts(), "")
	m.pairState = provision.WindowState{}
	if m.pairPlan.NeedsPolling {
		// No dialog on this machine: the person runs the printed command, and this
		// screen watches the record rather than waiting on a child it never spawned.
		m.motion = m.motion.With(SignalClock, SignalPulse)
		m.refreshWizard()
		return
	}
	if m.pairPlan.Path == provision.PathDeclined {
		m.refreshWizard()
		return
	}
	m.motion = m.motion.With(SignalClock, SignalPulse)
	m.refreshWizard()
}

// startPairingCmd runs the helper off the update loop. The mechanics block for the
// length of the window, which is exactly why this is a command and not a call.
func (m *Model) startPairingCmd() tea.Cmd {
	window := m.pairWindow
	if window == nil {
		return nil
	}
	w := *window
	return func() tea.Msg {
		state, outcome, err := w.Start(context.Background())
		return pairStartMsg{state: state, outcome: outcome, err: err}
	}
}

// pairTick keeps S4 honest once a second: it re-reads the record, so a window that
// expired while the screen was open closes on screen, and a window started by the
// person's own command in the no-agent path appears without this model ever having
// spawned it.
func (m *Model) pairTick() {
	if m.wizard == nil || m.wizard.step != wizard.Pairing || !m.pairDecided {
		return
	}
	if m.pairingMock() {
		rehearsal := wizard.NewRehearsal(hostnameOr("this machine"))
		if m.nowFunc().Sub(m.pairState.OpenedAt) >= rehearsal.Window() {
			m.pairOutcome = ""
			m.pairRehearsed = true
			m.motion = m.motion.Stop()
			m.refreshWizard()
		}
		return
	}
	if m.pairWindow == nil || m.pairOutcome != "" {
		return
	}
	state := m.pairWindow.State()
	switch {
	case state.Open:
		changed := !m.pairState.Open || state.OpenedAt != m.pairState.OpenedAt
		m.pairState = state
		if changed {
			m.refreshWizard()
		}
	case m.pairState.Open:
		// The record went away while the screen was open: the helper finished, and
		// the outcome arrives with pairStartMsg or - in the no-agent path, where this
		// model spawned nothing - the window simply closed.
		m.pairState = provision.WindowState{}
		m.setPairOutcome(provision.PairWindowClosed)
	}
}

// setPairOutcome records an outcome and words it from the mechanics. One place,
// so no caller can invent a pairing sentence.
func (m *Model) setPairOutcome(outcome provision.PairOutcome) {
	m.pairOutcome = outcome
	m.motion = m.motion.Stop()
	if outcome == provision.PairPaired {
		if doc := m.wizardDocument(); doc != nil {
			now := m.nowFunc()
			if doc.Evidence == nil {
				doc.Evidence = wizard.Evidence{}
			}
			doc.Evidence[wizard.Pairing] = wizard.StepEvidence{At: now, PairedAt: &now}
			doc.Complete(wizard.Pairing, now)
			m.saveWizardDocument()
		}
	}
	m.refreshWizard()
}

// cancelPairing is esc at S4. The window is a pairing surface, so closing it is
// the safe action; the sentence that follows is the mechanics' own, which is what
// keeps this screen from asserting "nothing was paired" when a helper would not
// stop.
func (m *Model) cancelPairing() {
	if !m.pairingMock() && m.pairWindow != nil {
		result := m.pairWindow.Cancel()
		// The mechanics decide what cancelling achieved. When it could not stop the
		// helper the record stays and the outcome says so, so this screen draws
		// "still open, closes by <time>" rather than the clean lie.
		m.pairState = result.State
		m.setPairOutcome(result.Outcome)
		return
	}
	m.pairOutcome = provision.PairWindowClosed
	m.pairState = provision.WindowState{}
	m.motion = m.motion.Stop()
	m.refreshWizard()
}

// pairingScreen is S4's state from the model. The window length is the rehearsal's
// when this is a mock run and the mechanics' own constant otherwise - passed in,
// never assumed by the frame.
func (m Model) pairingScreen() PairingScreen {
	window := provision.PairWindowDuration
	mock := m.pairingMock()
	if mock {
		window = wizard.NewRehearsal(hostnameOr("this machine")).Window()
	}
	device := m.pairDevice
	return PairingScreen{
		Open:     m.pairState.Open,
		OpenedAt: m.pairState.OpenedAt,
		Window:   window,
		Now:      m.nowFunc(),
		Device:   device,
		Mock:     mock,
	}
}

// pairFrame is which of S4's screens is drawn, from facts and never from a mode
// flag: an outcome wins, then a rehearsal that finished, then the open window.
func (m Model) pairFrame() []string {
	t, g, mo := m.tokens(), m.glyphsFor(), m.motionFor()
	width := m.contentWidthOr(0)
	if m.pairOutcome != "" {
		return WizardPairingOutcomeFrame(t, g, mo, width, m.pairOutcome, m.pairState, false)
	}
	if m.pairRehearsed {
		return WizardRehearsalDoneFrame(t, g, mo, width)
	}
	return WizardPairingWindowFrame(t, g, mo, width, m.pairingScreen())
}

// elevationFrame is G1.
func (m Model) elevationFrame() []string {
	t, g, mo := m.tokens(), m.glyphsFor(), m.motionFor()
	width := m.contentWidthOr(0)
	return WizardElevationScreen(t, g, mo, width, ElevationScreen{
		Plan:    m.pairPlan,
		Elapsed: m.motionFor().Elapsed(),
		Polling: m.pairPlan.NeedsPolling,
	}, m.pairingMock())
}

// pairStartMsg is the helper finishing. It carries the mechanics' outcome, never a
// screen-side guess: PairWindow.Start classifies the helper's own report.
type pairStartMsg struct {
	state   provision.WindowState
	outcome provision.PairOutcome
	err     error
}

// hostnameOr is the machine's name, or a plain phrase when it cannot be read. A
// rehearsal only needs a stable string to hash into a device name.
func hostnameOr(fallback string) string {
	name, err := os.Hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		return fallback
	}
	return name
}

// handlePairKey is S4's keyboard: r reopens, esc stops, v goes on to verification
// and p pairs again with the current token.
func (m *Model) handlePairKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.wizard == nil || m.wizard.step != wizard.Pairing {
		return false, nil
	}
	switch {
	case msg.Type == tea.KeyEsc:
		m.cancelPairing()
		return true, nil
	case msg.Type == tea.KeyRunes && len(msg.Runes) == 1:
		switch msg.Runes[0] {
		case 'r':
			m.pairRehearsed = false
			m.enterPairing()
			if m.pairPlan.NeedsPolling || m.pairPlan.Path == provision.PathDeclined {
				return true, nil
			}
			if m.pairingMock() {
				return true, nil
			}
			return true, m.startPairingCmd()
		case 'v':
			// Verification is S6's screen (.61); the pairing screen only offers the
			// key once it has an outcome that makes verification meaningful.
			if m.pairOutcome == provision.PairAlreadyPaired || m.pairOutcome == provision.PairPaired {
				m.replaceWizard(wizard.Verify)
				return true, nil
			}
			return true, nil
		}
		return true, nil
	}
	return true, nil
}

// SetAdapterAddressProbe supplies the Bluetooth address the device name is derived
// from. It is read once and kept: a name that changed between frames would send
// the person looking for a device that is not advertising.
func (m *Model) SetAdapterAddressProbe(probe func() string) {
	m.adapterAddressProbe = probe
	if probe != nil {
		m.adapterAddress = probe()
	}
}
