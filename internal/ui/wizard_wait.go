package ui

// The wizard's waiting states (waiting-states.md section 4, wizard.md section 4;
// swarm-erj.65).
//
// A wizard wait is not a new kind of screen. It is .53's step frame with a .64
// wait line in its slot, plus the tag the frame already knows how to carry. This
// file decides only what each state SAYS and WHEN it changes: the thresholds, the
// escalation sentences, the countdown and the terminal forms. Every row it draws
// comes from WizardStep.Frame, Wait.Line, Progress.Line or Notice.Line, so a
// wizard wait cannot be fitted, coloured, tagged or clipped differently from a
// conversation wait - and a change to the grammar changes both.
//
// Two rules the bead turns on:
//
//  1. A terminal state is a sentence, not a spinner. Every deadline here produces
//     a Notice failure or the route's own cancel row, never a stopped marker.
//  2. Mono must still speak. Every state is distinguishable by its words at the
//     ASCII tier: "waiting for your phone - 8m48s left" survives with no colour,
//     no pulse and no glyph.

import (
	"fmt"
	"strings"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// The documented thresholds, in one place so a test pins the moment a state
// changes its sentence rather than the millisecond a fixture happened to pick.
const (
	// WizardStartSlow is when the start admits it may take longer (W-01).
	WizardStartSlow = 3 * time.Second
	// WizardStartGiveUp is when muse-core is declared not started (W-01).
	WizardStartGiveUp = 15 * time.Second
	// WizardProvisionSlow is how long one installation phase may run before it
	// says why (W-04).
	WizardProvisionSlow = 2 * time.Minute
	// WizardFinishSlow / WizardFinishGiveUp are W-06c's 90 s and 5 min.
	WizardFinishSlow   = 90 * time.Second
	WizardFinishGiveUp = 5 * time.Minute
	// WizardPairSlowPulse is when the pairing pulse halves its cadence, and
	// WizardPairWarn is the one-minute warning (W-06b).
	WizardPairSlowPulse = 5 * time.Minute
	WizardPairWarn      = time.Minute
	// WizardPairWindow is the SDK's own window (pair.py:32).
	WizardPairWindow = wizard.PairWindow
	// WizardRegisterBound is the SDK's registration wait (link.py).
	WizardRegisterBound = 10 * time.Second
	// WizardVerifyBound is the live-verification deadline (S6).
	WizardVerifyBound = wizard.VerifyBound
	// WizardRehearsal is the mock footer's line: the one sentence a mock run
	// must carry so it can never be read as a device result.
	WizardRehearsal = "rehearsal - mock link, nothing here is verified on a device"
)

// wizardFooter is the non-mock key legend: the two exits a person looks for.
func wizardFooter(g Glyphs) string {
	return "esc to go back " + g.Text(GlyphSep) + " ctrl+c to quit"
}

// wizardScreen assembles one frame from the components. It is the only place a
// wizard wait becomes rows.
func wizardScreen(t Tokens, g Glyphs, mo Motion, width int, step wizard.StepID, title string, body, slot []string, footer string, mock bool) []string {
	st, ok := wizard.StepFor(step)
	if !ok {
		// An unknown step is a programming error, and a frame that guessed one
		// would put the person on a screen the route does not have.
		return []string{string(step) + ": not a wizard step"}
	}
	if footer == "" {
		footer = wizardFooter(g)
	}
	if mock {
		// The rehearsal line rides the footer, and the wait line already carries
		// the mock tag. Both survive a narrow pane: the footer clips in the
		// middle, so "rehearsal" and the keys stay while the middle goes.
		footer = WizardRehearsal + " " + g.Text(GlyphSep) + " " + footer
	}
	link := "unlinked"
	if mock {
		link = "mock"
	}
	number, _ := st.Number()
	return WizardStep{
		Number: number,
		Total:  wizard.Total(),
		Name:   st.Name,
		Link:   link,
		Title:  title,
		Body:   body,
		Slot:   slot,
		Footer: footer,
	}.Frame(t, g, mo, width)
}

// wizardWaitLine renders the one wait row for a state.
func wizardWaitLine(t Tokens, g Glyphs, mo Motion, width int, w Wait) string {
	return w.Line(t, g, mo, max(ContentWidth(width)-2, 1))
}

// wizardNotice renders a notice as the slot's rows. A notice that does not
// validate draws nothing rather than a half-anatomy, which is why the error is
// dropped only after being checked.
func wizardNotice(t Tokens, g Glyphs, width int, n Notice) []string {
	line, err := n.Line(t, g, max(ContentWidth(width)-2, 1))
	if err != nil {
		return nil
	}
	rows := strings.Split(line, "\n")
	for i := range rows {
		rows[i] = "  " + rows[i]
	}
	return rows
}

// -- W-01 / W-02: start and probes -----------------------------------------

// WizardStartFrame is the app starting: under 200 ms nothing animates (the
// grammar shows no elapsed before two seconds anyway), from 3 s it admits the
// first run may be slow, and at 15 s it stops pretending and says what to do.
func WizardStartFrame(t Tokens, g Glyphs, mo Motion, width int, elapsed time.Duration, mock bool) []string {
	body := []string{
		"Checking the core and the app state directory.",
		"Nothing here writes to a device.",
	}
	if elapsed >= WizardStartGiveUp {
		notice := Notice{
			Class: NoticeFailure,
			What:  "muse-core did not start",
			Why:   "the core was still starting after 15 seconds",
			Do:    "press l for the log, then r to try again",
			Kept:  "nothing has been sent",
		}
		return wizardScreen(t, g, mo, width, wizard.Readiness, "Starting.", nil, wizardNotice(t, g, width, notice), "", mock)
	}
	w := Wait{Kind: WaitWizard, HeadOverride: "starting muse-core", Elapsed: elapsed, Mock: mock}
	if elapsed >= WizardStartSlow {
		w.SlowOverride = "first run may take longer"
	}
	return wizardScreen(t, g, mo, width, wizard.Readiness, "Starting.", body,
		[]string{wizardWaitLine(t, g, mo, width, w)}, "", mock)
}

// -- W-04: runtime provisioning --------------------------------------------

// WizardPhase is one installation phase. Done rows carry their duration; the
// running one carries the elapsed time the progress row already shows.
type WizardPhase struct {
	Name string
	Done bool
}

// WizardProvisionFrame is provisioning: a real counter over named phases, never
// a percentage of time. The bar only moves when Done does.
func WizardProvisionFrame(t Tokens, g Glyphs, mo Motion, width int, done, total int, running string, elapsed time.Duration, phases []WizardPhase, mock bool) []string {
	w := Wait{Kind: WaitWizard, HeadOverride: running, Elapsed: elapsed, Mock: mock}
	if elapsed >= WizardProvisionSlow {
		// The progress row already says "nothing to do"; the wait line says only
		// what changed, which is why this is slow.
		w.SlowOverride = "this is one large download"
	}
	progress := Progress{
		Phase:     running,
		Done:      done,
		Total:     total,
		Elapsed:   elapsed,
		Meanwhile: "nothing to do",
	}
	body := make([]string, 0, len(phases))
	for i, p := range phases {
		if i >= 5 && len(phases) > 6 {
			body = append(body, fmt.Sprintf("%s %d more phases", g.Text(GlyphEllipsis), len(phases)-i))
			break
		}
		mark := g.Text(GlyphWorkingHollow)
		line := p.Name
		if p.Done {
			mark = g.Text(GlyphWorking)
		}
		body = append(body, mark+" "+line)
	}
	slot := []string{
		progress.Line(t, g, mo, max(ContentWidth(width)-2, 1)),
		wizardWaitLine(t, g, mo, width, w),
	}
	if mock {
		body = append(body, "installing runtime - mock link stays available the whole time")
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "Installing what Muse needs. This runs once.", body, slot, "", mock)
}

// -- W-06a / G1: elevation --------------------------------------------------

// WizardElevationFrame is the wait for the operating system's approval dialog.
// It names the fixed command, because "waiting for system approval" without
// saying what is being approved is a request for blind trust.
func WizardElevationFrame(t Tokens, g Glyphs, mo Motion, width int, elapsed time.Duration, dialogAvailable bool, mock bool) []string {
	body := []string{
		"Your system will ask you to approve opening Bluetooth pairing.",
		"It runs one fixed command: musegadget pair.",
	}
	if !dialogAvailable {
		body = []string{
			"This session can't show a system approval dialog.",
			"Run: sudo musegadget pair",
			"It opens pairing for 10 minutes; this screen updates by itself.",
		}
	}
	w := Wait{
		Kind:         WaitWizard,
		HeadOverride: "waiting for system approval",
		Elapsed:      elapsed,
		Mock:         mock,
	}
	return wizardScreen(t, g, mo, width, wizard.Elevation, "One approval, once.", body,
		[]string{wizardWaitLine(t, g, mo, width, w)}, "", mock)
}

// -- W-06b: pairing window --------------------------------------------------

// WizardPairingFrame is the ten-minute pairing window: a countdown from the SDK's
// own 600 s, a pulse that halves its cadence at five minutes left, a one-minute
// warning, and the phone steps kept on screen throughout because the person is
// holding a phone, not reading the terminal.
func WizardPairingFrame(t Tokens, g Glyphs, mo Motion, width int, openedAt, now time.Time, device string, mock bool) []string {
	// The decision uses the real remaining time; the display uses whole seconds.
	// Comparing the truncated value would fire the one-minute warning at 60.9 s.
	window := WizardPairWindow
	if mock {
		// A rehearsal runs the same screen at RehearsalSpeed: a developer should not
		// wait ten minutes to see the next one.
		window = WizardPairWindow / wizard.RehearsalSpeed
	}
	remaining := openedAt.Add(window).Sub(now)
	display := remaining.Truncate(time.Second)
	body := []string{
		"In the Muse app: Settings - Devices - Developer mode - Add Device (+)",
		"Choose:          " + device,
		"Then: continue past the community-device warning if this is yours",
		"and answer the Wi-Fi question by accepting the network shown",
	}
	w := Wait{
		Kind:          WaitWizard,
		HeadOverride:  "waiting for your phone",
		Elapsed:       now.Sub(openedAt),
		HaveRemaining: true,
		Remaining:     display,
		Mock:          mock,
	}
	if remaining <= WizardPairSlowPulse {
		// Not a new marker: the same three frames at the slower cadence already in
		// the table, so the row's shape and width do not change when it slows.
		w.PulseCadence = BusyDotPulse
		w.SlowOverride = "if the phone can't find the device, keep the app open and press r to reopen"
	}
	slot := []string{wizardWaitLine(t, g, mo, width, w)}
	if remaining <= WizardPairWarn && remaining > 0 {
		warn := Notice{
			Class: NoticeAttention,
			What:  "pairing closes in 1 minute",
			Do:    "r reopens it for another 10 minutes",
		}
		slot = append(wizardNotice(t, g, width, warn), slot...)
	}
	return wizardScreen(t, g, mo, width, wizard.Pairing, "Pairing is open. Take your phone.", body, slot,
		"The window closes on its own after 10 minutes - r reopens it - esc stops it", mock)
}

// WizardPairingClosedFrame is WINDOW_CLOSED: a terminal screen, not a blank step.
func WizardPairingClosedFrame(t Tokens, g Glyphs, mo Motion, width int, mock bool) []string {
	notice := Notice{
		Class: NoticeFailure,
		What:  "the pairing window closed after 10 minutes without a device pairing",
		Why:   "no phone asked to pair while the window was open",
		Do:    "r opens pairing again",
		Kept:  "nothing was paired and no credentials were written",
	}
	body := []string{"Phones must be on the same account as your SDK token."}
	return wizardScreen(t, g, mo, width, wizard.Pairing, "The window closed.", body,
		wizardNotice(t, g, width, notice), "r open pairing again - esc leaves the wizard", mock)
}

// WizardFinishingFrame is W-06c: the device is finishing its own setup. It never
// claims to know what the phone is showing, and it escalates twice.
func WizardFinishingFrame(t Tokens, g Glyphs, mo Motion, width int, elapsed time.Duration, mock bool) []string {
	body := []string{
		"Paired. Muse is finishing the device setup on the phone.",
		"Answer any prompt the Muse app shows, then come back here.",
	}
	w := Wait{
		Kind:           WaitWizard,
		HeadOverride:   "finishing setup",
		Elapsed:        elapsed,
		ActionOverride: "nothing to do",
		Mock:           mock,
	}
	if elapsed >= WizardFinishSlow {
		// The phone instruction goes in the body: a wait row that carries the whole
		// escalation loses it to the fitting rule at 80 columns.
		w.SlowOverride = "taking longer than usual"
		body = append(body, "Check the phone screen.")
	}
	footer := "esc stops waiting - ctrl+c to quit"
	if elapsed >= WizardFinishGiveUp {
		body = append(body,
			"Still waiting after five minutes.",
			"r to start over - l for the log")
		w.SlowOverride = ""
		footer = "r start over - l for the log - esc stops waiting"
	}
	return wizardScreen(t, g, mo, width, wizard.Pairing, "Paired.", body,
		[]string{wizardWaitLine(t, g, mo, width, w)}, footer, mock)
}

// -- W-07: Link registration ------------------------------------------------

// WizardRegisteringFrame shows the SDK's real ten-second bound, so the wait has
// an end the person can see.
func WizardRegisteringFrame(t Tokens, g Glyphs, mo Motion, width int, elapsed time.Duration, mock bool) []string {
	w := Wait{
		Kind:         WaitWizard,
		HeadOverride: "connecting",
		Elapsed:      elapsed,
		SlowOverride: "10s timeout",
		Mock:         mock,
	}
	body := []string{
		"Talking to Muse.",
		"Registering this machine as a Link node.",
	}
	return wizardScreen(t, g, mo, width, wizard.Register, "Connecting this machine to Muse.", body,
		[]string{wizardWaitLine(t, g, mo, width, w)}, "", mock)
}

// WizardRegisterTimeoutFrame is the registration failure: a network problem that
// names itself, not a spinner that stopped.
func WizardRegisterTimeoutFrame(t Tokens, g Glyphs, mo Motion, width int, mock bool) []string {
	notice := Notice{
		Class: NoticeFailure,
		What:  "Muse did not answer the registration in 10 seconds",
		Why:   "this is a network or firewall problem, not a pairing problem",
		Do:    "check that HTTPS to Muse is allowed, then press r",
		Kept:  "not linked",
	}
	return wizardScreen(t, g, mo, width, wizard.Register, "Connecting this machine to Muse.", nil,
		wizardNotice(t, g, width, notice), "r try again - esc stops - ctrl+c to quit", mock)
}

// -- S6: live verification --------------------------------------------------

// WizardVerifyFrame is the first message: the wait for a reply, with the message
// that was sent kept on screen so the reply can be read against it.
func WizardVerifyFrame(t Tokens, g Glyphs, mo Motion, width int, elapsed time.Duration, reply string, mock bool) []string {
	w := Wait{Kind: WaitWizard, HeadOverride: "waiting for a reply", Elapsed: elapsed, Mock: mock}
	body := []string{
		"Saying hello to Muse.",
		"you   Hello from the Muse for Linux app - this is its first live message.",
	}
	if reply != "" {
		body = append(body, "Muse  "+reply)
	}
	if elapsed >= WizardVerifyBound {
		notice := Notice{
			Class: NoticeFailure,
			What:  "Muse did not answer in 60 seconds",
			Why:   "the link is registered but the VM is not responding",
			Do:    "press r to try again, or /doctor for the setup checks",
			Kept:  "not verified",
		}
		return wizardScreen(t, g, mo, width, wizard.Verify, "Saying hello to Muse.", nil,
			wizardNotice(t, g, width, notice), "r try again - esc stops - ctrl+c to quit", mock)
	}
	return wizardScreen(t, g, mo, width, wizard.Verify, "Saying hello to Muse.", body,
		[]string{wizardWaitLine(t, g, mo, width, w)}, "", mock)
}

// WizardCancelledFrame is what a stopped wait leaves on screen: the step's own
// cancel sentence, taken from the route's table so the key handler and the screen
// cannot describe one cancellation two ways (wizard.md section 8).
func WizardCancelledFrame(t Tokens, g Glyphs, mo Motion, width int, step wizard.StepID, mock bool) []string {
	outcome, ok := wizard.CancelOutcomes[step]
	if !ok {
		outcome = wizard.CancelOutcome{Sentence: "stopped", Landed: "nothing was changed"}
	}
	notice := Notice{
		Class: NoticeAttention,
		What:  outcome.Sentence,
		Do:    "esc leaves the wizard, or l to link when you're ready",
	}
	if outcome.Landed != "" {
		notice.Why = outcome.Landed
	}
	return wizardScreen(t, g, mo, width, step, "Stopped.", nil,
		wizardNotice(t, g, width, notice), "", mock)
}

// WizardDoneFrame is S7: the terminal step. In mock it says what a rehearsal
// proved and, in the same breath, what it did not - a completed rehearsal is the
// most likely place for a developer to mistake the app working for a gadget
// working.
func WizardDoneFrame(t Tokens, g Glyphs, mo Motion, width int, level wizard.Level, device string, mock bool) []string {
	if mock {
		return wizardScreen(t, g, mo, width, wizard.Done, "Rehearsal finished - mock link.",
			[]string{
				// The terminal sentence is a body row, not the wait line's detail:
				// it is the result, and a result that only existed as a status-line
				// segment would be the first thing a narrow screen dropped.
				wizard.MockTerminal,
				"Nothing here was verified on a device.",
				"No gadget is paired and no message left this machine.",
				"Starting the shell in mock mode.",
			},
			[]string{wizardWaitLine(t, g, mo, width, Wait{Kind: WaitIdle, Mock: true})}, "", true)
	}
	body := []string{"transport real - registered"}
	if device != "" {
		body = append(body, "node "+device)
	}
	body = append(body, level.LinkWords(), "Starting your first chat.")
	return wizardScreen(t, g, mo, width, wizard.Done, "Linked to Muse.", body,
		[]string{wizardWaitLine(t, g, mo, width, Wait{Kind: WaitIdle})}, "", false)
}
