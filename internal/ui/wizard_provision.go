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
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// ProvisionScreen is S2's state: the journal, how long this screen has been up,
// and whether the run was stopped by the person.
type ProvisionScreen struct {
	Journal   provision.Journal
	Elapsed   time.Duration
	Stopped   bool
	Mock      bool
	MockPath  bool
	CancelMsg string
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
	body := []string{
		g.ProgressBar(done, total, 10) + "  " + itoaPlain(done) + "/" + itoaPlain(total) + " - " + running,
	}
	body = append(body, provisionRows(t, g, s.Journal)...)
	footer := "nothing to do - this finishes on its own " + g.Text(GlyphSep) + " esc stops it " + g.Text(GlyphSep) + " logs: ~/.local/state/muse/logs/"
	if s.Stopped {
		footer = "r resumes the install " + g.Text(GlyphSep) + " the phases already done stay done"
	}
	slot := []string{wizardWaitLine(t, g, mo, width, w)}
	if s.MockPath {
		// The design's mock clause, in the slot because the body is the phase list and
		// a line appended to it is the first thing a seven-phase journal clips away.
		slot = append(slot, t.Style(RoleInkDim).Render("installing the runtime - mock link stays available the whole time"))
	}
	if s.Stopped {
		slot = append(wizardNotice(t, g, width, Notice{
			Class: NoticeAttention,
			What:  s.CancelMsg,
			Do:    "press r to resume from the phase that did not finish",
		}), slot...)
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "Installing what Muse needs. This runs once.", body, slot, footer, s.Mock)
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
		wizardNotice(t, g, width, Notice{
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
		wizardNotice(t, g, width, Notice{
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
		done = "press r to try this phase again"
	}
	body := []string{
		failure.Sentence,
		"The install stopped here. Nothing that was already installed was removed or changed.",
	}
	return wizardScreen(t, g, mo, width, wizard.Provision, "The install stopped.", body,
		wizardNotice(t, g, width, Notice{
			Class: NoticeFailure, What: failure.Sentence, Do: done, Kept: "nothing that was already installed was changed",
		}), "r tries again "+g.Text(GlyphSep)+" esc leaves the wizard", mock)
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
	return wizardScreen(t, g, mo, width, wizard.Provision, "The install is stopped.", body,
		wizardNotice(t, g, width, Notice{
			Class: NoticeAttention, What: what,
			Do: "press r to carry on from the phase that did not finish",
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
	journal, err := provision.Load(m.stateDir)
	if err != nil {
		m.provFailure = &provision.Failure{
			Sentence: "The install record could not be read, so this screen cannot say what was done.",
		}
		m.provJournal = provision.NewJournal()
		return
	}
	m.provJournal = journal
}

// provTick keeps the rows current once a second. The journal is the only source, so
// a phase that finished while the screen was up appears without this model having
// run anything.
func (m *Model) provTick() {
	if m.wizard == nil || m.wizard.step != wizard.Provision {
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
		Journal: m.provJournal,
		Elapsed: m.nowFunc().Sub(m.provStarted),
		Stopped: m.provStopped,
		Mock:    m.pairingMock(),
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
	for _, step := range provision.Steps {
		if journal.Status(step) == provision.Blocked {
			return true
		}
	}
	return false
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
		m.provStopped = true
		m.motion = m.motion.Stop()
		m.refreshWizard()
		return true, nil
	case msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == 'r':
		m.enterProvision()
		return true, nil
	case msg.Type == tea.KeyEnter:
		if blocked(m.provJournal) {
			m.replaceWizard(wizard.Token)
			return true, nil
		}
		return true, nil
	}
	return true, nil
}
