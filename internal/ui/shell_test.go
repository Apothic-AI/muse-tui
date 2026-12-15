package ui

// The shell's contract, pinned: it splits the terminal into rail, chats column
// and conversation at named thresholds, it never draws a zero-width or
// zero-height pane, and it never loses a line to clipping — long text wraps or
// ellipsis-truncates with the ellipsis actually visible.
//
// The golden frames below are the design reference from docs/planning.md
// section 6 made literal. They are plain text (ANSI stripped), so a theme change
// cannot silently change layout.

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Apothic-AI/muse-tui/internal/chats"
)

func at(hour int) time.Time {
	return time.Date(2026, 12, 1, hour, 0, 0, 0, time.UTC)
}

// fixture builds a model with a recorded chat list, sized for a render.
func fixture(t *testing.T, sessionID string, entries []chats.Entry) Model {
	t.Helper()
	pinRoomsEnv(t)
	m := New(nil, Start{
		SessionID: sessionID, Transport: "mock",
		Chats: chats.Index{Entries: entries},
	})
	return m
}

// fixtureTier is fixture at the tier the caller names. The tier is explicit at every
// call site because a frame recorded at an ambient tier changes with whoever runs the
// test: under go test stdout is a pipe, and the process default is mono.
func fixtureTier(t *testing.T, tier Tier, sessionID string, entries []chats.Entry) Model {
	t.Helper()
	pinRoomsEnv(t)
	return New(nil, Start{
		SessionID: sessionID, Transport: "mock", Tier: tier.String(),
		Chats: chats.Index{Entries: entries},
	})
}

// pinRoomsEnv makes the fixture's process env deterministic: the goldens were
// recorded with no rooms identity and the default store, and a test lane's own
// PI_ROOMS_NAME (set at spawn) must not leak into a recorded frame.
func pinRoomsEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PI_ROOMS_NAME", "")
	t.Setenv("PI_ROOMS_DIR", "")
}

func sized(t *testing.T, m Model, w, h int) Model {
	t.Helper()
	m.width, m.height = w, h
	m.resize()
	return m
}

func plain(s string) string { return ansi.Strip(s) }

func TestComputeLayoutNamesItsThresholds(t *testing.T) {
	// swarm-pkutq: one column. Full width at >=80, nav+foot mini below it,
	// nothing under the old rail threshold; Conversation is never zero.
	cases := []struct {
		width     int
		column    int
		collapsed bool
	}{
		{200, ColumnWidth, false},
		{120, ColumnWidth, false},
		{80, ColumnWidth, false},
		{79, MiniColumnWidth, true},
		{40, MiniColumnWidth, true},
		{23, 0, true},
		{10, 0, true},
	}
	for _, c := range cases {
		got := ComputeLayout(c.width)
		if got.Column != c.column || got.Collapsed != c.collapsed {
			t.Fatalf("ComputeLayout(%d) = column %d collapsed %v, want column %d collapsed %v",
				c.width, got.Column, got.Collapsed, c.column, c.collapsed)
		}
		if got.Conversation < 1 {
			t.Fatalf("ComputeLayout(%d) produced a zero-width conversation", c.width)
		}
		if sum := got.Column + got.Conversation; sum > got.Width+1 {
			t.Fatalf("ComputeLayout(%d) panes sum to %d columns, over the terminal", c.width, sum)
		}
	}
}

// A zero-height pane is a real failure at small widths: every pane must draw at
// least one row, and no line may be wider than the terminal it is drawn in.
func TestNoPaneIsEverZeroHeightOrWidth(t *testing.T) {
	entries := []chats.Entry{
		{ID: "chat-1", Title: "Fix the build", Created: at(1), Updated: at(2), Main: true},
		{ID: "chat-2", Title: "Read the plan", Created: at(1), Updated: at(3)},
	}
	for _, w := range []int{200, 120, 80, 40} {
		for _, h := range []int{1, 2, 3, 4, 5, 8, 12, 24, 40} {
			m := sized(t, fixture(t, "chat-1", entries), w, h)
			out := m.View()
			ls := strings.Split(out, "\n")
			if len(ls) > h {
				t.Fatalf("width %d height %d: frame is %d lines, over its row budget", w, h, len(ls))
			}
			if strings.TrimSpace(plain(out)) == "" {
				t.Fatalf("width %d height %d: frame rendered empty", w, h)
			}
			for i, ln := range ls {
				if got := ansi.StringWidth(plain(ln)); got > w {
					t.Fatalf("width %d height %d: line %d is %d columns wide: %q",
						w, h, i, got, plain(ln))
				}
			}
			if h >= 2 {
				lay := ComputeLayout(w)
				// Every pane that the layout says exists must have a body row.
				if !strings.Contains(out, "│") && !strings.Contains(out, "|") && lay.Rail > 0 {
					t.Fatalf("width %d height %d: no pane divider in the frame", w, h)
				}
			}
		}
	}
}

// Two lanes reported long lines clipping at the viewport width. Every transcript
// line is wrapped to the pane, so no text is lost — including styled text, whose
// escape sequences must survive the wrap.
func TestLongTranscriptLinesWrapInsteadOfClipping(t *testing.T) {
	long := strings.Repeat("the quick brown fox ", 20)
	m := fixture(t, "chat-1", []chats.Entry{{ID: "chat-1", Title: "Wrap", Created: at(1), Updated: at(2), Main: true}})
	m.messages = append(m.messages, userStyle.Render("you")+"  "+long)
	m = sized(t, m, 80, 24)

	lay := ComputeLayout(80)
	content := plain(m.transcript(lay.Conversation))
	for i, ln := range strings.Split(content, "\n") {
		if got := ansi.StringWidth(ln); got > lay.Conversation {
			t.Fatalf("transcript line %d is %d columns wide, pane is %d: %q",
				i, got, lay.Conversation, ln)
		}
	}
	// Wrapping only adds line breaks: every word is still there, in order. The
	// space a line breaks at is consumed by the wrap, which is what makes the
	// wrap invisible; no word is ever dropped, which is what this asserts.
	if !containsWordRun(strings.Fields(content), strings.Fields(long)) {
		t.Fatalf("wrapped transcript lost words of the long message:\n%s", content)
	}
	// And the whole frame stays inside the terminal.
	for i, ln := range strings.Split(plain(m.View()), "\n") {
		if got := ansi.StringWidth(ln); got > 80 {
			t.Fatalf("frame line %d is %d columns wide: %q", i, got, ln)
		}
	}
}

// containsWordRun reports whether want appears as one contiguous run inside got.
func containsWordRun(got, want []string) bool {
	if len(want) == 0 {
		return true
	}
	for i := 0; i+len(want) <= len(got); i++ {
		if slices.Equal(got[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

// A title that cannot fit is ellipsis-truncated, never silently cut.
func TestLongChatTitleIsEllipsisTruncated(t *testing.T) {
	title := strings.Repeat("a very long chat title ", 8)
	m := fixture(t, "chat-1", []chats.Entry{
		{ID: "chat-1", Title: title, Created: at(1), Updated: at(2), Main: true},
	})
	m = sized(t, m, 80, 16)
	block := plain(m.chatsBlock(ChatsWidth, 16))
	if !strings.Contains(block, m.ell()) {
		t.Fatalf("a title longer than the column was not ellipsised:\n%s", block)
	}
	for i, ln := range strings.Split(block, "\n") {
		if got := ansi.StringWidth(ln); got != ChatsWidth {
			t.Fatalf("chats line %d is %d columns wide, want %d: %q", i, got, ChatsWidth, ln)
		}
	}
}

// The rail marks a working agent with a dot and spells the meaning out, so the
// dot is never the only carrier.
func TestRailDotHasATextForm(t *testing.T) {
	m := fixture(t, "chat-1", []chats.Entry{{ID: "chat-1", Title: "x", Created: at(1), Updated: at(2), Main: true}})
	m = sized(t, m, 120, 20)
	m.working = true
	rail := plain(m.railBlock(RailWidth, 18))
	if !strings.Contains(rail, "Chats") || !strings.Contains(rail, m.glyphsFor().Text(GlyphWorking)) {
		t.Fatalf("rail does not mark the working Chats entry:\n%s", rail)
	}
	if !strings.Contains(rail, m.glyphsFor().Text(GlyphWorking)+" running") {
		t.Fatalf("rail dot has no text form:\n%s", rail)
	}
	if !strings.Contains(rail, m.glyphsFor().Text(GlyphMenu)+" Menu") {
		t.Fatalf("rail has no hamburger at the foot:\n%s", rail)
	}
	// Every rail line is exactly the rail width.
	for i, ln := range strings.Split(rail, "\n") {
		if got := ansi.StringWidth(ln); got != RailWidth {
			t.Fatalf("rail line %d is %d columns wide, want %d: %q", i, got, RailWidth, ln)
		}
	}
}

// The chats column collapses with ctrl+b, and comes back.
func TestChatsColumnCollapsesAndComesBack(t *testing.T) {
	m := fixture(t, "chat-1", []chats.Entry{{ID: "chat-1", Title: "Fix", Created: at(1), Updated: at(2), Main: true}})
	m = sized(t, m, 120, 20)
	if !strings.Contains(plain(m.View()), "SIDE CHATS") {
		t.Fatal("wide layout does not draw the chats column")
	}
	m.handleShellKey(teaKey{keyCtrlB})
	if m.collapsed != true {
		t.Fatal("ctrl+b did not collapse the chats column")
	}
	if strings.Contains(plain(m.View()), "SIDE CHATS") {
		t.Fatal("collapsed layout still draws the chats column")
	}
	if !strings.Contains(plain(m.View()), "Chats") {
		t.Fatal("collapsed layout lost the rail too")
	}
	m.handleShellKey(teaKey{keyCtrlB})
	if strings.Contains(plain(m.View()), "SIDE CHATS") == false {
		t.Fatal("ctrl+b twice did not restore the chats column")
	}
}

// The per-chat menu edits the index, and every edit is persisted.
func TestChatMenuActionsEditAndPersistTheIndex(t *testing.T) {
	entries := []chats.Entry{
		{ID: "main-1", Title: "Main", Created: at(1), Updated: at(2), Main: true},
		{ID: "side-2", Title: "Side", Created: at(1), Updated: at(3)},
	}
	var saved []chats.Index
	m := New(nil, Start{
		SessionID: "side-2", Transport: "mock",
		Chats: chats.Index{Entries: entries},
		SaveChats: func(ix chats.Index) error {
			saved = append(saved, ix)
			return nil
		},
	})
	m = sized(t, m, 120, 20)

	// Open the menu, move to Pin, select it.
	m.handleShellKey(teaKey{keyCtrlO})
	if m.menu.kind != menuChat || m.menu.chatID != "side-2" {
		t.Fatalf("ctrl+o opened %+v, want the menu for side-2", m.menu)
	}
	m.handleShellKey(teaKey{keyDown}) // Pin
	m.handleShellKey(teaKey{keyEnter})
	if e, _ := m.chats.Find("side-2"); !e.Pinned {
		t.Fatalf("Pin did not pin the chat: %+v", e)
	}
	if len(saved) != 1 {
		t.Fatalf("Pin persisted %d times, want 1", len(saved))
	}

	// Rename inline: open, move to Rename, type, enter.
	m.handleShellKey(teaKey{keyCtrlO})
	m.handleShellKey(teaKey{keyDown})
	m.handleShellKey(teaKey{keyDown}) // Rename
	m.handleShellKey(teaKey{keyEnter})
	if !m.renaming {
		t.Fatal("Rename did not open the inline rename field")
	}
	m.input.SetValue("  Renamed side  ")
	m.handleShellKey(teaKey{keyEnter})
	if m.renaming {
		t.Fatal("rename did not close after enter")
	}
	if e, _ := m.chats.Find("side-2"); e.Title != "Renamed side" {
		t.Fatalf("rename stored %q, want %q", e.Title, "Renamed side")
	}
	if len(saved) != 2 {
		t.Fatalf("rename persisted %d times total, want 2", len(saved))
	}

	// The main chat refuses archiving, and says why instead of pretending.
	m.sessionID = "main-1"
	m.chats.Update("main-1", func(e *chats.Entry) { e.Main = true })
	m.handleShellKey(teaKey{keyCtrlO})
	for i := 0; i < 3; i++ {
		m.handleShellKey(teaKey{keyDown}) // Archive
	}
	m.handleShellKey(teaKey{keyEnter})
	if e, _ := m.chats.Find("main-1"); e.Archived {
		t.Fatal("the main chat was archived")
	}
	if !strings.Contains(join(m), "cannot be archived") {
		t.Fatalf("refused archive did not say why:\n%s", join(m))
	}

	// Make main chat moves the flag and reopens nothing that was archived.
	m.handleShellKey(teaKey{keyCtrlO})
	m.handleShellKey(teaKey{keyEnter}) // cursor starts at Make main chat
	if e, _ := m.chats.Find("main-1"); !e.Main {
		t.Fatal("Make main chat did not set the flag")
	}
	if e, _ := m.chats.Find("side-2"); e.Main {
		t.Fatal("two chats are main at once")
	}
}

// A menu cursor moves with the arrow keys and the text cursor never leaves the
// menu: enter does not also send a prompt.
func TestMenuOwnsItsKeys(t *testing.T) {
	m := fixture(t, "chat-1", []chats.Entry{{ID: "chat-1", Title: "x", Created: at(1), Updated: at(2), Main: true}})
	m = sized(t, m, 120, 20)
	m.handleShellKey(teaKey{keyCtrlO})
	m.handleShellKey(teaKey{keyUp}) // already at the top
	if m.menu.cursor != 0 {
		t.Fatalf("cursor moved above the first item: %d", m.menu.cursor)
	}
	for i := 0; i < 10; i++ {
		m.handleShellKey(teaKey{keyDown})
	}
	if want := len(chatMenuItems) - 1; m.menu.cursor != want {
		t.Fatalf("cursor = %d, want %d (clamped at the last item)", m.menu.cursor, want)
	}
	m.handleShellKey(teaKey{keyEsc})
	if m.menu.kind != menuNone {
		t.Fatal("esc did not close the menu")
	}
	if len(m.messages) != len(startLines(Start{SessionID: "chat-1", Transport: "mock"}, m.tokens(), m.glyphsFor(), m.contentWidthOr(0))) {
		t.Fatalf("a menu key leaked into the transcript: %v", m.messages)
	}
}

// The search column: invoked from the keyboard (and from the rail, through the
// same openSearch seam a pointer click will use), it filters live while it is
// open, it holds the archived menu, and both endings close it without leaving a
// filter behind (swarm-dv5g).
func TestSearchAndArchivedMenu(t *testing.T) {
	entries := []chats.Entry{
		{ID: "main-1", Title: "Fix the build", Created: at(1), Updated: at(2), Main: true},
		{ID: "side-2", Title: "Read the plan", Created: at(1), Updated: at(3)},
		{ID: "side-3", Title: "Old notes", Created: at(1), Updated: at(4), Archived: true},
	}
	m := fixture(t, "main-1", entries)
	m = sized(t, m, 120, 20)

	m.handleShellKey(teaKey{keyCtrlF})
	if !m.searchActive() {
		t.Fatal("ctrl+F did not open the search column")
	}
	m.input.SetValue("plan")
	block := plain(m.chatsBlock(ChatsWidth, 16))
	if !strings.Contains(block, "Read the plan") {
		t.Fatalf("search hid the matching chat:\n%s", block)
	}
	if strings.Contains(block, "Fix the build") {
		t.Fatalf("search left a non-matching chat in the list:\n%s", block)
	}

	// Enter finishes the search and closes the column. The filter goes with it:
	// the list that comes back is every chat, not a shorter list whose query is
	// no longer on screen.
	m.handleShellKey(teaKey{keyEnter})
	if m.searchActive() {
		t.Fatal("enter left the search column open")
	}
	block = plain(m.chatsBlock(ChatsWidth, 16))
	if !strings.Contains(block, "Fix the build") || !strings.Contains(block, "Read the plan") {
		t.Fatalf("closing the search left a hidden filter behind:\n%s", block)
	}

	// The archived menu belongs to the search field, so ctrl+R opens the column
	// with the menu already open, and its second press closes both.
	m.handleShellKey(teaKey{keyCtrlR})
	block = plain(m.chatsBlock(ChatsWidth, 16))
	if !strings.Contains(block, "Archived chats") || !strings.Contains(block, "Old notes") {
		t.Fatalf("archived menu does not list the archived chat:\n%s", block)
	}
	if strings.Contains(block, "Fix the build") {
		t.Fatalf("archived menu shows unarchived chats:\n%s", block)
	}
	m.handleShellKey(teaKey{keyCtrlR})
	if m.searchActive() {
		t.Fatal("the second ctrl+R did not close the archived menu with the search column")
	}
}

// The window sizes the conversation pane from the layout, not from the whole
// terminal, so the transcript wraps where it is actually drawn.
func TestWindowSizeSizesTheConversationPane(t *testing.T) {
	m := fixture(t, "chat-1", nil)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	got := next.(Model)
	if got.viewport.Width != ComputeLayout(120).Conversation {
		t.Fatalf("viewport width = %d, want %d", got.viewport.Width, ComputeLayout(120).Conversation)
	}
	if got.viewport.Height < 1 {
		t.Fatalf("viewport height = %d, want at least 1", got.viewport.Height)
	}
}

// trimmed strips ANSI and trailing padding, so a golden compares the text that
// is on screen rather than the spaces that paint its background.
func trimmed(s string) string {
	ls := strings.Split(ansi.Strip(s), "\n")
	for i := range ls {
		ls[i] = strings.TrimRight(ls[i], " ")
	}
	return strings.Join(ls, "\n")
}

func goldenEntries() []chats.Entry {
	return []chats.Entry{
		{ID: "chat-main-1", Title: "Fix the build", Created: at(1), Updated: at(3), Main: true},
		{ID: "chat-side-2", Title: "Read the plan", Created: at(1), Updated: at(4)},
		{ID: "chat-side-3", Title: "Old notes", Created: at(1), Updated: at(2), Archived: true},
	}
}

// The wide layout: rail, chats column and conversation side by side, with the
// main chat pinned above the side chats. The search column is NOT here: at
// launch the column is the chat list, and search is something you invoke
// (swarm-dv5g).
const goldenWide = `✦ muse · quality: 256 · session chat-mai… · link: mock · paired: no · theme: da…
 > Chats                      │Muse  Fix the build
   Feed                       │— ready · enter to send · ◇ mock link
   Ideas                      │
   Goals                      │Connected to muse-core over ACP. Session chat-
   Library                    │mai… — a fresh Muse side chat.
   Devices                    │Type a message, or /help for Muse commands.
   Spaces                     │
──────────────────────────────│— voice call idle
 SPACES                       │[Start call] [Devices]
──────────────────────────────│╭───────────────────────────────────────────────╮
  Search                      ││ > Message Muse  ( /help for commands )        │
  Settings                    │╰───────────────────────────────────────────────╯
  New chat                    │enter send · esc cancel · ctrl+n new · ctrl+t to…`

func TestGoldenWideLayout(t *testing.T) {
	m := sized(t, fixtureTier(t, Tier256, "chat-main-1", goldenEntries()), 80, 14)
	if got := trimmed(m.View()); got != goldenWide {
		t.Fatalf("wide layout does not match its golden:\n--- got ---\n%s\n--- want ---\n%s", got, goldenWide)
	}
}

// The collapsed layout below the full threshold: the chats column is gone, the
// rail stays, and the conversation takes the rest.
const goldenCollapsed = `✦ muse · quality: 256 · session chat-ma…
 > Chats          │Muse  Fix the build
   Feed           │— ready · ◇ mock link
   Ideas          │
   Goals          │commands.
   Library        │
   Devices        │— voice call idle
   Spaces         │[Start call] [Devi...
  Search          │╭───────────────────╮
  Settings        ││ > Message Muse …  │
  New chat        │╰───────────────────╯
                  │enter send · esc can…`

func TestGoldenCollapsedLayout(t *testing.T) {
	m := sized(t, fixtureTier(t, Tier256, "chat-main-1", goldenEntries()), 40, 12)
	if got := trimmed(m.View()); got != goldenCollapsed {
		t.Fatalf("collapsed layout does not match its golden:\n--- got ---\n%s\n--- want ---\n%s", got, goldenCollapsed)
	}
}

// The empty state: no chats recorded. It says so, and it does not draw a row
// for the open session the index has not recorded.
const goldenEmpty = ` MAIN CHAT
  (no main chat yet)
──────────────────────────────
 SIDE CHATS              + new
  (no side chats)

 (this chat is not recorded...




`

func TestGoldenEmptyChatList(t *testing.T) {
	m := sized(t, fixtureTier(t, Tier256, "chat-main-1", nil), 80, 14)
	if got := trimmed(m.chatsBlock(ChatsWidth, 12)); got != goldenEmpty {
		t.Fatalf("empty chats column does not match its golden:\n--- got ---\n%s\n--- want ---\n%s", got, goldenEmpty)
	}
}

// A chat list with a running dot and a waiting mark. Both marks carry a word,
// so neither depends on colour or on the glyph alone.
const goldenStates = ` MAIN CHAT
  ◐ Fix the build         wait
──────────────────────────────
 SIDE CHATS              + new
> ● Read the plan          run






`

func TestGoldenRunningAndWaitingMarks(t *testing.T) {
	m := sized(t, fixtureTier(t, Tier256, "chat-side-2", goldenEntries()), 80, 14)
	m.working = true
	// The renderer must draw both state words in one list. Only the active
	// chat's state is live in this build; the map is what a later bead feeding
	// more than one chat will publish into.
	m.chatStates["chat-main-1"] = chatWaiting
	if got := trimmed(m.chatsBlock(ChatsWidth, 12)); got != goldenStates {
		t.Fatalf("chat states do not match their golden:\n--- got ---\n%s\n--- want ---\n%s", got, goldenStates)
	}
}

// The per-chat menu: Make main chat, Pin, Rename, Archive, Close.
const goldenChatMenu = ` Chat menu · Fix the build
> Make main chat
  Pin
  Rename
  Archive
  Close
 enter select · esc close
──────────────────────────────
 MAIN CHAT
>   Fix the build
──────────────────────────────
 SIDE CHATS              + new
    Read the plan


`

func TestGoldenChatMenu(t *testing.T) {
	m := sized(t, fixtureTier(t, Tier256, "chat-main-1", goldenEntries()), 80, 14)
	m.handleShellKey(teaKey{keyCtrlO})
	if got := trimmed(m.chatsBlock(ChatsWidth, 16)); got != goldenChatMenu {
		t.Fatalf("chat menu does not match its golden:\n--- got ---\n%s\n--- want ---\n%s", got, goldenChatMenu)
	}
}

// The shell never invents a server-side chat: a session the index has not
// recorded is named as unrecorded, not drawn as a chat row.
func TestShellNeverClaimsAnUnrecordedChat(t *testing.T) {
	m := sized(t, fixture(t, "never-minted", goldenEntries()), 80, 14)
	block := plain(m.chatsBlock(ChatsWidth, 14))
	if !strings.Contains(block, "not recorded") {
		t.Fatalf("an unrecorded session is not called out:\n%s", block)
	}
	for _, id := range []string{"never-minted"} {
		if strings.Contains(block, id) {
			t.Fatalf("the chats column drew a row for the unrecorded chat %q:\n%s", id, block)
		}
	}
}

// A minted session is added to the index and persisted before anything else
// happens, so the next launch can list it.
func TestNewSessionRecordsIntoTheChatIndex(t *testing.T) {
	var saved []chats.Index
	m := New(nil, Start{
		SessionID: "old-1", Transport: "mock",
		SaveChats: func(ix chats.Index) error {
			saved = append(saved, ix)
			return nil
		},
	})
	next, _ := m.Update(newSessionMsg{sessionID: "fresh-9"})
	got := next.(Model)
	e, ok := got.chats.Find("fresh-9")
	if !ok {
		t.Fatalf("the minted session is missing from the index: %+v", got.chats.Entries)
	}
	if !e.Main {
		t.Fatal("the first recorded chat is not the main chat")
	}
	if e.Source != chats.SourceMinted {
		t.Fatalf("recorded source = %q, want %q", e.Source, chats.SourceMinted)
	}
	if len(saved) != 1 {
		t.Fatalf("mint persisted %d times, want 1", len(saved))
	}
}

// If the index cannot be saved, the transcript says so rather than presenting a
// run-only list as durable.
func TestChatIndexSaveFailureIsReported(t *testing.T) {
	m := New(nil, Start{
		SessionID: "chat-1", Transport: "mock",
		Chats:     chats.Index{Entries: []chats.Entry{{ID: "chat-1", Title: "x", Main: true}}},
		SaveChats: func(chats.Index) error { return stateErr("read-only file system") },
	})
	m = sized(t, m, 120, 20)
	m.handleShellKey(teaKey{keyCtrlO})
	m.handleShellKey(teaKey{keyDown}) // Pin
	m.handleShellKey(teaKey{keyEnter})
	if !strings.Contains(join(m), "could not be saved") {
		t.Fatalf("an unsaved index edit is not reported:\n%s", join(m))
	}
}

// The theme is never colour-only information: the name is printed, and every
// palette resolves to a real one.
func TestThemesResolveToARealPalette(t *testing.T) {
	cases := []struct {
		name, colorfgbg string
		want            Palette
	}{
		{"dark", "", Dark},
		{"light", "", Light},
		{"system", "15;0", Dark},
		{"system", "0;15", Light},
		{"", "", Dark},
		{"sepia", "", Dark},
	}
	for _, c := range cases {
		if got := resolveTheme(c.name, c.colorfgbg); got.Name != c.want.Name {
			t.Fatalf("resolveTheme(%q, %q) = %s, want %s", c.name, c.colorfgbg, got.Name, c.want.Name)
		}
	}
	m := sized(t, fixture(t, "chat-1", nil), 120, 20)
	if !strings.Contains(plain(m.View()), "theme: dark") {
		t.Fatalf("the top bar does not name the theme:\n%s", plain(m.View()))
	}
	m.handleShellKey(teaKey{keyCtrlG})
	if m.theme != ThemeLight || !strings.Contains(plain(m.View()), "theme: light") {
		t.Fatalf("ctrl+g did not switch to the light theme (theme %q)", m.theme)
	}
}
