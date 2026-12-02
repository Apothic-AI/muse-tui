package ui

// S3: the SDK token field (docs/design/wizard.md S3; swarm-erj.59).
//
// This is the one screen in the app that touches a secret, and the whole file is
// shaped by three rules from provisioning.md section 7:
//
//   - the field is real and the value is masked: nothing typed here reaches the
//     transcript, a golden fixture, the status line, a log line or wizard.json;
//   - the app keeps no copy. The value is handed to the privileged step once, in
//     that child's environment (provision.Privilege.Token), and dropped from the
//     model the moment the handoff returns. The only durable trace is the
//     fingerprint .56's document already accepts;
//   - the only write path is .56's atomic 0600 store. This file never writes a
//     file, never opens one, and has no state directory of its own.
//
// It is also the one sanctioned place a token is accepted, and only from the
// person at the keyboard: there is no flag, no ACP extension, no file-drop and no
// agent path, and a test walks this package's source to prove it.

import (
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// TokenScreen is S3's state, as data.
type TokenScreen struct {
	Mock    bool
	Typed   int                 // characters pasted or typed, never the characters
	Problem wizard.TokenProblem // the last shape rejection; zero means none
	Failed  string              // the privileged step's own sentence, when it refused
	Saved   string              // the recorded fingerprint, when the step is done
	Pairing bool                // a pairing already exists
	Caret   bool                // the caret is lit this frame
}

// tokenMaskChar is what a non-empty field draws: one mark per character, capped
// so a 48-character token does not become a full row. A mask that shrank with the
// value would publish the length of a near-miss paste.
func tokenMaskChar(g Glyphs) string {
	if g.ASCII() {
		return "*"
	}
	return "\u2022"
}

// maskToken is the field's value as it may be drawn: marks only.
func maskToken(g Glyphs, typed int) string {
	const cap = 44
	if typed > cap {
		typed = cap
	}
	if typed <= 0 {
		return ""
	}
	return strings.Repeat(tokenMaskChar(g), typed)
}

// WizardTokenFrame is S3. The heading says what is needed, the body says where a
// token comes from and what happens to it, and the slot is the field plus, when
// there is one, the sentence explaining why the last paste was not accepted.
func WizardTokenFrame(t Tokens, g Glyphs, mo Motion, width int, s TokenScreen) []string {
	body := []string{
		"Muse issues it to you at gadgets.muse.ai, under Account then SDK tokens.",
		"It starts with mgst_ and is 48 characters. The device sends it to Muse once,",
		"when it pairs, so Muse knows this machine is yours.",
		"It is stored on this machine, readable only by you. It is never shown again,",
		"never written to the transcript and never logged.",
	}
	// A rejection replaces the instructions rather than sitting under them: the
	// person is looking at this screen to fix one thing, and S1's no-adapter screen
	// already puts a notice in the body for the same reason. The slot stays the
	// field, so the sentence and the thing it is about never compete for rows.
	if s.Failed != "" {
		body = wizardNotice(t, g, max(width, 24), Notice{
			Class: NoticeFailure, What: s.Failed,
			Do:   "enter it again, or esc to go back",
			Kept: "nothing was saved and the field is empty again",
		})
	} else if s.Problem.Reject != wizard.TokenAccepted {
		what, do := s.Problem.Say()
		body = wizardNotice(t, g, max(width, 24), Notice{
			Class: NoticeFailure, What: what, Do: do,
			Kept: "nothing was saved and nothing was sent",
		})
	}
	slot := []string{tokenFieldRow(t, g, s)}
	if s.Saved == "" && s.Problem.Reject == wizard.TokenAccepted && s.Failed == "" && s.Typed > 0 {
		slot = append(slot, t.Style(RoleInkDim).Render("enter to check it - nothing is saved until the privileged step reports it"))
	}
	footer := "paste with ctrl+shift+v or ctrl+v " + g.Text(GlyphSep) + " enter to continue " + g.Text(GlyphSep) + " esc to go back"
	if s.Saved != "" {
		footer = "r to replace it " + g.Text(GlyphSep) + " enter to continue " + g.Text(GlyphSep) + " esc to go back"
	}
	if s.Mock {
		// A developer may rehearse with a real token; the footer says the rehearsal
		// will not send it anywhere, which is the only thing that differs.
		footer = "rehearsal - a mock pairing will not send this token to Muse"
	}
	title := "Paste your SDK token."
	if s.Saved != "" {
		title = "This machine already has a token."
	}
	return wizardScreen(t, g, mo, width, wizard.Token, title, body, slot, footer, s.Mock)
}

// tokenFieldRow is the field itself: a label, the mask, and a caret.
func tokenFieldRow(t Tokens, g Glyphs, s TokenScreen) string {
	value := maskToken(g, s.Typed)
	if s.Saved != "" {
		// A recorded token has no value to mask: the app holds no copy, so the
		// field shows the fingerprint, which is the only form that exists here.
		return t.Style(RoleInk).Render("SDK token  ") + t.Style(RoleInkDim).Render(s.Saved)
	}
	if value == "" {
		value = t.Style(RoleInkFaint).Render("(nothing pasted yet)")
	}
	caret := ""
	if s.Caret {
		caret = g.Text(GlyphCaret)
	}
	return t.Style(RoleInk).Render("SDK token  ") + t.Style(RoleInk).Render(value) + caret
}

// tokenKey feeds one key to the field. handled=false means the key is not the
// field's and the model may treat it normally.
//
// Paste arrives as a KeyMsg carrying runes, which is how Bubble Tea reports a
// bracketed paste: there is no separate paste event, so the field must accept a
// whole token in one message.
func (m *Model) tokenKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.wizard == nil || m.wizard.step != wizard.Token {
		return false, nil
	}
	switch msg.Type {
	case tea.KeyRunes:
		// Anything printable is accepted as text; the shape check decides later.
		// Whitespace is refused here so a paste that carried a newline cannot grow a
		// second line inside a one-line field.
		for _, r := range msg.Runes {
			if r == '\n' || r == '\r' || r == '\t' {
				continue
			}
			m.tokenDraft = provision.NewSecret(m.tokenDraft.Raw() + string(r))
			m.tokenTyped++
		}
		// A rune pasted into the field clears the previous rejection: the person is
		// fixing what the sentence complained about.
		m.tokenProblem = wizard.TokenProblem{Reject: wizard.TokenAccepted}
		m.refreshWizard()
		return true, nil
	case tea.KeyBackspace:
		if m.tokenTyped > 0 {
			raw := m.tokenDraft.Raw()
			runes := []rune(raw)
			m.tokenDraft = provision.NewSecret(string(runes[:len(runes)-1]))
			m.tokenTyped--
			m.tokenProblem = wizard.TokenProblem{Reject: wizard.TokenAccepted}
			m.refreshWizard()
		}
		return true, nil
	case tea.KeyEnter:
		// submitToken returns the command a token handoff started (swarm-h8tp); a
		// dropped command is an install that is created and never stepped.
		return true, m.submitToken()
	case tea.KeyEsc:
		// Esc backs out to the previous step, and the draft goes with it: a value
		// that was never handed on must not survive the screen that held it.
		m.tokenDraft = provision.Secret{}
		m.tokenTyped = 0
		m.tokenProblem = wizard.TokenProblem{Reject: wizard.TokenAccepted}
		if prev, ok := prevStep(wizard.Token); ok {
			m.replaceWizard(prev.ID)
		} else {
			m.closeWizard()
		}
		return true, nil
	}
	return true, nil
}

// submitToken validates the paste and, only when the shape is right, hands it to
// the privileged step. The handoff is the single moment the value leaves the
// model, and the draft is cleared whether it succeeded or not: a failed handoff
// must not leave a credential sitting in a struct for the next key to re-send.
func (m *Model) submitToken() tea.Cmd {
	paste := m.tokenDraft.Raw()
	token, problem := wizard.CheckToken(paste)
	if !problem.Accepted() {
		m.tokenProblem = problem
		m.refreshWizard()
		return nil
	}
	secret := provision.NewSecret(token)
	// The value is copied into the Secret and the raw string is dropped here.
	paste = ""
	_ = paste
	if err := m.deliverToken(secret); err != nil {
		m.tokenProblem = wizard.TokenProblem{Reject: wizard.TokenAccepted}
		m.tokenFailed = err.Error()
		m.tokenDraft = provision.Secret{}
		m.tokenTyped = 0
		m.refreshWizard()
		return nil
	}
	// The token can be placed, so the runner starts now - on this pointer, with the
	// token in this call only (swarm-h8tp). The command reaches Bubble Tea through
	// submitToken's return; nothing stores the secret.
	if m.provRunnerAvailable() {
		m.tokenCmd = m.startProvisionRun(secret)
	}
	// The privileged step reported success, so the fingerprint is what gets
	// recorded. The document refuses anything token-shaped, which is the point.
	fingerprint := wizard.TokenFingerprint(secret.Raw())
	m.tokenDraft = provision.Secret{}
	m.tokenTyped = 0
	m.tokenProblem = wizard.TokenProblem{Reject: wizard.TokenAccepted}
	m.tokenFailed = ""
	if doc := m.wizardDocument(); doc != nil {
		if err := doc.RecordToken(fingerprint, m.nowFunc()); err == nil {
			m.saveWizardDocument()
		}
	}
	if next, ok := nextStep(wizard.Token); ok {
		m.replaceWizard(next.ID)
	} else {
		m.refreshWizard()
	}
	// The sink may have started a run (swarm-h8tp); its command has to reach Bubble
	// Tea or the install would be started and never stepped.
	return m.tokenCmd
}

// -- the model's side -------------------------------------------------------

// nextStep and prevStep are the route's neighbours. They go through the route's
// own functions so the gate rule stays in one place: S3's neighbours are S2 and
// S4, and neither of them is the gate.
func nextStep(id wizard.StepID) (wizard.Step, bool) { return wizard.Next(id) }

// prevStep is nextStep backwards.
func prevStep(id wizard.StepID) (wizard.Step, bool) { return wizard.Prev(id) }

// TokenSinkCheck is the sink a launch installs: it answers whether the token can be
// placed at all, and never stores it.
//
// It is a READ-ONLY check on purpose. A method value taken from the model is bound
// to a copy, so a sink that mutated the model would set state nothing else can see -
// which is exactly how the first version of this wiring started an install and never
// stepped it. The command is created in submitToken, on the live model.
func (m Model) TokenSinkCheck(provision.Secret) error {
	if !m.provRunnerAvailable() {
		// Nothing can place the token, so nothing may record it. This is .59's
		// refusing default, kept rather than papered over.
		return errNoTokenSink
	}
	return nil
}

// SetTokenSink is what a launch hands the token to: the privileged step, in the
// child's environment (provision.Privilege.Token). Nil leaves the default sink,
// which refuses with a sentence rather than accepting a secret it cannot place.
func (m *Model) SetTokenSink(sink func(provision.Secret) error) { m.tokenSink = sink }

// deliverToken calls the sink and turns a nil sink into a sentence rather than a
// silent success: an app that swallowed a token without handing it on would tell
// the person their token was saved when nothing was.
func (m *Model) deliverToken(s provision.Secret) error {
	if m.tokenSink == nil {
		return errNoTokenSink
	}
	return m.tokenSink(s)
}

// errNoTokenSink is the default refusal. It is a sentence, not a panic: a build
// without a privileged step must still be usable, and must say so.
var errNoTokenSink = errString("the privileged step is not available in this build")

// errString is a one-value error, so this file needs no errors import.
type errString string

func (e errString) Error() string { return string(e) }

// tokenScreen is S3's state from the model.
func (m Model) tokenScreen() TokenScreen {
	s := TokenScreen{
		Mock:    wizard.Classify(m.wizardStatus()) == wizard.LevelMock,
		Typed:   m.tokenTyped,
		Problem: m.tokenProblem,
		Failed:  m.tokenFailed,
		Caret:   m.motion.Frame(SignalPulse)%2 == 0,
		Pairing: m.paired,
	}
	if ev, ok := m.wizardDocument().Evidence[wizard.Token]; ok {
		s.Saved = ev.Fingerprint
	}
	return s
}

// refreshWizard redraws the open step in place.
func (m *Model) refreshWizard() {
	if m.wizard == nil {
		return
	}
	m.replaceWizard(m.wizard.step)
}

// wizardStore is the one store this app reads and writes: .56's, at the state
// root the launch resolved. Tests point it at a temp directory.
func (m Model) wizardStore() wizard.Store {
	if m.stateDir == "" {
		return wizard.Store{}
	}
	return wizard.Store{Path: filepath.Join(m.stateDir, wizard.FileName)}
}

// wizardDocument is the wizard's document, loaded once. Loading is lazy so a
// launch that never opens the wizard never touches the state root, and a load
// failure is not a launch failure: the store's sentence replaces the document.
func (m *Model) wizardDocument() *wizard.Document {
	if m.wizardDoc != nil {
		return m.wizardDoc
	}
	doc := wizard.NewDocument()
	load, err := m.wizardStore().Read()
	if err == nil {
		doc = load.Doc
	}
	m.wizardDoc = &doc
	return m.wizardDoc
}

// saveWizardDocument writes the document through .56's store, which validates
// first: a document carrying anything token-shaped is refused there rather than
// written here. This is the only write S3 performs, and it is 0600 and atomic.
func (m *Model) saveWizardDocument() {
	if m.wizardDoc == nil {
		return
	}
	if err := m.wizardStore().Save(*m.wizardDoc); err != nil {
		m.tokenFailed = "the token was accepted but the progress file could not be written"
	}
}
