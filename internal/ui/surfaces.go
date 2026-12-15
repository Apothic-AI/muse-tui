package ui

// The replica's other surfaces: Feed, Ideas, Goals, Library, Devices, Spaces and
// the hamburger's Settings panel.
//
// The rule these panels exist to keep: where the Link/ACP channel cannot supply
// a surface, the TUI draws that surface's Muse-app *layout* and says plainly
// what it cannot do yet. No panel invents a row, no panel draws a plausible
// placeholder that could be mistaken for content, and no panel renders blank: a
// fake feed is worse than an empty one with a sentence — the same rule as the
// mock qualifier.
//
// Devices is the exception in the other direction. muse-core really does know
// the Link transport, pairing, registration, node id and device health, so that
// panel shows the live truth and says which transport it came from. In mock Link
// it says so on the panel, because a mock run may never read as a device result.
//
// The shell owns the rail, the chats column and the conversation renderer; this
// file owns the panels and the panel-navigation data they share. Surfaces.View
// returns "" for SurfaceChats, which is how the shell knows to draw the
// conversation instead.

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// SurfaceID names one surface of the replica. SurfaceChats is the conversation
// itself: every other surface backs out to it.
type SurfaceID string

const (
	SurfaceChats    SurfaceID = "chats"
	SurfaceFeed     SurfaceID = "feed"
	SurfaceIdeas    SurfaceID = "ideas"
	SurfaceGoals    SurfaceID = "goals"
	SurfaceLibrary  SurfaceID = "library"
	SurfaceDevices  SurfaceID = "devices"
	SurfaceSpaces   SurfaceID = "spaces"
	SurfaceSettings SurfaceID = "settings"
)

// PanelState is how much of a surface the channel can actually supply.
//
// PanelUnavailable and PanelEmpty are kept apart on purpose. Unavailable means
// no source exists — the panel draws the layout and the gap sentence and no
// rows, because there is nothing to show and a placeholder would be a lie.
// Empty means a source answered and had nothing — the panel says so in one line,
// so that an empty feed reads as empty instead of as a fabricated one.
type PanelState int

const (
	PanelUnavailable PanelState = iota
	PanelEmpty
	PanelReady
	// PanelLoading means a read is in flight. It is a state of its own because a
	// panel that is waiting and a panel that is empty must never look the same:
	// the reader has to be able to tell slow from dead, exactly as the
	// conversation's status line does.
	PanelLoading
)

// surface is one entry in the replica's rail. gap is empty for a surface the
// core can supply; for the rest it is the one sentence naming what Link cannot
// do yet, and bead is the work that would close it.
type surface struct {
	id    SurfaceID
	title string
	icon  string
	key   rune // rail key, pressed with alt so the composer keeps every letter
	blurb string
	units string

	gap   string
	bead  string
	empty string
}

// surfaceList is the rail's order and the single source of the panel metadata.
// Settings sits behind the hamburger: it is listed here so its panel has a
// definition, and RailEntries marks it as the foot of the rail.
var surfaceList = []surface{
	{
		id:    SurfaceFeed,
		title: "Feed",
		icon:  "◈",
		key:   'f',
		blurb: "Muse's daily briefing: what it read, noticed and posted since yesterday.",
		units: "posts",
		empty: "No posts yet — Muse has posted nothing to this Feed.",
		gap: "Link has no feed method, so muse-core cannot read Muse's daily briefing and this " +
			"panel shows the Feed's layout with no posts in it: unavailable, not empty.",
		bead: "swarm-72k",
	},
	{
		id:    SurfaceIdeas,
		title: "Ideas",
		icon:  "✧",
		key:   'i',
		blurb: "Ideas captured from your chats with Muse, kept in one list.",
		units: "ideas",
		empty: "No ideas yet — nothing has been captured from these chats.",
		gap: "Link has no ideas method, so nothing captured as an idea can reach this client " +
			"and no ideas are listed here: unavailable, not empty.",
		bead: "swarm-72k",
	},
	{
		id:    SurfaceGoals,
		title: "Goals",
		icon:  "◎",
		key:   'g',
		blurb: "Goals Muse is working towards, with how far along each one is.",
		units: "goals",
		empty: "No goals yet — none has been set with Muse.",
		gap: "Link has no goals method, so neither the goals Muse holds nor their progress can be " +
			"read here and none are listed: unavailable, not empty.",
		bead: "swarm-72k",
	},
	{
		id:    SurfaceLibrary,
		title: "Library",
		icon:  "▤",
		key:   'l',
		blurb: "The files and artifacts Muse has produced or filed away for you.",
		units: "items",
		empty: "No items yet — Muse has filed nothing into the Library.",
		gap: "Link has no library method, so the files and artifacts Muse keeps cannot be listed " +
			"here and none are shown: unavailable, not empty.",
		bead: "swarm-72k",
	},
	{
		id:    SurfaceDevices,
		title: "Devices",
		icon:  "▣",
		key:   'd',
		blurb: "This machine, the Link it holds, and the device health muse-core reports.",
		units: "devices",
	},
	{
		id:    SurfaceSpaces,
		title: "Spaces",
		icon:  "⌗",
		key:   's',
		blurb: "Muse spaces, with the ones you pinned kept at the top of the sidebar.",
		units: "spaces",
		empty: "No spaces yet — none has been created with Muse.",
		gap: "Link has no spaces method, so neither Muse's spaces nor which of them are pinned can " +
			"be read and the pinned spaces in the sidebar stay empty: unavailable, not empty.",
		bead: "swarm-72k",
	},
	{
		id:    SurfaceSettings,
		title: "Settings",
		icon:  "☰",
		key:   ',',
		blurb: "Connection, appearance and keys for this client.",
		units: "",
	},
}

// RailEntry is one icon in the replica's rail. The rail's order, glyphs and keys
// live here as data rather than as its own list, so every entry in this table is
// one that opens a panel — the navigation test holds that to be true.
type RailEntry struct {
	ID    SurfaceID
	Title string
	Icon  string
	Key   rune
	// Hamburger marks the entry that sits at the foot of the rail (Settings and
	// the panels behind it) rather than in the run of surfaces at the top.
	Hamburger bool
}

// RailEntries is the rail, top to bottom, with the hamburger last.
func RailEntries() []RailEntry {
	entries := []RailEntry{{ID: SurfaceChats, Title: "Chats", Icon: "◧", Key: 'c'}}
	for _, sf := range surfaceList {
		if sf.id == SurfaceSettings {
			continue
		}
		entries = append(entries, RailEntry{ID: sf.id, Title: sf.title, Icon: sf.icon, Key: sf.key})
	}
	for _, sf := range surfaceList {
		if sf.id != SurfaceSettings {
			continue
		}
		entries = append(entries, RailEntry{
			ID: sf.id, Title: sf.title, Icon: sf.icon, Key: sf.key, Hamburger: true,
		})
	}
	return entries
}

// surfaceByID looks up a surface's metadata. An id this build does not define
// still gets a panel — one that says so — because a blank panel is the one
// outcome the panels may never produce.
func surfaceByID(id SurfaceID) surface {
	for _, sf := range surfaceList {
		if sf.id == id {
			return sf
		}
	}
	return surface{
		id:    id,
		title: string(id),
		icon:  "?",
		blurb: "This surface is not defined in this build.",
		gap:   fmt.Sprintf("No panel is defined for surface %q, so there is nothing to draw here.", string(id)),
	}
}

// SurfaceItem is one row a surface's own source supplied. Only a surface with a
// source ever renders rows: the surfaces Link cannot supply have none, which is
// exactly why their panels carry a gap sentence instead.
type SurfaceItem struct {
	Title string
	Body  string
	Meta  string
}

// SessionFacts is what this launch already knows about its connection. It is the
// truth the header states, passed in rather than guessed at.
type SessionFacts struct {
	SessionID string
	Transport string
	Paired    bool
	MuseName  string
	Connected bool
}

// DeviceStatus is what muse-core actually answered. Every field is either read
// from the core or left at its zero value and reported as "not read" — nothing
// here is filled in for looks.
type DeviceStatus struct {
	read      bool
	statusErr error
	healthErr error
	// stale is set when this status is the last good read rather than the latest
	// one: a refresh failed and the values kept are the ones that were read
	// successfully. The panel says so, because an old number presented as current
	// is the same lie as a fabricated one.
	stale bool

	transport  string
	paired     bool
	registered bool
	museName   string
	nodeID     string
	detail     string

	health map[string]any
}

// Surfaces is the surface host the shell embeds: which panel is open, what each
// panel can read, and how it renders. It holds no conversation state.
type Surfaces struct {
	width, height int
	current       SurfaceID
	facts         SessionFacts
	devices       DeviceStatus
	send          sendFunc
	// dropinDir overrides the commands directory the Devices panel lists
	// (swarm-e4cl). Empty means provision.CommandsDir(). It exists so a test can
	// point the row at a directory it owns.
	dropinDir string

	// items and supplied record what a surface's own source answered. Neither is
	// populated for a surface Link cannot supply: there is no source to answer.
	items    map[SurfaceID][]SurfaceItem
	supplied map[SurfaceID]bool

	// relay is the synced-tree view for Spaces and Feed (bead swarm-7zjr). nil
	// means no relay host is configured, and the panels keep exactly the gap
	// sentences they drew before: a test that builds Surfaces directly is not
	// silently given a second source.
	relay *RelaySource
	// relaySel is the Spaces panel's row selector, moved by j/k and opened by o.
	relaySel int

	// themeNote is the honest line Settings shows about theme selection. The
	// shell sets it when it owns themes; this package never claims a control it
	// does not have.
	themeNote string

	// diagnostics reads the core's captured stderr for the Settings panel. It is
	// a function so the panel shows the buffer as it is now; nil means no core is
	// attached, which the panel states.
	diagnostics func() ([]string, string)

	// diagnosticsWhere says where the log is on disk, or why it is not.
	diagnosticsWhere func() string

	// loading records the surfaces whose read is in flight. A read is an
	// asynchronous command; this is the panel's side of it, so the panel can say
	// "waiting" without waiting for anything itself.
	loading map[SurfaceID]bool

	// chrome is the shell's presentation state: the tokens and glyphs to draw
	// with, and the app's one motion engine, which supplies the elapsed time a
	// loading panel shows. It is set on every render by the shell.
	chrome chrome
	// tier is the tier the panels draw at: mono folds every symbol to ASCII.
	tier Tier
	// wizardOpen is the shell's answer to "is the linking wizard on screen".
	wizardOpen bool

	// capabilities is the core's own answer to "can this channel read that
	// panel", and checked is the sentence saying when the core verified it. They
	// are recorded rather than assumed: an empty map means no core answered, which
	// the panels state, and is not the same as a core that answered "nothing is
	// readable".
	capabilities map[SurfaceID]capabilityEntry
	checked      string

	// answered records a surface the core advertised a read for and this build
	// read: the method and whether it answered. The panel states the answer; it
	// does not draw rows from a shape this build has no renderer for.
	answered map[SurfaceID]surfaceAnswer
}

// chrome is what a panel needs to draw a wait in the app's own grammar.
type chrome struct {
	tokens Tokens
	glyphs Glyphs
	motion Motion
}

const (
	linkStatusMethod   = "_ai.apothic/muse/link/status"
	deviceHealthMethod = "_ai.apothic/muse/device/health"

	// defaultSurfaceWidth is the panel's width before the shell reports one.
	defaultSurfaceWidth = 72
	// maxSurfaceWidth keeps a gap sentence readable on a very wide terminal: one
	// long line is harder to read than two, and the panel is content, not a
	// full-bleed background.
	maxSurfaceWidth = 96
	minSurfaceWidth = 12
)

// NewSurfaces builds the surface host. send is the ACP extension seam; nil means
// the Devices panel reports that there is no core to ask rather than inventing a
// status.
func NewSurfaces(width, height int, facts SessionFacts, send sendFunc) *Surfaces {
	return &Surfaces{
		width:    width,
		height:   height,
		facts:    facts,
		send:     send,
		current:  SurfaceChats,
		items:    make(map[SurfaceID][]SurfaceItem),
		supplied: make(map[SurfaceID]bool),
		loading:  make(map[SurfaceID]bool),
		answered: make(map[SurfaceID]surfaceAnswer),
		tier:     Tier256,
		themeNote: "not switchable in this build — light, dark and system themes are the " +
			"shell's work (swarm-erj.30)",
	}
}

// SetSize records the terminal size the panels wrap to.
func (s *Surfaces) SetSize(width, height int) {
	s.width, s.height = width, height
}

// SetThemeNote replaces the line Settings shows about appearance. The shell calls
// it once it can actually switch themes; until then the honest default stands.
func (s *Surfaces) SetThemeNote(note string) { s.themeNote = note }

// SetChrome hands the panels the shell's presentation state: the tokens and
// glyphs to draw with, and the app's one motion engine. There is no second tick
// and no second status format — a loading panel renders through Wait.Line, the
// same line the conversation uses.
// SetWizardOpen tells the panels whether the linking wizard is on screen, so the
// Devices panel can offer the entry only when it would do something (swarm-od3y).
func (s *Surfaces) SetWizardOpen(open bool) {
	s.wizardOpen = open
}

func (s *Surfaces) SetChrome(t Tokens, g Glyphs, mo Motion) {
	s.chrome = chrome{tokens: t, glyphs: g, motion: mo}
	if g.ASCII() {
		s.tier = TierMono
	} else {
		s.tier = Tier256
	}
}

// Loading reports whether a surface's read is still in flight, which is what the
// shell arms its motion engine on.
func (s *Surfaces) Loading(id SurfaceID) bool { return s.loading[id] }

// beginLoad marks a surface as reading. It starts nothing on its own: the shell
// runs the read command and arms the one ticker.
func (s *Surfaces) beginLoad(id SurfaceID) { s.loading[id] = true }

// endLoad clears the loading state. A failed read ends the wait too, with the
// panel then stating the failure rather than waiting forever.
func (s *Surfaces) endLoad(id SurfaceID) { delete(s.loading, id) }

// SetFacts records the session's current connection facts, so Settings and
// Devices state this launch rather than the one the host was built with.
func (s *Surfaces) SetFacts(f SessionFacts) { s.facts = f }

// SetDiagnostics gives the Settings panel a reader for the core's captured
// stderr. The lines are shown under an explicit diagnostics heading, never as
// part of the conversation.
func (s *Surfaces) SetDiagnostics(read func() ([]string, string)) { s.diagnostics = read }

// SetDiagnosticsWhere gives the panel the sentence naming where the log is kept
// on disk, or why it is not. It is a function so a write that starts failing mid
// session is reported without a restart.
func (s *Surfaces) SetDiagnosticsWhere(where func() string) { s.diagnosticsWhere = where }

// Current is the open surface. SurfaceChats means the shell draws the
// conversation and Surfaces.View returns nothing.
func (s *Surfaces) Current() SurfaceID { return s.current }

// Open makes id the current surface and returns the command that reads it, for
// the surfaces that are read. The conversation needs no command.
func (s *Surfaces) Open(id SurfaceID) tea.Cmd {
	s.current = id
	if id == SurfaceDevices {
		// The panel says "reading" from this moment, not when the reply lands:
		// that is the difference between a wait and an empty panel.
		s.beginLoad(id)
		return devicesCmd(s.send)
	}
	// A surface the core advertised a read for opens the same way: marked as
	// reading from the keystroke, then read. So the day one of the five gains a
	// method, the panel is a wait and not a blank, with no edit here.
	if method, ok := s.readMethod(id); ok {
		s.beginLoad(id)
		return readCmd(s.send, id, method)
	}
	return nil
}

// Back returns to the conversation, which is the state "and back" in the rail's
// navigation contract.
func (s *Surfaces) Back() { s.current = SurfaceChats }

// HandleKey consumes the keys the surfaces own: alt+<rail key> opens a surface,
// Esc leaves one for the conversation. It reports whether the key was consumed
// and the command the opened surface needs, so the shell can let everything else
// through to the composer.
func (s *Surfaces) HandleKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if msg.Type == tea.KeyEsc && s.current != SurfaceChats {
		s.Back()
		return true, nil
	}
	// Alt+key, never a bare letter: the composer owns the keyboard and every bare
	// letter belongs to the message being typed.
	if msg.Alt && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		want := unicode.ToLower(msg.Runes[0])
		for _, entry := range RailEntries() {
			if entry.Key != want {
				continue
			}
			if entry.ID == SurfaceChats {
				s.Back()
				return true, nil
			}
			return true, s.Open(entry.ID)
		}
	}
	return false, nil
}

// Supply records rows from a surface's own source, which is the one thing that
// moves a panel out of PanelUnavailable. Nothing in this build calls it for the
// surfaces Link cannot supply: that is what the gap sentence is for.
func (s *Surfaces) Supply(id SurfaceID, items []SurfaceItem) {
	s.supplied[id] = true
	s.items[id] = items
}

// SupplyWithoutSource clears a surface's rows and forgets that a source ever
// answered, returning it to PanelUnavailable for the shells and tests that need
// to say so again.
func (s *Surfaces) DropSource(id SurfaceID) {
	delete(s.supplied, id)
	delete(s.items, id)
}

// State reports how much of a surface can be shown.
func (s *Surfaces) State(id SurfaceID) PanelState {
	switch id {
	case SurfaceChats:
		return PanelReady
	case SurfaceDevices:
		if s.loading[SurfaceDevices] {
			return PanelLoading
		}
		if !s.devices.read {
			return PanelEmpty
		}
		// A failed first read is unavailable: nothing was read, so there are no
		// rows to draw. Once a read has succeeded the panel keeps its values and
		// states the failed refresh, so it is still a panel with content.
		if s.devices.health == nil && s.devices.statusErr != nil {
			return PanelUnavailable
		}
		return PanelReady
	case SurfaceSettings:
		return PanelReady
	}
	// A relay-backed panel answers from the synced snapshot, which is a
	// source of its own: a verified snapshot with rows is ready, a verified
	// feed with no readable rows is empty, and no snapshot (or no feed) is
	// unavailable. Supply() cannot say this for the relay, because SetRelay
	// hands over a whole snapshot at once and a sync can land mid-session;
	// deriving it here keeps State honest on every re-read.
	if relaySurface(id) && s.relay != nil {
		if s.loading[id] {
			return PanelLoading
		}
		snap := s.relay.Snapshot
		if snap == nil {
			return PanelUnavailable
		}
		if id == SurfaceSpaces {
			if len(snap.Spaces) == 0 {
				return PanelEmpty
			}
			return PanelReady
		}
		if snap.FeedProblem != "" || snap.Feed == nil || snap.Feed.Unshaped {
			return PanelUnavailable
		}
		if len(snap.Feed.Items) == 0 {
			return PanelEmpty
		}
		return PanelReady
	}
	if s.loading[id] {
		return PanelLoading
	}
	if !s.supplied[id] {
		return PanelUnavailable
	}
	if len(s.items[id]) == 0 {
		return PanelEmpty
	}
	return PanelReady
}

// Apply takes the surface messages the shell routes. It reports whether the
// message belonged to the surfaces at all.
func (s *Surfaces) Apply(msg tea.Msg) bool {
	switch m := msg.(type) {
	case devicesMsg:
		s.devices = keepLastGood(s.devices, m.status)
		s.endLoad(SurfaceDevices)
		return true
	case capabilitiesMsg:
		// No answer is recorded as no answer, not as an answer of "nothing is
		// readable": the panels then keep drawing this build's own copy.
		if m.err == nil && len(m.capabilities) > 0 {
			s.capabilities, s.checked = m.capabilities, m.checked
		}
		return true
	case surfaceReadMsg:
		if s.answered == nil {
			s.answered = make(map[SurfaceID]surfaceAnswer)
		}
		s.answered[m.id] = surfaceAnswer{method: m.method, err: m.err}
		s.endLoad(m.id)
		return true
	}
	return false
}

// keepLastGood folds one read into what the panel already had.
//
// A failed refresh never erases a value that was read successfully: the panel
// shows the last good numbers and states why they may be stale, which is the
// difference between "the device cannot be read" and "the device has nothing".
// A first read that fails has nothing to keep, so it stays a plain failure with
// no rows.
func keepLastGood(prev, next DeviceStatus) DeviceStatus {
	if !prev.read {
		return next
	}
	if next.statusErr == nil && next.healthErr == nil {
		return next
	}

	merged := prev
	merged.read = true
	merged.stale = true
	if next.statusErr != nil {
		merged.statusErr = next.statusErr
	} else {
		merged.statusErr = nil
		merged.transport, merged.paired, merged.registered = next.transport, next.paired, next.registered
		merged.museName, merged.nodeID, merged.detail = next.museName, next.nodeID, next.detail
	}
	if next.healthErr != nil {
		merged.healthErr = next.healthErr
	} else {
		merged.healthErr = nil
		merged.health = next.health
	}
	return merged
}

// devicesMsg carries one live read of Link status and device health.
type devicesMsg struct{ status DeviceStatus }

// devicesCmd reads the live truth the Devices panel shows: link/status and
// device.health, each best effort, each failure stated rather than papered over.
func devicesCmd(send sendFunc) tea.Cmd {
	return func() tea.Msg {
		st := DeviceStatus{read: true}
		if send == nil {
			st.statusErr = errors.New("no ACP client: this client is not connected to muse-core")
			st.healthErr = st.statusErr
			return devicesMsg{status: st}
		}
		if out, err := send(linkStatusMethod, nil); err != nil {
			st.statusErr = err
		} else if failed, reason := failureOf(out); failed {
			st.statusErr = errors.New(reason)
		} else {
			st.transport = deviceString(out, "transport")
			st.paired, _ = deviceBool(out, "paired")
			st.registered, _ = deviceBool(out, "registered")
			st.museName = deviceString(out, "muse_name")
			st.nodeID = deviceString(out, "node_id")
			st.detail = deviceString(out, "detail")
		}
		if out, err := send(deviceHealthMethod, nil); err != nil {
			st.healthErr = err
		} else if failed, reason := failureOf(out); failed {
			st.healthErr = errors.New(reason)
		} else {
			st.health = out
		}
		return devicesMsg{status: st}
	}
}

// -- styles -----------------------------------------------------------------

// The panel styles live here rather than in styles.go so this file and the
// shell work do not have to edit the same small file.
var (
	rowStyle = lipgloss.NewStyle()
	// gapBoxStyle is gone: the box shape is the tier's (borderFor), so a mono
	// frame gets an ASCII box instead of rounded corners.
)

// -- rendering --------------------------------------------------------------

// contentWidth is the panel's wrap width: the terminal's, capped so a sentence
// does not become an unreadable line on a wide screen.
func (s *Surfaces) contentWidth() int {
	w := s.width
	if w <= 0 {
		w = defaultSurfaceWidth
	}
	if w > maxSurfaceWidth {
		w = maxSurfaceWidth
	}
	if w < minSurfaceWidth {
		w = minSurfaceWidth
	}
	return w
}

// panelLine is one plain-text line plus the style it carries. Wrapping happens
// on the plain text, before styling, so no escape sequence is ever split and no
// rendered line can exceed the panel's width.
//
// prefix is emitted before the text and is not wrapped, so a field's label stays
// in its column; hanging is the indent later lines of a wrapped value keep, so
// the value lines up under itself rather than under the label. raw lines are
// already fitted (a bordered block) and are emitted untouched.
type panelLine struct {
	prefix  string
	text    string
	style   lipgloss.Style
	hanging int
	raw     bool
}

// View renders the open surface. It returns "" for SurfaceChats: the shell draws
// the conversation, and a surface panel must never stand in for it.
func (s *Surfaces) View() string {
	if s.current == SurfaceChats {
		return ""
	}
	sf := surfaceByID(s.current)
	width := s.contentWidth()

	var b strings.Builder
	b.WriteString(s.draw(s.headerLines(sf, width), width))

	body := s.bodyLines(sf)
	if len(body) > 0 {
		b.WriteString("\n")
		b.WriteString(s.draw(body, width))
	}

	footer := s.footerLines(sf)
	if len(footer) > 0 {
		b.WriteString("\n")
		b.WriteString(s.draw(footer, width))
	}
	return b.String()
}

// bodyLines is the part of a panel that depends on what can be read.
func (s *Surfaces) bodyLines(sf surface) []panelLine {
	switch sf.id {
	case SurfaceDevices:
		return s.devicesLines(sf)
	case SurfaceSettings:
		return s.settingsLines(sf)
	}

	// A relay panel reads the synced tree, which is a source of its own. When a
	// relay view is configured it outranks this build's gap sentence, because it
	// is measured rather than assumed; with no view the sentence stands.
	if relaySurface(sf.id) && s.relay != nil {
		return s.relayLines(sf)
	}

	var lines []panelLine
	// An advertised read that came back is stated before any state word: what the
	// core answered outranks what this build guessed it could read.
	if answer, ok := s.answered[sf.id]; ok {
		return append(lines, s.answeredLines(sf, answer)...)
	}
	switch s.State(sf.id) {
	case PanelLoading:
		detail := sf.title + " from muse-core"
		if method, ok := s.readMethod(sf.id); ok {
			// An advertised read names the method it is running: the reader can
			// then tell which request is stuck, not just that something is.
			detail = method
		}
		lines = append(lines, s.loadingLines(detail, false)...)
	case PanelUnavailable:
		lines = append(lines, s.gapLines(sf)...)
	case PanelEmpty:
		lines = append(lines, panelLine{text: "", style: muted})
		lines = append(lines, panelLine{text: sf.empty, style: muted})
	case PanelReady:
		lines = append(lines, panelLine{text: "", style: muted})
		lines = append(lines, itemLines(s.items[sf.id])...)
	}
	return lines
}

// loadingLines is a panel's waiting state, drawn through the same Wait line the
// conversation uses. The elapsed time comes from the app's one motion engine, so
// a panel that is slow shows a moving clock rather than a frozen sentence, and a
// panel that is dead keeps its last elapsed count and the slow sentence rather
// than claiming progress. There is no percentage: a Link read has no denominator
// to report, and inventing one would be the drawn version of a bare -32603.
func (s *Surfaces) loadingLines(detail string, hasValues bool) []panelLine {
	width := s.contentWidth()
	wait := Wait{
		Kind:           WaitSurface,
		Detail:         detail,
		Elapsed:        s.chrome.motion.Elapsed(),
		ActionOverride: "esc to leave",
	}
	lines := []panelLine{
		{text: "", style: muted},
		{text: wait.Line(s.chrome.tokens, s.chrome.glyphs, s.chrome.motion, width), raw: true},
		// The status line drops its action before it truncates its head, which is
		// right for one row and wrong for a panel: the way out has to survive every
		// width, because a wait may never hold the keyboard.
		{text: "esc leaves at once — the read keeps going in the background", style: muted},
	}
	// The slow sentence gets its own row rather than competing with the action in
	// a narrow pane: "the core has not answered" is the one thing a stuck read
	// must be able to say at any width.
	if slow := wait.Slow(); slow != "" {
		lines = append(lines, panelLine{text: slow, style: warnStyle})
	}
	note := "The panel is waiting for the core, not empty: no values are shown yet."
	if hasValues {
		note = "The values below are the last successful read, not a live one."
	}
	return append(lines,
		panelLine{text: "", style: muted},
		panelLine{text: note, style: muted},
	)
}

// headerLines is the panel's title block: the surface's name, a rule, and the one
// line saying what the surface is in the Muse app.
// headerLines is the panel's title block. The icon and the rule resolve through
// the tier's tables, not through literals: a mono frame carrying either is a
// frame a dumb terminal mangles (swarm-mueb).
func (s *Surfaces) headerLines(sf surface, width int) []panelLine {
	return []panelLine{
		{text: s.icon(sf) + "  " + sf.title, style: s.panelTitleStyle()},
		{text: strings.Repeat(s.rule(), width), style: muted},
		{text: sf.blurb, style: muted},
	}
}

// rule is the panel's horizontal rule, one column per cell at every tier.
func (s *Surfaces) rule() string {
	if s.tier == TierMono {
		return "-"
	}
	return "─"
}

// icon is the surface's mark. The ASCII forms are one column wide, so a mono
// frame keeps the layout its Unicode form had.
func (s *Surfaces) icon(sf surface) string {
	if s.tier != TierMono {
		return sf.icon
	}
	switch sf.id {
	case SurfaceFeed, SurfaceIdeas:
		return "*"
	case SurfaceGoals:
		return "o"
	case SurfaceDevices, SurfaceLibrary, SurfaceSpaces:
		return "#"
	case SurfaceSettings:
		return "="
	}
	return "#"
}

// draw renders panel lines, folding them to ASCII when the panel's tier is mono.
func (s *Surfaces) draw(lines []panelLine, width int) string {
	if s.tier == TierMono {
		for i := range lines {
			lines[i].text = monoText(lines[i].text)
		}
	}
	return renderLines(lines, width)
}

// staticGapLines is this build's own copy of the answer for a surface the channel
// cannot supply: the sentence naming the gap, the bead that would close it, and a
// statement that no rows are drawn. Nothing here stands in for content.
//
// It is the fallback, drawn only when no core answered the capability question
// (Capability returned nothing). When a core does answer, Surfaces.gapLines draws
// the core's sentence instead, because the core is the half that can see the
// SDK; this text is the same discovery written down here (swarm-erj.75), so the
// two agreeing is a regression test, not a coincidence.
func staticGapLines(sf surface) []panelLine {
	lines := []panelLine{
		{text: "", style: muted},
		{text: "⚠  unavailable over Link", style: warnStyle},
		{text: sf.gap, style: warnStyle},
	}
	if sf.bead != "" {
		lines = append(lines, panelLine{
			text:  "closing it: " + sf.bead + " — Link read methods for these surfaces",
			style: muted,
		})
	}
	lines = append(lines,
		panelLine{text: "", style: muted},
		panelLine{text: "No rows are drawn here: a placeholder would read as real content.", style: muted},
	)
	return lines
}

// itemLines renders rows a real source supplied.
func itemLines(items []SurfaceItem) []panelLine {
	var lines []panelLine
	for _, it := range items {
		if it.Meta != "" {
			lines = append(lines, panelLine{text: it.Meta, style: muted})
		}
		lines = append(lines, panelLine{text: "• " + it.Title, style: rowStyle})
		if it.Body != "" {
			lines = append(lines, panelLine{text: "  " + it.Body, style: muted})
		}
	}
	return lines
}

// footerLines says how to leave the panel and how to reach the others.
func (s *Surfaces) footerLines(sf surface) []panelLine {
	lines := []panelLine{{text: "", style: muted}}
	if sf.id == SurfaceDevices {
		// The two keys this panel owns, on one row, because the panel is fitted to
		// a fixed number of rows and a second footer line pushes the esc hint - the
		// exit a person looks for - out of a 28-row frame (swarm-od3y).
		//
		// The linking entry names the path that already exists: /link and ctrl+l both
		// go through openWizard, so this is a sign on one door, not a second door.
		// While the wizard is open it says why rather than inviting a dead key.
		//
		// Copy, not a claim: "links a gadget" names a key, not a fact about Muse.
		// The claim vocabulary is claims.go's claimWords(), and the .62 guard scans
		// only the words that list defines - so an edit that puts STATE in this
		// sentence must add the word there first, or the guard reads past it. (Writing
		// the words out here fails that guard, which is how this note was found.)
		if s.wizardOpen {
			lines = append(lines, panelLine{
				text:  "alt+d re-reads  ·  wizard open: finish or cancel it to link another",
				style: muted,
			})
		} else {
			lines = append(lines, panelLine{
				text:  "alt+d re-reads  ·  ctrl+l links a gadget",
				style: muted,
			})
		}
	}
	if hint := s.relayFooter(sf); hint != "" {
		lines = append(lines, panelLine{text: hint, style: muted})
	}
	return append(lines, panelLine{
		text:  "esc  back to the conversation  ·  alt+<key> opens another surface",
		style: muted,
	})
}

// devicesLines renders the Devices panel: the connection as muse-core reports it,
// then the health it answers, each labelled with where the numbers came from.
func (s *Surfaces) devicesLines(sf surface) []panelLine {
	width := s.contentWidth()
	lines := []panelLine{}
	if s.State(SurfaceDevices) == PanelLoading {
		lines = append(lines, s.loadingLines("device status", s.devices.read)...)
	}
	lines = append(lines, panelLine{text: "", style: muted})
	lines = append(lines, panelLine{text: "Link", style: s.sectionStyle()})

	transport := s.facts.Transport
	if s.devices.read && s.devices.transport != "" {
		transport = s.devices.transport
	}
	if transport == "" {
		transport = "unknown"
	}
	paired := s.facts.Paired
	if s.devices.read {
		paired = s.devices.paired
	}

	lines = append(lines, fieldLine("transport", transport))
	lines = append(lines, fieldLine("paired", yesNo(paired)))
	if s.devices.read {
		lines = append(lines, fieldLine("registered", yesNo(s.devices.registered)))
	} else {
		lines = append(lines, fieldLine("registered", "not read yet"))
	}

	muse := s.facts.MuseName
	if s.devices.read && s.devices.museName != "" {
		muse = s.devices.museName
	}
	if muse == "" {
		muse = "— none: no Muse is paired"
	}
	lines = append(lines, fieldLine("muse", muse))
	lines = append(lines, dropinField(s.dropinDir))
	lines = append(lines, identityField(), storeField())

	switch {
	case !s.devices.read:
		lines = append(lines, fieldLine("node id", "not read yet"))
	case s.devices.nodeID != "":
		lines = append(lines, fieldLine("node id", s.devices.nodeID))
	case transport == "mock":
		lines = append(lines, fieldLine("node id", "— none: mock Link has no pairing identity"))
	default:
		lines = append(lines, fieldLine("node id", "not reported by muse-core"))
	}
	if s.devices.read && s.devices.detail != "" {
		lines = append(lines, fieldLine("detail", s.devices.detail))
	}

	// The transport qualifier. This is the same rule as the mock qualifier: a
	// number answered by the mock transport may never read as a device result.
	switch {
	case transport == "mock":
		lines = append(lines, panelLine{
			style: warnStyle,
			text: "mock Link — no gadget and no live Muse are involved: the health below is this " +
				"host's, answered by muse-core's mock transport, not read from a device.",
		})
	case s.devices.read && s.devices.registered:
		lines = append(lines, panelLine{
			style: muted,
			text:  "registered — these values are served through the Link SDK for the paired Muse.",
		})
	case s.devices.read:
		lines = append(lines, panelLine{
			style: warnStyle,
			text: "real transport, not registered — the health below comes from this host's " +
				"muse-core, not from a gadget.",
		})
	}

	if s.devices.statusErr != nil {
		lines = append(lines, panelLine{text: "", style: muted})
		if s.devices.stale {
			lines = append(lines, s.boxLines(
				"refreshing link/status failed: "+s.devices.statusErr.Error()+
					". The Link values above are from the last successful read, not from this one.",
				width)...)
		} else {
			lines = append(lines, s.boxLines(
				"link/status did not answer: "+s.devices.statusErr.Error()+
					". Transport and pairing above are from the launch handshake; anything only a "+
					"fresh read supplies is marked not read. Press alt+d to read again.",
				width)...)
		}
	}

	lines = append(lines, panelLine{text: "", style: muted})
	lines = append(lines, panelLine{text: "Device health · device.health", style: s.sectionStyle()})
	switch {
	case !s.devices.read:
		lines = append(lines, panelLine{
			text:  "not read yet — no device.health reply has arrived in this session",
			style: muted,
		})
	case s.devices.healthErr != nil && s.devices.health == nil:
		// A first read that failed has no values to keep: the reason is the whole
		// answer, and no health row may stand in for a device that was not read.
		lines = append(lines, s.boxLines(
			"device.health did not answer: "+s.devices.healthErr.Error()+
				". No health numbers are shown, because none were read. Press alt+d to read again.",
			width)...)
	default:
		// The values are drawn first and the failed refresh is stated after them:
		// a stale number with its reason beats a blank panel.
		lines = append(lines, s.healthLines(s.devices.health)...)
		if s.devices.healthErr != nil {
			lines = append(lines, panelLine{text: "", style: muted})
			lines = append(lines, s.boxLines(
				"refreshing device.health failed: "+s.devices.healthErr.Error()+
					". The health numbers above are from the last successful read, not from this one.",
				width)...)
		}
	}
	return lines
}

// healthLines renders the device.health payload field by field. A field the core
// did not report says so; nothing is substituted for it.
func (s *Surfaces) healthLines(h map[string]any) []panelLine {
	lines := []panelLine{fieldLine("hostname", orNotReported(deviceString(h, "hostname")))}
	lines = append(lines, fieldLine("version", orNotReported(deviceString(h, "version"))))
	if secs, ok := deviceNumber(h, "uptime_s"); ok {
		lines = append(lines, fieldLine("uptime", humanUptime(secs)))
	} else {
		lines = append(lines, fieldLine("uptime", "not reported"))
	}
	if load, ok := DeviceField(h, "load"); ok {
		lines = append(lines, fieldLine("load 1/5/15", floatList(load)))
	} else {
		lines = append(lines, fieldLine("load 1/5/15", "not reported"))
	}
	lines = append(lines, fieldLine("memory", memoryPair(h)))
	lines = append(lines, fieldLine("disk", sizePair(h, "disk_gb", "GB")))
	if c, ok := numberFloat(mustField(h, "temperature_c")); ok {
		lines = append(lines, fieldLine("temperature", fmt.Sprintf("%.1f%s", c, s.degreeUnit())))
	} else {
		lines = append(lines, fieldLine("temperature", "not reported"))
	}
	return lines
}

// settingsLines renders the hamburger's Settings panel. Everything on it is a
// fact this client holds or a control it really has; a control it does not have
// is named as missing rather than drawn as if it worked.
func (s *Surfaces) settingsLines(sf surface) []panelLine {
	lines := []panelLine{{text: "", style: muted}, {text: "Connection", style: s.sectionStyle()}}
	core := "connected over ACP stdio"
	if !s.facts.Connected {
		core = "not connected — no core has answered initialize in this session"
	}
	lines = append(lines, fieldLine("core", core))
	transport := s.facts.Transport
	if transport == "" {
		transport = "unknown"
	}
	lines = append(lines, fieldLine("transport", transport))
	lines = append(lines, fieldLine("paired", yesNo(s.facts.Paired)))
	if s.facts.MuseName != "" {
		lines = append(lines, fieldLine("muse", s.facts.MuseName))
	} else {
		lines = append(lines, fieldLine("muse", "— none: no Muse is paired"))
	}
	if s.facts.SessionID != "" {
		lines = append(lines, fieldLine("session", shortID(s.facts.SessionID)+s.ellipsis()))
	}

	lines = append(lines, panelLine{text: "", style: muted})
	lines = append(lines, panelLine{text: "Appearance", style: s.sectionStyle()})
	lines = append(lines, fieldLine("theme", s.themeNote))

	lines = append(lines, s.diagnosticsLines(s.diagnostics, s.diagnosticsWhere)...)

	lines = append(lines, panelLine{text: "", style: muted})
	lines = append(lines, panelLine{text: "Keys", style: s.sectionStyle()})
	for _, entry := range RailEntries() {
		lines = append(lines, fieldLine("alt+"+string(entry.Key), entry.Title))
	}
	lines = append(lines, fieldLine("ctrl+p", "pin open chat"))
	lines = append(lines, fieldLine("p (Spaces panel)", "pin selected space"))
	lines = append(lines, fieldLine("alt+e", "expand spaces section"))
	lines = append(lines, fieldLine("alt+a", "expand side chats section"))
	return lines
}

// PinnedSpaces is what the sidebar's spaces block can honestly say. With no
// relay snapshot it is the spaces this client knows about, which is none
// until Link can list them; with one, it is the verified snapshot's titles.
// It returns lines rather than data so a shell cannot render an empty block
// by accident.
func (s *Surfaces) PinnedSpaces(width int) []string {
	if width <= 0 {
		width = 24
	}
	sf := surfaceByID(SurfaceSpaces)
	lines := []string{"spaces"}
	if s.relay != nil && s.relay.Snapshot != nil && len(s.relay.Snapshot.Spaces) > 0 {
		for _, sp := range s.relay.Snapshot.Spaces {
			lines = append(lines, "• "+sp.Title)
		}
		return wrapAll(lines, width)
	}
	if s.State(SurfaceSpaces) == PanelReady {
		for _, it := range s.items[SurfaceSpaces] {
			lines = append(lines, "• "+it.Title)
		}
		return wrapAll(lines, width)
	}
	lines = append(lines, "— none pinned: Link cannot list Muse spaces yet ("+sf.bead+")")
	return wrapAll(lines, width)
}

// wrapAll wraps plain strings to width, for callers outside the panel renderer.
func wrapAll(lines []string, width int) []string {
	var out []string
	for _, line := range lines {
		out = append(out, wrapText(line, width, width)...)
	}
	return out
}

// -- line fitting -----------------------------------------------------------

// renderLines wraps and styles each line. Wrapping happens on plain text so no
// line can exceed width and no style escape is ever cut in half.
func renderLines(lines []panelLine, width int) string {
	var out []string
	for _, ln := range lines {
		if ln.raw {
			out = append(out, ln.text)
			continue
		}
		hanging := ln.hanging
		if hanging >= width {
			hanging = 0
		}
		prefix := ln.prefix
		if lipgloss.Width(prefix) >= width {
			prefix, hanging = "", 0
		}
		first := width - lipgloss.Width(prefix)
		wrapped := wrapText(ln.text, first, width-hanging)
		for i, piece := range wrapped {
			switch {
			case i == 0:
				piece = prefix + piece
			case hanging > 0:
				piece = strings.Repeat(" ", hanging) + piece
			}
			out = append(out, ln.style.Render(piece))
		}
	}
	return strings.Join(out, "\n")
}

// boxLines renders text as a bordered block exactly width columns wide — the
// panel's way of saying "this is a statement, not content".
func (s *Surfaces) boxLines(text string, width int) []panelLine {
	inner := width - 4 // two border columns and one padding column a side
	if inner < 4 {
		inner = 4
	}
	box := s.boxStyle().Render(strings.Join(wrapText(monoProse(s.tier, text), inner, inner), "\n"))
	lines := make([]panelLine, 0, len(strings.Split(box, "\n")))
	for _, line := range strings.Split(box, "\n") {
		// Already fitted and already styled: wrapping it again would count the
		// border and the escape sequences as content and break the box.
		lines = append(lines, panelLine{text: line, raw: true})
	}
	return lines
}

// wrapText breaks plain text so the first line is at most first columns and the
// rest at most rest columns. A word wider than the limit is hard-split: an id, a
// path or a hash must never run past the edge of the panel.
func wrapText(text string, first, rest int) []string {
	if first < 1 {
		first = 1
	}
	if rest < 1 {
		rest = 1
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}
	hardLimit := first
	if rest < hardLimit {
		hardLimit = rest
	}
	var out []string
	cur, curWidth, limit := "", 0, first
	for _, word := range words {
		for _, piece := range splitWord(word, hardLimit) {
			w := lipgloss.Width(piece)
			switch {
			case curWidth == 0:
				cur, curWidth = piece, w
			case curWidth+1+w > limit:
				out = append(out, cur)
				cur, curWidth, limit = piece, w, rest
			default:
				cur += " " + piece
				curWidth += 1 + w
			}
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// splitWord breaks a word that cannot fit one line into pieces of at most limit
// columns. It splits on runes and measures with lipgloss.Width so a wide rune is
// never split across lines.
func splitWord(word string, limit int) []string {
	if lipgloss.Width(word) <= limit {
		return []string{word}
	}
	var out []string
	var cur strings.Builder
	curWidth := 0
	for _, r := range word {
		w := lipgloss.Width(string(r))
		if curWidth+w > limit && curWidth > 0 {
			out = append(out, cur.String())
			cur.Reset()
			curWidth = 0
		}
		cur.WriteRune(r)
		curWidth += w
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// fieldLine renders one label/value row of a panel: the label in a fixed column,
// the value beside it, and later lines of a long value indented under the value
// column rather than under the label.
func fieldLine(label, value string) panelLine {
	const labelWidth = 13
	prefix := "  " + label + strings.Repeat(" ", max(labelWidth-len(label), 1))
	return panelLine{
		prefix:  prefix,
		text:    value,
		hanging: lipgloss.Width(prefix),
	}
}

// -- small value helpers ----------------------------------------------------

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func orNotReported(v string) string {
	if v == "" {
		return "not reported"
	}
	return v
}

// DeviceField resolves one field from a reply. It is the same resolver the
// transcript uses: muse-core answers every device.* call in one normalised
// envelope, {ok, method, payload, error}, and the payload is where a command's
// own fields live.
func mustField(out map[string]any, key string) any {
	v, _ := DeviceField(out, key)
	return v
}

func numberFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// floatList renders a JSON array of numbers as a compact list.
func floatList(v any) string {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return "not reported"
	}
	parts := make([]string, 0, len(list))
	for _, item := range list {
		n, ok := numberFloat(item)
		if !ok {
			parts = append(parts, "?")
			continue
		}
		parts = append(parts, fmt.Sprintf("%.2f", n))
	}
	return strings.Join(parts, " ")
}

// sizePair renders a {total, available|free} pair the way the payload reports it,
// with the unit the payload's key names.
func sizePair(h map[string]any, key, unit string) string {
	m, ok := mustField(h, key).(map[string]any)
	if !ok {
		return "not reported"
	}
	total, okTotal := numberFloat(m["total"])
	used, okUsed := numberFloat(m[firstPresent(m, "available", "free")])
	if !okTotal {
		return "not reported"
	}
	if okUsed {
		return fmt.Sprintf("%.1f %s free of %.1f %s", used, unit, total, unit)
	}
	return fmt.Sprintf("%.1f %s total, split not reported", total, unit)
}

// memoryPair renders the {total, available} megabyte pair the health payload
// reports, in the units a person reads it in. It does its own GiB arithmetic
// rather than going through humanBytes, which stops at MiB.
func memoryPair(h map[string]any) string {
	m, ok := mustField(h, "memory_mb").(map[string]any)
	if !ok {
		return "not reported"
	}
	total, okTotal := numberFloat(m["total"])
	free, okFree := numberFloat(m["available"])
	if !okTotal {
		return "not reported"
	}
	gib := func(mb float64) string { return fmt.Sprintf("%.1f GiB", mb/1024) }
	if okFree {
		return gib(free) + " free of " + gib(total)
	}
	return gib(total) + " total, free memory not reported"
}

func firstPresent(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return k
		}
	}
	return keys[0]
}

// humanUptime renders a second count as a two-part duration, so a large number of
// seconds never has to fit on its own.
func humanUptime(seconds int) string {
	if seconds < 0 {
		seconds = 0
	}
	days := seconds / 86400
	hours := (seconds % 86400) / 3600
	minutes := (seconds % 3600) / 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

// ellipsis is the truncation mark for this tier. The glyph table already carries
// "…" and its "..." fallback, so the panel asks for it rather than pasting the
// unicode form into a sentence (the defect class swarm-mueb found).
func (s *Surfaces) ellipsis() string {
	return s.chrome.glyphs.Text(GlyphEllipsis)
}

// degreeUnit is the temperature unit in the form the tier can draw. The degree
// sign is copy rather than a state glyph, so it is not in the fold table: mono
// prints "C" and says what it means without a symbol a dumb terminal mangles.
func (s *Surfaces) degreeUnit() string {
	if s.tier == TierMono {
		return " C"
	}
	return " °C"
}

// monoProse folds a sentence to ASCII for the mono tier and leaves it alone at
// every other tier: the copy keeps its typography, the mono frame keeps the
// tier's ASCII promise (swarm-mueb).
func monoProse(tier Tier, text string) string {
	if tier == TierMono {
		return monoText(text)
	}
	return text
}

// panelTitleStyle is the panel's title: emphasis on the accent role, resolved
// from the panel's own tier. It is a method rather than a package-level style
// because a package-level one freezes whatever tier the process detected at
// start - the defect that kept a rounded box in monochrome frames (swarm-erj.71).
func (s *Surfaces) panelTitleStyle() lipgloss.Style {
	return s.chrome.tokens.EmphasisStyle(RoleAccent)
}

// sectionStyle is a second-level heading inside a panel. It takes its emphasis
// from body ink rather than a second hue, so the hierarchy is weight and a
// reader without colour still sees a heading.
func (s *Surfaces) sectionStyle() lipgloss.Style {
	return s.chrome.tokens.EmphasisStyle(RoleInk)
}

// boxStyle is the panel's statement box at the panel's tier: rounded corners are
// chrome for the colour tiers, and ASCII for mono (borderFor already draws that
// distinction for the rest of the UI).
func (s *Surfaces) boxStyle() lipgloss.Style {
	box := lipgloss.NewStyle().Border(borderFor(s.tier)).Padding(0, 1)
	if s.chrome.tokens.Tier().HasColour() {
		// Attention that is not a failure: the same role the panel's warning
		// words carry, instead of a colour number written here.
		box = box.BorderForeground(s.chrome.tokens.Colour(RoleWarn))
	}
	return box
}
