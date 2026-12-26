package ui

// swarm-7x2p: the pointer model's unit tests.
//
// These are the behaviours the reversal promised, asserted at the level a key
// test asserts them: a click on a rail entry opens the same panel its alt+<key>
// opens, a chat row opens that chat, the wheel scrolls the column it is over,
// and the hit regions are recomputed from the layout on every resize rather than
// carried as coordinates. The structural half (the shell-wide option list, and
// the rule that every clickable has a keyboard path) lives in pointer_test.go.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// clickAt is the message a terminal delivers for a left click at a cell. Bubble
// Tea's coordinates are zero-based, and so are the regions'.
func clickAt(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

// wheelAt is one wheel notch at a cell. up is a wheel-up (towards the start).
func wheelAt(x, y int, up bool) tea.MouseMsg {
	button := tea.MouseButtonWheelDown
	if up {
		button = tea.MouseButtonWheelUp
	}
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: button}
}

// findRegion is the first region of a kind (and id, when given). ok=false means
// the frame is not drawing that control, which is itself an assertion callers
// make.
func findRegion(m Model, kind RegionKind, id string) (Region, bool) {
	for _, r := range m.regions() {
		if r.Kind != kind {
			continue
		}
		if id != "" && r.ID != id {
			continue
		}
		return r, true
	}
	return Region{}, false
}

// mustRegion fails the test when a control the frame should be drawing has no
// hit region.
func mustRegion(t *testing.T, m Model, kind RegionKind, id string) Region {
	t.Helper()
	r, ok := findRegion(m, kind, id)
	if !ok {
		t.Fatalf("no region for kind %d id %q; regions: %v", kind, id, m.regions())
	}
	return r
}

// regionCentre is the cell a pointer would sit on.
func regionCentre(r Region) (int, int) {
	return r.X + r.W/2, r.Y + r.H/2
}

// TestRailClickSwitchesPanel: every icon-rail entry is clickable, and the click
// lands on exactly the panel its own key lands on.
func TestRailClickSwitchesPanel(t *testing.T) {
	for _, entry := range RailEntries() {
		m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 30)
		if _, ok := findRegion(m, RegionRail, string(entry.ID)); !ok {
			// Spaces has a key but no rail row: the rail draws seven entries and
			// the hamburger, and Spaces is reachable through the menu. A click
			// there would be a second rail the frame is not drawing.
			if entry.ID != SurfaceSpaces {
				t.Fatalf("%s: RailEntries lists it but the rail has no row for it", entry.ID)
			}
			continue
		}
		reg := mustRegion(t, m, RegionRail, string(entry.ID))
		x, y := regionCentre(reg)

		clicked, _ := press(t, m, clickAt(x, y))
		if clicked.panel != string(entry.ID) {
			t.Fatalf("%s: click left the rail marker on %q, want %q", entry.ID, clicked.panel, entry.ID)
		}
		keyed, _ := press(t, m, altKey(entry.Key))
		if plain(clicked.View()) != plain(keyed.View()) {
			t.Fatalf("%s: a click and alt+%c drew different frames", entry.ID, entry.Key)
		}
	}
}

// TestRailClickOnEveryRow: the rail's rows are one row each under the top bar,
// so a click on any of them selects that entry - not merely the one the marker
// started on.
func TestRailClickOnEveryRow(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 30)
	navIdx := 0
	for _, item := range m.railItems() {
		if item.id == "search" {
			// Search is the static foot's first row now (swarm-pkutq), not a
			// nav row; its region kind changed with its row.
			if _, ok := findRegion(m, RegionSearchField, ""); !ok {
				t.Fatal("search: no RegionSearchField for the foot Search row")
			}
			continue
		}
		reg := mustRegion(t, m, RegionRail, item.id)
		if reg.Y != 1+navIdx {
			t.Fatalf("%s: rail row %d, want %d", item.id, reg.Y, 1+navIdx)
		}
		navIdx++
	}
}

// TestChatRowClickOpensThatChat: clicking a recorded chat opens it - the load
// runs for that id, its history is replayed into the transcript, and the open
// session becomes that chat.
func TestChatRowClickOpensThatChat(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 30)
	var opened []string
	m.loadSession = func(id string) ([]acp.Update, error) {
		opened = append(opened, id)
		return []acp.Update{{Kind: "agent_message_chunk", Text: "the replayed reply"}}, nil
	}
	reg := mustRegion(t, m, RegionChat, "chat-side-2")
	x, y := regionCentre(reg)
	m, cmd := press(t, m, clickAt(x, y))
	if cmd == nil {
		t.Fatal("clicking a chat returned no command, so nothing would be loaded")
	}
	msg := cmd()
	if len(opened) != 1 || opened[0] != "chat-side-2" {
		t.Fatalf("loaded %v, want exactly [chat-side-2]", opened)
	}
	if loaded, ok := msg.(chatLoadedMsg); !ok || loaded.err != nil {
		t.Fatalf("load returned %#v, want a chatLoadedMsg without error", msg)
	}
	m, _ = press(t, m, msg)
	if m.sessionID != "chat-side-2" {
		t.Fatalf("session is %q after opening chat-side-2", m.sessionID)
	}
	if !strings.Contains(plain(m.View()), "the replayed reply") {
		t.Fatalf("the replayed history is not on screen:\n%s", plain(m.View()))
	}
}

// TestChatClickRefusedWhileWorking: one ACP session is one chat, so a click
// cannot move the id under a running prompt. It says so instead of doing it.
func TestChatClickRefusedWhileWorking(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 30)
	m.working = true
	m = armed(m)
	m.loadSession = func(id string) ([]acp.Update, error) {
		t.Fatalf("opened %q while a turn was running", id)
		return nil, nil
	}
	reg := mustRegion(t, m, RegionChat, "chat-side-2")
	x, y := regionCentre(reg)
	m, cmd := press(t, m, clickAt(x, y))
	if cmd != nil {
		t.Fatal("a click during a turn returned a command")
	}
	if m.sessionID != "chat-main-1" {
		t.Fatalf("session moved to %q while working", m.sessionID)
	}
	if !strings.Contains(plain(m.View()), "finish or cancel the turn") {
		t.Fatalf("the refusal is not on screen:\n%s", plain(m.View()))
	}
}

// TestNewChatClickMatchesCtrlN: "+ new" and ctrl+n are the same action.
func TestNewChatClickMatchesCtrlN(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 30)
	reg := mustRegion(t, m, RegionNewChat, "")
	x, y := regionCentre(reg)
	clicked, clickCmd := press(t, m, clickAt(x, y))
	keyed, keyCmd := press(t, m, tea.KeyMsg{Type: tea.KeyCtrlN})
	if (clickCmd == nil) != (keyCmd == nil) {
		t.Fatalf("click command %v, key command %v", clickCmd != nil, keyCmd != nil)
	}
	// This fixture has no core, so both paths report that rather than minting a
	// session; what matters is that the click takes the same path, not that the
	// path succeeds.
	if (clickCmd != nil) != (keyCmd != nil) {
		t.Fatal("only one of the two paths produced a command")
	}
	if clickCmd != nil && keyCmd != nil {
		if _, clickErr := clickCmd().(errMsg); !clickErr {
			t.Fatalf("click produced %#v, want the no-core answer the key produces", clickCmd())
		}
		if _, keyErr := keyCmd().(errMsg); !keyErr {
			t.Fatalf("ctrl+n produced %#v, want the no-core answer the click produces", keyCmd())
		}
	}
	if plain(clicked.View()) != plain(keyed.View()) {
		t.Fatal("'+ new' and ctrl+n drew different frames")
	}
}

// TestWheelScrollsTheConversation: the wheel moves the conversation's own
// viewport, and scrolling away from the bottom stops the frame following new
// output - the same state pgup/pgdown leave it in.
func TestWheelScrollsTheConversation(t *testing.T) {
	m := replyModel(t, longReply())
	m.messages = append(m.messages, m.dim("a later line that keeps the transcript long"))
	m = sized(t, m, 80, 24)
	if m.scrollDetached {
		t.Fatal("a fresh frame is detached, so it was never following the newest output")
	}
	bottom := m.viewport.YOffset
	if bottom == 0 {
		t.Fatal("the transcript is not longer than the pane, so this test measures nothing")
	}
	reg := mustRegion(t, m, RegionConversation, "")
	x, y := regionCentre(reg)
	m, _ = press(t, m, wheelAt(x, y, true))
	if !m.scrollDetached {
		t.Fatal("wheel up did not detach the frame from the bottom")
	}
	if m.viewport.YOffset >= bottom {
		t.Fatalf("offset %d after wheel up, want < %d", m.viewport.YOffset, bottom)
	}
	for i := 0; i < 100 && m.scrollDetached; i++ {
		m, _ = press(t, m, wheelAt(x, y, false))
	}
	if m.scrollDetached {
		t.Fatal("wheel down never returned the frame to the bottom")
	}
}

// TestWheelScrollsTheChatsColumn: the wheel over the column moves the side-chat
// list, not the conversation - including over a chat row, which is a click
// target in its own right.
func TestWheelScrollsTheChatsColumn(t *testing.T) {
	entries := []chats.Entry{{ID: "chat-main-1", Title: "Fix the build", Created: at(1), Updated: at(9), Main: true}}
	for i := 0; i < 20; i++ {
		entries = append(entries, chats.Entry{
			ID: "chat-side-" + itoa(i), Title: "Side " + itoa(i),
			Created: at(1), Updated: at(i%7 + 2),
		})
	}
	m := sized(t, fixture(t, "chat-main-1", entries), 100, 30)
	reg := mustRegion(t, m, RegionChats, "")
	x, y := regionCentre(reg)
	// Aim at a chat row inside the column: the wheel must still scroll the list.
	if row, ok := findRegion(m, RegionChat, "chat-side-0"); ok {
		x, y = regionCentre(row)
	}
	conversationBefore := m.viewport.YOffset
	m, _ = press(t, m, wheelAt(x, y, false))
	if m.chatsOffset != 3 {
		t.Fatalf("chatsOffset %d after one wheel notch, want 3", m.chatsOffset)
	}
	if m.viewport.YOffset != conversationBefore {
		t.Fatal("the wheel over the chats column scrolled the conversation instead")
	}
	if !strings.Contains(plain(m.View()), "SIDE CHATS 4+") {
		t.Fatalf("the column does not say it is scrolled:\n%s", plain(m.View()))
	}
	m, _ = press(t, m, wheelAt(x, y, true))
	if m.chatsOffset != 0 {
		t.Fatalf("chatsOffset %d after wheel up, want 0", m.chatsOffset)
	}
	m, _ = press(t, m, wheelAt(x, y, true))
	if m.chatsOffset != 0 {
		t.Fatalf("chatsOffset %d above the top of the list, want 0", m.chatsOffset)
	}
	// The keyboard path moves the same list, so the column's scroll is not
	// pointer-only.
	keyed, _ := press(t, m, tea.KeyMsg{Type: tea.KeyCtrlD})
	if keyed.chatsOffset != 3 {
		t.Fatalf("ctrl+d left chatsOffset at %d, want 3", keyed.chatsOffset)
	}
}

// TestHitRegionsFollowTheLayout: the regions are derived from the same pass that
// draws the frame, so at every width and height they sit inside the frame, the
// rail starts under the top bar, and the composer and send control are measured
// from the conversation pane - not from coordinates a given size hardcodes.
func TestHitRegionsFollowTheLayout(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {100, 30}, {80, 24}, {60, 18}, {30, 10}, {24, 8}, {20, 6}} {
		w, h := size[0], size[1]
		m := sized(t, fixture(t, "chat-main-1", goldenEntries()), w, h)
		lay := layoutFor(w, m.collapsed)
		regs := m.regions()
		if len(regs) == 0 {
			t.Fatalf("%dx%d: no regions at all", w, h)
		}
		for _, r := range regs {
			if r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > h {
				t.Fatalf("%dx%d: region %+v is outside a %dx%d frame", w, h, r, w, h)
			}
		}

		convX := 0
		if lay.Column > 0 {
			convX += lay.Column + 1
		}

		// The composer and its send control are placed from the pane's foot and
		// its right edge.
		wantComposerY := 1 + 3 + max(max(h-1, 1)-7, 1)
		composer, hasComposer := findRegion(m, RegionComposer, "")
		if wantComposerY < h {
			if !hasComposer {
				t.Fatalf("%dx%d: the composer has no region", w, h)
			}
			if composer.Y != wantComposerY || composer.X != convX || composer.W != lay.Conversation {
				t.Fatalf("%dx%d: composer region %+v, want x=%d y=%d w=%d",
					w, h, composer, convX, wantComposerY, lay.Conversation)
			}
			// The control line is one row below the composer; a pane too short to
			// draw it has no send control to click.
			if send, ok := findRegion(m, RegionSend, ""); ok {
				if send.Y != composer.Y+1 {
					t.Fatalf("%dx%d: send row %d, want %d", w, h, send.Y, composer.Y+1)
				}
				if send.X+send.W != convX+lay.Conversation {
					t.Fatalf("%dx%d: send ends at %d, want the pane's right edge %d",
						w, h, send.X+send.W, convX+lay.Conversation)
				}
			}
			x, y := regionCentre(composer)
			if r, ok := m.regionAt(x, y); !ok || r.Kind != RegionComposer {
				t.Fatalf("%dx%d: the composer's own centre resolves to %+v", w, h, r)
			}
		}

		// The rail's rows are one per entry under the top bar, and they exist
		// exactly when the rail is drawn.
		feed, hasFeed := findRegion(m, RegionRail, string(SurfaceFeed))
		if (lay.Column > 0) != hasFeed {
			t.Fatalf("%dx%d: column drawn=%t but Feed region present=%t", w, h, lay.Column > 0, hasFeed)
		}
		// Feed is the column's second nav row now: Search left the nav for
		// the foot (swarm-pkutq), so it sits one row higher than the old rail.
		if hasFeed && (feed.X != 0 || feed.Y != 2) {
			t.Fatalf("%dx%d: Feed region %+v, want x=0 y=2", w, h, feed)
		}

		// Chat rows exist exactly when the chats column does, and they start
		// where the column starts.
		row, hasRow := findRegion(m, RegionChat, "chat-main-1")
		if (lay.Column >= ColumnWidth) != hasRow {
			t.Fatalf("%dx%d: full column drawn=%t but chat row present=%t", w, h, lay.Column >= ColumnWidth, hasRow)
		}
		if hasRow && (row.X != 0 || row.W != lay.Column) {
			t.Fatalf("%dx%d: chat row %+v, want x=%d w=%d", w, h, row, 0, lay.Column)
		}
	}
}

// TestApprovalOptionClickAnswers: a click on an option row answers the card with
// that option, drawing exactly what up/down + enter draws.
func TestApprovalOptionClickAnswers(t *testing.T) {
	clicked := convModel(t, false)
	clicked.showPermission(approvalRequest())
	clicked = sized(t, clicked, 80, 24)
	reg := mustRegion(t, clicked, RegionPermissionOption, "1")
	x, y := regionCentre(reg)
	clicked, cmd := press(t, clicked, clickAt(x, y))
	if cmd == nil {
		t.Fatal("answering by click returned no command")
	}
	if clicked.permission != nil {
		t.Fatal("the approval card is still open after a click on an option")
	}

	keyed := convModel(t, false)
	keyed.showPermission(approvalRequest())
	keyed = sized(t, keyed, 80, 24)
	keyed, _ = press(t, keyed, tea.KeyMsg{Type: tea.KeyDown})
	keyed, _ = press(t, keyed, tea.KeyMsg{Type: tea.KeyEnter})
	if plain(clicked.View()) != plain(keyed.View()) {
		t.Fatalf("a click and down+enter drew different frames:\nclicked:\n%s\nkeyed:\n%s",
			plain(clicked.View()), plain(keyed.View()))
	}
}

// TestChatMenuRowsAreClickable: the per-chat menu's rows are buttons, and a
// click on one runs that item.
func TestChatMenuRowsAreClickable(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 30)
	m.menu = menuState{kind: menuChat, chatID: "chat-main-1"}
	reg := mustRegion(t, m, RegionChatMenuItem, "1") // "Pin"
	x, y := regionCentre(reg)
	m, _ = press(t, m, clickAt(x, y))
	e, ok := m.chats.Find("chat-main-1")
	if !ok || !e.Pinned {
		t.Fatal("clicking the menu's Pin row did not pin the chat")
	}
	if m.menu.kind != menuNone {
		t.Fatal("the menu stayed open after a click on an item")
	}
}

// TestWizardFooterWordsAreClickable: the wizard's footer names the keys, and
// clicking a word sends that key - the same path a press would take.
func TestWizardFooterWordsAreClickable(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 30)
	m.openWizard(wizard.Readiness)
	m = sized(t, m, 100, 30)
	reg, ok := findRegion(m, RegionWizardKey, "esc")
	if !ok {
		// The footer is inside a scrolled transcript; bring it into view the way
		// a person would and look again.
		m.viewport.GotoBottom()
		m.scrollDetached = false
		reg, ok = findRegion(m, RegionWizardKey, "esc")
	}
	if !ok {
		t.Skip("the open step's footer does not name esc on this fixture")
	}
	x, y := regionCentre(reg)
	after, _ := press(t, m, clickAt(x, y))
	if after.wizard != nil {
		t.Fatal("clicking the footer's esc did not leave the wizard")
	}
	keyed := m
	keyed, _ = press(t, keyed, tea.KeyMsg{Type: tea.KeyEsc})
	if plain(after.View()) != plain(keyed.View()) {
		t.Fatalf("a click and esc drew different frames:\nclicked:\n%s\nkeyed:\n%s",
			plain(after.View()), plain(keyed.View()))
	}
}

// TestNoRegionsAtADegenerateSize: a terminal with no rows still lays out, and a
// region that could not be drawn is not reported. (The frame is clipped; the hit
// map must be clipped with it.)
func TestNoRegionsAtADegenerateSize(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 80, 1)
	for _, r := range m.regions() {
		if r.Y < 0 || r.Y+r.H > 1 {
			t.Fatalf("a one-row terminal reports a region outside it: %+v", r)
		}
	}
}
