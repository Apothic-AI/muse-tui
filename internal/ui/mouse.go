package ui

// Mouse (swarm-7x2p): the shell's one pointer model.
//
// A decision reversed, and why it is written down twice. On 2026-12-02
// (swarm-iocg) this app was deliberately keyboard-only: bare letters belong to
// the composer, every surface key is alt+<key>, and a structural test
// (pointer_test.go) failed if any surface wired a mouse message, so "no mouse"
// could not decay into an accident. On 2026-12-09 Tom overrode that from direct
// use of the app - "I also noticed I couldn't click anything. Let's ensure it
// supports mouse interactions." - so the guard now asserts the opposite: the
// pointer is shell-wide, and every clickable still has a key.
//
// Two rules keep the reversal from becoming a second, partial pointer path:
//
//   - ONE pointer model, never per-screen. Regions are derived in the same pass
//     that draws the frame (shell.go composeFrame), so a click cannot point at a
//     row the frame is not drawing, and a resize moves the regions with the
//     layout rather than leaving coordinates behind.
//   - A click mirrors a key path. Every region below names the key, the typed
//     command or the menu it stands in for, and dispatches by building the same
//     Bubble Tea message the keyboard would deliver - so a click can never
//     reach a code path a key does not, and the keyboard keeps working exactly
//     as it did (see clickKeyPaths, and TestEveryClickHasAKeyboardPath).
//
// Cell motion, not all motion. tea.WithMouseCellMotion reports presses,
// releases and the wheel; all-motion would additionally report every pointer
// movement over the window. Nothing here draws a hover or pressed state - the
// frame has no such state to show, and the keyboard-only goldens must stay
// byte-identical - so the cheaper reporting is the honest one. If a hover state
// is ever drawn, it needs a golden per tier and a switch to all-motion in the
// same commit; TestPointerIsShellWide keeps the option list from changing
// quietly.

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// RegionKind says what a click at a rectangle does. The scroll kinds are hit
// only by the wheel; every other kind is a click target.
type RegionKind int

const (
	RegionNone RegionKind = iota
	// RegionRail is one icon-rail entry (or the hamburger at its foot).
	RegionRail
	// RegionChat is one recorded chat row in the column.
	RegionChat
	// RegionNewChat is the "+ new" control in the column's header.
	RegionNewChat
	// RegionSearchField is the column's search row.
	RegionSearchField
	// RegionArchivedMenu is the "menu: archived (n)" row.
	RegionArchivedMenu
	// RegionChatMenuItem is one row of the per-chat menu.
	RegionChatMenuItem
	// RegionComposer focuses the message box.
	RegionComposer
	// RegionSend is the send/stop control at the end of the control line.
	RegionSend
	// RegionPermissionOption is one option row of an approval card.
	RegionPermissionOption
	// RegionWizardKey is a key word in the wizard's footer ("enter", "esc", "r").
	RegionWizardKey
	// RegionConversation and RegionChats are the wheel's two columns.
	RegionConversation
	RegionChats
	// The voice-call strip buttons (swarm-rcmc.2). Each mirrors its /call
	// slash command through runCallCmd, the same dispatch the typed path
	// uses, so a click never invents a second behaviour.
	RegionCallStart
	RegionCallEnd
	RegionCallMute
	RegionCallDevices
	// RegionSpace is one space row in the column; RegionSpacePin/RegionChatPin
	// are the two-column pin targets at a row's right end; RegionSectionToggle
	// is a spaces/chats fold marker row (id "spaces" or "chats").
	RegionSpace
	RegionSpacePin
	RegionChatPin
	RegionSectionToggle
)

// clickKeyPaths names the keyboard path every clickable region stands in for.
// The mouse is additive: a region with no keyboard path would be the one
// affordance a keyboard user cannot reach, which design-system 13 forbids, so
// TestEveryClickHasAKeyboardPath fails when a kind is added without saying what
// a person would press instead.
var clickKeyPaths = map[RegionKind]string{
	RegionRail:             "alt+<rail key> (RailEntries), the same key the rail's own navigation uses",
	RegionChat:             "/open <chat id> (and, for a chat already open, alt+c)",
	RegionNewChat:          "ctrl+n",
	RegionSearchField:      "ctrl+f",
	RegionArchivedMenu:     "ctrl+r",
	RegionChatMenuItem:     "ctrl+o opens the menu, up/down select, enter runs it",
	RegionComposer:         "the composer always holds the keyboard, so there is nothing to press",
	RegionSend:             "enter",
	RegionPermissionOption: "up/down select an option, enter answers it",
	RegionWizardKey:        "enter / esc / r, the words the wizard's own footer names",
	RegionConversation:     "pgup / pgdown scroll the conversation",
	RegionChats:            "ctrl+u / ctrl+d scroll the chats column",
	RegionCallStart:        "/call start",
	RegionCallEnd:          "/call end",
	RegionCallMute:         "/call mute (and /call unmute while muted)",
	RegionCallDevices:      "/call devices",
	RegionSpace:            "alt+s opens Spaces; j/k select the space, o opens it",
	RegionSpacePin:         "p in the Spaces panel (alt+s) pins the selected space",
	RegionChatPin:          "ctrl+p pins the open chat, ctrl+o menu Pin pins another",
	RegionSectionToggle:    "alt+e folds spaces, alt+a folds side chats",
}

// Region is one clickable (or scrollable) rectangle in screen cells, with the
// origin at the terminal's top-left corner.
type Region struct {
	Kind RegionKind
	// ID carries the payload: a surface id, a chat id, a menu or option index,
	// or a footer key word.
	ID   string
	X, Y int
	W, H int
}

// Contains reports whether the cell is inside the rectangle.
func (r Region) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// rowHit is what a block builder reports: the row it drew (relative to the
// block's first row) and what a click there would mean. x and w are relative to
// the block and default to the whole row when w is zero.
type rowHit struct {
	row  int
	kind RegionKind
	id   string
	x, w int
}

// regions is the hit map for the frame that View is about to draw. It is
// computed by the same pass (composeFrame) that composes the frame, so the two
// cannot disagree after a resize.
func (m Model) regions() []Region {
	_, regs := m.composeFrame()
	return regs
}

// regionAt finds the click target at a cell. Region kinds are checked before the
// two scroll columns, because the wheel regions cover their whole pane and would
// otherwise swallow every click inside them.
func (m Model) regionAt(x, y int) (Region, bool) {
	regs := m.regions()
	// Pin and section-toggle targets sit inside chat/space rows (the last two
	// columns, or a marker row) and must win over the row beneath them.
	for i := range regs {
		r := regs[i]
		if (r.Kind == RegionSpacePin || r.Kind == RegionChatPin || r.Kind == RegionSectionToggle) && r.Contains(x, y) {
			return r, true
		}
	}
	var scroll *Region
	for i := range regs {
		r := regs[i]
		if !r.Contains(x, y) {
			continue
		}
		switch r.Kind {
		case RegionConversation, RegionChats:
			if scroll == nil {
				scroll = &regs[i]
			}
		default:
			return r, true
		}
	}
	if scroll != nil {
		return *scroll, true
	}
	return Region{}, false
}

// handleMouse routes a pointer message. Clicks dispatch by building the key
// message or calling the handler the keyboard uses, never by reaching into state
// a key could not reach.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.quitting {
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		return m.scrollWheel(msg)
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	reg, ok := m.regionAt(msg.X, msg.Y)
	if !ok {
		return m, nil
	}
	switch reg.Kind {
	case RegionRail:
		return m.clickRail(reg.ID)
	case RegionChat:
		return m.clickChat(reg.ID)
	case RegionSpace:
		return m.clickSpace(reg.ID)
	case RegionSpacePin:
		m.toggleSpacePin(reg.ID)
		return m, nil
	case RegionChatPin:
		m.toggleChatPin(reg.ID)
		return m, nil
	case RegionSectionToggle:
		if reg.ID == "spaces" {
			m.spacesExpanded = !m.spacesExpanded
		} else {
			m.chatsExpanded = !m.chatsExpanded
		}
		m.render()
		return m, nil
	case RegionNewChat:
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	case RegionSearchField:
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
	case RegionArchivedMenu:
		return m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	case RegionChatMenuItem:
		i, err := strconv.Atoi(reg.ID)
		if err != nil {
			return m, nil
		}
		m.menu.cursor = clamp(i, 0, len(chatMenuItems)-1)
		m.applyMenu()
		return m, nil
	case RegionComposer:
		// The composer holds the keyboard already; a click states the intent and
		// guarantees focus, without moving the text cursor to a guessed column.
		if !m.input.Focused() {
			m.input.Focus()
		}
		return m, nil
	case RegionSend:
		return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	case RegionPermissionOption:
		i, err := strconv.Atoi(reg.ID)
		if err != nil || m.permission == nil || i < 0 || i >= len(m.permission.req.Options) {
			return m, nil
		}
		m.permission.cursor = i
		return m, m.answerSelected()
	case RegionCallStart:
		return m, m.runCallCmd([]string{"start"})
	case RegionCallEnd:
		return m, m.runCallCmd([]string{"end"})
	case RegionCallMute:
		if m.callState().mutedUser {
			return m, m.runCallCmd([]string{"unmute"})
		}
		return m, m.runCallCmd([]string{"mute"})
	case RegionCallDevices:
		return m, m.runCallCmd([]string{"devices"})
	case RegionWizardKey:
		if key, ok := wizardKeyMsg(reg.ID); ok {
			return m.Update(key)
		}
		return m, nil
	}
	return m, nil
}

// clickRail opens the panel a rail entry names, through the same alt+<key>
// message the keyboard sends, so the surface host and the rail's active marker
// stay in step exactly as they do for a key.
func (m Model) clickRail(id string) (tea.Model, tea.Cmd) {
	key, ok := railKeyFor(id)
	if !ok {
		return m, nil
	}
	return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}, Alt: true})
}

// clickSpace opens the Spaces panel at the clicked space: the panel owns
// j/k/o, so the click selects that slug there first (swarm-pkutq).
func (m Model) clickSpace(slug string) (tea.Model, tea.Cmd) {
	if m.surfaces != nil && m.surfaces.relay != nil && m.surfaces.relay.Snapshot != nil {
		for i, sp := range m.surfaces.relay.Snapshot.Spaces {
			if sp.Slug == slug {
				m.surfaces.relaySel = i
				break
			}
		}
	}
	if m.panel == string(SurfaceSpaces) && m.surfacesOpen() {
		return m, nil
	}
	return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}, Alt: true})
}

// clickChat opens a recorded chat. Switching is refused while a turn is in
// flight: one ACP session is one chat, and moving the id under a running prompt
// would answer in the wrong place.
func (m Model) clickChat(id string) (tea.Model, tea.Cmd) {
	if id == "" {
		return m, nil
	}
	if id == m.sessionID {
		m.panel = string(SurfaceChats)
		return m, nil
	}
	if m.loadSession == nil {
		m.say("this chat cannot be opened: no muse-core is connected")
		return m, nil
	}
	if m.working || m.permission != nil {
		m.say("Muse is working in this chat - finish or cancel the turn before opening another")
		return m, nil
	}
	return m, m.openChatCmd(id)
}

// scrollColumnAt finds the wheel's column at a cell, ignoring click targets.
func (m Model) scrollColumnAt(x, y int) (Region, bool) {
	for _, r := range m.regions() {
		if r.Kind != RegionChats && r.Kind != RegionConversation {
			continue
		}
		if r.Contains(x, y) {
			return r, true
		}
	}
	return Region{}, false
}

// scrollWheel scrolls the column under the pointer. The conversation's scroll
// is the viewport's own (the same state pgup/pgdown move); the chats column has
// a list offset because its rows are not a viewport.
func (m Model) scrollWheel(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	delta := 3
	if msg.Button == tea.MouseButtonWheelUp {
		delta = -delta
	}
	// Which column the wheel is over is a question about geometry, not about
	// which control is under the pointer: a chat row is a click target, and the
	// wheel over it must still scroll the list it belongs to.
	if reg, ok := m.scrollColumnAt(msg.X, msg.Y); ok && reg.Kind == RegionChats {
		m.scrollChats(delta)
		return m, nil
	}
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	// The wheel and pgup/pgdown share this viewport, so they share the rule that
	// decides whether the frame follows new output.
	m.scrollDetached = !m.viewport.AtBottom()
	return m, cmd
}

// scrollChats moves the side-chat list by delta rows, clamped so the column
// never scrolls past its own content. The main chat stays pinned: it is the
// column's fixed row by design, not the head of the scroll.
func (m *Model) scrollChats(delta int) {
	n := 0
	for _, e := range m.filteredChats() {
		if !e.Main {
			n++
		}
	}
	next := clamp(m.chatsOffset+delta, 0, max(n-1, 0))
	if next == m.chatsOffset {
		return
	}
	m.chatsOffset = next
	m.render()
}

// railKeyFor is the alt+<key> a rail entry answers to. RailEntries is the one
// table that maps a surface to its key, so the pointer does not keep a second
// copy of it.
func railKeyFor(id string) (rune, bool) {
	for _, e := range RailEntries() {
		if string(e.ID) == id {
			return e.Key, true
		}
	}
	return 0, false
}

// wizardKeyMsg turns a key word in the wizard's footer into the message that
// word names. The list is deliberately short: only words the footer uses as
// actions, never prose.
func wizardKeyMsg(word string) (tea.KeyMsg, bool) {
	switch word {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}, true
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}, true
	case "r":
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}}, true
	}
	return tea.KeyMsg{}, false
}

// approvalOptionIndex reads an option row of an approval card back to its
// option number. It reads the drawn line ("  2) Allow once (allow_once)") rather
// than rebuilding the card's row arithmetic, so the click cannot drift from the
// card: the marker is the card's own.
func approvalOptionIndex(line string) (int, bool) {
	s := strings.TrimSpace(ansi.Strip(line))
	s = strings.TrimPrefix(s, "> ")
	s = strings.TrimSpace(s)
	close := strings.Index(s, ") ")
	if close <= 0 {
		return 0, false
	}
	n, err := strconv.Atoi(s[:close])
	if err != nil || n < 1 {
		return 0, false
	}
	return n - 1, true
}

// wizardFooterRegions maps the action words in the wizard's footer onto the rows
// the viewport is showing. It reads the drawn line rather than the step's facts,
// because each step words its own footer and a second table of them would drift.
func (m Model) wizardFooterRegions(x, y, w, h int, vpOffset int) []Region {
	block := m.wizard
	if block == nil || block.lines == 0 {
		return nil
	}
	last := block.at + block.lines - 1
	if last < 0 || last >= len(m.messages) {
		return nil
	}
	rows := m.messageRows(w)
	row := rows[last] - vpOffset
	if row < 0 || row >= h {
		return nil
	}
	line := ansi.Strip(m.messages[last])
	var regs []Region
	for _, tok := range footerKeyWords(line) {
		regs = append(regs, Region{
			Kind: RegionWizardKey,
			ID:   tok.word,
			X:    x + tok.col,
			Y:    y + row,
			W:    tok.width,
			H:    1,
		})
	}
	return regs
}

// footerToken is one action word found in a footer line and where it sits.
type footerToken struct {
	word  string
	col   int
	width int
}

// footerKeyWords finds the action words a footer names, at word boundaries, with
// the column each starts at in the drawn (ANSI-stripped) line.
func footerKeyWords(line string) []footerToken {
	var out []footerToken
	for _, word := range []string{"enter", "esc", "r"} {
		for from := 0; from < len(line); {
			i := strings.Index(line[from:], word)
			if i < 0 {
				break
			}
			start := from + i
			end := start + len(word)
			if isWordStart(line, start) && isWordEnd(line, end) {
				out = append(out, footerToken{
					word:  word,
					col:   ansi.StringWidth(line[:start]),
					width: ansi.StringWidth(line[start:end]),
				})
			}
			from = end
		}
	}
	return out
}

func isWordStart(s string, i int) bool {
	if i == 0 {
		return true
	}
	return !isWordByte(s[i-1])
}

func isWordEnd(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	return !isWordByte(s[i])
}

func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
