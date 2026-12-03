package ui

// S2: the provisioning screen (docs/design/wizard.md S2; swarm-erj.58).
//
// The screen renders the journal lifecycle's .47 owns and invents none of it: the
// phases are provision.Steps, each row's state is that step's record, the count is
// Journal.Progress, and every failure sentence comes from provision.FailureFor.
// What belongs to this file is the progress row, the slow-phase copy, the cancel
// semantics and the resume edges - exactly the four things the bead says the
// wizard owns.
//
// Two rules that shape the code rather than decorate it:
//
//   - determinate progress comes from the journal and only from the journal. There
//     is no percentage anywhere, because a bar that advances on elapsed time is a
//     bar that lies on a slow network.
//   - a blocked step is not a failure and not a skip. P3 blocked on the SDK token is
//     the state swarm-8jdb made real, and the screen says what it is waiting for
//     rather than drawing an error over a machine that is fine.

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// ProvisionScreen is S2's state: the journal, how long this screen has been up,
// and whether the run was stopped by the person.
type ProvisionScreen struct {
	Journal  provision.Journal
	Elapsed  time.Duration
	Stopped  bool
	Mock     bool
	MockPath bool
	// Viewer is true when this build cannot drive the runner: the screen then says it
	// is showing the record rather than drawing a bar it cannot move (swarm-h8tp).
	Viewer bool
	// StillRunning is true when the person asked to stop and the run has not returned
	// yet: a stop that cannot be confirmed is said, never assumed.
	StillRunning bool
	CancelMsg    string
	// Event is the last progress emission, nil before the first one. It refines the
	// running row's detail and never the counts.
	Event *provision.Progress
}

// WizardProvisionScreen is S2 in progress: a determinate progress row from the
// journal, one row per phase, and the slow-phase copy after two minutes.
func WizardProvisionScreen(t Tokens, g Glyphs, mo Motion, width int, s ProvisionScreen) []string {
	total := len(provision.Steps)
	done, _ := s.Journal.Progress()
	running := ""
	if next, more := s.Journal.Next(); more {
		running = provision.StepName(next)
	}
	if len(s.Journal.Records) == 0 {
		// The bead's clause: a journal with no phases is a named sentence, never a
		// blank pane that looks like a screen still loading.
		return WizardProvisionEmptyScreen(t, g, mo, width, s)
	}
	w := Wait{Kind: WaitWizard, HeadOverride: running, Elapsed: s.Elapsed, Mock: s.Mock}
	if s.Elapsed >= WizardProvisionSlow {
		// The progress row already says "nothing to do"; the wait line says only what
		// changed, which is why this is slow.
		w.SlowOverride = "this is one large download"
	}
	detail := running
	bar := g.ProgressBar(done, total, 10) + "  " + itoaPlain(done) + "/" + itoaPlain(total)
	if s.Event != nil {
		switch {
		case s.Event.Detail != "":
			detail = s.Event.Detail
		}
		if s.Event.Done > 0 && s.Event.Total > 0 && s.Event.Done < s.Event.Total {
			// A step's own denominator is shown only while that step is still short of
			// its own total: an event claiming D == T claims the step finished, and a
			// step finishes when the JOURNAL says so, not when a byte counter does.
			bar += "  " + itoaPlain(s.Event.Done) + "/" + itoaPlain(s.Event.Total)
		}
	}
	body := []string{bar + " - " + detail}
	if s.Event != nil && s.Event.Done < 0 {
		// Done < 0 is the mechanics' heartbeat: no denominator exists, so nothing here
		// draws a bar for it. A bar may only measure something the reader wants to be
		// closer to, and "unknown" is not that.
		body = append(body, g.Text(GlyphWorking)+" "+s.Event.Detail)
	}
	body = append(body, provisionRows(t, g, s.Journal)...)
	footer := "nothing to do - this finishes on its own " + g.Text(GlyphSep) + " esc stops it " + g.Text(GlyphSep) + " logs: ~/.local/state/muse/logs/"
	if s.Viewer {
		footer = "this build only shows the install record " + g.Text(GlyphSep) + " esc goes back"
	}
	if s.Stopped {
		footer = "r resumes the install " + g.Text(GlyphSep) + " the phases already done stay done"
	}
	slot := []string{wizardWaitLine(t, g, mo, width, w)}
	// One line, not two: the slot is three rows and the wait row can wrap, so two
	// separate asides would push the mock clause off the bottom - which is the clause
	// a developer needs most.
	if aside := provisionAside(s); aside != "" {
		slot = append(slot, t.Style(RoleInkDim).Render(aside))
	}
	if s.Stopped && s.StillRunning {
		slot = append(wizardNotice(t, g, frameBodyWidth(width), Notice{
			Class: NoticeAttention,
			What:  "the install is still running",
			Do:    "it stops at the next phase boundary; press r when this screen says it stopped",
		}), slot...)
	} else if s.Stopped {
		slot = append(wizardNotice(t, g, frameBodyWidth(width), Notice{
			Class: NoticeAttention,
			What:  s.CancelMsg,
			Do:    "press r to resume from the phase that did not finish",
		}), slot...)
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "Installing what Muse needs. This runs once.", body, slot, footer, s.Mock)
}

// provisionAside is the one aside the slot carries: whether this build can run the
// install at all, and whether mock stays available while it does.
func provisionAside(s ProvisionScreen) string {
	switch {
	case s.Viewer && s.MockPath:
		return "this build shows the record only - mock link stays available"
	case s.Viewer:
		return "this build shows the install record only - nothing here runs it"
	case s.MockPath:
		return "installing the runtime - mock link stays available the whole time"
	}
	return ""
}

// provisionRows is one row per phase: done, running, blocked, failed, or next.
func provisionRows(t Tokens, g Glyphs, journal provision.Journal) []string {
	next, hasNext := journal.Next()
	rows := make([]string, 0, len(provision.Steps))
	for _, step := range provision.Steps {
		status := journal.Status(step)
		name := provision.StepName(step)
		mark, style, suffix := g.Text(GlyphWorkingHollow), RoleInkDim, ""
		switch status {
		case provision.Done, provision.Skipped:
			mark, style = verifiedStepMark(g), RoleInk
			if status == provision.Skipped {
				suffix = "  (nothing to do here)"
			}
		case provision.Running:
			mark, style = g.Text(GlyphWorking), RoleInk
		case provision.Blocked:
			// Blocked is its own mark: it is waiting on a person, not failing.
			mark, style = g.Text(GlyphBlocked), RoleInk
			suffix = "  (waiting)"
		case provision.Failed:
			mark, style = g.Text(GlyphFailed), RoleInk
			suffix = "  (stopped here)"
		default:
			if hasNext && step == next {
				suffix = "  (next step)"
			}
		}
		rows = append(rows, t.Style(style).Render(mark+" "+name+suffix))
	}
	return rows
}

// verifiedStepMark is the done mark for a phase row. Provisioning's rows are drawn
// only in real runs, but the mark still comes from one place so a mock variant
// cannot acquire a verified glyph by accident.
func verifiedStepMark(g Glyphs) string { return verifiedMark(g, false) }

// WizardProvisionEmptyScreen is the "no phases" case: a sentence naming the fault
// rather than a pane that looks like it is still loading.
func WizardProvisionEmptyScreen(t Tokens, g Glyphs, mo Motion, width int, s ProvisionScreen) []string {
	body := []string{
		"The provisioning journal has no phases in it.",
		"That is a fault in this build, not something waiting will fix.",
		"Nothing was installed and nothing was changed.",
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "The install record is empty.", body,
		wizardNotice(t, g, frameBodyWidth(width), Notice{
			Class: NoticeFailure,
			What:  "the install record has no phases",
			Do:    "press r to reload it, or report this build",
			Kept:  "nothing was installed and nothing was changed",
		}), "r reloads the record "+g.Text(GlyphSep)+" esc leaves the wizard", s.Mock)
}

// WizardProvisionBlockedScreen is P3 waiting for the SDK token: the state swarm-8jdb
// made real. It is not an error - nothing is wrong with the machine - and the next
// action is the token step rather than a retry.
func WizardProvisionBlockedScreen(t Tokens, g Glyphs, mo Motion, width int, s ProvisionScreen) []string {
	done, total := s.Journal.Progress()
	body := []string{
		"Installing what Muse needs. This runs once.",
		g.ProgressBar(done, total, 10) + "  " + itoaPlain(done) + "/" + itoaPlain(total) + " - waiting for your SDK token",
		"Everything before the token step is finished and recorded.",
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "This install is waiting for you.", body,
		wizardNotice(t, g, frameBodyWidth(width), Notice{
			Class: NoticeAttention,
			What:  "waiting for the SDK token",
			Do:    "enter it on the next screen; the install carries on from exactly here",
			Kept:  "everything already installed stays installed",
		}), "enter to enter the token "+g.Text(GlyphSep)+" esc leaves the wizard", s.Mock)
}

// WizardProvisionFailureScreen draws one class's sentence through the notice
// component, with the remedies the catalogue lists.
func WizardProvisionFailureScreen(t Tokens, g Glyphs, mo Motion, width int, failure provision.Failure, mock bool) []string {
	done := ""
	if len(failure.Remedies) > 0 {
		// The first remedy is the one the catalogue puts first; the rest are named in
		// the footer so a person can see there is more than one way out.
		done = failure.Remedies[0].Label
		rest := make([]string, 0, len(failure.Remedies)-1)
		for _, remedy := range failure.Remedies[1:] {
			rest = append(rest, remedy.Label)
		}
		if len(rest) > 0 {
			done += " (also: " + strings.Join(rest, ", ") + ")"
		}
	}
	if done == "" {
		// No action exists for this fact yet: say what the keys that ARE bound do, and
		// do not dress it as a fix.
		done = "press r re-reads the record; esc leaves the wizard"
	}
	// The notice goes in the BODY, not the slot: the slot is three rows and a
	// two-row sentence plus its remedy is four, so the remedy - the only part a
	// person can act on - was the row that got clipped.
	body := wizardNotice(t, g, frameBodyWidth(width), Notice{
		Class: NoticeFailure, What: failure.Sentence, Do: done,
		// One row, so the path row fits beside it at conversation width.
		Kept: "nothing installed was changed",
	})
	// The record's path goes in the SLOT, not the body: a path is a fact on its own
	// row, and the body is where a long sentence can already use every row it has.
	// Only the unreadable case carries one - the other three are told what is wrong,
	// not where to look (lifecycle's ruling).
	var slot []string
	if failure.File != "" && len(failure.Remedies) == 0 {
		// A path is one unbreakable fact: it is clipped in the middle through the width
		// contract (both ends stay visible) rather than wrapped, because a wrapped path
		// reads as two paths and points at neither.
		slot = []string{truncateLabel(failure.File, frameBodyWidth(width), g.Text(GlyphEllipsis))}
	}
	if len(body) > WizardBodyRows {
		// Narrow width: the sentence is the fact a person acts on, so the reassurance
		// row is what goes. It is the row the catalogue's own sentence already
		// duplicates for an older or damaged record ("starting over keeps the record").
		body = body[:WizardBodyRows]
	}
	footer := "r re-reads the record " + g.Text(GlyphSep) + " esc leaves the wizard"
	if _, ok := resetRemedy(failure); ok {
		// The catalogue offered the archive action, so the key that performs it is
		// named here - and only here (swarm-otte's rule: no copy names an unbound key).
		footer = "enter starts over " + g.Text(GlyphSep) + " esc leaves the wizard"
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "The install stopped.", body, slot, footer, mock)
}

// WizardProvisionStoppedScreen is cancel: a state, not a failure. It says how far
// the run got and that resuming continues rather than starts over.
func WizardProvisionStoppedScreen(t Tokens, g Glyphs, mo Motion, width int, s ProvisionScreen) []string {
	done, total := s.Journal.Progress()
	body := []string{
		"Installing what Muse needs. This runs once.",
		g.ProgressBar(done, total, 10) + "  " + itoaPlain(done) + "/" + itoaPlain(total) + " - stopped",
		"The phases that finished stay finished.",
	}
	what := "stopped after " + itoaPlain(done) + " of " + itoaPlain(total) + " phases"
	do := "press r to carry on from the phase that did not finish"
	if s.StillRunning {
		// A cancel that has not been confirmed is not a stop: say what is true.
		what = "the install is still running after you asked it to stop"
		do = "it stops at the next phase boundary; press r when this screen says it stopped"
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "The install is stopped.", body,
		wizardNotice(t, g, frameBodyWidth(width), Notice{
			Class: NoticeAttention, What: what, Do: do,
		}), "r resumes "+g.Text(GlyphSep)+" esc leaves the wizard", s.Mock)
}

// itoaPlain is a small integer formatter, kept here so this file needs no strconv
// and no caller can hand it a float that would print a percentage.
func itoaPlain(n int) string {
	if n == 0 {
		return "0"
	}
	digits := make([]byte, 0, 4)
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// -- the model's side -------------------------------------------------------

// enterProvision opens S2 by reading the journal lifecycle's .47 owns. The screen
// renders it; it does not run it - the provisioner runs at launch, and this bead
// is the screen.
func (m *Model) enterProvision() {
	m.provStarted = m.nowFunc()
	m.provStopped = false
	m.provFailure = nil
	m.loadJournal()
	m.motion = m.motion.With(SignalClock)
	m.refreshWizard()
}

// loadJournal reads the record into the model. A corrupt record is a named failure
// rather than a fresh start: treating damage as first run is how a resumed install
// forgets what it did.
func (m *Model) loadJournal() {
	if strings.TrimSpace(m.stateDir) == "" {
		// No root to read: keep whatever a provision run already reported rather than
		// overwriting it with an empty record (swarm-xnpp).
		return
	}
	journal, err := provision.Load(m.stateDir)
	if err != nil {
		m.provFailure = journalFailure(err, m.stateRootOr())
		m.provJournal = provision.NewJournal()
		return
	}
	m.provJournal = journal
}

// journalFailure turns a record the screen cannot use into the sentence its remedy
// needs. The words and the action come from ONE catalogue entry point,
// provision.JournalFailureFor, so nothing here types a label, words a sentence or
// parses a detail string to decide which recovery is safe (swarm-x1n2, after ca6x's
// scan).
//
// This used to carry one exception: the NEWER case kept its own prose, because the
// catalogue's sentence told the person to update the app and this build has no update
// path. The catalogue now names the two options that exist and offers the archive it
// names, so the exception is gone - and it went in the same commit that took their
// sentence, which is the rule for a capability and the copy describing it.
func journalFailure(err error, stateRoot string) *provision.Failure {
	// The At form fills failure.File, so the path is the catalogue's fact like the
	// sentence and the action are: this package draws it and constructs nothing
	// (lifecycle's Failure.File, taken in the commit that fixed the older prose).
	if failure, ok := provision.JournalFailureForAt(err, stateRoot); ok {
		return &failure
	}
	// Not a journal fault at all: say the generic true thing rather than dressing it
	// as one of the four record facts.
	return &provision.Failure{
		Sentence: "The install record could not be read, so this screen cannot say what was done.",
	}
}

// frameBodyWidth is the width a body or slot row must be composed at: the frame indents
// every row by two after composition, so composing at the pane width adds the indent
// twice and the second wrap eats the row's last two columns mid-word.
func frameBodyWidth(width int) int { return max(width-2, 1) }

// resetRemedy reports the archive action when the catalogue offered it, and where
// the screen's enter key may therefore act. The kind is the catalogue's; this is the
// screen's side of the same fact, and a test pins that the two agree.
func resetRemedy(failure provision.Failure) (provision.Remedy, bool) {
	for _, remedy := range failure.Remedies {
		if remedy.Kind == provision.ResetJournal {
			return remedy, true
		}
	}
	return provision.Remedy{}, false
}

// provTick keeps the rows current once a second. The journal is the only source, so
// a phase that finished while the screen was up appears without this model having
// run anything.
func (m *Model) provTick() {
	if m.wizard == nil || m.wizard.step != wizard.Provision {
		return
	}
	if m.provRunning {
		// The runner is emitting: its detail arrives as events, so the journal is read
		// only when a run finishes. Polling it as well would be a second reader of the
		// same fact, and the slower one would win the frame.
		return
	}
	before, _ := m.provJournal.Progress()
	m.loadJournal()
	after, _ := m.provJournal.Progress()
	if before != after {
		m.refreshWizard()
	}
}

// provisionFrame picks S2's screen from the journal: a failure first, then a
// blocked step, then the person's own stop, then progress.
func (m Model) provisionFrame() []string {
	t, g, mo := m.tokens(), m.glyphsFor(), m.motionFor()
	width := m.contentWidthOr(0)
	screen := ProvisionScreen{
		Journal:      m.provJournal,
		Elapsed:      m.nowFunc().Sub(m.provStarted),
		Stopped:      m.provStopped,
		Mock:         m.pairingMock(),
		Viewer:       !m.provRunnerAvailable(),
		StillRunning: m.provStopped && m.provRunning,
		Event:        m.provEvent,
		// Mock is the developer path: the design says an install must never block it,
		// so the line appears whenever this launch can still use mock.
		MockPath:  m.pairingMock(),
		CancelMsg: m.provCancelMessage(),
	}
	if m.provFailure != nil {
		return WizardProvisionFailureScreen(t, g, mo, width, *m.provFailure, screen.Mock)
	}
	if blocked(m.provJournal) {
		return WizardProvisionBlockedScreen(t, g, mo, width, screen)
	}
	if m.provStopped {
		return WizardProvisionStoppedScreen(t, g, mo, width, screen)
	}
	if len(m.provJournal.Records) == 0 {
		return WizardProvisionEmptyScreen(t, g, mo, width, screen)
	}
	return WizardProvisionScreen(t, g, mo, width, screen)
}

// blocked reports whether any step is waiting on the person.
func blocked(journal provision.Journal) bool {
	_, _, waiting := blockedStep(journal)
	return waiting
}

// blockedStep names the step the install record says is waiting on a person, with the
// record's own words for why (swarm-bl5y).
//
// `.8jdb` established that a blocked step is BLOCKED, not skipped: its own screen, an
// attention notice, and a resume. That model existed and had exactly one reader - the
// provisioning screen - so the readiness step went on waiting for a registration the
// record already said could not finish. This is the one read both screens use, driven
// from provision.Steps so a new blocked step needs no new branch anywhere.
func blockedStep(journal provision.Journal) (provision.Step, string, bool) {
	for _, step := range provision.Steps {
		if journal.Status(step) != provision.Blocked {
			continue
		}
		for _, rec := range journal.Records {
			if rec.Step == step {
				return step, rec.Detail, true
			}
		}
		return step, "", true
	}
	return provision.Preflight, "", false
}

// provCancelMessage is the sentence a stop leaves behind: how far the run got, and
// that it resumes rather than restarts.
func (m Model) provCancelMessage() string {
	done, total := m.provJournal.Progress()
	return "stopped after " + itoaPlain(done) + " of " + itoaPlain(total) + " phases"
}

// handleProvisionKey is S2's keyboard: esc stops, r resumes (or re-reads), and
// enter goes on to the token step when the install is blocked on it.
func (m *Model) handleProvisionKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.wizard == nil || m.wizard.step != wizard.Provision {
		return false, nil
	}
	switch {
	case msg.Type == tea.KeyEsc:
		// Cancel is a state, not a failure: the phases that finished stay finished and
		// the journal is untouched, so a later run resumes at the first incomplete one.
		// When the wizard is driving the runner this also cancels the RUN, which is the
		// whole point of swarm-h8tp.
		m.stopProvision()
		return true, nil
	case msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == 'r':
		m.enterProvision()
		return true, m.startProvisionRun(provision.Secret{})
	case msg.Type == tea.KeyEnter:
		if m.provFailure != nil {
			// The catalogue's action, applied: archive the record and start fresh. The
			// label came from the catalogue, so what the key does and what the button
			// says cannot disagree (swarm-x1n2).
			if _, ok := resetRemedy(*m.provFailure); ok {
				return true, m.resetInstallRecord()
			}
			return true, nil
		}
		if blocked(m.provJournal) {
			m.replaceWizard(wizard.Token)
			return true, nil
		}
		return true, nil
	}
	return true, nil
}

// -- the runner seam (swarm-h8tp) -------------------------------------------

// ProvisionRun is one invocation of lifecycle's runner, from where the journal
// says to start. The token is passed in rather than stored: it exists for the
// length of this call and nowhere else, which is .59's rule and this bead's.
//
// The wizard supplies the context so cancel can reach a running step; it does not
// build the runner, because the step table belongs to provisioning and a second
// table would be a second install path.
type ProvisionRun func(ctx context.Context, token provision.Secret, onProgress func(provision.Progress)) (provision.Result, error)

// SetProvisionRun installs the runner. Nil leaves S2 a viewer, which the screen
// says out loud rather than drawing a progress bar that cannot move.
func (m *Model) SetProvisionRun(run ProvisionRun) { m.provisionRun = run }

// provDoneMsg is one finished run: the journal it left and where it stopped.
type provDoneMsg struct {
	result provision.Result
	err    error
}

// startProvisionRun runs the runner off the update loop, from where the journal
// says to start. It is called on entering S2 and again whenever the person asks to
// resume, which is what makes "resume" the same code path as "start".
func (m *Model) startProvisionRun(token provision.Secret) tea.Cmd {
	if m.provisionRun == nil {
		return nil
	}
	if m.provRunning {
		// A second run beside a live one would install twice. The screen says the
		// first is still going rather than starting another.
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.provCancel = cancel
	m.provRunning = true
	m.provStopped = false
	m.provFailure = nil
	m.provEvent = nil
	m.motion = m.motion.With(SignalClock, SignalPulse)
	run := m.provisionRun
	// Buffered so the callback never blocks: the mechanics promise that a blocking
	// consumer must not stall the install, and the way to keep that promise here is
	// to drop an event rather than wait for the render.
	events := make(chan provision.Progress, 8)
	m.provEvents = events
	progress := func(p provision.Progress) {
		select {
		case events <- p:
		default:
		}
	}
	return func() tea.Msg {
		defer cancel()
		result, err := run(ctx, token, progress)
		return provDoneMsg{result: result, err: err}
	}
}

// provProgressMsg is one visible change from the runner.
type provProgressMsg struct{ progress provision.Progress }

// waitProvisionEvent reads one event. It is re-issued after every event, so the
// screen follows the run without polling the journal for the running detail.
func (m Model) waitProvisionEvent() tea.Cmd {
	events := m.provEvents
	if events == nil {
		return nil
	}
	return func() tea.Msg {
		p, ok := <-events
		if !ok {
			return nil
		}
		return provProgressMsg{progress: p}
	}
}

// applyProvisionProgress keeps the running detail current WITHOUT touching the
// counts: the journal is the only place a step becomes done, so an event can say
// more but it can never say "finished" on its own.
func (m *Model) applyProvisionProgress(p provision.Progress) {
	if !m.provRunning {
		return
	}
	event := p
	m.provEvent = &event
	m.refreshWizard()
}

// applyProvision records what a finished run left behind.
func (m *Model) applyProvision(msg provDoneMsg) {
	m.provRunning = false
	m.provCancel = nil
	if msg.result.Journal.Records != nil {
		m.provJournal = msg.result.Journal
	}
	switch {
	case msg.result.Failure != nil:
		m.provFailure = msg.result.Failure
		m.motion = m.motion.Stop()
	case msg.result.Blocked:
		// P3 waiting on the token: not a failure, and not the person's stop. The
		// screen says what it is waiting for and enter goes to S3.
		m.provStopped = false
		m.motion = m.motion.Stop()
	case msg.result.Complete:
		m.motion = m.motion.Stop()
		m.recordProvisionDone()
	case msg.err != nil && m.provStopped:
		// The person's cancel reached a running step: a state, not a failure.
		m.motion = m.motion.Stop()
	}
	m.refreshWizard()
}

// stopProvision is esc at S2 when the wizard is driving the runner: the context is
// cancelled, so the RUN stops rather than the drawing. Whether it stopped is
// reported by the run itself, not assumed here.
func (m *Model) stopProvision() {
	m.provStopped = true
	if m.provCancel != nil {
		m.provCancel()
		m.provCancel = nil
	}
	m.motion = m.motion.Stop()
	m.refreshWizard()
}

// recordProvisionDone is the S2 evidence: the journal is complete, which is what
// the route reads on a resume.
func (m *Model) recordProvisionDone() {
	doc := m.wizardDocument()
	if doc == nil {
		return
	}
	if doc.Evidence == nil {
		doc.Evidence = wizard.Evidence{}
	}
	ev := doc.Evidence[wizard.Provision]
	ev.At = m.nowFunc()
	// The record's format version is the manifest version this install ran under: a
	// change to the journal format is the change that makes an old record unusable,
	// and Load reports it rather than guessing.
	ev.ManifestVersion = itoaPlain(m.provJournal.Version)
	doc.Evidence[wizard.Provision] = ev
	doc.Complete(wizard.Provision, m.nowFunc())
	m.saveWizardDocument()
}

// provRunnerAvailable reports whether this launch can actually drive an install,
// so the screen can say "this build only shows the record" instead of pretending.
func (m Model) provRunnerAvailable() bool { return m.provisionRun != nil }

// stateRootOr is the state root this screen read, for a sentence that names the file
// a person can look at with their own tools.
func (m Model) stateRootOr() string {
	if m.stateDir != "" {
		return m.stateDir
	}
	return "the app state directory"
}

// resetInstallRecord is the archive action the catalogue offered, performed.
//
// ArchiveJournal renames the record aside and keeps it: the record is evidence, so
// "start the install over" never deletes what was there, and pressing twice is safe
// because there is nothing left to archive. The screen then reloads, which is what
// makes the next frame a fresh install rather than the same complaint.
func (m *Model) resetInstallRecord() tea.Cmd {
	root := m.stateRootOr()
	archived, err := provision.ArchiveJournal(root)
	if err != nil {
		m.provFailure = &provision.Failure{
			Sentence: "The install record could not be archived, so it is still in the way.",
		}
		m.refreshWizard()
		return nil
	}
	_ = archived // kept readable on disk; nothing here needs the name
	m.provFailure = nil
	m.enterProvision()
	return m.startProvisionRun(provision.Secret{})
}
