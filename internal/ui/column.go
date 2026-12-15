package ui

// The single left column (swarm-pkutq): nav items at the top, spaces under
// them, side chats under the spaces, and a STATIC foot pinned to the column's
// last three rows — Search, Settings, New chat. This replaces the old
// rail | chats-column split: Tom's screenshot showed two left columns where
// the app has one, and Spaces had no entry in either, so spaces were
// reachable only through the foot Menu (which opens Settings) or alt+s.
//
// Rules kept from the old shell:
//
//   - Nothing is clipped without saying so. Overflow truncates the list
//     sections (see sectionWindow) and the foot stays pinned; the column
//     never grows past the height it was given.
//   - No pane is ever zero-width: below the mini-column threshold the column
//     is gone entirely and the conversation takes the terminal (see
//     ComputeLayout), never a one-column sliver with unreadable rows.
//   - An open search replaces the whole column body (swarm-dv5g): the search
//     view is drawn where the column is, and esc restores the column below.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Apothic-AI/muse-tui/internal/chats"
	"github.com/Apothic-AI/muse-tui/internal/relay"
)

// Section sizes (swarm-pkutq): after five spaces and five side chats the
// section shows a collapse/expand marker row instead of more rows. Five is
// the point where a 24-row terminal still shows the whole rest of the column
// (nav 7 + headers/rules 4 + main chat 2 + foot 3 = 16 rows before either
// list), and where continuing to list rows costs more scanning than the
// app's folded sections do. alt+e folds spaces, alt+a folds side chats; the
// marker rows are clickable and name the key.
const (
	spacesSectionSize = 5
	chatsSectionSize  = 5
)

// favoritesFile is the pinned-spaces-and-chats record inside the state root.
const favoritesFile = "favorites.json"

// favoritesState is what the person pinned: space slugs and chat ids.
type favoritesState struct {
	Spaces []string `json:"spaces,omitempty"`
	Chats  []string `json:"chats,omitempty"`
}

func (f favoritesState) hasSpace(slug string) bool { return containsString(f.Spaces, slug) }
func (f favoritesState) hasChat(id string) bool    { return containsString(f.Chats, id) }

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// removeString returns a copy of list without want.
func removeString(list []string, want string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s != want {
			out = append(out, s)
		}
	}
	return out
}

func appendString(list []string, add string) []string {
	out := make([]string, len(list), len(list)+1)
	copy(out, list)
	return append(out, add)
}

// columnFavoritesPath is <state root>/favorites.json.
func columnFavoritesPath(stateDir string) string {
	return filepath.Join(stateDir, favoritesFile)
}

// loadFavorites reads the pins. A missing or corrupt file is empty
// favorites, never a crash and never a wipe of other state: the file is the
// only thing this function touches.
func loadFavorites(stateDir string) favoritesState {
	if strings.TrimSpace(stateDir) == "" {
		return favoritesState{}
	}
	raw, err := os.ReadFile(columnFavoritesPath(stateDir))
	if err != nil {
		return favoritesState{}
	}
	var fav favoritesState
	if err := json.Unmarshal(raw, &fav); err != nil {
		return favoritesState{}
	}
	fav.Spaces = cleanIDs(fav.Spaces)
	fav.Chats = cleanIDs(fav.Chats)
	return fav
}

func cleanIDs(list []string) []string {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// saveFavorites writes the pins atomically (temp file + rename, 0600), the
// same pattern the chats index save uses (internal/chats Store.Save).
func saveFavorites(stateDir string, fav favoritesState) error {
	if strings.TrimSpace(stateDir) == "" {
		return nil
	}
	dir := filepath.Dir(columnFavoritesPath(stateDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(fav, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".favorites-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), columnFavoritesPath(stateDir))
}

// persistFavorites saves the pins for this run's state dir and says so in the
// transcript when it cannot, matching persistChats: a pin that will not
// survive the next launch is not presented as durable.
func (m *Model) persistFavorites() {
	if strings.TrimSpace(m.stateDir) == "" {
		return
	}
	if err := saveFavorites(m.stateDir, m.favorites); err != nil {
		m.say("! favorites could not be saved (" + err.Error() + ") \u2014 these pins are for this run only")
	}
}

// toggleSpacePin pins or unpins a space by slug and persists the choice.
func (m *Model) toggleSpacePin(slug string) {
	if slug == "" {
		return
	}
	title := slug
	for _, sp := range m.orderedSpaces() {
		if sp.Slug == slug {
			title = sp.Title
		}
	}
	if m.favorites.hasSpace(slug) {
		m.favorites.Spaces = removeString(m.favorites.Spaces, slug)
		m.persistFavorites()
		m.say("unpinned space " + title)
		return
	}
	m.favorites.Spaces = appendString(m.favorites.Spaces, slug)
	m.persistFavorites()
	m.say("pinned space " + title)
}

// toggleChatPin pins or unpins a chat by id. A chat is pinned when it is in
// favorites or carries the index's own Pinned flag (the per-chat menu's Pin
// action writes both, so the two never disagree about direction).
func (m *Model) toggleChatPin(id string) {
	if id == "" {
		return
	}
	entry, ok := m.chats.Find(id)
	pinned := m.favorites.hasChat(id) || (ok && entry.Pinned)
	if pinned {
		m.favorites.Chats = removeString(m.favorites.Chats, id)
		if ok {
			m.chats.Update(id, func(e *chats.Entry) { e.Pinned = false })
		}
		m.persistFavorites()
		m.persistChats()
		m.say("unpinned " + m.chatTitle(id))
		return
	}
	m.favorites.Chats = appendString(m.favorites.Chats, id)
	if ok {
		m.chats.Update(id, func(e *chats.Entry) { e.Pinned = true })
	}
	m.persistFavorites()
	m.persistChats()
	m.say("pinned " + m.chatTitle(id))
}

// isChatPinned reports whether id is pinned in the favorites sense.
func (m Model) isChatPinned(id string) bool {
	if m.favorites.hasChat(id) {
		return true
	}
	if e, ok := m.chats.Find(id); ok {
		return e.Pinned
	}
	return false
}

// orderedSpaces is the verified snapshot's spaces with pinned favorites
// first (in pin order), then the rest in manifest order.
//
// A pinned slug that no longer exists in the snapshot is SKIPPED here but
// kept in favorites.json: the pin is the person's record, and a sync that
// drops a space for one round must not silently unpin it.
func (m Model) orderedSpaces() []relay.Space {
	if m.relay == nil || m.relay.Snapshot == nil {
		return nil
	}
	bySlug := make(map[string]relay.Space, len(m.relay.Snapshot.Spaces))
	for _, sp := range m.relay.Snapshot.Spaces {
		bySlug[sp.Slug] = sp
	}
	out := make([]relay.Space, 0, len(m.relay.Snapshot.Spaces))
	used := map[string]bool{}
	for _, slug := range m.favorites.Spaces {
		if sp, ok := bySlug[slug]; ok && !used[slug] {
			out = append(out, sp)
			used[slug] = true
		}
	}
	for _, sp := range m.relay.Snapshot.Spaces {
		if !used[sp.Slug] {
			out = append(out, sp)
			used[sp.Slug] = true
		}
	}
	return out
}

// sortSideChatsByPin puts pinned side chats first, keeping the index's own
// order (newest-updated first) inside each group.
func (m Model) sortSideChatsByPin(side []chats.Entry) []chats.Entry {
	out := append([]chats.Entry(nil), side...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := m.isChatPinned(out[i].ID), m.isChatPinned(out[j].ID)
		if pi != pj {
			return pi
		}
		return false
	})
	return out
}

// sectionWindow applies a section's size: collapsed shows the first size
// rows and reports how many are hidden; expanded shows all.
func sectionWindow(n, size int, expanded bool) (shown, hidden int) {
	if expanded || n <= size {
		return n, 0
	}
	return size, n - size
}

// sectionShown fits a section into avail rows: the section cap (5, or all
// when expanded) narrowed by the height budget the column actually has.
// marker reports whether a fold row fits in the budget; it is reserved a
// row whenever anything is hidden, so a truncated list always says so.
func sectionShown(n, capSize int, expanded bool, avail int) (shown, hidden int, marker bool) {
	if avail <= 0 || n == 0 {
		return 0, n, false
	}
	byCap := n
	if !expanded && n > capSize {
		byCap = capSize
	}
	shown = min(byCap, avail)
	marker = shown < n || (expanded && n > capSize)
	if marker && shown+1 > avail {
		shown = max(0, avail-1)
	}
	hidden = n - shown
	if hidden == 0 && !(expanded && n > capSize) {
		marker = false
	}
	return shown, hidden, marker
}

// spacesGapLines is the honest no-snapshot text (relayLines rule), wrapped
// to the column so the relay dir is named across rows rather than truncated
// away at 30 columns.
func (m Model) spacesGapLines(w int) []string {
	dir := ""
	lineText := "never synced \u2014 no relay tree"
	if m.relay != nil {
		dir = m.relay.Dir
		if m.relay.Age.Line != "" {
			lineText = m.relay.Age.Line
		}
	} else if strings.TrimSpace(m.stateDir) != "" {
		dir = relay.RelayDir(m.stateDir)
		lineText = relay.DescribeAge(dir, false, m.now(), m.now()).Line
	}
	if dir != "" && !strings.Contains(lineText, dir) {
		lineText += " at " + dir
	}
	return wrapText(lineText, max(w-2, 1), max(w-2, 1))
}

// spacesWant is the rows the spaces section wants at this width, used to
// budget nav/spaces/chats against the column height (swarm-pkutq).
func (m Model) spacesWant(w int) int {
	if m.relay == nil || m.relay.Snapshot == nil {
		return 1 + len(m.spacesGapLines(w)) + 1
	}
	n := len(m.orderedSpaces())
	if n == 0 {
		return 2
	}
	capN := n
	if !m.spacesExpanded && n > spacesSectionSize {
		capN = spacesSectionSize
	}
	want := 1 + capN
	if n > capN || (m.spacesExpanded && n > spacesSectionSize) {
		want++
	}
	return want
}

// columnShowsSpaces reports whether this frame's column has room for the
// spaces section (the full column, not the nav-only mini column).
func (m Model) columnShowsSpaces() bool {
	w, _ := m.terminalSize()
	return layoutFor(w, m.collapsed).Column >= ColumnWidth
}

// ---- the column pane ----

// columnPane draws the single left column and reports its hit rows. It is the
// one layout pass for the column's body, foot and pointer map (swarm-7x2p
// pattern): nav, spaces, chats, then the static foot in the last rows.
func (m Model) columnPane(w, h int) (string, []rowHit) {
	if h <= 0 {
		return "", nil
	}
	foot := m.footLines(w)
	bodyH := h - len(foot)
	if bodyH < 0 {
		bodyH = 0
	}

	var body []line
	var hits []rowHit
	addLines := func(ls []line, hs []rowHit) {
		base := len(body)
		body = append(body, ls...)
		for _, hit := range hs {
			hit.row += base
			hits = append(hits, hit)
		}
	}

	if m.searchActive() && w >= MiniColumnWidth {
		return m.columnWithFoot(m.searchBlock(w, bodyH), foot, hits, w, h)
	} else if w < ColumnWidth {
		// The mini column is nav + foot only (below the full threshold):
		// no spaces, no chats, so a narrow terminal keeps its conversation
		// and the nav stays reachable. alt+s still opens Spaces.
		ls, hs := m.navLines(w)
		addLines(ls, hs)
	} else if m.searchActive() {
		// Search replaces the column body while it is open (swarm-dv5g);
		// the static foot below it stays, with Search marked active.
		return m.columnWithFoot(m.searchBlock(w, bodyH), foot, hits, w, h)
	} else {
		ls, hs := m.navLines(w)
		addLines(ls, hs)
		addLines([]line{m.rule(w)}, nil)
		// Budget (swarm-pkutq): nav is fixed; spaces get what they want next
		// (capped by what remains for chats' fixed rows), chats get the rest.
		// This keeps MAIN CHAT/SIDE CHATS visible at short heights instead of
		// truncating hovered-off the foot upward.
		fixedChats := 4 // MAIN CHAT head+row, rule, SIDE CHATS head
		spacesAvail := bodyH - len(body) - 1 - fixedChats
		spacesWant := m.spacesWant(w)
		if spacesAvail > spacesWant {
			spacesAvail = spacesWant
		}
		if spacesAvail < 0 {
			spacesAvail = 0
		}
		ls, hs = m.spacesLines(w, spacesAvail)
		addLines(ls, hs)
		addLines([]line{m.rule(w)}, nil)
		ls, hs = m.chatsLines(w, max(bodyH-len(body), 0))
		addLines(ls, hs)
	}

	// Overflow truncates the body from the foot upward: the foot is pinned,
	// so the rows that lose are the ones nearest it, never the foot itself.
	if len(body) > bodyH {
		body = body[:bodyH]
		kept := hits[:0]
		for _, hit := range hits {
			if hit.row < bodyH {
				kept = append(kept, hit)
			}
		}
		hits = kept
	}
	for i, fl := range foot {
		row := bodyH + i
		if row >= h {
			break
		}
		body = append(body, fl)
		hits = append(hits, m.footHit(i, row, w))
	}
	return renderBlock(body, w, h, m.columnStyle()), hits
}

// columnWithFoot joins an already-rendered body block (search) to the foot
// lines, keeping the foot's hit rows pinned to the block's last rows.
func (m Model) columnWithFoot(body string, foot []line, _ []rowHit, w, h int) (string, []rowHit) {
	bodyH := h - len(foot)
	if bodyH < 0 {
		bodyH = 0
	}
	ls := make([]line, 0, h)
	for _, s := range strings.Split(body, "\n") {
		ls = append(ls, line{text: s})
	}
	var hits []rowHit
	for i, fl := range foot {
		row := bodyH + i
		if row >= h {
			break
		}
		ls = append(ls, fl)
		hits = append(hits, m.footHit(i, row, w))
	}
	// The body lines already carry their own styles; renderBlock would
	// re-pad plain text, so join the styled body rows directly instead.
	_ = ls
	rows := strings.Split(body, "\n")
	for len(rows) < bodyH {
		rows = append(rows, "")
	}
	if len(rows) > bodyH {
		rows = rows[:bodyH]
	}
	for i, fl := range foot {
		if bodyH+i >= h {
			break
		}
		rows = append(rows, m.columnStyle().Render(padRight(fl.text, w, m.ell())))
	}
	return strings.Join(rows, "\n"), hits
}

// navLines is the column's top section: the surfaces in rail order, minus
// Search (the static foot owns it now). Spaces is a nav item here — that is
// the fix for "Tom cannot see them": at launch, under the nav, listed.
func (m Model) navLines(w int) ([]line, []rowHit) {
	var ls []line
	var hits []rowHit
	colTitle := m.columnTitleStyle()
	_ = colTitle
	for _, it := range m.railItems() {
		if it.id == "search" {
			continue
		}
		marker := " "
		var st *lipgloss.Style
		if it.active {
			marker = ">"
			s := m.columnActiveStyle()
			st = &s
		}
		dot := " "
		if it.dot {
			dot = m.glyphsFor().Text(GlyphWorking)
		}
		text := " " + marker + " " + padRight(fitWidth(it.label, 14, m.ell()), 14, m.ell()) + dot
		ls = append(ls, line{text: text, style: st})
		hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionRail, id: it.id})
	}
	for _, it := range m.railItems() {
		if it.dot {
			ls = append(ls, line{text: "  " + m.glyphsFor().Text(GlyphWorking) + " " + it.dotWord})
		}
	}
	return ls, hits
}

// spacesLines is the SPACES section: snapshot rows (pinned first) or the
// honest gap. No snapshot fabricated rows, ever (swarm-7zjr rule).
func (m Model) spacesLines(w int, avail int) ([]line, []rowHit) {
	var ls []line
	var hits []rowHit
	colTitle := m.columnTitleStyle()
	colMuted := m.columnMutedStyle()
	ls = append(ls, line{text: " SPACES", style: &colTitle})

	spaces := m.orderedSpaces()
	if m.relay == nil || m.relay.Snapshot == nil {
		// The honest gap (relayLines rule): wrapped to the column so the
		// relay dir is named across rows, never truncated away (swarm-pkutq).
		gapLines := m.spacesGapLines(w)
		rows := min(len(gapLines), max(avail-2, 0))
		for i := 0; i < rows; i++ {
			ls = append(ls, line{text: "  " + gapLines[i], style: &colMuted})
		}
		if avail >= 2 {
			ls = append(ls, line{text: "  (no spaces to draw yet)", style: &colMuted})
		}
		return ls, hits
	}

	shown, hidden, marker := sectionShown(len(spaces), spacesSectionSize, m.spacesExpanded, max(avail-1, 0))
	for i := 0; i < shown; i++ {
		sp := spaces[i]
		ls = append(ls, m.spaceRow(sp, w))
		hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionSpace, id: sp.Slug})
		pinCol := w - 2
		hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionSpacePin, id: sp.Slug, x: pinCol, w: 2})
	}
	if len(spaces) == 0 {
		ls = append(ls, line{text: "  (no spaces in this snapshot)", style: &colMuted})
	}
	if marker && hidden > 0 {
		ls = append(ls, line{text: fmt.Sprintf("  show all spaces +%d (alt+e)", hidden), style: &colMuted})
		hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionSectionToggle, id: "spaces"})
	} else if marker && m.spacesExpanded && len(spaces) > spacesSectionSize {
		ls = append(ls, line{text: "  show less (alt+e)", style: &colMuted})
		hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionSectionToggle, id: "spaces"})
	}
	return ls, hits
}

// spaceRow is one space line: pin mark (when pinned), title. Clicking the
// title opens the Spaces panel at that space; clicking the last two columns
// (the pin region) toggles the pin.
func (m Model) spaceRow(sp relay.Space, w int) line {
	pin := "  "
	if m.favorites.hasSpace(sp.Slug) {
		pin = m.glyphsFor().Text(GlyphPin) + " "
	}
	titleW := max(w-ansi.StringWidth(pin)-3, 1)
	title := padRight(truncateLabel(sp.Title, titleW, m.ell()), titleW, m.ell())
	suffix := "  "
	if m.favorites.hasSpace(sp.Slug) {
		suffix = " " + m.glyphsFor().Text(GlyphPin)
	}
	return line{text: " " + pin + title + suffix}
}

// chatsLines is the chats section of the column: MAIN CHAT, then SIDE CHATS
// (pinned favorites first), windowed by the section size. It is what
// chatsPane renders on its own (the tests' chatsBlock seam) and what the
// column composes under the spaces.
func (m Model) chatsLines(w int, avail int) ([]line, []rowHit) {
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
	sideChats = m.sortSideChatsByPin(sideChats)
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
			hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionChatPin, id: e.ID, x: w - 2, w: 2})
		}
	}

	add(m.rule(w), RegionNone, "")
	sideHead := " SIDE CHATS"
	if offset > 0 {
		sideHead = fmt.Sprintf(" SIDE CHATS %d+", offset+1)
	}
	newLabel := "+ new"
	header := twoCols(sideHead, newLabel, w, m.ell())
	ls = append(ls, line{text: header, style: &colTitle})
	if w > ansi.StringWidth(sideHead)+ansi.StringWidth(newLabel) {
		hits = append(hits, rowHit{
			row: len(ls) - 1, kind: RegionNewChat, id: "",
			x: w - ansi.StringWidth(newLabel), w: ansi.StringWidth(newLabel),
		})
	}

	shown, hidden, marker := sectionShown(len(sideChats), chatsSectionSize, m.chatsExpanded, avail-4)
	switch {
	case len(sideChats) == 0 && m.searchTerm() != "":
		add(line{text: fmt.Sprintf("  (no chats match %q)", m.searchTerm()), style: &colMuted}, RegionNone, "")
	case len(sideChats) == 0:
		add(line{text: "  (no side chats)", style: &colMuted}, RegionNone, "")
	default:
		for _, e := range sideChats[:shown] {
			add(m.chatRow(e, w), RegionChat, e.ID)
			hits = append(hits, rowHit{row: len(ls) - 1, kind: RegionChatPin, id: e.ID, x: w - 2, w: 2})
		}
	}
	if marker && hidden > 0 {
		add(line{text: fmt.Sprintf("  show all chats +%d (alt+a)", hidden), style: &colMuted}, RegionSectionToggle, "chats")
	} else if m.chatsExpanded && len(sideChats) > chatsSectionSize {
		add(line{text: "  show less (alt+a)", style: &colMuted}, RegionSectionToggle, "chats")
	}

	if m.sessionID != "" && !m.chats.Has(m.sessionID) {
		add(line{}, RegionNone, "")
		add(line{text: " (this chat is not recorded yet)", style: &colMuted}, RegionNone, "")
	}
	return ls, hits
}

// footLines is the static foot: Search, Settings, New chat, always the
// column's last three rows, whatever the lists above it did.
func (m Model) footLines(w int) []line {
	col := m.columnStyle()
	var ls []line
	search := "  Search"
	if m.searchActive() {
		search = " >Search"
	}
	ls = append(ls, line{text: fitWidth(search, w, m.ell()), style: &col})
	ls = append(ls, line{text: fitWidth("  Settings", w, m.ell()), style: &col})
	ls = append(ls, line{text: fitWidth("  New chat", w, m.ell()), style: &col})
	return ls
}

func (m Model) footHit(i, row, w int) rowHit {
	switch i {
	case 0:
		return rowHit{row: row, kind: RegionSearchField, id: ""}
	case 1:
		return rowHit{row: row, kind: RegionRail, id: string(SurfaceSettings)}
	default:
		return rowHit{row: row, kind: RegionNewChat, id: ""}
	}
}
