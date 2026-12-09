package ui

// S5 registration and S6 live verification (docs/design/wizard.md section 4;
// swarm-erj.61).
//
// The step that makes the wizard's promise real. Two things follow from that and
// neither is a matter of taste:
//
//   - a success is the four facts and a real reply, never one of them. The frame
//     is built from wizard.Registration, which refuses to be ready without all
//     four, so a screen cannot show green on three.
//   - a reply that says "not paired" is a failure. It is drawn as one, with the
//     next action, because a person who reads it as an answer will believe the
//     wizard verified something it did not.
//
// The words come from wizard.SentenceFor and wizard.RegistrationOf: this file
// joins them with the tier's separator so a mono frame stays ASCII, and adds the
// phase list, which is the one thing the facts alone cannot draw.

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// registerPhases are S5's four rows, in the design's order.
var registerPhases = []string{
	"talking to Muse",
	"registering this machine",
	"opening a Link session",
	"ready",
}

// RegisterScreen is S5's state.
type RegisterScreen struct {
	Facts   wizard.RegistrationFacts
	Elapsed time.Duration
	Mock    bool
}

// WizardRegisterScreen is S5: what is happening, which phase is done, and the
// SDK's real ten-second bound as a visible deadline rather than a hope.
func WizardRegisterScreen(t Tokens, g Glyphs, mo Motion, width int, s RegisterScreen) []string {
	reg := wizard.RegistrationOf(s.Facts)
	body := registerRows(t, g, reg, s.Mock)
	if reg.Node != "" {
		// A body row is added only when it says something the heading does not: the
		// heading is already "Connecting this machine to Muse.", and repeating it as row
		// 0 drew the same sentence twice (swarm-ch33).
		body = append([]string{"Connecting this machine to Muse as " + reg.Node + "."}, body...)
	}
	if reg.Muse != "" {
		// Shown only when the service reported it: an absent muse_name is not an
		// unknown to guess at.
		body = append(body, "Muse: "+reg.Muse)
	}
	w := Wait{
		Kind:         WaitWizard,
		HeadOverride: "connecting",
		Elapsed:      s.Elapsed,
		Mock:         s.Mock,
	}
	slot := []string{wizardWaitLine(t, g, mo, width, w)}
	if s.Elapsed >= wizard.RegisterBound {
		slot = append(slot, wizardNotice(t, g, width, Notice{
			Class: NoticeFailure,
			What:  "Muse did not answer the registration in 10 seconds",
			Do:    "this is a network or firewall problem, not a pairing problem; allow HTTPS to Muse, then press r",
			Kept:  "not linked",
		})...)
	}
	footer := "esc stops waiting " + g.Text(GlyphSep) + " ctrl+c to quit"
	if reg.Phase == wizard.RegBlocked {
		footer = "r checks again " + g.Text(GlyphSep) + " esc goes back " + g.Text(GlyphSep) + " ctrl+c to quit"
	}
	return wizardScreen(t, g, mo, width, wizard.Register, "Connecting this machine to Muse.", body, slot, footer, s.Mock)
}

// registerRows draws the phase list: each row says what it is doing, and a done
// row says so with the tier's own glyph.
func registerRows(t Tokens, g Glyphs, reg wizard.Registration, mock bool) []string {
	done := 0
	switch reg.Phase {
	case wizard.RegRegistering:
		done = 1
	case wizard.RegReady:
		done = 4
	case wizard.RegBlocked:
		done = 1
		if len(reg.Missing) == 0 {
			done = 0
		}
	}
	rows := make([]string, 0, len(registerPhases))
	for i, name := range registerPhases {
		mark := g.Text(GlyphWorkingHollow)
		style := RoleInkDim
		if i < done {
			mark = verifiedMark(g, mock)
			style = RoleInk
		} else if i == done && reg.Phase != wizard.RegBlocked {
			mark = g.Text(GlyphWorking)
			style = RoleInk
		}
		rows = append(rows, t.Style(style).Render(mark+" "+name))
	}
	if reg.Phase == wizard.RegBlocked {
		rows = append(rows, t.Style(RoleInkDim).Render("missing: "+strings.Join(reg.Missing, ", ")))
	}
	return rows
}

// WizardRegisterBlockedScreen is S5 when waiting cannot help: the facts are
// missing something only a person can supply, so the frame says which and stops.
func WizardRegisterBlockedScreen(t Tokens, g Glyphs, mo Motion, width int, s RegisterScreen) []string {
	reg := wizard.RegistrationOf(s.Facts)
	// The frame's heading is already "Connecting this machine to Muse.", so the body
	// does not repeat it: the heading and the first body row were the same sentence.
	// "a live link", not "a real transport": the service socket is the flagless
	// default and it is live, so naming "real" here told a working install it needed
	// the developer fallback (swarm-jrzb).
	body := []string{
		"Registration needs all four: a live link to Muse, a pairing, registration and a node id.",
		registerSentence(reg),
	}
	if reason := strings.TrimSpace(reg.Blocked); reason != "" {
		// The reason is a FACT, so it goes in the body and keeps its own words (the
		// service's reply verbatim when there is one). It used to be glued onto the
		// notice's action sentence, which then read "pairing.; press r" - a reason
		// belongs next to what it explains, not inside what the person should do.
		body = append(body, reason)
	}
	notice := Notice{
		Class: NoticeFailure,
		What:  "Muse cannot register this machine yet",
		// The action lives here, next to the reason it answers, and it names r. The
		// footer therefore does not repeat r (swarm-ch33): a frame names a key once,
		// or a person reading two versions of one instruction has to decide which is
		// authoritative.
		Do:   "press r to check again",
		Kept: "not linked",
	}
	return wizardScreen(t, g, mo, width, wizard.Register, "Connecting this machine to Muse.", body,
		wizardNotice(t, g, frameBodyWidth(width), notice), "esc goes back", s.Mock)
}

// registerSentence names what is missing in one line.
func registerSentence(reg wizard.Registration) string {
	if len(reg.Missing) == 0 {
		return "Nothing is missing."
	}
	return "Missing: " + strings.Join(reg.Missing, ", ") + "."
}

// WizardVerifyScreen is S6: the fixed hello, the stream as it arrives, and the
// sixty-second bound.
func WizardVerifyScreen(t Tokens, g Glyphs, mo Motion, width int, elapsed time.Duration, reply string, mock bool) []string {
	body := []string{
		"Sending one message to Muse on this machine's own link.",
		"The message is fixed: " + wizard.HelloMessage,
		"A real reply is the only thing that proves the link works.",
	}
	reg := wizard.RegistrationOf(wizard.RegistrationFacts{Transport: "real", Paired: true, Registered: true, NodeID: "x"})
	_ = reg
	w := Wait{
		Kind:         WaitWizard,
		HeadOverride: "waiting for Muse to answer",
		Elapsed:      elapsed,
		Mock:         mock,
	}
	slot := []string{wizardWaitLine(t, g, mo, width, w)}
	if trimmed := strings.TrimSpace(reply); trimmed != "" {
		// The reply is drawn as it arrives, wrapped by the width contract, so a
		// stream that stops mid-sentence is visible as one.
		for _, row := range strings.Split(WrapBody(trimmed, ContentWidth(width)), "\n") {
			slot = append(slot, t.Style(RoleInk).Render(row))
		}
	}
	return wizardScreen(t, g, mo, width, wizard.Verify, "Checking the link with one message.", body, slot,
		"esc stops the message and leaves the chat open in the shell", mock)
}

// WizardVerifyOutcomeScreen draws what one attempt produced: a success is a
// stamped fact, a failure is a sentence with the next action.
// verifyAttempt is what the frame draws of the attempt: the hello that was sent and
// the text that arrived (empty when nothing did).
type verifyAttempt struct {
	Hello   string
	Arrived string
}

func WizardVerifyOutcomeScreen(t Tokens, g Glyphs, mo Motion, width int, outcome wizard.VerifyOutcome, chars int, at time.Time, attempt verifyAttempt, mock bool) []string {
	if mock {
		// A rehearsal has no Muse to answer, so there is no success screen to reach:
		// the frame returns the rehearsal sentence before it looks at the outcome.
		// This is the structural half of "a mock frame cannot show verified".
		return WizardRehearsalDoneFrame(t, g, mo, width)
	}
	words := wizard.SentenceFor(outcome, chars)
	hello := attempt.Hello
	if hello == "" {
		hello = attemptHello()
	}
	attemptRows := AttemptRows(t, width, hello, attempt.Arrived, 3)
	if outcome == wizard.VerifyOk {
		// The reply is the evidence for the stamp, so the success frame keeps both.
		body := []string{words.What + "."}
		body = append(body, attemptRows...)
		body = append(body, "Verified at "+at.UTC().Format("15:04 UTC")+".")
		return wizardScreen(t, g, mo, width, wizard.Verify, "Verified.", body,
			[]string{t.Style(RoleInk).Render(verifiedMark(g, mock) + " " + strings.ToLower(words.What))},
			"enter to finish the wizard", mock)
	}
	// The attempt first: what the person asked for outranks the app describing itself,
	// and on a narrow frame the commentary is the part that should go.
	body := attemptRows
	if len(body) == 0 {
		body = []string{"One message went out and nothing came back."}
	}
	class := NoticeFailure
	title := "The link is not verified."
	if outcome == wizard.VerifyStillWaiting {
		// Not a verdict, and not a failure card: the attempt is still open, so the
		// screen says what is true about the clock and keeps the message on screen.
		class = NoticeAttention
		title = "Still waiting for Muse."
	}
	return wizardScreen(t, g, mo, width, wizard.Verify, title, body,
		wizardNotice(t, g, width, Notice{
			Class: class, What: words.What, Do: words.Do, Kept: words.Kept,
		}), "r sends the hello again "+g.Text(GlyphSep)+" esc leaves the chat open in the shell", mock)
}

// verifiedMark is the only way a frame draws the verified glyph.
//
// The guarantee is structural rather than editorial: a frame asks for the mark
// with its own mode, and in a rehearsal the answer is the empty string. A frame
// that does not route through here is caught by a source scan, so "a mock frame
// never shows verified" is a property of the code rather than of the tests we
// remembered to write.
func verifiedMark(g Glyphs, mock bool) string {
	if mock {
		return ""
	}
	return g.Text(GlyphVerified)
}

// -- the model's side -------------------------------------------------------

// linkFacts is the ONE read of the link's state: transport, pairing, registration,
// the node id and Muse's name.
//
// The top bar and the wizard both take their answer from here (swarm-ch33). They used
// to read the same field by two routes - the bar rendered m.paired every frame, while
// the wizard's facts filled Paired only inside the Devices read - so a launch that had
// not finished its first status read showed "paired: yes" above "Missing: a pairing".
// One accessor makes that disagreement impossible rather than unlikely, and the test
// asserts the two rendered answers are equal so a future split still shows up.
//
// The Devices read is the more specific answer when it exists: it is the service's own
// word, refreshed. The launch's transport and pairing are the fallback for the moment
// before the first read, because a fact the launch knows is still a fact.
func (m Model) linkFacts() wizard.RegistrationFacts {
	facts := wizard.RegistrationFacts{
		Transport: m.transport,
		Paired:    m.paired,
		MuseName:  m.museName,
	}
	if m.surfaces == nil {
		return facts
	}
	d := m.surfaces.devices
	if d.read {
		if d.transport != "" {
			facts.Transport = d.transport
		}
		facts.Paired = d.paired
		facts.Registered = d.registered
		facts.NodeID = d.nodeID
		if d.museName != "" {
			facts.MuseName = d.museName
		}
		facts.Detail = d.detail
	}
	if d.statusErr != nil {
		// A failed status read is not a fact: it is the reason there are no facts, and
		// RegistrationOf blocks on it rather than guessing. ReadErr carries the reason
		// separately so the screen can say "the read failed" instead of "a pairing is
		// missing" - the two are different problems with different fixes (swarm-c8b4).
		facts.Detail = d.statusErr.Error()
		facts.ReadErr = d.statusErr.Error()
	}
	return facts
}

// registrationSkipped reports the install steps that would register this machine
// and that the record says were skipped.
//
// A complete record whose P3-P6 are all skipped is an ordinary install shape (a
// mock run, or a machine that never got the SDK service), and it is exactly the
// case where S5's wait has no producer: nothing in the app will register this
// machine, so "registering this machine" waits for an event that cannot happen.
// The four steps are read from provision.Steps' vocabulary, never from a copy.
func registrationSkipped(j provision.Journal) ([]string, bool) {
	if !j.Complete {
		return nil, false
	}
	live := []provision.Step{provision.SDKService, provision.SDKToken, provision.Pairing, provision.Verify}
	names := make([]string, 0, len(live))
	for _, step := range live {
		if j.Status(step) != provision.Skipped {
			return nil, false
		}
		names = append(names, provision.StepName(step))
	}
	return names, true
}

// registerFacts is S5's evidence: the same read the top bar renders, so the header and
// the step cannot give two answers about one field. Mock is added here rather than in
// linkFacts, because pairingMock asks the ladder which asks this read: setting it
// below would be a cycle.
func (m Model) registerFacts() wizard.RegistrationFacts {
	facts := m.linkFacts()
	facts.Mock = m.pairingMock()
	return facts
}

// enterRegister opens S5: it asks for a fresh link/status read and starts the
// clock. The registration bound is the SDK's, and the frame shows it as a
// deadline rather than letting the wait run forever.
func (m *Model) enterRegister() {
	m.registerStarted = m.nowFunc()
	// Read the install record before offering a wait (swarm-bl5y): a registration
	// cannot finish while an earlier step is waiting on a person, and the record is
	// what knows that.
	m.loadJournal()
	m.motion = m.motion.With(SignalClock, SignalPulse)
	m.refreshWizard()
}

// registerCmd re-reads the live facts. It is the same command the Devices panel
// uses, so there is one reader of link/status in this app.
func (m *Model) registerCmd() tea.Cmd {
	send := m.sender()
	if send == nil {
		return nil
	}
	return devicesCmd(send)
}

// registerTick moves S5 along: it refreshes the facts once a second while the
// bound has not passed, records the step when all four hold, and stops the clock
// when waiting cannot help.
func (m *Model) registerTick() tea.Cmd {
	if m.wizard == nil || m.wizard.step != wizard.Register {
		return nil
	}
	facts := m.registerFacts()
	reg := wizard.RegistrationOf(facts)
	if reg.Ready {
		m.recordVerifiedFacts(facts)
		if next, ok := nextStep(wizard.Register); ok {
			m.replaceWizard(next.ID)
			return m.startVerify()
		}
		return nil
	}
	if reg.Phase == wizard.RegBlocked {
		m.motion = m.motion.Stop()
		return nil
	}
	if m.nowFunc().Sub(m.registerStarted) >= wizard.RegisterBound {
		m.motion = m.motion.Stop()
		return nil
	}
	// One fresh read a second: the status call is the only authority, and a cached
	// answer would let the screen show old facts as if they were current.
	if m.nowFunc().Sub(m.lastRegisterRead) >= time.Second {
		m.lastRegisterRead = m.nowFunc()
		return m.registerCmd()
	}
	return nil
}

// recordVerifiedFacts stores registration's share of the four facts. It is not a
// verification: VerifiedAt is set by .61's reply check, and nothing here claims it.
func (m *Model) recordVerifiedFacts(facts wizard.RegistrationFacts) {
	doc := m.wizardDocument()
	if doc == nil {
		return
	}
	if doc.Evidence == nil {
		doc.Evidence = wizard.Evidence{}
	}
	ev := doc.Evidence[wizard.Register]
	ev.At = m.nowFunc()
	ev.Transport = "real"
	ev.Registered = facts.Registered
	ev.NodeID = facts.NodeID
	doc.Evidence[wizard.Register] = ev
	doc.Complete(wizard.Register, m.nowFunc())
	m.saveWizardDocument()
}

// startVerify opens S6 and sends the fixed hello through the ordinary prompt path,
// so the verification goes over the same client a chat uses.
func (m *Model) startVerify() tea.Cmd {
	m.verifyStarted = m.nowFunc()
	m.verifyOutcome = ""
	m.verifyChars = 0
	m.verifyReply = ""
	m.motion = m.motion.With(SignalClock, SignalPulse)
	if m.pairingMock() {
		// A rehearsal has no Muse to answer. It shows the waiting frame and never a
		// result: the outcome screen's mock branch is unreachable by construction.
		m.refreshWizard()
		return nil
	}
	if m.client == nil {
		m.setVerifyOutcome(wizard.VerifyNoReply)
		return nil
	}
	m.working = true
	m.turnStart = m.nowFunc()
	m.sendVerifyHello = true
	m.refreshWizard()
	return m.verifyHelloCmd()
}

// verifyHelloCmd sends the fixed message. It is separate from the chat's send so
// the text cannot be edited: verification of a message the person chose would be
// verification of the person.
func (m Model) verifyHelloCmd() tea.Cmd {
	return m.sendPromptCmd(wizard.HelloMessage)
}

// recordVerifyArrival keeps the arrived text and the count of it as ONE value.
//
// A frame that says "16 characters arrived" must be able to draw the characters it
// counted, on every frame the outcome lives for - including the one drawn after the
// cancelled turn returns, which is the frame the person who pressed esc looks at
// first (swarm-lrhq). Deriving the count here means the two cannot diverge: there is
// no way to count text the frame does not hold.
func (m *Model) recordVerifyArrival(text string) {
	m.verifyReply = text
	m.verifyChars = len([]rune(text))
}

// setVerifyOutcome records one attempt and, when it verified, the evidence that
// makes the promise real. The count is the arrival's, never an argument: a caller
// that could pass a number could pass one the frame cannot draw.
func (m *Model) setVerifyOutcome(outcome wizard.VerifyOutcome) {
	m.verifyOutcome = outcome
	m.verifyChars = len([]rune(m.verifyReply))
	m.verifyAt = m.nowFunc()
	m.motion = m.motion.Stop()
	if outcome == wizard.VerifyOk {
		facts := m.registerFacts()
		doc := m.wizardDocument()
		if doc != nil {
			if doc.Evidence == nil {
				doc.Evidence = wizard.Evidence{}
			}
			doc.Evidence[wizard.Verify] = wizard.VerifiedEvidence(m.verifyAt, facts)
			doc.Complete(wizard.Verify, m.verifyAt)
			m.saveWizardDocument()
		}
	}
	m.refreshWizard()
}

// verifyTick is S6's clock: the sixty-second bound, and the streaming reply as it
// arrives. A reply that stopped mid-sentence is caught by CheckVerify, not here.
func (m *Model) verifyTick() {
	if m.wizard == nil || m.wizard.step != wizard.Verify || m.verifyOutcome != "" {
		return
	}
	if m.pairingMock() {
		return
	}
	if m.nowFunc().Sub(m.verifyStarted) >= wizard.VerifyBound {
		// Time, not a verdict: the stream stays armed and a reply that arrives later
		// replaces this state with whatever it proves. Only the screen's wording
		// changes here; nothing records a failure.
		m.verifyOutcome = wizard.VerifyStillWaiting
		m.verifyAt = m.nowFunc()
		m.refreshWizard()
	}
}

// verifyFrame picks between S6's three states: an outcome, a stream in flight, or
// the wait before the first token.
func (m Model) verifyFrame() []string {
	t, g, mo := m.tokens(), m.glyphsFor(), m.motionFor()
	width := m.contentWidthOr(0)
	if m.verifyOutcome != "" {
		// The attempt travels with the outcome: a sentence that counts or keeps the
		// attempt has to be next to the text it is talking about.
		arrived := m.verifyReply
		if arrived == "" {
			arrived = m.pending
		}
		return WizardVerifyOutcomeScreen(t, g, mo, width, m.verifyOutcome, m.verifyChars, m.verifyAt,
			verifyAttempt{Hello: attemptHello(), Arrived: arrived}, m.pairingMock())
	}
	reply := m.pending
	if reply == "" {
		reply = m.verifyReply
	}
	return WizardVerifyScreen(t, g, mo, width, m.motionFor().Elapsed(), reply, m.pairingMock())
}

// registerFrame picks between S5's three states.
func (m Model) registerFrame() []string {
	t, g, mo := m.tokens(), m.glyphsFor(), m.motionFor()
	width := m.contentWidthOr(0)
	screen := RegisterScreen{Facts: m.registerFacts(), Elapsed: m.motionFor().Elapsed(), Mock: m.pairingMock()}
	// The record comes first: an earlier step waiting on a person gates everything
	// after it, so a wait here would be a misdirection (swarm-bl5y).
	if step, why, waiting := blockedStep(m.provJournal); waiting {
		return WizardRegisterWaitingOnInstallScreen(t, g, mo, width, step, why, screen.Mock)
	}
	if wizard.RegistrationOf(screen.Facts).Phase == wizard.RegBlocked {
		return WizardRegisterBlockedScreen(t, g, mo, width, screen)
	}
	// A wait with no producer is a hang with better manners. When the install
	// record says the steps that register this machine were skipped, waiting is
	// not slow - it is impossible - so the screen names that and offers the step
	// that fixes it (swarm-c8b4).
	if skipped, ok := registrationSkipped(m.provJournal); ok {
		return WizardRegisterUnfundedScreen(t, g, mo, width, screen, skipped)
	}
	return WizardRegisterScreen(t, g, mo, width, screen)
}

// WizardRegisterUnfundedScreen is S5 when nothing in this install will register
// the machine.
//
// It is a FAILURE, not an attention line: the record is complete, the live steps
// were skipped, and every second spent here is spent waiting for a producer that
// does not exist. The action is the install step, because that is what runs them.
func WizardRegisterUnfundedScreen(t Tokens, g Glyphs, mo Motion, width int, s RegisterScreen, skipped []string) []string {
	body := []string{
		"This machine is not registered, and nothing in this install will register it:",
		"the install record marks these steps skipped: " + strings.Join(skipped, ", ") + ".",
	}
	return wizardScreen(t, g, mo, width, wizard.Register,
		"Registration was skipped during the install.", body,
		wizardNotice(t, g, frameBodyWidth(width), Notice{
			Class: NoticeFailure,
			What:  "the install finished without registering this machine",
			Do:    "press enter to run the install step",
			Kept:  "nothing has been registered with Muse yet",
		}), "enter to the install step "+g.Text(GlyphSep)+" esc goes back", s.Mock)
}

// WizardRegisterWaitingOnInstallScreen is S5 when the install record says an earlier
// step is waiting on a person.
//
// The reason is the record's own detail, not a sentence typed here (the ca6x rule):
// the run wrote "waiting for the SDK token" when it blocked, and this screen quotes it.
// The step's name is provision.StepName's, so the next blocked step is named correctly
// without a new branch.
func WizardRegisterWaitingOnInstallScreen(t Tokens, g Glyphs, mo Motion, width int, step provision.Step, why string, mock bool) []string {
	name := provision.StepName(step)
	body := []string{"That step: " + name + "."}
	if reason := strings.TrimSpace(why); reason != "" && !strings.EqualFold(reason, name) {
		// Only when it says something the step's name does not already say: the token
		// step's name and the record's detail are the same sentence today.
		body = append(body, reason+".")
	}
	return wizardScreen(t, g, mo, width, wizard.Register, "This machine is not registered yet.", body,
		wizardNotice(t, g, frameBodyWidth(width), Notice{
			Class: NoticeAttention,
			What:  "the install is waiting for you, so registration cannot finish yet",
			Do:    "press enter to go to that step",
			Kept:  "nothing has been registered with Muse yet",
		}), "enter to that step "+g.Text(GlyphSep)+" esc goes back", mock)
}

// handleRegisterKey is S5's keyboard: r checks again, esc goes back one step.
func (m *Model) handleRegisterKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.wizard == nil || m.wizard.step != wizard.Register {
		return false, nil
	}
	switch {
	case msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == 'r':
		m.enterRegister()
		return true, m.registerCmd()
	case msg.Type == tea.KeyEnter:
		// The step the copy names: enter goes to the step the record says is waiting,
		// which is the only way this registration can ever finish (swarm-bl5y). The
		// same key runs the install when the record says the registering steps were
		// skipped outright (swarm-c8b4).
		if _, _, waiting := blockedStep(m.provJournal); waiting {
			m.replaceWizard(wizard.Provision)
			return true, nil
		}
		if _, skipped := registrationSkipped(m.provJournal); skipped {
			m.replaceWizard(wizard.Provision)
			return true, nil
		}
		return true, nil
	case msg.Type == tea.KeyEsc:
		if prev, ok := prevStep(wizard.Register); ok {
			m.replaceWizard(prev.ID)
		} else {
			m.closeWizard()
		}
		return true, nil
	}
	return true, nil
}

// handleVerifyKey is S6's keyboard. Every key the copy names is bound here, because
// a footer that offers a key the app does not have is the same defect as a sentence
// that claims a state the app does not hold.
func (m *Model) handleVerifyKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.wizard == nil || m.wizard.step != wizard.Verify {
		return false, nil
	}
	switch {
	case msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == 'r':
		if m.working && m.cancelTurn != nil {
			_ = m.cancelTurn()
		}
		return true, m.startVerify()
	case msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == 'p':
		// The reply-to-pair path: the copy offers p, so p opens the pairing window
		// rather than telling the person to go and find it.
		m.replaceWizard(wizard.Pairing)
		m.enterPairing()
		return true, nil
	case msg.Type == tea.KeyEsc:
		// Cancel interrupts the message and leaves the chat open in the shell, marked
		// not verified: the turn is stopped, the wizard stays where it is.
		if m.working && m.cancelTurn != nil {
			_ = m.cancelTurn()
		}
		m.sendVerifyHello = false
		// The text arrives with the count and STAYS with the outcome: the turn's own
		// return moves m.pending into the transcript and clears it, and without this
		// the outcome frame would count characters it no longer draws.
		m.recordVerifyArrival(m.pending)
		m.setVerifyOutcome(wizard.VerifyDropped)
		return true, nil
	}
	return true, nil
}
