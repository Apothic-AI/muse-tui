// Package ui is the Bubble Tea front end for muse-tui.
package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/supervisor"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// Model is the TUI state.
type Model struct {
	client    *acp.Client
	sessionID string
	transport string
	paired    bool
	museName  string

	// send is the Muse-extension seam. New points it at the ACP client; tests
	// replace it to exercise command dispatch without a live core.
	send sendFunc
	// sendFromClient records that send is the client's own Extension, so a
	// restart can rebind it without overwriting a test's seam.
	sendFromClient bool

	// core is the live client, read through one pointer so a restart changes it
	// for every reader at once (the pumps, the diagnostics panel, the cards).
	core *coreRef
	// events is the supervision stream. It is nil for a launch nothing is
	// supervising (tests, headless), where a dead core is reported as an error.
	events <-chan supervisor.Event
	// restart is the restart in flight; down is "the core is gone and a
	// replacement is not here yet"; gaveUp is the end of the line.
	restart *restart
	down    bool
	gaveUp  bool
	// save records the current session id so the next launch resumes this
	// chat. It is called when a turn in the chat is first answered, never at
	// mint time; nil means nothing is recorded.
	save func(string) error
	// sessionRecorded is true once sessionID is on disk as the next launch's
	// chat. A resumed chat starts true; a minted one becomes true after its
	// first answered turn (swarm-c8b4).
	sessionRecorded bool
	// pendingWrite holds a /write that is waiting for the user to confirm
	// replacing an existing file. While it is set, the next Enter answers it.
	pendingWrite *writePlan

	messages []string // rendered chat lines
	pending  string   // assistant text still streaming in
	working  bool

	// droppedSeen is how many abandoned update chunks have already been
	// reported in the transcript, so each loss is shown once.
	droppedSeen uint64

	viewport viewport.Model
	input    textinput.Model
	// motion is the app's one animation schedule. Nothing else may own a
	// timer; components ask it for a signal and render the frame it returns.
	motion   Motion
	width    int
	height   int
	err      string
	quitting bool

	// The shell: the app-owned chat index, the theme it is drawn in, which rail
	// surface is open, and the menus the chats column can show.
	chats     chats.Index
	saveIndex func(chats.Index) error
	theme     ThemeName
	// palette is the resolved theme's colours; tokens() combines it with the
	// motion engine's tier, so one model renders the same information at every
	// tier and no draw path reads a process global.
	palette Palette
	// styles is the transcript's convenience set, derived from the palette and
	// that tier.
	styles    uiStyles
	layout    Layout
	collapsed bool
	panel     string

	// diagWhere is the diagnostics-location sentence for this launch.
	diagWhere string

	// surfaces is the replica's other panels (Feed, Ideas, Goals, Library,
	// Devices, Spaces, Settings). It owns which one is open and what it can read;
	// the shell owns the frame around it. It is a pointer because Model is copied
	// by value on every update and a surface's read state must survive the copy.
	surfaces *Surfaces

	// relayHost is the synced-tree machinery (store, local server, pane opener)
	// and relay is the view it produces for the Spaces and Feed panels. Both are
	// nil in every launch that does not configure a relay, which is what keeps
	// the panels' pre-relay gap sentences reachable.
	relayHost *RelayHost
	relay     *RelaySource

	// unseenFeed is the Feed rail dot. The Feed surface belongs to another
	// bead; until it publishes a seen/unseen count this stays false rather
	// than claiming unseen posts the app has not received.
	unseenFeed bool

	// chatStates is per-chat live state. Only the active chat can be running or
	// waiting in this build (one ACP session per process); the map is where a
	// later bead feeding more than one chat will publish its state.
	chatStates map[string]chatState

	menu      menuState
	renaming  bool
	renameID  string
	searching bool
	search    string

	// Turn state: what the agent is doing, for how long, and the cards the
	// conversation carries. Only one turn runs at a time (one ACP session per
	// process), so this is turn state, not per-chat state.
	turnStart      time.Time
	turnStopReason string
	step           string
	stepIndex      int
	stepTotal      int
	toolCalls      []*toolCard
	expanded       map[string]bool
	// artifactSeen keys the file diffs already shown as artifact cards, so a
	// repeated tool_call_update does not draw the same card twice.
	artifactSeen map[string]bool
	queued       []string
	permission   *permissionCard
	question     *questionCard
	commands     []acp.Command

	// permissionTimeout is how long an approval card waits for an answer before
	// it cancels the request itself. now is the clock, injectable so a test can
	// prove the countdown changes without sleeping.
	permissionTimeout time.Duration
	now               func() time.Time

	// answerRequest writes a permission decision back to the agent; cancelTurn
	// asks it to stop the in-flight prompt. Both are seams over the ACP client
	// so the card paths are testable without a process.
	answerRequest func(id int, optionID string) error
	cancelTurn    func() error

	// The wizard (swarm-erj.57): the screen it is showing, whether the startup
	// rule already opened it, the saved progress it resumed from, and the two
	// facts S0 can state about this launch's state directory.
	wizard           *wizardBlock
	wizardAutoOpened bool
	wizardDoc        *wizard.Document
	stateDir         string
	adapterProbe     wizard.AdapterProbe
	// The token field's state (S3, swarm-erj.59). The draft is a
	// provision.Secret, so no verb can print it and no JSON can carry it; only
	// the length is kept beside it because the mask draws one mark per character.
	tokenDraft   provision.Secret
	tokenTyped   int
	tokenProblem wizard.TokenProblem
	tokenFailed  string
	tokenSink    func(provision.Secret) error
	// S4's state (swarm-erj.60): the mechanics, the plan, the window record and the
	// outcome - facts, never drawings. pairDevice is the name the mechanics produced.
	pairWindow     *provision.PairWindow
	elevationProbe func() wizard.ElevationFacts
	pairPlan       provision.ElevationPlan
	pairState      provision.WindowState
	pairOutcome    provision.PairOutcome
	pairDecided    bool
	pairRehearsed  bool
	pairDevice     string
	// S5/S6 state (swarm-erj.61): when registration started and when it was last
	// read, the verification's own clock, its outcome and the streamed text.
	registerStarted  time.Time
	lastRegisterRead time.Time
	verifyStarted    time.Time
	verifyAt         time.Time
	verifyOutcome    wizard.VerifyOutcome
	verifyChars      int
	verifyReply      string
	sendVerifyHello  bool
	// S2's state (swarm-erj.58): the journal this launch's provisioner wrote, when
	// the screen opened, and whether the person stopped it.
	provJournal provision.Journal
	provFailure *provision.Failure
	provStarted time.Time
	provStopped bool
	// The runner seam (swarm-h8tp): the wizard supplies the context so cancel can
	// reach a running step, and passes the token in for the length of one call.
	provisionRun ProvisionRun
	provCancel   context.CancelFunc
	provRunning  bool
	// The runner's emissions (swarm-h8tp, seam swarm-111v): a channel it writes to
	// without blocking, and the last event, which refines the running row's detail.
	provEvents chan provision.Progress
	provEvent  *provision.Progress
	// tokenCmd carries the command a token handoff started (swarm-h8tp): the sink
	// cannot return a tea.Cmd, so the field holds it until submitToken returns.
	tokenCmd tea.Cmd
	// adapterAddress and its probe: the one fact the device name needs, read once at
	// launch and injectable so a test can describe a machine.
	adapterAddress      string
	adapterAddressProbe func() string
}

type errMsg struct{ err error }
type statusMsg struct{ text string }
type updateMsg struct{ u acp.Update }
type promptDoneMsg struct{ stopReason string }
type newSessionMsg struct{ sessionID string }
type writeConfirmMsg struct{ plan writePlan }

// permissionMsg is an agent request that needs the user's decision.
type permissionMsg struct{ req acp.Request }

// turnTickMsg advances the waiting state: the elapsed clock, the approval
// countdown, and the pulse. It is the motion engine's tick under the name the
// conversation has always used for its one-second clock, so there is exactly one
// schedule rather than a clock beside an animation.
type turnTickMsg = motionTickMsg

// questionMsg is the typed seam for a question card. ACP has no question
// primitive and muse-core does not send one, so nothing in the live path
// produces this today; the renderer and the answer path are exercised by tests
// and a future core method plugs in here. It is not faked from a chat message.
type questionMsg struct {
	prompt  string
	options []string
}
type extResultMsg struct {
	title  string
	body   string
	failed bool // the reply carried ok:false; render it as a failure
	warn   bool // a deliberate non-error outcome, e.g. a cancelled write
}

// Start is everything a launch knows about its session before the first
// keystroke: who it is talking to, and how the session was opened.
type Start struct {
	SessionID string
	Transport string
	Paired    bool
	MuseName  string

	// Resumed is true when SessionID came from an earlier run and
	// session/load accepted it. History is what that load replayed: restored
	// history, rendered once under its own marker rather than as fresh output.
	Resumed bool
	History []acp.Update

	// Recorded is true when SessionID is already on disk as the next launch's
	// chat. A minted id is not: session/new mints a chat a live Muse does not
	// have until the first send, so the model records it only once a turn in
	// this chat has been answered (swarm-c8b4).
	Recorded bool

	// Notes are honest statements about how the session was opened — a stored
	// id that could not be read or resumed, an id that could not be recorded.
	// They are shown once, up front, so a fallback never looks like a clean
	// start over lost history.
	Notes []string

	// Save records the current session id so the next launch resumes this
	// chat. It runs the first time a turn in this chat is answered - the first
	// moment the id names a chat Muse actually has - and never at mint time.
	// nil means the launch keeps no record.
	Save func(string) error

	// Chats is the app-owned chat index the shell lists. It contains only chats
	// this app minted or the agent listed; an empty index shows an empty list,
	// never a placeholder chat.
	Chats chats.Index
	// SaveChats persists the index after an edit. nil means edits last for this
	// run only, and the shell says so when it saves.
	SaveChats func(chats.Index) error
	// Theme is "dark", "light" or "system"; empty means dark.
	Theme string
	// Tier overrides terminal detection ("mono", "16", "256", "truecolor").
	// Empty means detect once from the environment at startup.
	Tier string
	// DiagWhere says where the core's stderr is kept on disk, or why it is not —
	// one honest sentence the diagnostics views show.
	DiagWhere string

	// Events is the supervision stream for this launch's core. nil means this
	// launch is not supervised: a dead core is then reported as an error and
	// nothing restarts it.
	Events <-chan supervisor.Event
}

// New builds a model around a connected ACP client.
func New(client *acp.Client, start Start) Model {
	ti := textinput.New()
	ti.Placeholder = inputHint
	ti.Focus()
	ti.CharLimit = 4000
	ti.Width = 80

	lay := ComputeLayout(FullFrom)
	vp := viewport.New(lay.Conversation, 17)
	theme := ThemeName(strings.ToLower(strings.TrimSpace(start.Theme)))
	switch theme {
	case ThemeDark, ThemeLight, ThemeSystem:
	default:
		theme = ThemeDark
	}
	p := resolveTheme(string(theme), os.Getenv("COLORFGBG"))
	tier := DetectTierFromEnv()
	if start.Tier != "" {
		if parsed, ok := ParseTier(start.Tier); ok {
			tier = parsed
		}
	}
	m := Model{
		client: client, sessionID: start.SessionID, transport: start.Transport,
		paired: start.Paired, museName: start.MuseName,
		send:            client.Extension,
		save:            start.Save,
		sessionRecorded: start.Recorded,
		core:            &coreRef{c: client}, events: start.Events,
		sendFromClient: client != nil,
		input:          ti, viewport: vp,
		// The motion engine takes the tier this launch resolved, not a second
		// environment read: an explicit --tier must reach the animation too.
		motion: NewMotion(tier, ReducedMotionFromEnv()),
		chats:  start.Chats, saveIndex: start.SaveChats,
		theme: theme, palette: p, layout: lay, diagWhere: start.DiagWhere,
		panel: "chats", chatStates: map[string]chatState{},
		expanded: map[string]bool{}, artifactSeen: map[string]bool{},
		permissionTimeout: defaultPermissionTimeout, now: time.Now,
	}
	m.styles = stylesForTokens(m.tokens())
	if client != nil {
		m.answerRequest = client.RespondPermission
		m.cancelTurn = func() error { return client.Cancel(start.SessionID) }
	}
	m.messages = startLines(start, m.tokens(), m.glyphsFor())
	m.surfaces = NewSurfaces(lay.Conversation, 20, m.surfaceFacts(), m.sender())
	if client != nil {
		// The core's diagnostics live in the ACP client's bounded ring; the
		// Settings panel reads them on demand rather than being handed a copy
		// that would go stale.
		// Read the live client through the ref, not the launch's pointer: after a
		// restart the dead client's ring is not what the panel should quote.
		m.surfaces.SetDiagnostics(func() ([]string, string) {
			c := m.core.get()
			if c == nil {
				return nil, "no muse-core connected"
			}
			return c.StderrTail(6), c.StderrNote()
		})
		m.surfaces.SetDiagnosticsWhere(m.diagnosticsWhere)
	}
	return m
}

// startLines builds the transcript a launch opens with: what was connected,
// any honest note about the session it could not restore, and — once — the
// restored history under a marker that names its chat.
func startLines(start Start, t Tokens, g Glyphs) []string {
	ell := g.Text(GlyphEllipsis)
	// The dash between the session and the sentence is typography, not a marker:
	// the words are identical either way, and mono may not draw an em dash.
	dash := "—"
	if g.ASCII() {
		dash = "-"
	}
	var lines []string
	if start.Resumed {
		lines = append(lines, t.Render(RoleInkDim,
			"Connected to muse-core over ACP. Session "+shortID(start.SessionID)+ell+" "+dash+" resumed from an earlier run."))
		lines = append(lines, restoredMarker(start.SessionID, len(start.History), t, g))
		lines = append(lines, restoredLines(start.History, t, g)...)
	} else {
		lines = append(lines, t.Render(RoleInkDim,
			"Connected to muse-core over ACP. Session "+shortID(start.SessionID)+ell+" "+dash+" a fresh Muse side chat."))
		for _, note := range start.Notes {
			lines = append(lines, t.EmphasisStyle(RoleWarn).Render(g.Text(GlyphAttention)+" "+note))
		}
	}
	lines = append(lines, t.Render(RoleInkDim, "Type a message, or /help for Muse commands."))
	return lines
}

// recordSession writes the current chat id as the one the next launch resumes.
//
// It is called when a turn in this chat has been answered - the first moment the
// id names a chat Muse actually has. Minting is not enough on a live Link: the
// side chat is created by the first send, so a minted id persisted earlier is a
// resume the next launch cannot honour (swarm-c8b4). ONE line either way: the
// record working is not news, and the record failing must not be silent.
func (m *Model) recordSession() {
	if m.save == nil || m.sessionID == "" {
		return
	}
	if err := m.save(m.sessionID); err != nil {
		m.messages = append(m.messages, m.styles.warn.Render(fmt.Sprintf(
			"%s session %s%s was answered but its id could not be recorded (%v) - the next launch will start fresh",
			m.glyphsFor().Text(GlyphAttention), shortID(m.sessionID), m.ell(), err)))
		m.render()
		return
	}
	m.sessionRecorded = true
	m.messages = append(m.messages, m.dim("this session is recorded - relaunching resumes this chat"))
	m.render()
}

// restoredMarker is the single line that says this block is history from an
// earlier run, which chat it belongs to, and why that is a mock-mode
// capability: the mock Link keeps a chat's backlog on disk, while a live Muse
// side chat has none for a relaunched client to read. It is two short lines
// rather than one long one so nothing that matters is clipped on a normal
// terminal.
func restoredMarker(sessionID string, restored int, t Tokens, g Glyphs) string {
	sep, ell := g.Text(GlyphSep), g.Text(GlyphEllipsis)
	if restored == 0 {
		return t.Render(RoleInkDim, g.Text(GlyphRestored)+" resumed session "+shortID(sessionID)+ell+sep+" no earlier events were replayed") + "\n" +
			t.Render(RoleInkDim, "  nothing was said in it yet"+sep+" mock Link only - a live Muse has no backlog")
	}
	return t.Render(RoleInkDim, fmt.Sprintf("%s restored history%s session %s%s%s %d event(s) from an earlier run",
		g.Text(GlyphRestored), sep, shortID(sessionID), ell, sep, restored)) + "\n" +
		t.Render(RoleInkDim, "  replayed, not received now"+sep+" mock Link only - a live Muse has no backlog")
}

// restoredLines renders replayed history in arrival order. These updates are
// complete events from a previous run, so they go straight into the transcript
// and never through the streaming buffer — nothing here is still arriving.
func restoredLines(history []acp.Update, t Tokens, g Glyphs) []string {
	lines := make([]string, 0, len(history))
	for _, u := range history {
		if u.Text == "" {
			continue
		}
		switch u.Kind {
		case "user_message_chunk":
			lines = append(lines, t.EmphasisStyle(RoleInk).Render("you")+"  "+u.Text)
		case "agent_message_chunk":
			lines = append(lines, t.EmphasisStyle(RoleAccent).Render("Muse")+"  "+u.Text)
		default:
			lines = append(lines, t.Render(RoleInkDim, u.Text))
		}
	}
	return lines
}

// Init starts the ACP update pump and the agent-request pump. It starts no
// animation timer: an idle app has nothing to animate, and the engine schedules
// its first tick when a wait actually begins.
func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.waitUpdate, m.waitRequest, m.waitSupervision}
	if m.surfaces != nil {
		// Ask the core which of its surfaces this channel can read, so the
		// panels state the core's answer instead of this build's memory of it.
		if capability := m.surfaces.Capability(); capability != nil {
			cmds = append(cmds, capability)
		}
	}
	if m.wizard != nil {
		// The startup rule can open a step before the program runs. Every wizard
		// wait has a clock, so the first tick has to be scheduled here or the
		// open step never advances (swarm-c8b4).
		m.motion = m.motion.With(SignalPulse, SignalClock)
		cmds = append(cmds, m.tickCmd())
	} else if !m.wizardAutoOpened && m.surfaces != nil && !m.pairingMock() {
		// The startup rule decides on a link/status READ, so ask for one at
		// launch: without this it would wait for a read only the Devices panel
		// makes, and an unpaired machine would never be offered the wizard
		// (swarm-c8b4).
		cmds = append(cmds, devicesCmd(m.sender()))
	}
	return tea.Batch(cmds...)
}

func (m Model) waitUpdate() tea.Msg {
	if m.client == nil {
		return nil
	}
	u, ok := <-m.client.Updates()
	if !ok {
		// The core's stdout ended. The pump is not re-armed: the protocol channel
		// is gone, and the error carries the child's own last words rather than
		// pretending the conversation simply stopped.
		return errMsg{err: m.client.ExitError()}
	}
	return updateMsg{u: u}
}

// waitRequest delivers an agent-to-client request (a permission decision, for
// now). It keeps pumping so a second request is never left waiting behind the
// first.
func (m Model) waitRequest() tea.Msg {
	if m.client == nil {
		return nil
	}
	req, ok := <-m.client.Requests()
	if !ok {
		return nil
	}
	return permissionMsg{req: req}
}

// Update handles keys, ACP updates, and command results.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case relayReadyMsg:
		if msg.src != nil {
			// A periodic re-read must not erase the note from the last open: the
			// URL or pane a reader just got is the one thing on this panel they
			// may still be about to use, and a 5s tick is not a reason to lose it.
			if msg.src.LastOpen == nil && m.relay != nil {
				msg.src.LastOpen = m.relay.LastOpen
			}
			m.relay = msg.src
			m.surfaces.SetRelay(m.relay)
		}
		// Keep the slow tick alive only while a relay panel is open: a read of
		// the manifest is not an animation and must not tick behind the
		// conversation.
		if m.relayWanted() {
			return m, relayTick()
		}
		return m, nil
	case relayOpenedMsg:
		if msg.src != nil {
			if msg.err != nil {
				msg.src.LastOpen = openFailureNote(msg.slug, msg.err)
			}
			m.relay = msg.src
			m.surfaces.SetRelay(m.relay)
		}
		return m, nil
	case relayTickMsg:
		if !m.relayWanted() {
			return m, nil
		}
		now := m.now()
		host := m.relayHost
		return m, tea.Batch(func() tea.Msg {
			return relayReadyMsg{src: host.Refresh(now)}
		}, relayTick())
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
	case tea.KeyMsg:
		// Ctrl+C quits from every state, before anything else can claim the key.
		// An approval card, a menu and a surface all hold the keyboard while they
		// are open; none of them may hold it against quitting, and the wait-line
		// test asserts exactly that for every wait a person can be in.
		if msg.Type == tea.KeyCtrlC {
			m.quitting = true
			return m, tea.Quit
		}
		// The surfaces own the rail keys and Esc while one is open. They are
		// tried before the shell so a surface can close itself without the
		// composer or a menu swallowing the key.
		if handled, cmd := m.handleSurfaceKey(msg); handled {
			return m, cmd
		}
		if m.surfacesOpen() {
			// A surface holds the pane the composer is drawn in, so typed text has
			// no visible place to go: keys are not fed to a hidden input. Ctrl+C
			// still quits and the rail keys above still navigate.
			if msg.Type == tea.KeyCtrlC {
				m.quitting = true
				return m, tea.Quit
			}
			return m, nil
		}
		// The token field holds the keyboard while S3 is open: a pasted credential
		// must not land in the composer, and the field is the only place in the app
		// that accepts text without showing it.
		if handled, cmd := m.tokenKey(msg); handled {
			return m, cmd
		}
		if handled, cmd := m.handlePairKey(msg); handled {
			return m, cmd
		}
		if handled, cmd := m.handleRegisterKey(msg); handled {
			return m, cmd
		}
		if handled, cmd := m.handleVerifyKey(msg); handled {
			return m, cmd
		}
		if handled, cmd := m.handleProvisionKey(msg); handled {
			return m, cmd
		}
		if handled, cmd := m.handleShellKey(shellKeyOf(msg)); handled {
			return m, cmd
		}
		switch msg.Type {
		case tea.KeyCtrlC:
			m.quitting = true
			return m, tea.Quit
		case tea.KeyEsc:
			if m.wizard != nil {
				m.closeWizard()
				return m, nil
			}
			// Esc cancels a pending overwrite before it can interrupt a prompt:
			// nothing is in flight when the confirmation is waiting.
			if plan := m.pendingWrite; plan != nil {
				m.pendingWrite = nil
				m.input.Placeholder = inputHint
				return m, writeCancelledCmd(*plan)
			}
			if escAction(m.working) == actionCancel {
				return m, m.cancelCmd()
			}
			return m, nil
		case tea.KeyCtrlL:
			// The design's shortcut for the wizard. It is an explicit request, so
			// it opens even in mock and even when linked (it verifies, then offers
			// re-pair rather than destroying a working pairing).
			return m, m.linkCmd()
		case tea.KeyCtrlN:
			return m, m.newSessionCmd
		case tea.KeyEnter:
			text := strings.TrimSpace(m.input.Value())
			// A pending overwrite owns the next Enter: only an explicit yes
			// writes, and neither answer is sent to Muse as a prompt.
			if plan := m.pendingWrite; plan != nil {
				m.pendingWrite = nil
				m.input.SetValue("")
				m.input.Placeholder = inputHint
				if text != "" {
					m.messages = append(m.messages, m.dim(m.glyphsFor().Text(GlyphMenu)+" "+text))
				}
				m.render()
				return m, confirmWriteCmd(m.sender(), *plan, text)
			}
			if text == "" {
				return m, nil
			}
			// A supervised core that is gone cannot take a message yet. The text
			// stays in the box rather than vanishing into a request that fails at
			// once; the restart line already says what is happening. A slash
			// command is still a client-side read or session control, so it goes
			// through and fails on its own terms if it needs the core.
			if (m.down || m.gaveUp) && !strings.HasPrefix(text, "/") {
				m.messages = append(m.messages, m.dim(
					"muse-core is not connected - your message is still in the box, nothing was sent"))
				m.render()
				return m, nil
			}
			m.input.SetValue("")
			// A message typed while the agent works is queued, not dropped and
			// not sent as a second turn: one ACP prompt is in flight at a time.
			// Slash commands still run immediately — they are client-side reads
			// or session control, not another prompt.
			if m.working && !strings.HasPrefix(text, "/") {
				m.queueMessage(text)
				return m, nil
			}
			if strings.HasPrefix(text, "/") {
				return m, m.runSlash(text)
			}
			m.messages = append(m.messages, m.userSay(text))
			m.working = true
			m.motion = m.motion.With(SignalPulse, SignalClock)
			m.turnStart = m.nowFunc()
			m.turnStopReason = ""
			m.step = ""
			m.stepIndex, m.stepTotal = 0, 0
			m.input.Placeholder = workingHint
			m.render()
			return m, tea.Batch(m.sendPromptCmd(text), m.tickCmd())
		}
	case updateMsg:
		u := msg.u
		if u.SessionID != "" && u.SessionID != m.sessionID {
			return m, m.waitUpdate
		}
		switch u.Kind {
		case "agent_message_chunk":
			m.pending += u.Text
		case "agent_thought_chunk":
			// Show thoughts dimmed, inline.
			if u.Text != "" {
				m.pending += m.dim(u.Text)
			}
		case "tool_call", "tool_call_update":
			m.applyToolUpdate(u.Tool)
		case "plan":
			m.applyPlan(u.Plan)
		case "available_commands_update":
			m.applyCommands(u.Commands)
		default:
			if u.Text != "" {
				m.pending += u.Text
			}
		}
		m.render()
		return m, m.waitUpdate
	case permissionMsg:
		req := msg.req
		if req.Session != "" && req.Session != m.sessionID {
			// Not this chat's decision to make, but it still must be answered or
			// the agent hangs.
			if m.answerRequest != nil {
				_ = m.answerRequest(req.ID, "")
			}
			return m, m.waitRequest
		}
		m.showPermission(req)
		return m, tea.Batch(m.waitRequest, m.tickCmd())
	case turnTickMsg:
		// The ticker serves the conversation and the panels: an idle conversation
		// with a reading panel is still waiting, and must keep its clock moving.
		if !m.waiting() {
			m.motion = m.motion.Stop()
			return m, nil
		}
		m.motion = m.motion.With(SignalPulse, SignalClock)
		frameBefore := m.motion.Frame(SignalPulse)
		secondsBefore := int(m.motion.Elapsed() / time.Second)
		m.motion = m.motion.Tick(m.nowFunc())
		if m.permission != nil && !m.nowFunc().Before(m.permission.deadline) {
			return m, m.expirePermission()
		}
		m.pairTick()
		m.provTick()
		registerCmd := m.registerTick()
		m.verifyTick()
		if registerCmd != nil {
			return m, tea.Batch(registerCmd, m.tickCmd())
		}
		// Repaint only when the frame or the clock second actually changed: the
		// tick is 100 ms, but nothing visible moves more often than its cadence.
		if m.motion.Frame(SignalPulse) != frameBefore || int(m.motion.Elapsed()/time.Second) != secondsBefore {
			m.render()
		}
		return m, m.tickCmd()
	case provDoneMsg:
		m.applyProvision(msg)
		return m, nil
	case provProgressMsg:
		m.applyProvisionProgress(msg.progress)
		return m, m.waitProvisionEvent()
	case pairStartMsg:
		if msg.err != nil {
			m.setPairOutcome(provision.PairServiceUnreachable)
			return m, nil
		}
		if msg.state.Open {
			// Reattached to a window that was already open: keep counting, do not
			// start a second one.
			m.pairState = msg.state
			m.refreshWizard()
			return m, nil
		}
		if msg.outcome != "" {
			m.setPairOutcome(msg.outcome)
		}
		return m, nil
	case questionMsg:
		m.showQuestion(msg)
		return m, nil
	case promptDoneMsg:
		m.turnStopReason = msg.stopReason
		if m.wizard != nil && m.wizard.step == wizard.Verify && m.sendVerifyHello {
			// The verification's own turn ended: the reply text that arrived is the
			// evidence, and CheckVerify decides what it proves.
			body := m.pending
			m.sendVerifyHello = false
			m.recordVerifyArrival(body)
			m.setVerifyOutcome(wizard.CheckVerify(wizard.VerifyReply{
				Body:       body,
				StopReason: msg.stopReason,
				Chars:      len([]rune(body)),
				Elapsed:    m.nowFunc().Sub(m.verifyStarted),
				Facts:      m.registerFacts(),
			}))
		}
		if m.pending != "" {
			m.messages = append(m.messages, m.museSay(m.pending))
			m.pending = ""
		}
		m.working = false
		m.step = ""
		m.stepIndex, m.stepTotal = 0, 0
		// The first answered turn is when a minted chat starts to exist on the
		// Link side, so it is the first moment session/load can find it. A
		// cancelled turn is not counted: nothing was created by it.
		if !m.sessionRecorded && msg.stopReason != "cancelled" {
			m.recordSession()
		}
		if msg.stopReason == "cancelled" {
			m.messages = append(m.messages, m.dim(m.glyphsFor().Text(GlyphStop)+" stopped - stopReason: cancelled"))
		}
		m.noteDropped()
		m.input.Placeholder = inputHint

		// A queued message is sent when this turn ended normally. After a stop
		// it is held, because the user just asked for silence; the notice says
		// how to release it.
		if len(m.queued) > 0 && msg.stopReason != "cancelled" {
			next := m.queued[0]
			m.queued = m.queued[1:]
			m.messages = append(m.messages, m.dim("sending queued message - next turn"))
			m.messages = append(m.messages, m.userSay(next))
			m.working = true
			m.motion = m.motion.With(SignalPulse, SignalClock)
			m.turnStart = m.nowFunc()
			m.turnStopReason = ""
			m.input.Placeholder = workingHint
			m.render()
			return m, tea.Batch(m.sendPromptCmd(next), m.tickCmd())
		} else if len(m.queued) > 0 {
			m.messages = append(m.messages, m.dim(fmt.Sprintf(
				"queued message held after stop (%d) - press enter on an empty box to send it", len(m.queued))))
		}
		m.render()
		return m, nil
	case newSessionMsg:
		m.sessionID = msg.sessionID
		if m.surfaces != nil {
			m.surfaces.SetFacts(m.surfaceFacts())
		}
		// Record the mint immediately: a chat the index does not know cannot
		// be listed later, and a fresh chat is the first one most runs ever
		// record. The blank title reads "New chat" until it is renamed.
		now := time.Now()
		entry := chats.Entry{ID: msg.sessionID, Source: chats.SourceMinted, Created: now, Updated: now}
		if len(m.chats.Visible()) == 0 {
			entry.Main = true
		}
		if err := m.chats.Record(entry); err != nil {
			m.messages = append(m.messages, m.styles.warn.Render(m.glyphsFor().Text(GlyphAttention)+" the new chat could not be added to the chat list: "+err.Error()))
		} else {
			m.persistChats()
		}
		m.messages = append(m.messages, m.dim("New session "+shortID(msg.sessionID)+m.ell()+" - a fresh Muse side chat."))
		// Not recorded yet, deliberately: session/new mints an id a live Muse
		// does not know until the first send, so storing it now would make the
		// next launch ask to resume a chat that never existed (swarm-c8b4).
		m.sessionRecorded = false
		m.render()
		return m, nil
	case openWizardMsg:
		m.openWizard(msg.step)
		return m, nil
	case extResultMsg:
		label := m.styles.tool.Render(msg.title)
		switch {
		case msg.failed:
			label = m.styles.failure.Render(m.glyphsFor().Text(GlyphFailed) + " " + msg.title)
		case msg.warn:
			label = m.styles.warn.Render(m.glyphsFor().Text(GlyphAttention) + " " + msg.title)
		}
		m.messages = append(m.messages, label+"  "+msg.body)
		m.render()
		return m, nil
	case writeConfirmMsg:
		plan := msg.plan
		m.pendingWrite = &plan
		m.input.Placeholder = "type yes to overwrite - anything else cancels"
		m.messages = append(m.messages, m.styles.warn.Render(m.glyphsFor().Text(GlyphAttention)+" file.write needs confirmation")+"  "+overwriteQuestion(plan))
		m.render()
		return m, nil
	case capabilitiesMsg:
		// The core answered (or did not) what the Link can read. The panels say so
		// from here on; nothing in the conversation changes.
		if m.surfaces != nil {
			m.surfaces.Apply(msg)
			m.render()
		}
		return m, nil
	case surfaceReadMsg:
		// A read this build issued because the core advertised it came back
		// (or did not). The panel states which; it draws no rows from a reply it
		// has no renderer for.
		if m.surfaces != nil {
			m.surfaces.Apply(msg)
			m.render()
		}
		return m, nil
	case devicesMsg:
		// The Devices panel asked for a live read; the panel keeps the last good
		// values if this one failed and states why.
		if m.surfaces != nil {
			m.surfaces.Apply(msg)
		}
		if m.wizard != nil {
			// A read landing must redraw the open step: the block is a snapshot in
			// the transcript, and without this the screen keeps saying "connecting"
			// after the facts that decide it have arrived (swarm-c8b4). The close
			// check comes first, so a machine that just answered registered does not
			// get one more frame of a wizard it no longer needs.
			m.maybeCloseRegisteredWizard()
			if m.wizard != nil {
				m.refreshWizard()
			}
			m.render()
			return m, nil
		}
		// The startup rule waits for the first read, so it opens (or does not) on
		// facts rather than on the launch's guess about registration.
		m.maybeAutoOpenWizard()
		return m, nil
	case statusMsg:
		m.messages = append(m.messages, m.dim(msg.text))
		m.render()
		return m, nil
	case supervisionMsg:
		return m.applySupervision(msg.ev)
	case supervisionEndedMsg:
		// Nothing is watching this core any more, so nothing is going to
		// restart it. Saying so is the difference between an app that is
		// waiting and an app that is stuck.
		m.events = nil
		if m.down && !m.gaveUp {
			m.gaveUp = true
			m.restart = nil
			m.err = "muse-core stopped and nothing is restarting it"
			m.messages = append(m.messages, m.dim(
				"supervision ended - no further attempt to start muse-core will be made"))
			m.motion = m.motion.Settled()
			m.render()
		}
		return m, nil
	case errMsg:
		// A supervised launch reports an exit through the supervision sentence,
		// which carries the exit status and the core's last words. Painting the
		// in-flight call's error as well would describe one exit twice.
		if m.events != nil && coreExitError(msg.err) {
			m.working = false
			return m, nil
		}
		m.err = msg.err.Error()
		// The transcript keeps it: a status line is one row and clips, while a
		// wrapped cause sentence in the scrollback is what makes a failure
		// diagnosable. The label keeps it from reading as something Muse said.
		// A failed turn is a bubble, not a styled string: the gutter says failed
		// and the body carries the sentence (design-system 8.1). Both sides are
		// kept here - swarm-erj.69's rule that the model's own tokens decide the
		// paint, and swarm-erj.52's failed-bubble form - because the bubble
		// resolves its roles through m.tokens(), which is the same tier-resolved
		// palette m.styles is built from.
		m.messages = append(m.messages, m.failedSay(m.err))
		m.working = false
		m.motion = m.motion.Settled()
		m.render()
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	cmds = append(cmds, cmd)
	m.viewport, cmd = m.viewport.Update(msg)
	cmds = append(cmds, cmd)
	return m, tea.Batch(cmds...)
}

// View renders the whole screen: the replica shell's frame around the
// conversation.
func (m Model) View() string {
	if m.quitting {
		return "Goodbye.\n"
	}
	return m.foldForTier(m.shellView())
}

// foldForTier is the shell's last step on the way to the terminal: at mono every
// symbol the frame draws outside the glyph table - separators in prose, an em
// dash, a box that a style rather than a line drew - becomes its ASCII form.
//
// It is a fold at the draw site, not a second copy of the copy: the strings keep
// their typography, and the colour tiers are untouched. The glyph table still
// owns everything that carries state; this owns the punctuation between it.
func (m Model) foldForTier(view string) string {
	if m.motion.Tier() != TierMono {
		return view
	}
	return monoText(view)
}

func (m *Model) render() {
	// A repaint must not yank a reader who scrolled up back to the bottom; when
	// they are at the bottom, stay pinned there across the reflow.
	atBottom := m.viewport.AtBottom()
	m.viewport.SetContent(m.transcript(m.viewport.Width))
	if atBottom {
		m.viewport.GotoBottom()
	}
}

func (m Model) sendPromptCmd(text string) tea.Cmd {
	return func() tea.Msg {
		stop, err := m.client.Prompt(m.sessionID, text)
		if err != nil {
			return errMsg{err}
		}
		return promptDoneMsg{stopReason: stop}
	}
}

func (m Model) newSessionCmd() tea.Msg {
	sid, err := m.client.NewSession("")
	if err != nil {
		return errMsg{err}
	}
	return newSessionMsg{sessionID: sid}
}

// runSlash dispatches a "/" command typed in the input box.
func (m Model) runSlash(text string) tea.Cmd {
	fields := strings.Fields(text)
	cmd := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	args := fields[1:]
	switch cmd {
	case "help":
		return func() tea.Msg {
			return extResultMsg{title: "commands", body: `
/new              new session (fresh Muse side chat)
/health           device.health — uptime, load, memory, disk
/status           Link transport / pairing / registration
/info             device.info — musegadget identity and pairing state
/doctor           device.doctor — setup checks and troubleshooting
/raw <name>       a reply as the core sent it — developer view, not a surface
/link             open the linking wizard — check the machine, pair a gadget
                  mock mode rehearses the whole flow and proves the app, not the gadget
/history          newest events for this chat (≤ 50)
/logs             the core's own stderr tail — diagnostics, not Muse
/run <cmd>        system.run — run a shell command here
/read <p> [off] [lim] file.read — page a file in ≤64 KiB chunks, decoded
/write <p> <txt>  file.write — asks before replacing an existing file, then shows sha256
/voice <p.wav> [m] voice note: post a WAV (≤ 2 MiB) with an optional message
/quit             exit`}
		}
	case "quit":
		m.quitting = true
		return tea.Quit
	case "new":
		return m.newSessionCmd
	case "health":
		// swarm-erj.54's decoder: one reply layer for every device command, so
		// /health and the Devices panel read the same payload through the same
		// decoder instead of each formatting it (swarm-erj.33 resolves here).
		return m.extRender(deviceHealthMethod, nil, "health", healthReply)
	case "status":
		return m.extRender(linkStatusMethod, nil, "link status", statusReply)
	case "info":
		return m.extRender(deviceInfoMethod, nil, "info", infoReply)
	case "doctor":
		return m.extRender(deviceDoctorMethod, nil, "doctor", doctorReply)
	case "raw":
		return m.rawCmd(args)
	case "link":
		return m.linkCmd()
	case "logs":
		return func() tea.Msg {
			return extResultMsg{
				title: "core stderr · diagnostics, not Muse",
				body:  m.stderrReport(),
			}
		}
	case "history":
		return m.extRender("_ai.apothic/muse/link/history",
			map[string]any{"session_id": m.sessionID}, "history", historyReply)
	case "voice":
		return m.runVoiceCmd(args)
	case "run":
		if len(args) == 0 {
			return func() tea.Msg { return errMsg{fmt.Errorf("usage: /run <shell command>")} }
		}
		return m.extRender("_ai.apothic/muse/device/system_run",
			map[string]any{"command": strings.Join(args, " ")}, "system.run", runRender)
	case "read":
		return m.runReadCmd(args)
	case "write":
		plan, err := planWrite(args)
		if err != nil {
			return func() tea.Msg { return errMsg{err} }
		}
		// An existing target costs one confirmation; a new one needs none.
		if plan.exists {
			return func() tea.Msg { return writeConfirmMsg{plan: plan} }
		}
		return writeCmd(m.sender(), plan)
	default:
		return func() tea.Msg { return errMsg{fmt.Errorf("unknown command: /%s (try /help)", cmd)} }
	}
}

// sendFunc sends one Muse extension request. It is a seam so command
// builders can be exercised without a live ACP client.
type sendFunc func(method string, params map[string]any) (map[string]any, error)

const (
	voiceMethod = "_ai.apothic/muse/link/voice"
	// maxVoiceBytes is muse-core's cap: 2 MiB of WAV audio per note.
	maxVoiceBytes = 2 * 1024 * 1024
)

const (
	// inputHint is the input placeholder while no confirmation is pending.
	// No ellipsis: it is prose, not truncation, and mono may not draw U+2026.
	inputHint = "Message Muse  ( /help for commands )"

	// searchHint is the composer's placeholder while the search column has the
	// keyboard. Both endings close the column, so the hint names both and
	// promises neither a filter nor a result that outlives it (swarm-dv5g).
	searchHint = "search chats  ( enter or esc closes )"

	fileWriteMethod = "_ai.apothic/muse/device/file_write"
	// maxWriteChunk is muse-core's MAX_CHUNK_BYTES: the most one file.write
	// call may carry. A /write payload is never split across chunks.
	maxWriteChunk = 65536

	// The musegadget CLI passthroughs run locally; they need no gadget, no
	// pairing and no Link transport, so /info and /doctor work in mock mode.
	deviceInfoMethod   = "_ai.apothic/muse/device/info"
	deviceDoctorMethod = "_ai.apothic/muse/device/doctor"
)

// runVoiceCmd is the /voice entry point.
func (m Model) runVoiceCmd(args []string) tea.Cmd {
	return voiceCmd(m.sender(), m.sessionID, args)
}

// voiceCmd posts the WAV named by args[0] to Muse as a voice note, with any
// remaining words as the accompanying message. It refuses a missing, unreadable
// or oversize file before any request is made, so an over-cap note never leaves
// the client.
func voiceCmd(send sendFunc, sessionID string, args []string) tea.Cmd {
	return func() tea.Msg {
		if len(args) == 0 {
			return errMsg{fmt.Errorf("usage: /voice <path.wav> [message]")}
		}
		path := args[0]
		message := strings.Join(args[1:], " ")

		info, err := os.Stat(path)
		if err != nil {
			return errMsg{fmt.Errorf("voice: cannot read %s: %v", path, err)}
		}
		if info.IsDir() {
			return errMsg{fmt.Errorf("voice: %s is a directory, not a WAV file", path)}
		}
		if info.Size() > maxVoiceBytes {
			return errMsg{fmt.Errorf("voice: %s is %s, over the %s cap — nothing was sent",
				path, humanBytes(int(info.Size())), humanBytes(maxVoiceBytes))}
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return errMsg{fmt.Errorf("voice: cannot read %s: %v", path, err)}
		}
		if len(raw) > maxVoiceBytes {
			return errMsg{fmt.Errorf("voice: %s grew to %s while reading, over the %s cap — nothing was sent",
				path, humanBytes(len(raw)), humanBytes(maxVoiceBytes))}
		}

		out, err := send(voiceMethod, map[string]any{
			"wav_b64":    base64.StdEncoding.EncodeToString(raw),
			"session_id": sessionID,
			"message":    message,
		})
		if err != nil {
			return errMsg{err}
		}
		return extResultMsg{title: "voice", body: voiceBody(out, len(raw))}
	}
}

// voiceBody renders a link/voice reply as readable text — what was posted, over
// which transport, and Muse's own reply — rather than raw JSON.
func voiceBody(out map[string]any, size int) string {
	reply, _ := out["reply"].(string)
	if reply == "" {
		pretty, _ := json.MarshalIndent(out, "", "  ")
		return string(pretty)
	}
	line := "posted " + humanBytes(size) + " WAV"
	if transport, _ := out["transport"].(string); transport != "" {
		line += " (" + transport + ")"
	}
	return line + " → " + reply
}

const fileReadMethod = "_ai.apothic/muse/device/file_read"

// runReadCmd is the /read entry point.
func (m Model) runReadCmd(args []string) tea.Cmd {
	params, err := readParams(args)
	if err != nil {
		return func() tea.Msg { return errMsg{err} }
	}
	return m.extRender(fileReadMethod, params, "file.read", readRender)
}

// readParams builds device/file.read params from "/read <path> [offset] [limit]".
// muse-core caps each chunk at 64 KiB and answers offset/next_offset/eof so the
// next chunk can be requested by offset.
func readParams(args []string) (map[string]any, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("usage: /read <path> [offset] [limit]")
	}
	params := map[string]any{"path": args[0]}
	if len(args) > 1 {
		offset, err := strconv.Atoi(args[1])
		if err != nil || offset < 0 {
			return nil, fmt.Errorf("read: offset must be a non-negative byte count, got %q", args[1])
		}
		params["offset"] = offset
	}
	if len(args) > 2 {
		limit, err := strconv.Atoi(args[2])
		if err != nil || limit <= 0 {
			return nil, fmt.Errorf("read: limit must be a positive byte count, got %q", args[2])
		}
		params["limit"] = limit
	}
	return params, nil
}

// readRender renders a device/file.read reply as a one-line metadata header and
// the decoded chunk — text when the bytes are UTF-8, otherwise a binary notice
// with the paging hint.
func readRender(out map[string]any) (string, error) {
	header := make([]string, 0, 7)
	if path := deviceString(out, "path"); path != "" {
		header = append(header, path)
	}
	if size, ok := deviceNumber(out, "size"); ok {
		header = append(header, "size "+humanBytes(size))
	}
	if offset, ok := deviceNumber(out, "offset"); ok {
		header = append(header, fmt.Sprintf("offset %d", offset))
	}
	if next, ok := deviceNumber(out, "next_offset"); ok {
		header = append(header, fmt.Sprintf("next %d", next))
	}
	eof, hasEOF := deviceBool(out, "eof")
	if hasEOF {
		header = append(header, fmt.Sprintf("eof %t", eof))
	}
	if more, ok := deviceBool(out, "has_more"); ok {
		header = append(header, fmt.Sprintf("has_more %t", more))
	} else if hasEOF {
		// has_more is the compatibility spelling of !eof and lives only in the
		// flat layer; derive it so a payload-only reply reads the same.
		header = append(header, fmt.Sprintf("has_more %t", !eof))
	}
	if sha := deviceString(out, "sha256"); sha != "" {
		header = append(header, "sha256 "+sha)
	}

	raw, present := DeviceField(out, "data_b64")
	encoded, isString := raw.(string)
	if !present || !isString {
		return "", fmt.Errorf("read: reply carried no data_b64")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("read: data_b64 is not valid base64: %w", err)
	}
	body := string(data)
	if !isText(data) {
		body = fmt.Sprintf("[binary payload: %s — pass an offset and limit to page through it]", humanBytes(len(data)))
	}
	return strings.Join(header, " · ") + "\n" + body, nil
}

// writePlan is a validated /write request: what to write, where, and whether
// the target already exists (which is what makes confirmation necessary).
type writePlan struct {
	path   string
	text   string
	exists bool
	size   int // bytes the existing target would lose; 0 when it is new
}

// planWrite validates a /write request before any request leaves the client.
// It joins the text, refuses a payload that would need more than one 64 KiB
// chunk (muse-tui never splits user text), and records whether the target
// exists so an overwrite can be confirmed rather than assumed.
func planWrite(args []string) (writePlan, error) {
	if len(args) < 2 {
		return writePlan{}, fmt.Errorf("usage: /write <path> <text>")
	}
	path := args[0]
	text := strings.Join(args[1:], " ")
	if len(text) > maxWriteChunk {
		return writePlan{}, fmt.Errorf(
			"write: %s payload is over the %s single-chunk limit — nothing was written. "+
				"/write never splits text; write this file in pieces with another tool",
			humanBytes(len(text)), humanBytes(maxWriteChunk))
	}
	info, err := os.Stat(path)
	switch {
	case err == nil && info.IsDir():
		return writePlan{}, fmt.Errorf("write: %s is a directory, not a file — nothing was written", path)
	case err == nil:
		return writePlan{path: path, text: text, exists: true, size: int(info.Size())}, nil
	case errors.Is(err, fs.ErrNotExist):
		return writePlan{path: path, text: text}, nil
	default:
		return writePlan{}, fmt.Errorf("write: cannot check %s: %v — nothing was written", path, err)
	}
}

// overwriteQuestion is the single confirmation /write shows for an existing
// target: the file, the bytes that would be replaced, and the payload size.
func overwriteQuestion(plan writePlan) string {
	return fmt.Sprintf("%s exists (%s)\nwriting %s would replace it\ntype yes to overwrite · anything else cancels; the file is untouched until then",
		plan.path, humanBytes(plan.size), humanBytes(len(plan.text)))
}

// writeAccepted reports whether an answer confirms an overwrite. Only an
// explicit yes does: a typo, an empty line, or the next prompt cancels.
func writeAccepted(answer string) bool {
	return strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(answer), "/"), "yes")
}

// confirmWriteCmd resolves a pending overwrite. A declined answer makes no
// request at all; an accepted one performs exactly one write.
func confirmWriteCmd(send sendFunc, plan writePlan, answer string) tea.Cmd {
	if !writeAccepted(answer) {
		return writeCancelledCmd(plan)
	}
	return writeCmd(send, plan)
}

// writeCancelledCmd reports a declined overwrite without touching the file.
func writeCancelledCmd(plan writePlan) tea.Cmd {
	return func() tea.Msg { return writeCancelledMsg(plan) }
}

func writeCancelledMsg(plan writePlan) tea.Msg {
	return extResultMsg{
		title: "file.write cancelled",
		body: fmt.Sprintf("%s was not modified — %s left as it was; nothing was sent",
			plan.path, humanBytes(plan.size)),
		warn: true,
	}
}

// writeCmd performs exactly one file.write for a plan. The payload sha256 rides
// with the request so muse-core can refuse to publish a corrupted file, and
// overwrite is always stated instead of relying on muse-core's overwrite=true
// default: a new target is sent with overwrite=false, so a file that appeared
// since the plan was made is refused rather than clobbered.
func writeCmd(send sendFunc, plan writePlan) tea.Cmd {
	payload := []byte(plan.text)
	sum := sha256.Sum256(payload)
	params := map[string]any{
		"path":      plan.path,
		"offset":    0,
		"data_b64":  base64.StdEncoding.EncodeToString(payload),
		"final":     true,
		"sha256":    hex.EncodeToString(sum[:]),
		"overwrite": plan.exists,
	}
	return extCmd(send, fileWriteMethod, params, "file.write", func(out map[string]any) (string, error) {
		return writeBody(out, plan)
	})
}

// writeBody renders a file.write reply: that the write happened, the byte count
// muse-core published, and the sha256 it verified. A digest that does not match
// the payload is an error, never a success line.
func writeBody(out map[string]any, plan writePlan) (string, error) {
	path := deviceString(out, "path")
	if path == "" {
		path = plan.path
	}
	size, ok := deviceNumber(out, "size")
	if !ok {
		size = len(plan.text)
	}
	sha := deviceString(out, "sha256")
	line := fmt.Sprintf("wrote %s to %s", humanBytes(size), path)
	if sha == "" {
		return line + " — the reply carried no sha256, so the contents could not be verified", nil
	}
	sum := sha256.Sum256([]byte(plan.text))
	if want := hex.EncodeToString(sum[:]); !strings.EqualFold(sha, want) {
		return "", fmt.Errorf("file.write: %s reports sha256 %s but %s was sent — the file on disk is not what was asked for",
			path, sha, want)
	}
	// The digest gets its own line: 64 hex characters on the end of a long
	// path would be clipped by the viewport width.
	return line + "\nsha256 " + sha, nil
}

// runRender renders a system.run reply: the exit status, then stdout, with
// stderr marked and the payload's timeout/truncation flags stated. Like the
// other device.* renderers it never prints raw JSON.
func runRender(out map[string]any) (string, error) {
	head := "exit status "
	if code, ok := deviceNumber(out, "exit_code"); ok {
		head += strconv.Itoa(code)
	} else {
		head += "unknown"
	}

	lines := []string{head}
	lines = append(lines, cliLines(deviceString(out, "stdout"), "  ")...)
	lines = append(lines, cliLines(deviceString(out, "stderr"), "  ! ")...)
	if timedOut, ok := deviceBool(out, "timed_out"); ok && timedOut {
		lines = append(lines, "  ! timed out")
	}
	if truncated, ok := deviceBool(out, "truncated"); ok && truncated {
		lines = append(lines, "  ! output truncated")
	}
	if len(lines) == 1 {
		lines = append(lines, "  (no output)")
	}
	return strings.Join(lines, "\n"), nil
}

// DeviceField resolves one field from a device.* reply. muse-core answers every
// device.* call in one normalised envelope — {"ok", "method", "payload",
// "error"} — and the payload is where a command's own fields live. The flat
// top-level copies are the compatibility layer muse-core still emits for older
// clients (bead swarm-q9v removes them): they are read only when the reply
// carries no payload at all, so a payload that deliberately omits a field is
// never silently filled from the deprecated layer.
func DeviceField(out map[string]any, key string) (any, bool) {
	if payload, ok := out["payload"].(map[string]any); ok {
		v, present := payload[key]
		return v, present
	}
	v, present := out[key]
	return v, present
}

// deviceString reads a field as a string: "" when it is absent or not a string.
func deviceString(out map[string]any, key string) string {
	v, _ := DeviceField(out, key)
	s, _ := v.(string)
	return s
}

// deviceNumber reads a field as an int, for JSON numbers and Go ints.
func deviceNumber(out map[string]any, key string) (int, bool) {
	v, ok := DeviceField(out, key)
	if !ok {
		return 0, false
	}
	return number(v)
}

// deviceBool reads a field as a bool.
func deviceBool(out map[string]any, key string) (bool, bool) {
	v, ok := DeviceField(out, key)
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

// isText reports whether a chunk is safe to print as UTF-8 text.
func isText(b []byte) bool {
	return utf8.Valid(b) && !bytes.ContainsRune(b, 0)
}

// number reads a JSON number — float64 from encoding/json — as an int.
func number(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	}
	return 0, false
}

// humanBytes formats a byte count for a one-line transcript entry.
func humanBytes(n int) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	kib := float64(n) / unit
	if kib < unit {
		return fmt.Sprintf("%.1f KiB", kib)
	}
	return fmt.Sprintf("%.1f MiB", kib/unit)
}

// renderFunc turns an extension reply into transcript text.
type renderFunc func(map[string]any) (string, error)

// ext calls a Muse extension this build has no decoder for. It is the honest
// default the bead asks for: a counted sentence naming /raw, never a payload
// dumped into the transcript.
func (m Model) ext(method string, params map[string]any, title string) tea.Cmd {
	return m.extRender(method, params, title, unknownReply(method))
}

// rawCmd implements /raw <name>: the developer escape hatch, and the only place
// a reply is printed as it arrived. The title says "raw" so a reader can never
// mistake a developer view for a surface.
func (m Model) rawCmd(args []string) tea.Cmd {
	if len(args) == 0 {
		return func() tea.Msg {
			return errMsg{fmt.Errorf("usage: /raw <name> - raw reads health, status, info or doctor, " +
				"or any _ai.apothic/muse/ method that needs no arguments")}
		}
	}
	method, ok := rawMethod(args[0])
	if !ok {
		return func() tea.Msg {
			return errMsg{fmt.Errorf("raw: %q is not a method this shell can call without arguments", args[0])}
		}
	}
	return m.extRender(method, nil, "raw - developer view - "+method, jsonBody)
}

// sender is the extension seam for this model: the ACP client in the app, a
// fake in tests, and nil only if the model was built by hand without either.
func (m Model) sender() sendFunc {
	if m.send != nil {
		return m.send
	}
	if m.client != nil {
		return m.client.Extension
	}
	return nil
}

// extRender calls a Muse extension and renders its reply with render.
func (m Model) extRender(method string, params map[string]any, title string, render renderFunc) tea.Cmd {
	return extCmd(m.sender(), method, params, title, render)
}

// extCmd sends one extension request and renders its result. The send seam keeps
// command builders testable without a live ACP client.
func extCmd(send sendFunc, method string, params map[string]any, title string, render renderFunc) tea.Cmd {
	return func() tea.Msg {
		if send == nil {
			return errMsg{fmt.Errorf("%s: no ACP client", title)}
		}
		out, err := send(method, params)
		if err != nil {
			return errMsg{err}
		}
		if failed, reason := failureOf(out); failed {
			// Not the bare reason: a failure says what failed, why, what to do and
			// what was not changed (design-system 8.8), and failureBody builds it
			// through Notice.Validate so a half-anatomy cannot be drawn.
			return extResultMsg{title: title, body: failureBody(method, title, reason), failed: true}
		}
		body, err := render(out)
		if err != nil {
			return errMsg{err}
		}
		return extResultMsg{title: title, body: body}
	}
}

// failureOf reports whether an extension reply says ok:false, and returns a
// one-line reason for it. Anything else — including a missing ok — is not
// treated as a failure, so replies that never carry ok keep rendering normally.
func failureOf(out map[string]any) (bool, string) {
	ok, present := out["ok"]
	if !present || ok != false {
		return false, ""
	}
	if reason, ok := out["error"].(string); ok && reason != "" {
		return true, reason
	}
	compact, err := json.Marshal(out)
	if err != nil {
		return true, "reply carried ok:false"
	}
	return true, string(compact)
}

// cliRender renders a musegadget CLI passthrough reply (device.info or
// device.doctor): the exit status first, then the check lines, with stderr
// marked. Raw JSON never reaches the transcript.
func cliRender(label string) renderFunc {
	return func(out map[string]any) (string, error) {
		head := label + " · exit status "
		if code, ok := deviceNumber(out, "exit_code"); ok {
			head += strconv.Itoa(code)
		} else {
			head += "unknown"
		}

		lines := []string{head}
		lines = append(lines, cliLines(deviceString(out, "stdout"), "  ")...)
		lines = append(lines, cliLines(deviceString(out, "stderr"), "  ! ")...)
		if len(lines) == 1 {
			lines = append(lines, "  (no output)")
		}
		return strings.Join(lines, "\n"), nil
	}
}

// cliLines splits captured CLI output into numbered-free transcript lines,
// dropping blank ones and prefixing each with marker.
func cliLines(v any, marker string) []string {
	text, ok := v.(string)
	if !ok {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, marker+line)
	}
	return lines
}

// jsonBody is the default renderer: the reply as pretty-printed JSON.
func jsonBody(out map[string]any) (string, error) {
	pretty, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "", err
	}
	return string(pretty), nil
}

// keyAction is what a key press means for the session.
type keyAction int

const (
	actionNone keyAction = iota
	actionQuit
	actionCancel
)

// escAction decides what Esc does. While a prompt is in flight it interrupts
// that prompt (session/cancel) rather than quitting the app; idle it is a no-op,
// so a stray Esc cannot end the chat. Ctrl+C is still quit.
func escAction(working bool) keyAction {
	if working {
		return actionCancel
	}
	return actionNone
}

// cancelCmd asks muse-core to stop the prompt that is currently in flight.
func (m Model) cancelCmd() tea.Cmd {
	return func() tea.Msg {
		cancel := m.cancelTurn
		if cancel == nil && m.client != nil {
			cancel = func() error { return m.client.Cancel(m.sessionID) }
		}
		if cancel == nil {
			return statusMsg{text: "stop: no agent connection to cancel"}
		}
		if err := cancel(); err != nil {
			return errMsg{err}
		}
		return statusMsg{text: "interrupting — session/cancel sent for this chat"}
	}
}

// noteDropped surfaces any update chunks the client had to abandon, so a partial
// transcript never looks like a complete reply.
func (m *Model) noteDropped() {
	if m.client == nil {
		return
	}
	if n := m.client.Dropped(); n > m.droppedSeen {
		m.messages = append(m.messages, m.styles.err.Render(fmt.Sprintf(
			"%s %d update chunk(s) were dropped - this transcript is incomplete", m.glyphsFor().Text(GlyphAttention), n-m.droppedSeen)))
		m.droppedSeen = n
	}
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func boolStr(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
