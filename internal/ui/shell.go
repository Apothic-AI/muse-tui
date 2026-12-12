package ui

// The shell is the replica frame from docs/planning.md section 6: a narrow icon
// rail on the left, a chats column beside it, and the conversation to the
// right. It owns navigation and layout only — the conversation body is a
// separate bead.
//
// Two rules shape everything here.
//
//   - Nothing is clipped without saying so. Every line the shell lays out is
//     truncated with an ellipsis or wrapped; the transcript is hard-wrapped to
//     the pane width, so a long line loses no text. A narrow terminal is a
//     layout change, not a silent data loss.
//   - No pane is ever zero-width or zero-height. Below the full-layout
//     threshold the chats column collapses to the rail; the conversation keeps
//     at least one column and every block is padded or clipped to exactly the
//     height it was given.

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/chats"
)

// Layout thresholds, named because a reader of the code (and the tests) needs
// to know where the layout changes:
//
//   - width >= FullFrom (80): rail + chats column + conversation. 80 is the
//     narrowest conventional full terminal, and leaves the conversation 39
//     columns after the rail (9) and the column (30).
//   - RailOnlyFrom (24) <= width < FullFrom: the chats column collapses to the
//     rail alone; the conversation takes the rest.
//   - width < RailOnlyFrom: the rail collapses too, leaving the conversation
//     at least one column. Nothing here can produce a zero-width pane.
//
// The numbers themselves are defined in tokens.go (swarm-erj.70). These are
// re-exports, kept because the shell's own code and its tests read them by these
// names; there is exactly one definition and it is the token file's.
const (
	RailWidth       = ThresholdRailWidth
	ChatsWidth      = ThresholdChatsWidth
	FullFrom        = ThresholdFullFrom
	RailOnlyFrom    = ThresholdRailOnlyFrom
	minConversation = 1
)

// Layout is the horizontal split of one render.
type Layout struct {
	Width int
	// Rail, Chats and Conversation are pane widths in columns. Chats is 0 when
	// the column is collapsed; Rail is 0 only in a terminal too narrow for it.
	Rail, Chats, Conversation int
	Collapsed                 bool
}

// ComputeLayout splits width columns into the shell's panes. The return value
// always has Conversation >= 1.
func ComputeLayout(width int) Layout {
	if width <= 0 {
		width = FullFrom
	}
	l := Layout{Width: width}
	if width < RailOnlyFrom {
		l.Collapsed = true
		l.Conversation = max(width, minConversation)
		return l
	}
	l.Rail = RailWidth
	if width >= FullFrom {
		l.Chats = ChatsWidth
	} else {
		l.Collapsed = true
	}
	gutters := 1 // divider after the rail
	if l.Chats > 0 {
		gutters++ // and between column and conversation
	}
	l.Conversation = max(width-l.Rail-l.Chats-gutters, minConversation)
	return l
}

// layoutFor splits width, honouring a user collapse of the chats column. The
// automatic thresholds are ComputeLayout's; this only ever removes the column
// the user asked to put away.
func layoutFor(width int, collapsed bool) Layout {
	l := ComputeLayout(width)
	if collapsed && l.Chats > 0 {
		l.Chats = 0
		l.Collapsed = true
		l.Conversation = max(width-l.Rail-1, minConversation)
	}
	return l
}

// line is one plain block line and the style to paint it with once it has been
// laid out. A nil style means the block's base style.
type line struct {
	text  string
	style *lipgloss.Style
}

// renderBlock lays out plain lines at exactly w×h cells. Text is ellipsis-
// truncated, never silently dropped, and every line is padded so neighbouring
// panes line up.
func renderBlock(ls []line, w, h int, base lipgloss.Style) string {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	out := make([]string, h)
	for i := range out {
		st := base
		text := ""
		if i < len(ls) {
			text = ls[i].text
			if ls[i].style != nil {
				st = *ls[i].style
			}
		}
		out[i] = st.Render(padRight(text, w, baseEllipsis))
	}
	return strings.Join(out, "\n")
}

// styledBlock lays out already-styled lines at exactly w×h cells and pads with
// base-coloured space. It is for content the transcript already coloured (the
// input box, the agent header), where re-styling the text would nest resets.
func styledBlock(ls []string, w, h int, base lipgloss.Style, tail string) string {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	out := make([]string, h)
	for i := range out {
		text := ""
		if i < len(ls) {
			text = ls[i]
		}
		text = ansi.Truncate(text, w, tail)
		if n := w - ansi.StringWidth(text); n > 0 {
			text += base.Render(strings.Repeat(" ", n))
		}
		out[i] = text
	}
	return strings.Join(out, "\n")
}

// baseEllipsis is the ASCII truncation mark. The shell's own truncation goes
// through Model.ell(), which asks the glyph table; this is the fallback for the
// few pure helpers that have no model to ask.
const baseEllipsis = "..."

// padRight pads s to w columns, ellipsis-truncating it when it is longer.
func padRight(s string, w int, tail string) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, tail)
	if n := w - ansi.StringWidth(s); n > 0 {
		s += strings.Repeat(" ", n)
	}
	return s
}

// fitWidth ellipsis-truncates s to w columns.
func fitWidth(s string, w int, tail string) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, tail)
}

// twoCols places right at the end of a w-column line, left-aligned text at the
// start, and truncates left when they cannot both fit.
func twoCols(left, right string, w int, tail string) string {
	gap := w - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return padRight(left, w, tail)
	}
	return left + strings.Repeat(" ", gap) + right
}

// clipToHeight trims s to h lines and pads it to h, so the frame never grows
// past the terminal or leaves a reader without the rows it promised.
func clipToHeight(s string, h int) string {
	if h < 1 {
		return ""
	}
	ls := strings.Split(s, "\n")
	if len(ls) > h {
		ls = ls[:h]
	}
	for len(ls) < h {
		ls = append(ls, "")
	}
	return strings.Join(ls, "\n")
}

// terminalSize is the size to lay out at: the last WindowSizeMsg, or a sane
// default before the first one arrives (and in tests).
func (m Model) terminalSize() (int, int) {
	w, h := m.width, m.height
	if w <= 0 {
		w = FullFrom
	}
	if h <= 0 {
		h = 24
	}
	return w, h
}

// resize recomputes the layout for the current terminal and sizes the pieces
// that live inside the conversation pane.
func (m *Model) resize() {
	w, h := m.terminalSize()
	m.layout = layoutFor(w, m.collapsed)
	paneH := max(h-1, 1) // one top bar row
	m.viewport.Width = m.layout.Conversation
	m.viewport.Height = max(paneH-7, 1)
	m.input.Width = max(m.layout.Conversation-4, 4)
	if m.surfaces != nil {
		m.surfaces.SetSize(m.layout.Conversation, max(paneH-1, 1))
	}
	m.render()
}

// transcript renders the conversation at width w. Every line is hard-wrapped to
// the pane, so a long message wraps instead of being clipped by the viewport.
func (m Model) transcript(w int) string {
	return strings.Join(m.transcriptLines(w), "\n")
}

// transcriptLines is the transcript as the rows it is drawn as: every message
// wrapped at the pane width, plus the trailing blank row. transcript() is its
// join, so a card's row on screen and its message index come from one wrapping
// (swarm-7x2p).
func (m Model) transcriptLines(w int) []string {
	lines := append(append([]string{}, m.messages...), "")
	if m.pending != "" {
		// m.styles, not the process default: the author line must be painted at the
		// tier this launch resolved, or a mono run inherits truecolor chrome.
		lines = append(lines, m.styles.assistant.Render("Muse")+"  "+m.pending)
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		// The width contract (width.go): word wrap, hard-break tokens that cannot
		// break, author line breaks and blank lines preserved. A long reply re-wraps
		// on resize rather than being clipped by the viewport.
		out = append(out, strings.Split(WrapBody(line, ContentWidth(w)), "\n")...)
	}
	return out
}

// shellView composes the frame: top bar, then rail | column | conversation.
func (m Model) shellView() string {
	frame, _ := m.composeFrame()
	return frame
}

// composeFrame is the shell's one layout pass: it composes the frame and the
// hit regions for that same frame, so a click can never point at a row the
// frame is not drawing and a resize moves both together (swarm-7x2p).
func (m Model) composeFrame() (string, []Region) {
	w, h := m.terminalSize()
	lay := layoutFor(w, m.collapsed)
	paneH := max(h-1, 1)
	const topBarRows = 1

	var blocks []string
	var regs []Region
	x := 0

	// addRows turns a block's own rows into screen cells. x is the block's left
	// column at the moment its rows are added, so the arithmetic can never drift
	// from the order the blocks are joined in.
	addRows := func(rows []rowHit, blockW int) {
		for _, r := range rows {
			if r.row < 0 || r.row >= paneH {
				continue
			}
			rw := r.w
			if rw <= 0 {
				rw = blockW
			}
			regs = append(regs, Region{
				Kind: r.kind, ID: r.id,
				X: x + r.x, Y: topBarRows + r.row, W: rw, H: 1,
			})
		}
	}

	if lay.Rail > 0 {
		text, rows := m.railPane(lay.Rail, paneH)
		addRows(rows, lay.Rail)
		blocks = append(blocks, text)
		x += lay.Rail
	}
	if lay.Chats > 0 {
		if lay.Rail > 0 {
			blocks = append(blocks, m.dividerBlock(paneH))
			x++
		}
		// The chats column's wheel target covers the pane; it is matched after
		// every click target, so a click on a row still lands on that row.
		chatX := x
		text, rows := "", []rowHit(nil)
		if m.searchActive() {
			// The search view replaces the chat list while it is open. It has no row
			// hits of its own yet (the rail row and ctrl+F are the way in and out),
			// so the column's wheel target is the only region over it.
			text = m.searchBlock(lay.Chats, paneH)
		} else {
			text, rows = m.chatsPane(lay.Chats, paneH)
		}
		addRows(rows, lay.Chats)
		regs = append(regs, Region{Kind: RegionChats, X: chatX, Y: topBarRows, W: lay.Chats, H: paneH})
		blocks = append(blocks, text)
		x += lay.Chats
	}
	if len(blocks) > 0 {
		blocks = append(blocks, m.dividerBlock(paneH))
		x++
	}
	// An open search takes the column's place. When the column is collapsed
	// (a narrow terminal) it takes the conversation pane's place instead: a
	// search key that drew nothing would be a key that does nothing, and the
	// search view must never be a pane with no width to draw in (swarm-dv5g).
	switch {
	case m.searchActive() && lay.Chats == 0:
		blocks = append(blocks, m.searchBlock(lay.Conversation, paneH))
		// An open surface takes the conversation pane's place. The conversation is
		// not rendered while it is closed away, and nothing about it is reset, so
		// closing the surface returns to the same session and the same transcript.
	case m.surfacesOpen():
		blocks = append(blocks, m.surfaceBlock(lay.Conversation, paneH))
	default:
		blocks = append(blocks, m.conversationBlock(lay.Conversation, paneH))
	}
	regs = append(regs, m.paneRegions(x, topBarRows, lay.Conversation, paneH)...)

	body := lipgloss.JoinHorizontal(lipgloss.Top, blocks...)
	return clipToHeight(m.topBar(w)+"\n"+body, h), onScreen(regs, w, h)
}

// onScreen drops regions the frame clipped away. A control that is not drawn is
// not clickable, so the hit map is clipped in the same pass as the frame.
func onScreen(regs []Region, w, h int) []Region {
	kept := regs[:0]
	for _, r := range regs {
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		if r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > h {
			continue
		}
		kept = append(kept, r)
	}
	return kept
}

// paneRegions is the conversation pane's hit map. Its row arithmetic mirrors
// conversationBlock's, and the two functions are kept together here for that
// reason: the composer and the control line sit at fixed offsets from the pane's
// foot, not at coordinates any terminal size hardcodes.
func (m Model) paneRegions(x, y, w, h int) []Region {
	regs := []Region{{Kind: RegionConversation, X: x, Y: y, W: w, H: h}}
	_, stripHits, stripH := m.callStripForPane(w, h, false)
	vh := max(h-7-stripH, 1)
	composerRow := 3 + vh + stripH
	controlRow := composerRow + 1
	if composerRow < h {
		regs = append(regs, Region{Kind: RegionComposer, X: x, Y: y + composerRow, W: w, H: 1})
	}
	if controlRow < h {
		// The send/stop control is the right end of the control line, so the
		// target is measured from the pane's right edge at every width.
		sendW := min(10, w)
		regs = append(regs, Region{Kind: RegionSend, X: x + w - sendW, Y: y + controlRow, W: sendW, H: 1})
	}
	if m.surfacesOpen() {
		// A surface holds this pane: its rows are the panel's, not the
		// transcript's, so the transcript's clickable rows are not on screen.
		// The call strip still renders at the foot of the surface pane
		// (swarm-rcmc.2, design section 10), so its buttons stay clickable
		// above the panel body.
		for _, hit := range stripHits {
			row := h - stripH + hit.row
			if row >= 0 && row < h {
				regs = append(regs, Region{Kind: hit.kind, ID: hit.id, X: x + hit.x, Y: y + row, W: hit.w, H: 1})
			}
		}
		return regs
	}
	for _, hit := range stripHits {
		row := 3 + vh + hit.row
		if row < h {
			regs = append(regs, Region{Kind: hit.kind, ID: hit.id, X: x + hit.x, Y: y + row, W: hit.w, H: 1})
		}
	}
	return append(regs, m.transcriptRegions(x, y+3, w, vh)...)
}

// transcriptRegions finds the transcript's clickable rows - approval-card
// options and the wizard's footer key words - on the rows the viewport is
// actually showing. The offset is the viewport's own, so a scrolled transcript
// keeps its targets on the rows the text moved to.
func (m Model) transcriptRegions(x, y, w, h int) []Region {
	offset := m.drawnScroll(w, h)
	rows := m.messageRows(w)
	at := func(msg int) (int, bool) {
		if msg < 0 || msg >= len(m.messages) {
			return 0, false
		}
		row := rows[msg] - offset
		if row < 0 || row >= h {
			return 0, false
		}
		return y + row, true
	}
	var regs []Region
	if m.permission != nil {
		card := m.permission
		for i, line := range m.permissionCardLines() {
			option, ok := approvalOptionIndex(line)
			if !ok {
				continue
			}
			row, visible := at(card.at + i)
			if !visible {
				continue
			}
			regs = append(regs, Region{Kind: RegionPermissionOption, ID: strconv.Itoa(option), X: x, Y: row, W: w, H: 1})
		}
	}
	if m.wizard != nil {
		regs = append(regs, m.wizardFooterRegions(x, y, w, h, offset)...)
	}
	return regs
}

// drawnScroll is the first transcript row the conversation pane is showing. It
// is the viewport's offset after the same bottom-pinning conversationBlock
// applies, so the pointer map and the drawn text agree.
func (m Model) drawnScroll(w, h int) int {
	vp := m.viewport
	vp.Width, vp.Height = w, h
	vp.SetContent(m.transcript(w))
	if !m.scrollDetached {
		vp.GotoBottom()
	}
	return vp.YOffset
}

// messageRows is the first drawn row of each transcript line, so a card that
// knows its message index can be found on screen.
func (m Model) messageRows(w int) []int {
	at := make([]int, len(m.messages)+1)
	for i, line := range m.messages {
		at[i+1] = at[i] + wrappedRows(line, w)
	}
	return at
}

// wrappedRows is how many screen rows one transcript line occupies at width w.
func wrappedRows(line string, w int) int {
	if w <= 0 || line == "" {
		return 1
	}
	return len(strings.Split(WrapBody(line, w), "\n"))
}

// surfaceFacts is what this launch knows about its connection, in the form the
// surfaces state it: the same truth the top bar shows, not a second guess.
func (m Model) surfaceFacts() SessionFacts {
	return SessionFacts{
		SessionID: m.sessionID,
		Transport: m.transport,
		Paired:    m.paired,
		MuseName:  m.museName,
		Connected: m.client != nil,
	}
}

// surfacesOpen reports whether a surface is holding the conversation pane.
func (m Model) surfacesOpen() bool {
	return m.surfaces != nil && m.surfaces.Current() != SurfaceChats
}

// handleSurfaceKey routes rail keys and Esc to the surface host. It reports
// whether the key belonged to the surfaces; when it did, the rail's active
// marker is brought back in step with the panel that is actually open, so the
// shell's copy and the surface host can never disagree.
func (m *Model) handleSurfaceKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.surfaces == nil {
		return false, nil
	}
	// The relay panels own three bare keys (j/k/o, r) while they hold the pane.
	// They are tried before the rail so a letter works without alt, which is
	// safe here because a surface holding the pane means the composer is not
	// receiving text.
	if handled, cmd := m.handleRelayKey(msg); handled {
		return true, cmd
	}
	handled, cmd := m.surfaces.HandleKey(msg)
	if !handled {
		return false, nil
	}
	m.panel = string(m.surfaces.Current())
	// Opening a relay panel reads the synced tree at once: the panel states the
	// age of what it is about to draw, so it must not draw a stale view that
	// happened to be in memory from a previous visit.
	if m.relayHost != nil && relaySurface(m.surfaces.Current()) {
		now := m.now()
		host := m.relayHost
		return true, tea.Batch(cmd, func() tea.Msg {
			return relayReadyMsg{src: host.Refresh(now)}
		}, relayTick())
	}
	if m.surfaces.Loading(m.surfaces.Current()) {
		// A panel that opened a read uses the app's one motion engine: the same
		// tick, the same clock. Nothing else may own a timer.
		m.motion = m.motion.With(SignalPulse, SignalClock)
		return true, tea.Batch(cmd, m.tickCmd())
	}
	return true, cmd
}

// surfacesLoading reports whether an open panel has a read in flight, which is
// what keeps the motion engine alive while the conversation is idle.
func (m Model) surfacesLoading() bool {
	return m.surfaces != nil && m.surfaces.Loading(m.surfaces.Current())
}

// surfaceBlock draws the open surface where the conversation would be drawn.
// The panel is fitted to the pane; a surface that somehow renders nothing is
// reported as the bug it is rather than left as a blank pane.
func (m Model) surfaceBlock(w, h int) string {
	// The panels draw waits with the shell's own tokens, glyphs and engine, so a
	// loading panel and the conversation's status line are the same grammar at
	// every tier, including mono.
	m.surfaces.SetChrome(m.tokens(), m.glyphsFor(), m.motion)
	// The Devices panel offers the linking wizard only while there is no wizard on
	// screen: an entry that would do nothing is a lie, and the panel says why
	// instead (swarm-od3y).
	m.surfaces.SetWizardOpen(m.wizard != nil)
	body := m.surfaces.View()
	if strings.TrimSpace(ansi.Strip(body)) == "" {
		body = m.glyphsFor().Text(GlyphAttention) + " this surface rendered nothing - that is a bug, not an empty panel"
	}
	// The call strip renders at the foot of the pane even while a surface
	// holds it (swarm-rcmc.2, design section 10): panel switches never
	// freeze a call, and the strip stays visible and clickable above the
	// panel body, which is given the rows above it.
	stripText, _, stripH := m.callStripForPane(w, h, true)
	lines := strings.Split(body, "\n")
	avail := max(h-stripH, 0)
	if len(lines) > avail {
		lines = lines[:avail]
	}
	for len(lines) < avail {
		lines = append(lines, "")
	}
	if stripH > 0 {
		lines = append(lines, strings.Split(stripText, "\n")...)
	}
	return styledBlock(lines, w, h, m.paneStyle(), m.ell())
}

// topBar is the one global line above the panes: who the client is talking to
// and which theme it is drawing with.
func (m Model) topBar(w int) string {
	parts := []string{m.glyphsFor().Text(GlyphMuse) + " muse", "quality: " + m.tierName()}
	if m.sessionID != "" {
		parts = append(parts, "session "+shortID(m.sessionID)+m.ell())
	}
	// The bar renders the same read the wizard's step does (swarm-ch33): one accessor,
	// so "paired: yes" above "Missing: a pairing" cannot happen.
	link := m.linkFacts()
	parts = append(parts, "link: "+link.Transport, "paired: "+boolStr(link.Paired))
	if link.MuseName != "" {
		parts = append(parts, "muse: "+link.MuseName)
	}
	parts = append(parts, "theme: "+string(m.theme))
	text := strings.Join(parts, " "+m.sep()+" ")
	return m.paneMutedStyle().Render(padRight(text, w, m.ell()))
}

// tierName is the capability the frame is drawn for, so a person can see why a
// terminal looks the way it does.
func (m Model) tierName() string { return m.tokens().Tier().String() }

// dividerChar is the structural rule between panes. It is not a state glyph, so
// it is not in the glyph table; mono gets ASCII, which keeps the same one-cell
// shape and no non-ASCII byte.
func (m Model) dividerChar() string {
	if m.glyphsFor().ASCII() {
		return "|"
	}
	return "│"
}

// dividerBlock is the one-column rule between panes.
func (m Model) dividerBlock(h int) string {
	rows := make([]string, h)
	for i := range rows {
		rows[i] = m.dividerStyle().Render(m.dividerChar())
	}
	return strings.Join(rows, "\n")
}

// railItem is one entry in the icon rail. dot is the attention marker; dotWord
// is its text form, printed as a legend at the foot of the rail so the marker
// never carries meaning on its own.
type railItem struct {
	label string
	// id is the surface this entry opens, so a click and the alt+<key> the entry
	// answers to name the same panel (swarm-7x2p).
	id      string
	active  bool
	dot     bool
	dotWord string
}

// railSearchIndex is the row of the Search entry in railItems(), named so the
// pointer path (swarm-7x2p) can map a click to openSearch by meaning rather than
// by counting. A renderer that adds a rail row uses it to keep the hit region
// and the drawn rail in step.
const railSearchIndex = 1

func (m Model) railItems() []railItem {
	return []railItem{
		{label: "Chats", id: string(SurfaceChats), active: m.panel == "chats", dot: m.working, dotWord: "running"},
		{label: "Search", id: "search", active: m.searchActive()},
		{label: "Feed", id: string(SurfaceFeed), active: m.panel == "feed", dot: m.unseenFeed, dotWord: "new"},
		{label: "Ideas", id: string(SurfaceIdeas), active: m.panel == "ideas"},
		{label: "Goals", id: string(SurfaceGoals), active: m.panel == "goals"},
		{label: "Library", id: string(SurfaceLibrary), active: m.panel == "library"},
		{label: "Devices", id: string(SurfaceDevices), active: m.panel == "devices"},
	}
}

// surface styles: the shell's panes, resolved from the model's own tokens. No
// draw site names a colour or a surface step.
func (m Model) railStyle() lipgloss.Style {
	return m.tokens().SurfaceStyle(RoleInk, SurfaceRail)
}
func (m Model) railActiveStyle() lipgloss.Style {
	return m.tokens().EmphasisSurfaceStyle(RoleInk, SurfaceRailActive)
}
func (m Model) columnStyle() lipgloss.Style {
	return m.tokens().SurfaceStyle(RoleInk, SurfaceColumn)
}
func (m Model) columnTitleStyle() lipgloss.Style {
	return m.tokens().EmphasisSurfaceStyle(RoleInkDim, SurfaceColumn)
}
func (m Model) columnMutedStyle() lipgloss.Style {
	return m.tokens().SurfaceStyle(RoleInkDim, SurfaceColumn)
}
func (m Model) columnRuleStyle() lipgloss.Style {
	return m.tokens().SurfaceStyle(RoleInkFaint, SurfaceColumn)
}
func (m Model) columnActiveStyle() lipgloss.Style {
	return m.tokens().EmphasisSurfaceStyle(RoleInk, SurfaceColumnActive)
}
func (m Model) menuCursorStyle() lipgloss.Style {
	return m.tokens().EmphasisSurfaceStyle(RoleAccent, SurfaceColumnActive)
}
func (m Model) paneStyle() lipgloss.Style {
	return m.tokens().SurfaceStyle(RoleInk, SurfacePane)
}
func (m Model) paneMutedStyle() lipgloss.Style {
	return m.tokens().SurfaceStyle(RoleInkDim, SurfacePane)
}
func (m Model) dividerStyle() lipgloss.Style {
	return m.tokens().SurfaceStyle(RoleInkFaint, SurfacePane)
}

// railBlock draws the icon rail: one marker column, the label, and a status
// column, then the text legend for any dot, then the hamburger at the foot.
func (m Model) railBlock(w, h int) string {
	text, _ := m.railPane(w, h)
	return text
}

// railPane draws the rail and reports where each entry landed, so the frame and
// the pointer map are one pass (swarm-7x2p).
func (m Model) railPane(w, h int) (string, []rowHit) {
	items := m.railItems()
	var ls []line
	var hits []rowHit
	const labelW = 7
	for _, it := range items {
		marker := " "
		var st *lipgloss.Style
		if it.active {
			marker = ">"
			s := m.railActiveStyle()
			st = &s
		}
		dot := " "
		if it.dot {
			dot = m.glyphsFor().Text(GlyphWorking)
		}
		text := marker + padRight(fitWidth(it.label, labelW, m.ell()), labelW, m.ell()) + dot
		ls = append(ls, line{text: text, style: st})
		hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionRail, id: it.id})
	}

	var legend []string
	for _, it := range items {
		if it.dot {
			legend = append(legend, m.glyphsFor().Text(GlyphWorking)+" "+it.dotWord)
		}
	}
	if len(legend) > 0 {
		ls = append(ls, line{})
		for _, text := range legend {
			ls = append(ls, line{text: text})
		}
	}

	// The hamburger sits at the foot of the rail, opening Settings and the
	// other panels. Its label is a word, not only the glyph, and it carries the
	// active marker when one of the panels behind it is open.
	menu := m.glyphsFor().Text(GlyphMenu) + " Menu"
	menuLine := line{text: menu}
	if m.panel == string(SurfaceSettings) || m.panel == string(SurfaceSpaces) {
		active := m.railActiveStyle()
		menuLine = line{text: menu, style: &active}
	}
	if h <= 1 {
		// A one-row rail can only show the menu, so nothing above it is on screen
		// and nothing above it is clickable.
		return renderBlock([]line{menuLine}, w, h, m.railStyle()),
			[]rowHit{{row: 0, kind: RegionRail, id: string(SurfaceSettings)}}
	}
	for len(ls) < h-1 {
		ls = append(ls, line{})
	}
	if len(ls) > h-1 {
		ls = ls[:h-1]
	}
	ls = append(ls, menuLine)
	hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionRail, id: string(SurfaceSettings)})
	return renderBlock(ls, w, h, m.railStyle()), hits
}

// chatState is what a chat row says about the chat. Only the active chat can be
// running or waiting in this build: one ACP session is one process. The
// remaining entries are recorded history, and the map is where a later bead
// (chat switching) will publish live per-chat state.
type chatState int

const (
	chatIdle chatState = iota
	chatRunning
	chatWaiting
)

func (m Model) chatState(id string) chatState {
	if s, ok := m.chatStates[id]; ok {
		return s
	}
	if id == m.sessionID {
		if m.pendingWrite != nil {
			return chatWaiting
		}
		if m.working {
			return chatRunning
		}
	}
	return chatIdle
}

// chatsBlock draws the chats column. Its normal face is the chat list: the main
// chat pinned at the top, then side chats with their +. While a search is open
// the column draws the search view instead (searchBlock): the search column is
// something a person invokes, never a permanent part of the launch layout
// (swarm-dv5g — "the search column was open by default").
func (m Model) chatsBlock(w, h int) string {
	if m.searchActive() {
		return m.searchBlock(w, h)
	}
	text, _ := m.chatsPane(w, h)
	return text
}

// chatsPane draws the column and reports where each row a person can click
// landed, so the frame and the pointer map are one pass (swarm-7x2p). The side
// chats are the part that scrolls; the main chat stays pinned because the column
// pins it by design, not because it happens to sort first.
func (m Model) chatsPane(w, h int) (string, []rowHit) {
	var ls []line
	var hits []rowHit
	add := func(l line, kind RegionKind, id string) {
		ls = append(ls, l)
		if kind == RegionNone {
			return
		}
		hits = append(hits, rowHit{row: len(ls) - 1, kind: kind, id: id})
	}

	if m.menu.kind == menuChat {
		// The menu's rows are chatMenuItems in order, after its one title row.
		base := len(ls)
		ls = append(ls, m.chatMenuLines(w)...)
		for i := range chatMenuItems {
			hits = append(hits, rowHit{row: base + 1 + i, kind: RegionChatMenuItem, id: strconv.Itoa(i)})
		}
	}

	visible := m.filteredChats()

	var mainChats, sideChats []chats.Entry
	for _, e := range visible {
		if e.Main {
			mainChats = append(mainChats, e)
		} else {
			sideChats = append(sideChats, e)
		}
	}
	// The side list scrolls by whole chats. The offset is clamped against the
	// list's own length here, so a resize that shortens the column can never
	// leave it scrolled past the end.
	offset := clamp(m.chatsOffset, 0, max(len(sideChats)-1, 0))
	if offset > 0 {
		sideChats = sideChats[offset:]
	}

	colTitle := m.columnTitleStyle()
	colMuted := m.columnMutedStyle()
	add(line{text: " MAIN CHAT", style: &colTitle}, RegionNone, "")
	switch {
	case len(mainChats) == 0:
		add(line{text: "  (no main chat yet)", style: &colMuted}, RegionNone, "")
	default:
		for _, e := range mainChats {
			add(m.chatRow(e, w), RegionChat, e.ID)
		}
	}

	add(m.rule(w), RegionNone, "")
	sideHead := " SIDE CHATS"
	if offset > 0 {
		// Say that the list is scrolled rather than silently showing a middle
		// slice: the shell never clips without saying so.
		sideHead = fmt.Sprintf(" SIDE CHATS %d+", offset+1)
	}
	newLabel := "+ new"
	header := twoCols(sideHead, newLabel, w, m.ell())
	ls = append(ls, line{text: header, style: &colTitle})
	// "+ new" is the right end of the header, and only when the row had room for
	// both halves; when twoCols had to truncate, the label is not on screen.
	if w > ansi.StringWidth(sideHead)+ansi.StringWidth(newLabel) {
		hits = append(hits, rowHit{
			row: len(ls) - 1, kind: RegionNewChat, id: "",
			x: w - ansi.StringWidth(newLabel), w: ansi.StringWidth(newLabel),
		})
	}
	switch {
	case len(sideChats) == 0 && m.searchTerm() != "":
		add(line{text: fmt.Sprintf("  (no chats match %q)", m.searchTerm()), style: &colMuted}, RegionNone, "")
	case len(sideChats) == 0:
		add(line{text: "  (no side chats)", style: &colMuted}, RegionNone, "")
	default:
		for _, e := range sideChats {
			add(m.chatRow(e, w), RegionChat, e.ID)
		}
	}

	if m.sessionID != "" && !m.chats.Has(m.sessionID) {
		// The open session is not in the index. Say that instead of drawing a
		// row for a chat the app has not recorded.
		add(line{}, RegionNone, "")
		add(line{text: " (this chat is not recorded yet)", style: &colMuted}, RegionNone, "")
	}
	return renderBlock(ls, w, h, m.columnStyle()), hits
}

// searchActive reports whether the search column is open. It is open exactly
// while the search field has focus, which is what makes the column something a
// person invoked rather than a permanent part of the launch layout
// (swarm-dv5g).
func (m Model) searchActive() bool { return m.searching }

// searchTerm is the text the open search is matching on: what has been typed
// into the field. A closed search has no term, so nothing filters a list whose
// query is no longer on screen.
func (m Model) searchTerm() string {
	if !m.searchActive() {
		return ""
	}
	return strings.TrimSpace(m.input.Value())
}

// openSearch opens the search column and focuses its field. It is the ONE way
// the column opens: ctrl+F calls it, and the pointer path (swarm-7x2p) calls
// the same method from the rail's Search row, so a click cannot drift from the
// keybinding. railSearchIndex names that row for the hit region.
func (m *Model) openSearch() {
	m.searching = true
	m.input.SetValue(m.search)
	m.input.CursorEnd()
	m.input.Placeholder = searchHint
	m.render()
}

// closeSearch closes the search column and clears its field. Dismissing (esc)
// and completing (enter) both land here: the search is over when the column is
// gone, and no filter is left behind for a query the person can no longer see
// (swarm-dv5g).
func (m *Model) closeSearch() {
	m.search = strings.TrimSpace(m.input.Value()) // seed the next search
	m.searching = false
	if m.menu.kind == menuArchived {
		m.menu = menuState{}
	}
	m.input.SetValue("")
	m.input.Placeholder = inputHint
	m.render()
}

// searchBlock draws the search column: the query, the search field's archived
// menu, and the chats that match. It is the only place the archived menu is
// drawn, because that menu belongs to the search field, and it replaces the
// chat list while the search is open.
func (m Model) searchBlock(w, h int) string {
	var ls []line
	col := m.columnStyle()
	colMuted := m.columnMutedStyle()

	query := m.searchTerm()
	head := "Search chats" + m.ell()
	if query != "" {
		head = "Search: " + query
	}
	ls = append(ls, line{text: fitWidth(head, w, m.ell()), style: &col})

	archived := m.chats.Archived()
	// The search field's menu, spelled out with its count: it is not only an
	// icon, and it says how many chats are behind it.
	menuLabel := fmt.Sprintf("  menu: archived (%d)", len(archived))
	if m.menu.kind == menuArchived {
		menuLabel = "  menu: archived - open"
	}
	ls = append(ls, line{text: menuLabel, style: &colMuted})
	ls = append(ls, m.rule(w))

	if m.menu.kind == menuArchived {
		colTitle := m.columnTitleStyle()
		ls = append(ls, line{text: " Archived chats", style: &colTitle})
		if len(archived) == 0 {
			ls = append(ls, line{text: "  (none archived)", style: &colMuted})
		}
		for _, e := range archived {
			ls = append(ls, m.chatRow(e, w))
		}
		ls = append(ls, line{})
		ls = append(ls, line{text: " esc closes the menu", style: &colMuted})
		return renderBlock(ls, w, h, m.columnStyle())
	}

	if query == "" {
		// An open field with nothing typed yet is not a result set: say what the
		// column wants instead of showing every chat under a search header.
		ls = append(ls, line{text: " type to search your chats", style: &colMuted})
		ls = append(ls, line{text: fmt.Sprintf(" %d chat(s) indexed", len(m.chats.Visible())), style: &colMuted})
		ls = append(ls, line{})
		ls = append(ls, line{text: " esc closes", style: &colMuted})
		return renderBlock(ls, w, h, m.columnStyle())
	}

	visible := m.filteredChats()
	colTitle := m.columnTitleStyle()
	ls = append(ls, line{text: fmt.Sprintf(" RESULTS (%d)", len(visible)), style: &colTitle})
	if len(visible) == 0 {
		ls = append(ls, line{text: fmt.Sprintf("  (no chats match %q)", query), style: &colMuted})
	}
	for _, e := range visible {
		ls = append(ls, m.chatRow(e, w))
	}
	ls = append(ls, line{})
	ls = append(ls, line{text: " esc closes", style: &colMuted})
	return renderBlock(ls, w, h, m.columnStyle())
}

// filteredChats applies the search. Only an OPEN search filters the list: a
// closed search leaves no filter behind, because the column that showed the
// query is gone and a list silently missing rows would have no visible reason
// (swarm-dv5g).
func (m Model) filteredChats() []chats.Entry {
	visible := m.chats.Visible()
	q := m.searchTerm()
	if q == "" {
		return visible
	}
	q = strings.ToLower(q)
	var out []chats.Entry
	for _, e := range visible {
		if strings.Contains(strings.ToLower(e.DisplayTitle()), q) || strings.Contains(strings.ToLower(e.ID), q) {
			out = append(out, e)
		}
	}
	return out
}

// chatRow is one chat line: active marker, state marker, title, state word. The
// dot and the word both carry the state, so a monochrome terminal loses
// nothing.
func (m Model) chatRow(e chats.Entry, w int) line {
	active := e.ID == m.sessionID
	state := m.chatState(e.ID)

	marker := " "
	if active {
		marker = ">"
	}
	dot, word := " ", "     "
	switch state {
	case chatRunning:
		dot, word = m.glyphsFor().Text(GlyphWorking), "  run"
	case chatWaiting:
		dot, word = m.glyphsFor().Text(GlyphBlocked), " wait"
	}
	head := marker + " " + dot + " "
	const wordW = 5
	titleW := max(w-ansi.StringWidth(head)-wordW, 1)
	// A title is a label, so it may be clipped — but with a middle ellipsis, so
	// a narrow chats column still shows both the start and the end of it, and
	// with the tier's own mark, because mono draws "...".
	title := padRight(truncateLabel(e.DisplayTitle(), titleW, m.ell()), titleW, m.ell())

	var st *lipgloss.Style
	if active {
		s := m.columnActiveStyle()
		st = &s
	}
	return line{text: head + title + word, style: st}
}

// chatMenuLines is the per-chat menu: Make main chat, Pin, Rename, Archive and
// Close. The cursor is a text marker plus a highlight, never colour alone.
func (m Model) chatMenuLines(w int) []line {
	title := "(unrecorded chat)"
	if e, ok := m.chats.Find(m.menu.chatID); ok {
		title = e.DisplayTitle()
	}
	colTitle := m.columnTitleStyle()
	col := m.columnStyle()
	colMuted := m.columnMutedStyle()
	cursorStyle := m.menuCursorStyle()
	ls := []line{{text: fitWidth(" Chat menu "+m.sep()+" "+title, w, m.ell()), style: &colTitle}}
	for i, item := range chatMenuItems {
		marker, st := "  ", &col
		if i == m.menu.cursor {
			marker, st = "> ", &cursorStyle
		}
		ls = append(ls, line{text: marker + item, style: st})
	}
	ls = append(ls, line{text: " enter select " + m.sep() + " esc close", style: &colMuted})
	ls = append(ls, m.rule(w))
	return ls
}

// ruleChar is the horizontal rule. Like the divider it is structure, not a
// state glyph: mono gets ASCII and keeps the same one-cell line.
func (m Model) ruleChar() string {
	if m.glyphsFor().ASCII() {
		return "-"
	}
	return "─"
}

// rule is a full-width horizontal rule line.
func (m Model) rule(w int) line {
	if w <= 0 {
		return line{}
	}
	st := m.columnRuleStyle()
	return line{text: strings.Repeat(m.ruleChar(), w), style: &st}
}

// conversationBlock draws the conversation pane: the pinned agent header, the
// live status, the transcript, the composer and its control line. Exactly h
// lines, so the frame never overflows its row budget.
// noticeRow is the single row between the header and the transcript. It carries
// a status outside the conversation, and is blank when there is nothing to say,
// so the row budget the frame already reserves never changes (swarm-wwad).
func (m Model) noticeRow(w int) string {
	if m.notice == "" {
		return ""
	}
	// Clipped before it is styled, so a wrap can never land inside an escape
	// sequence and mono gets an ASCII ellipsis like everything else.
	return m.styles.muted.Render(fitWidth(m.notice, max(w-2, 1), m.ell()))
}

func (m Model) conversationBlock(w, h int) string {
	stripText, _, stripH := m.callStripForPane(w, h, false)
	vh := max(h-7-stripH, 1)
	vp := m.viewport
	vp.Width, vp.Height = w, vh
	vp.SetContent(m.transcript(w))
	// Follow the newest output unless the reader scrolled away from it: that is
	// what makes pgup/pgdown and the wheel mean anything, and it is why a resize
	// still keeps the newest message visible (swarm-7x2p).
	if !m.scrollDetached {
		vp.GotoBottom()
	}

	ls := m.agentHeaderLines(w) // two lines: agent + chat, then live status
	ls = append(ls, m.noticeRow(w))
	ls = append(ls, strings.Split(vp.View(), "\n")...)
	if stripH > 0 {
		ls = append(ls, strings.Split(stripText, "\n")...)
	}
	// The box is painted at this model's tier, not the process default, and the
	// placeholder is fitted here: textinput clips an overlong placeholder with
	// U+2026, which mono may not draw, and a placeholder is set from a dozen
	// places that have no business knowing the tier.
	// Fit to what is actually left for text: textinput renders the prompt, keeps a
	// cell for the cursor, and re-clips with its own U+2026 when the placeholder
	// does not fit — which mono may not draw. Fitting the whole box width is one
	// cell too generous and the last character becomes that ellipsis.
	avail := max(m.input.Width-ansi.StringWidth(m.input.Prompt)-1, 1)
	m.input.Placeholder = fitWidth(m.input.Placeholder, avail, m.ell())
	// m.styles.input is tokens.InputStyle for this model's tier: one definition of
	// the composer's box, so it cannot be rounded in mono while the token set says
	// otherwise (swarm-erj.33).
	ls = append(ls, strings.Split(m.styles.input.Render(m.input.View()), "\n")...)
	ls = append(ls, m.controlLine(w))
	return styledBlock(ls, w, h, m.paneStyle(), m.ell())
}

// menuKind is which menu is open, if any.
type menuKind int

const (
	menuNone menuKind = iota
	menuChat
	menuArchived
)

// menuState is the open menu and its cursor.
type menuState struct {
	kind   menuKind
	chatID string
	cursor int
}

// chatMenuItems is the per-chat menu, in order. The labels are also the actions.
var chatMenuItems = []string{"Make main chat", "Pin", "Rename", "Archive", "Close"}

// handleShellKey handles the shell's own keys. It reports whether the key was
// consumed; when it returns false the key belongs to the composer or the rest of
// the app. A consumed key may carry a command (answering a card, for example).
func (m *Model) handleShellKey(k teaKey) (bool, tea.Cmd) {
	// An approval owns the keyboard: it is the one thing the agent is waiting
	// for, and its options are the question being asked.
	if m.permission != nil {
		switch k.kind {
		case keyUp:
			m.movePermissionCursor(-1)
		case keyDown:
			m.movePermissionCursor(1)
		case keyEnter:
			return true, m.answerSelected()
		case keyEsc:
			return true, tea.Batch(
				m.answerPermission("", "stopped — the agent was told cancelled"), m.cancelCmd())
		}
		return true, nil
	}
	if m.question != nil {
		switch k.kind {
		case keyUp:
			m.moveQuestionCursor(-1)
		case keyDown:
			m.moveQuestionCursor(1)
		case keyEnter:
			return true, m.answerQuestion()
		case keyEsc:
			return true, m.dismissQuestion()
		}
		return true, nil
	}
	if m.renaming {
		switch k.kind {
		case keyEsc:
			m.renaming = false
			m.renameID = ""
			m.input.SetValue("")
			m.input.Placeholder = inputHint
			m.render()
			return true, nil
		case keyEnter:
			m.commitRename()
			return true, nil
		}
		return false, nil // typing goes to the rename field
	}
	if m.searching {
		switch k.kind {
		case keyEsc, keyEnter:
			// Both endings close the column: enter means the search is finished,
			// esc means it was dropped. Neither leaves a filter behind, so the
			// chat list that comes back is every chat, not a shorter list with no
			// visible reason (swarm-dv5g).
			m.closeSearch()
			return true, nil
		case keyCtrlR:
			// The archived menu is the search field's menu, so its key toggles it
			// open and closed inside the column. Closing it closes the column too:
			// the menu has no life of its own outside the search field.
			if m.menu.kind == menuArchived {
				m.closeSearch()
			} else {
				m.menu = menuState{kind: menuArchived}
				m.render()
			}
			return true, nil
		}
		return false, nil // typing goes to the search field
	}
	if m.menu.kind != menuNone {
		switch k.kind {
		case keyUp:
			m.menu.cursor = clamp(m.menu.cursor-1, 0, len(chatMenuItems)-1)
		case keyDown:
			m.menu.cursor = clamp(m.menu.cursor+1, 0, len(chatMenuItems)-1)
		case keyEnter:
			m.applyMenu()
		case keyEsc:
			m.menu = menuState{}
		}
		m.render()
		return true, nil // a menu owns every key while it is open
	}

	switch k.kind {
	case keyCtrlB:
		m.collapsed = !m.collapsed
		m.resize()
		return true, nil
	case keyCtrlO:
		m.openChatMenu()
		return true, nil
	case keyCtrlR:
		// The archived menu belongs to the search field, so opening it opens the
		// search column. ctrl+R again closes both (see the menu arm above).
		m.openSearch()
		m.menu = menuState{kind: menuArchived}
		m.render()
		return true, nil
	case keyCtrlF:
		// The one entry point to the search column: the rail's Search row calls
		// the same method once pointer support lands (swarm-7x2p).
		m.openSearch()
		return true, nil
	case keyCtrlG:
		m.cycleTheme()
		return true, nil
	case keyCtrlT:
		m.toggleLastChip()
		return true, nil
	case keyCtrlD:
		// The chats column's own scroll, so the wheel is never the only way to
		// move a list that scrolls (design-system 13: every clickable has a key).
		m.scrollChats(3)
		return true, nil
	case keyCtrlU:
		m.scrollChats(-3)
		return true, nil
	}
	return false, nil
}

// teaKey is the small slice of a key press the shell cares about, so shell key
// handling is testable without constructing a Bubble Tea message.
type teaKey struct{ kind shellKey }

type shellKey int

const (
	keyOther shellKey = iota
	keyEnter
	keyEsc
	keyUp
	keyDown
	keyCtrlB
	keyCtrlO
	keyCtrlR
	keyCtrlF
	keyCtrlG
	keyCtrlT
	// keyCtrlD and keyCtrlU scroll the chats column, the keyboard path the
	// column's wheel mirrors (swarm-7x2p).
	keyCtrlD
	keyCtrlU
)

// shellKeyOf classifies a Bubble Tea key message.
func shellKeyOf(msg tea.KeyMsg) teaKey {
	switch msg.Type {
	case tea.KeyEnter:
		return teaKey{keyEnter}
	case tea.KeyEsc:
		return teaKey{keyEsc}
	case tea.KeyUp:
		return teaKey{keyUp}
	case tea.KeyDown:
		return teaKey{keyDown}
	case tea.KeyCtrlB:
		return teaKey{keyCtrlB}
	case tea.KeyCtrlO:
		return teaKey{keyCtrlO}
	case tea.KeyCtrlR:
		return teaKey{keyCtrlR}
	case tea.KeyCtrlF:
		return teaKey{keyCtrlF}
	case tea.KeyCtrlG:
		return teaKey{keyCtrlG}
	case tea.KeyCtrlT:
		return teaKey{keyCtrlT}
	case tea.KeyCtrlD:
		return teaKey{keyCtrlD}
	case tea.KeyCtrlU:
		return teaKey{keyCtrlU}
	}
	return teaKey{keyOther}
}

// openChatMenu opens the per-chat menu for the open session's chat.
func (m *Model) openChatMenu() {
	if m.sessionID == "" {
		m.say("no chat is open to show a menu for")
		return
	}
	if !m.chats.Has(m.sessionID) {
		m.say("this chat is not in the index yet — there is no menu to show")
		return
	}
	m.menu = menuState{kind: menuChat, chatID: m.sessionID}
	m.render()
}

// applyMenu performs the selected per-chat menu action and closes the menu.
func (m *Model) applyMenu() {
	if m.menu.kind != menuChat {
		m.menu = menuState{}
		return
	}
	id := m.menu.chatID
	item := chatMenuItems[clamp(m.menu.cursor, 0, len(chatMenuItems)-1)]
	m.menu = menuState{}
	if !m.chats.Has(id) {
		m.say("that chat is no longer recorded — nothing was changed")
		return
	}
	switch item {
	case "Make main chat":
		if m.chats.SetMain(id) {
			m.persistChats()
			m.say("made " + m.chatTitle(id) + " the main chat")
		}
	case "Pin":
		pinned := false
		m.chats.Update(id, func(e *chats.Entry) { e.Pinned = !e.Pinned; pinned = e.Pinned })
		m.persistChats()
		if pinned {
			m.say("pinned " + m.chatTitle(id))
		} else {
			m.say("unpinned " + m.chatTitle(id))
		}
	case "Rename":
		m.startRename(id)
	case "Archive":
		if e, _ := m.chats.Find(id); e.Main {
			m.say("the main chat cannot be archived — make another chat main first")
		} else {
			m.chats.Update(id, func(e *chats.Entry) { e.Archived = true })
			m.persistChats()
			m.say("archived " + m.chatTitle(id) + " — it is under menu: archived")
		}
	case "Close":
		m.render()
	}
}

// startRename puts the composer into inline-rename mode for id.
func (m *Model) startRename(id string) {
	e, ok := m.chats.Find(id)
	if !ok {
		m.say("that chat is no longer recorded — nothing to rename")
		return
	}
	m.renaming = true
	m.renameID = id
	m.input.SetValue(e.Title)
	m.input.CursorEnd()
	m.input.Placeholder = "rename chat — enter saves · esc cancels"
	m.render()
}

// commitRename saves the typed title, refusing an empty one rather than
// blanking a name the user can no longer see.
func (m *Model) commitRename() {
	title := strings.TrimSpace(m.input.Value())
	id := m.renameID
	m.renaming = false
	m.renameID = ""
	m.input.SetValue("")
	m.input.Placeholder = inputHint
	if title == "" {
		m.say("rename cancelled — a chat title cannot be empty")
		return
	}
	if m.chats.Update(id, func(e *chats.Entry) { e.Title = title }) {
		m.persistChats()
		m.say("renamed chat to " + title)
	}
}

// chatTitle is a chat's display title, or its short id when it has no entry.
// The ellipsis comes from the tier's glyph table: mono may not draw U+2026.
func (m Model) chatTitle(id string) string {
	if e, ok := m.chats.Find(id); ok {
		return e.DisplayTitle()
	}
	return shortID(id) + m.ell()
}

// cycleTheme switches between the two explicit themes. The system theme is a
// launch choice; cycling it is not offered because a running process cannot ask
// the terminal again.
func (m *Model) cycleTheme() {
	if m.theme == ThemeLight {
		m.setTheme(ThemeDark)
	} else {
		m.setTheme(ThemeLight)
	}
}

func (m *Model) setTheme(t ThemeName) {
	m.theme = t
	m.palette = resolveTheme(string(t), "")
	m.styles = stylesForTokens(m.tokens())
	m.say("theme: " + m.palette.Name)
}

// persistChats saves the index and reports a failure in the transcript, so a
// list that will not survive the next launch is not presented as durable.
func (m *Model) persistChats() {
	if m.saveIndex == nil {
		return
	}
	if err := m.saveIndex(m.chats); err != nil {
		m.say("! chat index could not be saved (" + err.Error() + ") — this list is for this run only")
	}
}

// say appends one muted transcript line and re-renders.
func (m *Model) say(text string) {
	m.messages = append(m.messages, m.styles.muted.Render(text))
	m.render()
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
