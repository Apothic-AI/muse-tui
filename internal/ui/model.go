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

	// loadSession is the resume seam: opening a recorded chat goes through it, so
	// the pointer and /open share one path and a test can open a chat without a
	// core process (swarm-7x2p). Nil means no core is connected.
	loadSession func(string) ([]acp.Update, error)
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

	// start is the launch's opening facts, kept so the restored block can be
	// rebuilt in place when a deferred load finishes; startLen is how many
	// opening lines may be replaced without touching later output.
	start       Start
	startLen    int
	resumePlan  *ResumePlan
	resuming    bool
	resumeStart time.Time
	// pendingWrite holds a /write that is waiting for the user to confirm
	// replacing an existing file. While it is set, the next Enter answers it.
	pendingWrite *writePlan

	messages []string // rendered chat lines
	// notice is the one line drawn OUTSIDE the transcript: a status the reader
	// needs, which is not conversation. Only the most recent is kept - the row is
	// one line, and a queue of stale statuses would be a scrollback of news.
	notice  string
	pending string // assistant text still streaming in
	working bool

	// droppedSeen is how many abandoned update chunks have already been
	// reported in the transcript, so each loss is shown once.
	droppedSeen uint64

	viewport viewport.Model
	input    textinput.Model
	// motion is the app's one animation schedule. Nothing else may own a
	// timer; components ask it for a signal and render the frame it returns.
	motion Motion
	// motionArmed and relayArmed say a tick of that kind is already in flight.
	// Update arms ticks (armTicks); no handler schedules one.
	motionArmed bool
	relayArmed  bool
	width       int
	height      int
	err         string
	quitting    bool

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
	// chatsOffset is how many side chats the column has scrolled past. The main
	// chat stays pinned; this offsets the side list only (swarm-7x2p).
	chatsOffset int
	// favorites are the pinned spaces/chats (swarm-pkutq), persisted to
	// <stateDir>/favorites.json; spacesExpanded/chatsExpanded are the
	// column section folds (alt+e / alt+a).
	favorites      favoritesState
	spacesExpanded bool
	chatsExpanded  bool
	// scrollDetached is true once the reader has scrolled the conversation away
	// from the bottom. While it is false the frame keeps the newest output in
	// view, which is the behaviour every keyboard flow had; a wheel or pgup sets
	// it, and returning to the bottom clears it (swarm-7x2p).
	scrollDetached bool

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

	// call is the live voice-call mirror (swarm-rcmc.2). A pointer for the
	// same reason surfaces is one: Model is copied by value on every update,
	// and the call the core is running must survive those copies. nil means
	// no /call has been issued yet; the first command allocates it.
	call *voiceCallState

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

	// piRoomsCancel stops the pi-rooms stream the session owns (swarm-lf4g).
	// Held so a session can END the stream rather than outlive it.
	piRoomsCancel func()

	// piRoomsSend delivers a stream message through the RUNNING program
	// (swarm-lf4g.1). The pump runs on a goroutine over the model captured at
	// session start, and Update has a value receiver, so mutating that copy
	// queues into a model nobody renders. main.go binds this to
	// tea.Program.Send after NewProgram; nil is the test-only direct path.
	//
	// No error is returned, because there is no error to return: bubbletea
	// v1.3.10's Program.Send is a no-op once the program has exited
	// (tea.go:774), so a send after the session ended is dropped silently
	// rather than reported. The seam must not pretend otherwise.
	piRoomsSend func(tea.Msg)

	// piRoomsStart, when set, opens the session's pi-rooms stream once a session is
	// live. Nil means NO stream: the session does not invent one, and the absence is
	// not reported as a failure.
	piRoomsStart func() (streamSource, func(), error)

	// piRoomsWhy records which route answered, or what was missing. It is kept even
	// on success, because "no stream" and "a stream nobody looked for" would otherwise
	// read the same from outside.
	piRoomsWhy string
	permission *permissionCard
	question   *questionCard
	commands   []acp.Command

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

// piRoomsStartMsg asks Update to open the session stream for a session that
// was already live when the model was built (swarm-lf4g.2). A first launch
// mints inside session.Prepare, before New, so no newSessionMsg ever arrives
// for it; Init schedules this instead, and the start happens inside the
// event loop, after main.go has bound the delivery seam to the program.
type piRoomsStartMsg struct{}

type resumeDoneMsg struct {
	outcome ResumeOutcome
	err     error
}

// chatLoadedMsg is a recorded chat opened by id: the history the agent replayed
// for it, or why it could not be opened.
type chatLoadedMsg struct {
	id      string
	history []acp.Update
	err     error
}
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

// HistoryState is what the core reported about the history it replayed.
// It is separate from History because "the core did not answer" is a different
// fact from "the chat is empty", and only one of them may be rendered as empty.
type HistoryState struct {
	Known         bool
	Source        string
	Note          string
	Pages         int
	Messages      int
	Truncated     bool
	Authoritative bool
}

// ResumePlan is a deferred session/load: the launch draws its first frame,
// then asks this to read the stored chat's history. The read is a direct Link
// round trip (measured 1.9 s on vici), so it is an animated wait rather than a
// blank startup (swarm-okq9).
type ResumePlan struct {
	SessionID string
	Resume    func() (ResumeOutcome, error)
}

// ResumeOutcome is what the deferred load found: the chat it opened (the
// stored one, or a fresh mint after a refused resume), the replay and its
// provenance, and any honest note about a fallback.
type ResumeOutcome struct {
	SessionID string
	Resumed   bool
	History   []acp.Update
	State     HistoryState
	Notes     []string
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

	// HistoryState is the provenance of History: the core's own report of
	// where the replay came from, why a fallback happened, and how many
	// pages/messages it read. The zero value means the core did not report,
	// which is NOT the same as an empty chat and is never rendered as one
	// (swarm-okq9).
	HistoryState HistoryState

	// PendingResume defers the stored chat's session/load until the first
	// frame is drawn. Nil means the launch already opened its session.
	PendingResume *ResumePlan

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
		call:  newVoiceCallState(),
		panel: "chats", chatStates: map[string]chatState{},
		expanded: map[string]bool{}, artifactSeen: map[string]bool{},
		permissionTimeout: defaultPermissionTimeout, now: time.Now,
	}
	m.styles = stylesForTokens(m.tokens())

	// The session owns its pi-rooms stream (open decision 3, recorded in
	// docs/design/pi-rooms-bridge.md), so it is the session that opens it. A failed
	// lookup is recorded HERE, at construction, rather than left to surface later by
	// someone trying to start one.
	if factory, why := piRoomsStreamFactory(); factory != nil {
		m.piRoomsStart = factory
		m.piRoomsWhy = why
	} else {
		m.piRoomsWhy = why
	}
	if client != nil {
		m.answerRequest = client.RespondPermission
		m.cancelTurn = func() error { return client.Cancel(start.SessionID) }
		m.loadSession = func(id string) ([]acp.Update, error) { return client.LoadSession(id, "") }
	}
	m.messages = startLines(start, m.tokens(), m.glyphsFor(), m.contentWidthOr(0))
	m.start = start
	m.startLen = len(m.messages)
	if plan := start.PendingResume; plan != nil {
		m.resumePlan = plan
		m.resuming = true
		m.resumeStart = time.Now()
	}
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
func startLines(start Start, t Tokens, g Glyphs, width int) []string {
	ell := g.Text(GlyphEllipsis)
	// The dash between the session and the sentence is typography, not a marker:
	// the words are identical either way, and mono may not draw an em dash.
	dash := "—"
	if g.ASCII() {
		dash = "-"
	}
	var lines []string
	if start.PendingResume != nil {
		lines = append(lines, t.Render(RoleInkDim,
			"Connected to muse-core over ACP. Session "+shortID(start.SessionID)+ell+" "+dash+" reading this chat's earlier messages."))
		lines = append(lines, t.Render(RoleInkDim,
			"  muse-core is reading up to 200 stored messages; the transcript appears when the read finishes."))
		for _, note := range start.Notes {
			lines = append(lines, t.EmphasisStyle(RoleWarn).Render(g.Text(GlyphAttention)+" "+note))
		}
	} else if start.Resumed {
		lines = append(lines, t.Render(RoleInkDim,
			"Connected to muse-core over ACP. Session "+shortID(start.SessionID)+ell+" "+dash+" resumed from an earlier run."))
		lines = append(lines, restoredMarker(start.SessionID, len(start.History), start.HistoryState, t, g))
		lines = append(lines, restoredLines(start.History, t, g, width)...)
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
	// Resuming is assumed behaviour, not news (swarm-wwad): the transcript is
	// conversation only, so a successful record says nothing here. The failure
	// branch above still speaks, because a record that did not happen is.
	m.render()
}

// restoredMarker is the single block that says this is history from an earlier
// run, which chat it belongs to, and where the replay actually came from. The
// source is the core's measured report, never this build's memory: a live Muse
// side chat IS readable now (the daemon /chat/history route, keyed by the ACP
// session id), a buffer fallback says so, and an unreported source says that
// instead of claiming the chat was empty.
func restoredMarker(sessionID string, restored int, state HistoryState, t Tokens, g Glyphs) string {
	sep, ell := g.Text(GlyphSep), g.Text(GlyphEllipsis)
	if restored == 0 {
		return t.Render(RoleInkDim, g.Text(GlyphRestored)+" resumed session "+shortID(sessionID)+ell+sep+" no earlier events were replayed") + "\n" +
			t.Render(RoleInkDim, "  "+emptyResumeReason(state, sep))
	}
	line := fmt.Sprintf("%s restored history%s session %s%s%s %d event(s) from an earlier run",
		g.Text(GlyphRestored), sep, shortID(sessionID), ell, sep, restored)
	out := t.Render(RoleInkDim, line) + "\n" +
		t.Render(RoleInkDim, "  replayed, not received now"+sep+historySourceClause(state))
	if state.Note != "" {
		out += "\n" + t.Render(RoleInkDim, "  "+state.Note)
	}
	return out
}

// emptyResumeReason names the true reason a resumed chat shows no history.
// "nothing was said in it yet" is reserved for an authoritative read that
// returned zero events: an unreadable or unreported source is never an empty
// chat, and saying so was the false claim this bead removes (swarm-okq9).
func emptyResumeReason(state HistoryState, sep string) string {
	if !state.Known {
		return "the core did not report whether this chat has earlier messages"
	}
	if state.Messages > 0 {
		// The core measured earlier messages but none reached this client: a
		// filtered replay is not an empty chat, and must not be rendered as one.
		return fmt.Sprintf("the core read %d earlier %s but none reached this client",
			state.Messages, plural(state.Messages, "message"))
	}
	if !state.Authoritative {
		reason := "earlier messages could not be read"
		if state.Note != "" {
			reason += sep + state.Note
		}
		return reason
	}
	if state.Source == "mock" {
		return "nothing was said in it yet" + sep + "mock Link store"
	}
	return "Muse has no earlier messages in this chat"
}

// historySourceClause says where the replayed history actually came from, so a
// live-buffer fallback is never presented as the chat's stored history.
func historySourceClause(state HistoryState) string {
	if !state.Known {
		return "source not reported by the core"
	}
	switch state.Source {
	case "chat-history":
		return "read from Muse's stored chat history (direct Link)"
	case "mock":
		return "replayed from the mock Link store"
	case "buffer":
		return "from this run's live stream only"
	default:
		if state.Source == "" {
			return "source not reported by the core"
		}
		return "source " + state.Source
	}
}

// restoredLines renders replayed history in arrival order. These updates are
// complete events from a previous run, so they go straight into the transcript
// and never through the streaming buffer — nothing here is still arriving.
// restoredLines draws replayed history through the SAME Bubble the live pane
// uses (swarm-wwad): a resumed chat must not come back as plain lines beside
// bubbles drawn for everything after it. Replayed chunks are not still arriving,
// so Streaming stays off and no caret is drawn.
func restoredLines(history []acp.Update, t Tokens, g Glyphs, width int) []string {
	lines := make([]string, 0, len(history))
	for _, u := range history {
		if u.Text == "" {
			continue
		}
		switch u.Kind {
		case "user_message_chunk":
			lines = append(lines, Bubble{Who: "you", Body: u.Text}.Lines(t, g, Motion{}, width)...)
		case "agent_message_chunk":
			lines = append(lines, Bubble{Who: "Muse", Body: u.Text}.Lines(t, g, Motion{}, width)...)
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
	// The update pump reads the SAME channel LoadSession drains. Starting it
	// beside a deferred session/load lets it steal replayed chunks, which is
	// how a live resume showed 2 of the core's 3 events (swarm-okq9). So the
	// pump starts after the load has drained, or immediately when there is no
	// load to do.
	cmds := []tea.Cmd{m.waitRequest, m.waitSupervision, armTicksCmd}
	if m.resumePlan != nil {
		cmds = append(cmds, m.resumeCmd())
	} else {
		cmds = append(cmds, m.waitUpdate)
		if m.piRoomsStart != nil {
			// No deferred load: this session is already live, minted or
			// prepared, so its stream starts now - inside the event loop,
			// where the returned model copy is the rendered one and the
			// program seam is already bound (swarm-lf4g.2). A resumed
			// session takes resumeDoneMsg instead, after its load drains.
			cmds = append(cmds, func() tea.Msg { return piRoomsStartMsg{} })
		}
	}
	if m.surfaces != nil {
		// Ask the core which of its surfaces this channel can read, so the
		// panels state the core's answer instead of this build's memory of it.
		if capability := m.surfaces.Capability(); capability != nil {
			cmds = append(cmds, capability)
		}
	}
	if m.wizard == nil && !m.wizardAutoOpened && m.surfaces != nil && !m.pairingMock() {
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

// Update delivers one message, then arms the tick chains the resulting state
// needs. Handlers never schedule a tick themselves, so this is the only place a
// tick is created: at most one motion tick and one relay tick are in flight.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case motionTickMsg:
		m.motionArmed = false
	case relayTickMsg:
		m.relayArmed = false
	}
	next, cmd := m.update(msg)
	nm, tick := next.(Model).armTicks()
	return nm, joinCmds(cmd, tick)
}

// update handles keys, ACP updates, and command results. It returns the model
// and the commands for the event; Update arms the ticks.
func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tickArmMsg:
		return m, nil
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
		return m, func() tea.Msg {
			return relayReadyMsg{src: host.Refresh(now)}
		}
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
	case tea.MouseMsg:
		// The pointer is shell-wide (swarm-7x2p): one handler, and it dispatches
		// by building the message a key would have sent. Keys below are untouched
		// and keep working exactly as they did.
		return m.handleMouse(msg)
	case tea.KeyMsg:
		// Ctrl+C quits from every state, before anything else can claim the key.
		// An approval card, a menu and a surface all hold the keyboard while they
		// are open; none of them may hold it against quitting, and the wait-line
		// test asserts exactly that for every wait a person can be in.
		if msg.Type == tea.KeyCtrlC {
			m.quitting = true
			// The session owns its stream, so quitting ends it too
			// (swarm-lf4g.1): a stream that outlives the session keeps
			// delivering into a session nobody is watching.
			m.stopPiRooms()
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
					m.setNotice(m.glyphsFor().Text(GlyphMenu) + " " + text)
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
				m.setNotice(
					"muse-core is not connected - your message is still in the box, nothing was sent")
				m.render()
				return m, nil
			}
			// A prompt before session/load finishes would be sent to a session the
			// core has not opened yet. Keep the text and say why (swarm-okq9).
			if m.resuming && !strings.HasPrefix(text, "/") {
				m.setNotice(
					"still reading earlier messages - your message is still in the box, nothing was sent")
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
			return m, m.sendPromptCmd(text)
		}
	case updateMsg:
		u := msg.u
		if u.SessionID != "" && u.SessionID != m.sessionID {
			return m, m.waitUpdate
		}
		if u.Voice != nil {
			// A live voice-call event (swarm-rcmc.2): the core forwarded it
			// as an ordinary chunk with _meta.voice, and dispatch promoted
			// it to a typed event. It must never fall into pending chat
			// text, so it is handled here and returns before the switch.
			m.applyVoiceEvent(u.Voice)
			m.render()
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
		return m, m.waitRequest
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
			// The answer's command delivers the next tick, so the chain stays armed
			// through it and Update must not arm a second one beside it.
			m.motionArmed = true
			cmd := m.expirePermission()
			return m, cmd
		}
		m.pairTick()
		m.provTick()
		registerCmd := m.registerTick()
		m.verifyTick()
		if registerCmd != nil {
			return m, registerCmd
		}
		// Repaint only when the frame or the clock second actually changed: the
		// tick is 100 ms, but nothing visible moves more often than its cadence.
		if m.motion.Frame(SignalPulse) != frameBefore || int(m.motion.Elapsed()/time.Second) != secondsBefore {
			m.render()
			if m.callActive() {
				// One state poll per repaint second while a call is active:
				// the strip duration runs on core elapsed_ms counters, and
				// this is what keeps those counters moving between events
				// (swarm-rcmc.2). The poll is silent on failure; applyVoiceResult
				// drops state errors so a down core never spams the notice row.
				return m, m.runCallCmd([]string{"state"})
			}
		}
		return m, nil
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
			m.setNotice(m.glyphsFor().Text(GlyphStop) + " stopped - stopReason: cancelled")
		}
		m.noteDropped()
		m.input.Placeholder = inputHint

		// A queued message is sent when this turn ended normally. After a stop
		// it is held, because the user just asked for silence; the notice says
		// how to release it.
		if len(m.queued) > 0 && msg.stopReason != "cancelled" {
			next := m.queued[0]
			m.queued = m.queued[1:]
			m.setNotice("sending queued message - next turn")
			m.messages = append(m.messages, m.userSay(next))
			m.working = true
			m.motion = m.motion.With(SignalPulse, SignalClock)
			m.turnStart = m.nowFunc()
			m.turnStopReason = ""
			m.input.Placeholder = workingHint
			m.render()
			return m, m.sendPromptCmd(next)
		} else if len(m.queued) > 0 {
			m.setNotice(fmt.Sprintf(
				"queued message held after stop (%d) - press enter on an empty box to send it", len(m.queued)))
		}
		m.render()
		return m, nil
	case resumeDoneMsg:
		m.resuming = false
		m.resumePlan = nil
		start := m.start
		start.PendingResume = nil
		if msg.err != nil {
			// No session could be opened at all. Say that, and do not pretend a
			// chat is ready: the composer stays useful for /new and /help.
			m.err = "could not open a session: " + msg.err.Error()
			start.Notes = append(append([]string{}, start.Notes...),
				"the earlier chat could not be opened ("+msg.err.Error()+") - no session is ready")
		} else {
			out := msg.outcome
			start.SessionID = out.SessionID
			start.Resumed = out.Resumed
			start.History = out.History
			start.HistoryState = out.State
			start.Notes = append(append([]string{}, start.Notes...), out.Notes...)
			m.sessionID = out.SessionID
			m.err = ""
			// A session that is now live owns its stream. startPiRooms states its own
			// failure, so this discards the error rather than reporting it twice.
			m.maybeStartPiRooms()
			if out.Resumed {
				m.sessionRecorded = true
			} else {
				// The resume was refused and a fresh chat was minted. Record it
				// like any other mint; keep it OFF disk as the resume target until
				// a turn in it has been answered (swarm-c8b4).
				m.sessionRecorded = false
				m.recordMinted(out.SessionID)
			}
			if m.surfaces != nil {
				m.surfaces.SetFacts(m.surfaceFacts())
			}
		}
		m.start = start
		lines := startLines(start, m.tokens(), m.glyphsFor(), m.contentWidthOr(0))
		var rest []string
		if m.startLen > 0 && m.startLen <= len(m.messages) {
			rest = m.messages[m.startLen:]
		}
		m.messages = append(lines, rest...)
		m.startLen = len(lines)
		m.render()
		// The load has drained the update channel; the live pump can start now
		// without racing it for the replayed chunks (swarm-okq9).
		return m, m.waitUpdate
	case chatLoadedMsg:
		if msg.err != nil {
			m.say("could not open " + m.chatTitle(msg.id) + ": " + msg.err.Error())
			return m, nil
		}
		// Opening a recorded chat replaces the transcript with the history the
		// agent replayed, marked as restored so it never reads as fresh output.
		callCmd := m.endCallViewCmd("chat_loaded")
		m.sessionID = msg.id
		m.working = false
		m.pending = ""
		m.toolCalls = nil
		m.expanded = map[string]bool{}
		m.artifactSeen = map[string]bool{}
		m.panel = string(SurfaceChats)
		m.messages = []string{m.dim("Opened chat " + shortID(msg.id) + m.ell() + " - replayed, not received now.")}
		m.messages = append(m.messages, restoredLines(msg.history, m.tokens(), m.glyphsFor(), m.contentWidthOr(0))...)
		if m.surfaces != nil {
			m.surfaces.SetFacts(m.surfaceFacts())
		}
		// The chat is already in the index (that is how it was listed), so the
		// next launch should resume it; opening it is the explicit choice.
		m.sessionRecorded = true
		if m.save != nil {
			if err := m.save(msg.id); err != nil {
				m.messages = append(m.messages, m.dim("this chat could not be recorded for the next launch: "+err.Error()))
			}
		}
		m.render()
		return m, callCmd
	case piRoomsStartMsg:
		// The initially live session opens its stream here (swarm-lf4g.2):
		// maybeStartPiRooms is idempotent, states its own failure in the
		// transcript, and the cancel it stores survives on this copy.
		m.maybeStartPiRooms()
		m.render()
		return m, nil
	case newSessionMsg:
		callCmd := m.endCallViewCmd("new_session")
		m.sessionID = msg.sessionID
		// A freshly minted session owns its stream exactly as a resumed one
		// does (swarm-lf4g.2): without this the first launch of a state root
		// has no wake path until a later launch resumes it. maybeStartPiRooms
		// is idempotent and states its own failure, mirroring resumeDoneMsg.
		m.maybeStartPiRooms()
		if m.surfaces != nil {
			m.surfaces.SetFacts(m.surfaceFacts())
		}
		m.recordMinted(msg.sessionID)
		m.messages = append(m.messages, m.dim("New session "+shortID(msg.sessionID)+m.ell()+" - a fresh Muse side chat."))
		// Not recorded yet, deliberately: session/new mints an id a live Muse
		// does not know until the first send, so storing it now would make the
		// next launch ask to resume a chat that never existed (swarm-c8b4).
		m.sessionRecorded = false
		m.render()
		return m, callCmd
	case openWizardMsg:
		m.openWizard(msg.step)
		return m, nil
	case voiceResultMsg:
		m.applyVoiceResult(msg)
		m.render()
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
		m.setNotice(msg.text)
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
			m.setNotice(
				"supervision ended - no further attempt to start muse-core will be made")
			m.motion = m.motion.Settled()
			m.render()
		}
		return m, nil
	case piRoomsProblemMsg:
		// A stream line that could not become a prompt — a blank line, a line
		// that is not JSON. It arrives as a MESSAGE because the pump's goroutine
		// must not mutate the rendered model directly (swarm-lf4g.1); Update
		// names it, so a dropped line and a line that never arrived stay distinct.
		m.messages = append(m.messages, muted.Render("pi-rooms: "+msg.Text))
		return m, nil
	case deliveredPromptMsg:
		// A prompt that arrived from pi-rooms — a watcher firing, or a new DM
		// or post. It takes the same door a message typed while working takes,
		// so a delivered prompt is queued and never dropped, and it cannot run
		// ahead of a turn already in flight.
		m.deliverFromPiRooms(msg.From, msg.Text)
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
	// Scrolling (pgup/pgdown and the wheel share this viewport) decides whether
	// the frame follows the newest output or stays where the reader put it.
	m.scrollDetached = !m.viewport.AtBottom()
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
	// A repaint must not yank a reader who scrolled up back to the bottom; a
	// frame that is following the conversation stays pinned across the reflow.
	m.viewport.SetContent(m.transcript(m.viewport.Width))
	if !m.scrollDetached {
		m.viewport.GotoBottom()
	}
}

// recordMinted puts a freshly minted chat in the app's index. It is listed
// immediately, but it is NOT saved as the resume target: a live Muse does not
// know the id until a message creates the chat (swarm-c8b4).
func (m *Model) recordMinted(id string) {
	now := time.Now()
	entry := chats.Entry{ID: id, Source: chats.SourceMinted, Created: now, Updated: now}
	if len(m.chats.Visible()) == 0 {
		entry.Main = true
	}
	if err := m.chats.Record(entry); err != nil {
		m.messages = append(m.messages, m.styles.warn.Render(m.glyphsFor().Text(GlyphAttention)+" the new chat could not be added to the chat list: "+err.Error()))
		return
	}
	m.persistChats()
}

// resumeCmd runs the deferred session/load off the UI goroutine, so the
// reading wait is drawn and animated instead of a blank startup.
func (m Model) resumeCmd() tea.Cmd {
	plan := m.resumePlan
	return func() tea.Msg {
		out, err := plan.Resume()
		return resumeDoneMsg{outcome: out, err: err}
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
	if m.client == nil {
		return errMsg{fmt.Errorf("no muse-core is connected")}
	}
	sid, err := m.client.NewSession("")
	if err != nil {
		return errMsg{err}
	}
	return newSessionMsg{sessionID: sid}
}

// openChatCmd resumes a recorded chat by id. It is the one path behind both a
// click on a chat row and /open, so the pointer cannot open a chat a typed
// command could not (swarm-7x2p).
func (m Model) openChatCmd(id string) tea.Cmd {
	load := m.loadSession
	return func() tea.Msg {
		if load == nil {
			return chatLoadedMsg{id: id, err: fmt.Errorf("no muse-core is connected")}
		}
		history, err := load(id)
		return chatLoadedMsg{id: id, history: history, err: err}
	}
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
/open <chat id>   open a recorded chat - click one in the chats column, or type this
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
/call start|end|mute|unmute|devices live voice call - /call devices lists audio devices
/quit             exit`}
		}
	case "quit":
		m.quitting = true
		// /quit is an exit route like Ctrl+C: the session's stream ends with it
		// (swarm-lf4g.1). The cancel closure is shared state, so stopping from
		// this copy ends the stream even though the field write does not.
		m.stopPiRooms()
		return tea.Quit
	case "new":
		return m.newSessionCmd
	case "open":
		if len(args) != 1 {
			return func() tea.Msg {
				return errMsg{fmt.Errorf("usage: /open <chat id> - the id a chat row shows in the list")}
			}
		}
		if m.working || m.permission != nil {
			return func() tea.Msg {
				return errMsg{fmt.Errorf("Muse is working in this chat - finish or cancel the turn before opening another")}
			}
		}
		return m.openChatCmd(args[0])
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
	case "call":
		return m.runCallCmd(args)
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
