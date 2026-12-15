package ui

// The wizard's entry screens and its mount (docs/design/wizard.md sections 2 and
// 4; swarm-erj.57).
//
// Two things live here. The S0 readiness and S1 Bluetooth screens are frames built
// from the .65 helpers - the step frame, the wait grammar, the notice anatomy - so
// they need no renderer of their own. The mount is a block in the transcript rather
// than a pane replacement: the shell owns the conversation pane (shell.go), so the
// wizard takes the same shape the approval card already does, which also means its
// keys are the model's and the ctrl+c ordering is untouched.

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// Readiness is S0's row data: what the scan found. Each field is a sentence or a
// value, never a guess, and an unknown one is said in words.
type Readiness struct {
	Core        string // "running (muse-core 0.1.0)"
	Transport   string // "service" (the default) / "real" / "mock"; see wizard.Live
	StateDir    string // the path, plus "(writable)" when it is
	Musegadget  string // "installed 0.4.0 at /opt/musegadget"
	Previous    string // "none", or what an earlier attempt left
	Writable    bool
	StateDirErr string
}

// readinessRows is S0's body: one row per probe, in the design's order.
func readinessRows(t Tokens, g Glyphs, r Readiness) []string {
	row := func(label, value string) string {
		return g.Text(GlyphWorking) + " " + padLabel(label, 18) + orUnknown(value)
	}
	state := r.StateDir
	if r.StateDirErr != "" {
		state = r.StateDirErr
	} else if r.Writable {
		state = r.StateDir + "   (writable)"
	}
	return []string{
		row("core", r.Core),
		row("transport", r.Transport),
		row("state directory", state),
		row("musegadget", r.Musegadget),
		row("previous attempt", r.Previous),
	}
}

// WizardReadinessFrame is S0: the scan, its rows, and one line that says what is
// happening. Under 200 ms nothing animates; the wait row carries no elapsed time
// until two seconds, which the grammar already enforces.
func WizardReadinessFrame(t Tokens, g Glyphs, mo Motion, width int, r Readiness, mock bool) []string {
	w := Wait{Kind: WaitWizard, HeadOverride: "checking this machine", Mock: mock}
	slot := []string{wizardWaitLine(t, g, mo, width, w), "continuing"}
	return wizardScreen(t, g, mo, width, wizard.Readiness, "Checking this machine.",
		readinessRows(t, g, r), slot, "", mock)
}

// WizardBluetoothFrame is S1. It has four forms because Bluetooth has four honest
// answers, and each one names the next action rather than leaving a dead screen:
// ready, no adapter (with the mock escape), switched off, and cannot be asked.
func WizardBluetoothFrame(t Tokens, g Glyphs, mo Motion, width int, b wizard.AdapterReport, mock bool) []string {
	body := []string{"adapter   " + b.Text()}
	switch b.State {
	case wizard.AdapterReady:
		body = append(body,
			"",
			"Pairing uses this adapter for about ten minutes. Keep the machine",
			"awake and within a few metres of the phone.",
		)
		w := Wait{Kind: WaitWizard, HeadOverride: "Bluetooth is ready", Mock: mock}
		return wizardScreen(t, g, mo, width, wizard.Bluetooth, "Bluetooth is ready.", body,
			[]string{wizardWaitLine(t, g, mo, width, w)}, "enter continues - esc to go back", mock)
	case wizard.AdapterAbsent:
		// The why lives in the body and the notice carries the anatomy's three
		// remaining parts, because the slot is three rows and a failure that lost
		// "nothing was changed" to the row cap would be an incomplete anatomy.
		notice := Notice{
			Class: NoticeFailure,
			What:  "this machine has no Bluetooth adapter",
			// No key is offered here: mock is a LAUNCH choice (--mock), and .62's rule is
			// that the wizard never sets or suggests the transport variable. A screen
			// that offered "press m" would be promising a key it cannot bind honestly.
			Do:   "plug in an adapter, or start the app with --mock to rehearse without one",
			Kept: "nothing was changed",
		}
		return wizardScreen(t, g, mo, width, wizard.Bluetooth, "This machine has no Bluetooth adapter.",
			[]string{"Muse pairs over Bluetooth LE, so the wizard needs one.",
				"USB adapters work; a desktop without one cannot link a gadget."},
			wizardNotice(t, g, width, notice), "m mock link - esc to go back", mock)
	case wizard.AdapterPoweredOff:
		notice := Notice{
			Class: NoticeAttention,
			What:  "Bluetooth is switched off",
			Do:    "turn Bluetooth on (rfkill unblock bluetooth, or the desktop's switch), then press r",
		}
		return wizardScreen(t, g, mo, width, wizard.Bluetooth, "Bluetooth is switched off.", body,
			wizardNotice(t, g, width, notice), "r try again - esc to go back", mock)
	}
	notice := Notice{
		Class: NoticeFailure,
		What:  "can't read the Bluetooth state",
		Why:   b.Detail,
		Do:    "press r after Bluetooth is enabled, or press m to rehearse in mock",
		Kept:  "nothing was changed",
	}
	if notice.Why == "" {
		notice.Why = "BlueZ did not answer this account"
	}
	return wizardScreen(t, g, mo, width, wizard.Bluetooth, "Can't read the Bluetooth state.", body,
		wizardNotice(t, g, width, notice), "r try again - m mock link - esc to go back", mock)
}

// -- the mount --------------------------------------------------------------

// wizardBlock is the wizard's screen while it is open: where its rows sit in the
// transcript, and what step they show. It is a block, not a pane: the shell owns
// the conversation pane, and a card the model can replace in place is the same
// shape the approval card already uses.
type wizardBlock struct {
	level wizard.Level
	step  wizard.StepID
	at    int
	lines int
}

// wizardStatus builds the evidence the ladder classifies, from what this launch
// actually knows: the launch's transport and pairing, and - when the Devices read
// has answered - registration and the node id. Reading the surface's status here
// is the same package; nothing is written to a file another lane owns.
func (m Model) wizardStatus() wizard.Status {
	// One read for the ladder, the header and the step's facts (swarm-ch33).
	link := m.linkFacts()
	var readErr error
	if m.surfaces != nil {
		readErr = m.surfaces.devices.statusErr
	}
	return wizard.Status{
		Transport:  link.Transport,
		Paired:     link.Paired,
		Registered: link.Registered,
		NodeID:     link.NodeID,
		Detail:     link.Detail,
		Err:        readErr,
		Mode:       m.transport,
	}
}

// openWizard puts the wizard on screen at a step. It is the one entry point: the
// rail's command, /link, ctrl+l and the startup rule all come through here, so
// none of them can render a different first screen.
func (m *Model) openWizard(step wizard.StepID) {
	level := wizard.Classify(m.wizardStatus())
	if m.wizard != nil {
		// Re-entering while open just moves to the step asked for.
		m.replaceWizard(step)
		return
	}
	// Load the document once, before the first frame: a resumed token step must
	// show the fingerprint it already recorded, not an empty field.
	m.wizardDocument()
	// And the install record, once, from the same entry point (swarm-xnpp): the
	// readiness and registration steps decide from it, and it used to be filled only
	// inside the provisioning screen's own path - so every other step read a zero
	// Journal and drew "waiting" for a run its own record said was blocked.
	if len(m.provJournal.Records) == 0 {
		m.loadJournal()
	}
	block := &wizardBlock{level: level, step: step, at: len(m.messages)}
	m.wizard = block
	frame := m.wizardFrame(step)
	block.lines = len(frame)
	m.messages = append(m.messages, frame...)
	m.input.Placeholder = wizardHint()
	m.render()
	if step == wizard.Register {
		// S5 is a clocked wait: arm its bound and issue the first read now, or the
		// step is a still picture of the launch's facts (swarm-c8b4).
		m.enterRegister()
	}
}

// replaceWizard swaps the open block for another step's frame.
func (m *Model) replaceWizard(step wizard.StepID) {
	block := m.wizard
	if block == nil {
		m.openWizard(step)
		return
	}
	frame := m.wizardFrame(step)
	m.replaceRange(block.at, block.lines, frame)
	block.step = step
	block.lines = len(frame)
	m.render()
}

// wizardFrame renders the open step. The frames are .65's and .57's; the block
// only decides which one.
func (m Model) wizardFrame(step wizard.StepID) []string {
	width := m.contentWidthOr(0)
	t, g, mo := m.tokens(), m.glyphsFor(), m.motionFor()
	mock := wizard.Classify(m.wizardStatus()) == wizard.LevelMock
	switch step {
	case wizard.Readiness:
		return WizardReadinessFrame(t, g, mo, width, m.readiness(), mock)
	case wizard.Bluetooth:
		return WizardBluetoothFrame(t, g, mo, width, m.adapter(), mock)
	case wizard.Done:
		return WizardDoneFrame(t, g, mo, width, m.wizardLevel(), m.wizardNode(), mock)
	case wizard.Token:
		return WizardTokenFrame(t, g, mo, width, m.tokenScreen())
	case wizard.Elevation:
		return m.elevationFrame()
	case wizard.Pairing:
		return m.pairFrame()
	case wizard.Provision:
		return m.provisionFrame()
	case wizard.Register:
		return m.registerFrame()
	case wizard.Verify:
		return m.verifyFrame()
	}
	// A step whose screen is another bead's (provisioning, token, pairing,
	// registration, verification) says which one instead of drawing a placeholder
	// that looks finished.
	return wizardScreen(t, g, mo, width, step, wizard.StepName(step)+": not built yet.",
		[]string{"This step's screen belongs to a later bead."}, nil, "", mock)
}

// readiness is what this launch can say about S0's rows.
func (m Model) readiness() Readiness {
	r := Readiness{
		Core:       "connected over ACP stdio",
		Transport:  orUnknown(m.transport),
		StateDir:   orUnknown(m.stateDir),
		Musegadget: "not checked yet",
		Previous:   "none",
	}
	if m.client == nil {
		r.Core = "not connected - no core has answered initialize"
	}
	if m.wizardDoc != nil && m.wizardDoc.Cancel != nil {
		r.Previous = m.wizardDoc.Cancel.ResumeSentence()
	}
	return r
}

// CloseWizard leaves the wizard. A cancellation records the route's own sentence
// in place of the frame; a finished wizard removes it.
func (m *Model) closeWizard() {
	block := m.wizard
	if block == nil {
		return
	}
	outcome := wizard.Advance(wizard.Document{Step: block.step}, wizard.Facts{}, wizard.ActCancel, m.nowFunc())
	line := "wizard closed - " + outcome.Sentence
	m.replaceRange(block.at, block.lines, []string{"", m.dim(line)})
	m.wizard = nil
	m.input.Placeholder = inputHint
	if m.working {
		m.input.Placeholder = workingHint
	}
	m.render()
}

// wizardLevel is the level the open block was opened at.
func (m Model) wizardLevel() wizard.Level {
	if m.wizard == nil {
		return wizard.Classify(m.wizardStatus())
	}
	return m.wizard.level
}

// wizardNode is the node id the done screen reports, empty when there is none.
func (m Model) wizardNode() string {
	if m.surfaces == nil || !m.surfaces.devices.read {
		return ""
	}
	return m.surfaces.devices.nodeID
}

// WizardStepName is the current step's name, for a status line or a test.
func (m Model) WizardStepName() string {
	if m.wizard == nil {
		return ""
	}
	return string(m.wizard.step)
}

// WizardAutoOpened reports whether the startup rule opened the wizard.
func (m Model) WizardAutoOpened() bool { return m.wizardAutoOpened }

// maybeAutoOpenWizard is the startup rule. Real mode below L3 opens; mock never
// does; and it opens at most once per session, because a wizard that reopens after
// a dismiss is a wizard nobody can dismiss.
//
// It decides on the first link/status READ, not on the launch's own pairing flag:
// the launch knows it is paired but not whether Muse has registered this machine,
// and opening on that guess is how a registered machine got an S5 it could never
// satisfy (swarm-c8b4).
func (m *Model) maybeAutoOpenWizard() {
	if m.wizardAutoOpened {
		return
	}
	if m.surfaces == nil || !m.surfaces.devices.read {
		return
	}
	status := m.wizardStatus()
	if wizard.Registered(status) {
		// The machine is registered, so there is no wizard to show and none to
		// trap: say the one thing that is still missing, once, and stop.
		m.wizardAutoOpened = true
		m.noteRegisteredMachine(status)
		return
	}
	level := wizard.Classify(status)
	step, open := wizard.ShouldAutoOpen(level, m.wizardAutoOpened)
	if !open {
		return
	}
	m.wizardAutoOpened = true
	m.openWizard(step)
}

// maybeCloseRegisteredWizard closes an auto-opened wizard whose reason is gone:
// link/status says this machine is registered over a live link.
//
// A wizard the person opened themselves (/link) is theirs to close, and one they
// have moved past the first steps is mid-task, so only the steps the startup rule
// opens are closed here. Nothing waits for a keystroke: a wizard a person cannot
// dismiss is a wizard, not a hang with better manners (swarm-c8b4).
func (m *Model) maybeCloseRegisteredWizard() {
	if m.wizard == nil || !m.wizardAutoOpened {
		return
	}
	switch m.wizard.step {
	case wizard.Readiness, wizard.Register:
	default:
		return
	}
	status := m.wizardStatus()
	if !wizard.Registered(status) {
		return
	}
	block := m.wizard
	m.replaceRange(block.at, block.lines, []string{"", m.dim(registeredSentence(status))})
	m.wizard = nil
	m.input.Placeholder = inputHint
	if m.working {
		m.input.Placeholder = workingHint
	}
	m.render()
}

// noteRegisteredMachine says why no wizard opened, in one line. The node-id gap
// is part of it: the ladder cannot call a machine linked without one, and hiding
// that would make /status disagree with the absence of a wizard.
func (m *Model) noteRegisteredMachine(status wizard.Status) {
	m.messages = append(m.messages, m.dim(registeredSentence(status)))
	m.render()
}

// registeredSentence is the one sentence the transcript gets for a registered
// machine: what stands, and what the service did not report.
func registeredSentence(status wizard.Status) string {
	line := "this machine is registered with Muse - no linking wizard is needed"
	if strings.TrimSpace(status.NodeID) == "" {
		line += "; link/status reported no node id"
	}
	return line
}

// linkCmd is /link: an explicit request, so it opens even in mock (that is the
// rehearsal path) and even when already linked (it verifies and offers re-pair).
func (m Model) linkCmd() tea.Cmd {
	return func() tea.Msg {
		level := wizard.Classify(m.wizardStatus())
		step, ok := wizard.OpeningStep(level)
		if !ok {
			return extResultMsg{
				title: "link",
				body: fmt.Sprintf("this machine is %s - nothing to do; /status shows the four facts",
					level.LinkWords()),
			}
		}
		return openWizardMsg{step: step}
	}
}

// openWizardMsg asks the model to open the wizard at a step, so the request can
// come from a command without the command mutating the model.
type openWizardMsg struct{ step wizard.StepID }

// wizardHint is the composer hint while the wizard is open.
func wizardHint() string { return "wizard: enter next - esc leaves - pgup/pgdn scroll" }

// linkedWordIn lives in claims.go: one tokeniser for every claim word, so the
// wizard's frames and the guard test cannot disagree about what a claim is.

// adapter is this launch's Bluetooth answer. It is a real read (the kernel's
// adapter directory plus BlueZ), made once when the S1 screen is opened rather
// than at startup, so a wizard nobody opens costs no subprocess.
func (m Model) adapter() wizard.AdapterReport {
	if m.adapterProbe == nil {
		return wizard.BluetoothUnavailable()
	}
	return m.adapterProbe()
}

// SetAdapterProbe installs the Bluetooth read for this launch. nil leaves the
// wizard claiming nothing, which is what a test model and a build without a
// probe should do.
func (m *Model) SetAdapterProbe(p wizard.AdapterProbe) { m.adapterProbe = p }

// MaybeAutoOpenWizard applies the startup rule once, and is what the launch calls
// after the model exists. It is explicit rather than done inside New so a test
// model is never silently in a wizard, and so the rule has one call site.
func (m *Model) MaybeAutoOpenWizard() { m.maybeAutoOpenWizard() }

// SetStateDir records the app state directory S0 reports, so the row names the
// real path instead of a guess.
func (m *Model) SetStateDir(dir string) {
	m.stateDir = dir
	m.favorites = loadFavorites(dir)
}
