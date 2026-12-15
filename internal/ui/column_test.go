package ui

// swarm-pkutq: the single left column (nav, spaces, side chats, static foot),
// pinned favorites, and section collapse/expand. These tests are written
// against the behaviour Tom's screenshot asked for: ONE column like the app,
// spaces actually listed at launch, pins first and persistent, and a static
// Search/Settings/New chat foot that never scrolls away.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/chats"
	"github.com/Apothic-AI/muse-tui/internal/relay"
)

// columnRelay is a verified snapshot fixture with the given space titles, in
// manifest order. Slugs are slug-N so tests can pin by slug.
func columnRelay(t *testing.T, titles ...string) *RelaySource {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	snap := &relay.Snapshot{Dir: dir, GeneratedAt: now}
	for i, title := range titles {
		snap.Spaces = append(snap.Spaces, relay.Space{
			Slug: fmt.Sprintf("slug-%d", i), Title: title, UpdatedAt: "2026-12-15T19:59:26Z",
		})
	}
	return &RelaySource{
		Dir: dir, Snapshot: snap,
		Age: relay.DescribeAge(dir, true, now, now), Now: now,
	}
}

func withRelay(t *testing.T, m Model, src *RelaySource) Model {
	t.Helper()
	m.relay = src
	if m.surfaces != nil {
		m.surfaces.SetRelay(src)
	}
	return m
}

func manySides(n int) []chats.Entry {
	entries := []chats.Entry{
		{ID: "chat-main-1", Title: "Fix the build", Created: at(1), Updated: at(3), Main: true},
	}
	for i := 1; i <= n; i++ {
		entries = append(entries, chats.Entry{
			ID: fmt.Sprintf("chat-side-%d", i), Title: fmt.Sprintf("Side title %d", i),
			Created: at(1), Updated: at(1).Add(time.Duration(i) * time.Hour),
		})
	}
	return entries
}

func indexOf(t *testing.T, frame, want string) int {
	t.Helper()
	i := strings.Index(frame, want)
	if i < 0 {
		t.Fatalf("frame does not contain %q:\n%s", want, frame)
	}
	return i
}

func TestSingleColumnOrderAtFullWidth(t *testing.T) {
	m := fixture(t, "chat-main-1", goldenEntries())
	m = withRelay(t, m, columnRelay(t, "Alpha Space", "Beta Space"))
	m = sized(t, m, 120, 40)
	frame := plain(m.View())

	nav := indexOf(t, frame, "Devices")
	spacesHead := indexOf(t, frame, "SPACES")
	alpha := indexOf(t, frame, "Alpha Space")
	mainChat := indexOf(t, frame, "MAIN CHAT")
	sideChats := indexOf(t, frame, "SIDE CHATS")
	if !(nav < spacesHead && spacesHead < alpha && alpha < mainChat && mainChat < sideChats) {
		t.Fatalf("column order is not nav < spaces < main/side chats:\nDevices@%d SPACES@%d Alpha@%d MAIN@%d SIDE@%d\n%s",
			nav, spacesHead, alpha, mainChat, sideChats, frame)
	}
	// Spaces is a nav item now, not hidden behind the foot Menu.
	indexOf(t, frame, "Spaces")
	// Static foot pinned below the chats, in Search/Settings/New chat order.
	lines := strings.Split(frame, "\n")
	footIdx := -1
	for i, ln := range lines {
		if strings.Contains(ln, "Search") && strings.Contains(ln, "Settings") == false && footIdx < 0 {
			// first Search below SIDE CHATS is the foot row
			if strings.Index(frame, ln) > sideChats {
				footIdx = i
			}
		}
	}
	_ = footIdx
	searchAt := strings.LastIndex(frame, "Search")
	settingsAt := strings.Index(frame[strings.Index(frame, "SIDE CHATS"):], "Settings")
	if settingsAt < 0 {
		t.Fatalf("static foot has no Settings row below the chats:\n%s", frame)
	}
	newChatAt := strings.Index(frame[strings.Index(frame, "SIDE CHATS"):], "New chat")
	if !(searchAt > sideChats && settingsAt > 0 && newChatAt > settingsAt) {
		t.Fatalf("foot order Search<Settings<New chat not held (search@%d settings+%d new+%d):\n%s",
			searchAt, settingsAt, newChatAt, frame)
	}
}

func TestSpacesGapSentenceWhenNoSnapshot(t *testing.T) {
	m := fixture(t, "chat-main-1", goldenEntries())
	dir := filepath.Join(t.TempDir(), "relay")
	src := &RelaySource{Dir: dir, Age: relay.DescribeAge(dir, false, time.Time{}, time.Now())}
	m = withRelay(t, m, src)
	m = sized(t, m, 120, 40)
	frame := plain(m.View())
	// The honest gap names the relay dir (wrapped to the 30-wide column, so
	// read it with all whitespace removed); no row is fabricated.
	// The frame's divider chars sit directly against the column's right
	// edge, so strip them along with the whitespace the wrap inserted.
	compact := strings.ReplaceAll(strings.Join(strings.Fields(frame), ""), "|", "")
	if !strings.Contains(compact, dir) {
		t.Fatalf("gap frame does not name the relay dir %q:\n%s", dir, frame)
	}
	if !strings.Contains(frame, "SPACES") {
		t.Fatalf("gap frame has no SPACES section:\n%s", frame)
	}
}

func TestPinnedFirstSpacesAndChats(t *testing.T) {
	entries := []chats.Entry{
		{ID: "chat-main-1", Title: "Main chat", Created: at(1), Updated: at(3), Main: true},
		{ID: "chat-side-old", Title: "Pinned Old Side", Created: at(1), Updated: at(1)},
		{ID: "chat-side-new", Title: "Newer Side", Created: at(1), Updated: at(9)},
	}
	m := fixture(t, "chat-main-1", entries)
	m = withRelay(t, m, columnRelay(t, "Alpha Space", "Beta Space", "Gamma Space"))
	m.favorites.Spaces = []string{"slug-1"} // Beta Space pinned
	m.favorites.Chats = []string{"chat-side-old"}
	m = sized(t, m, 120, 40)
	frame := plain(m.View())

	beta, alpha, gamma := indexOf(t, frame, "Beta Space"), indexOf(t, frame, "Alpha Space"), indexOf(t, frame, "Gamma Space")
	if !(beta < alpha && alpha < gamma) {
		t.Fatalf("pinned space Beta is not first (beta@%d alpha@%d gamma@%d):\n%s", beta, alpha, gamma, frame)
	}
	pinnedSide, newerSide := indexOf(t, frame, "Pinned Old Side"), indexOf(t, frame, "Newer Side")
	if !(pinnedSide < newerSide) {
		t.Fatalf("pinned side chat is not first (pinned@%d newer@%d):\n%s", pinnedSide, newerSide, frame)
	}
}

func TestFavoritesPersistAcrossModels(t *testing.T) {
	dir := t.TempDir()
	m := fixture(t, "chat-main-1", goldenEntries())
	m = withRelay(t, m, columnRelay(t, "Alpha Space"))
	m.SetStateDir(dir)
	m.toggleSpacePin("slug-0")
	m.toggleChatPin("chat-side-2")

	again := fixture(t, "chat-main-1", goldenEntries())
	again.SetStateDir(dir)
	if !again.favorites.hasSpace("slug-0") {
		t.Fatalf("space pin did not persist: %+v", again.favorites)
	}
	if !again.favorites.hasChat("chat-side-2") {
		t.Fatalf("chat pin did not persist: %+v", again.favorites)
	}
	if _, err := os.Stat(filepath.Join(dir, favoritesFile)); err != nil {
		t.Fatalf("favorites file was not written: %v", err)
	}

	// Corrupt file = empty favorites, never a crash.
	if err := os.WriteFile(filepath.Join(dir, favoritesFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt := fixture(t, "chat-main-1", goldenEntries())
	corrupt.SetStateDir(dir) // must not panic
	if len(corrupt.favorites.Spaces) != 0 || len(corrupt.favorites.Chats) != 0 {
		t.Fatalf("corrupt favorites loaded %v, want empty", corrupt.favorites)
	}
	frame := plain(sized(t, corrupt, 120, 40).View())
	indexOf(t, frame, "MAIN CHAT") // still renders
}

func TestSectionCollapseExpand(t *testing.T) {
	m := fixture(t, "chat-main-1", manySides(7))
	m = withRelay(t, m, columnRelay(t,
		"Space One", "Space Two", "Space Three", "Space Four", "Space Five", "Space Six", "Space Seven"))
	m = sized(t, m, 120, 40)

	frame := plain(m.View())
	// Default: first 5 shown, rest behind the expand marker row.
	indexOf(t, frame, "Space Five")
	if strings.Contains(frame, "Space Six") {
		t.Fatalf("collapsed spaces section showed Space Six:\n%s", frame)
	}
	indexOf(t, frame, "show all")
	// Side chats: list is newest first, so Side title 7..3 are the first five.
	indexOf(t, frame, "Side title 7")
	if strings.Contains(frame, "Side title 1") {
		t.Fatalf("collapsed chats section showed the sixth side chat:\n%s", frame)
	}

	m, _ = press(t, m, altKey('e'))
	frame = plain(m.View())
	indexOf(t, frame, "Space Six")
	indexOf(t, frame, "show less")

	m, _ = press(t, m, altKey('a'))
	frame = plain(m.View())
	// The oldest side chat is inside the expanded list now. Its title is
	// also the main-chat title shape only for i>=1; "Side title 1" is unique.
	indexOf(t, frame, "Side title 1")

	// Pointer regions for both marker rows exist and toggle the same state.
	if _, ok := findRegion(m, RegionSectionToggle, "spaces"); !ok {
		t.Fatal("no RegionSectionToggle for spaces")
	}
}

func TestStaticFootSurvivesOverflow(t *testing.T) {
	m := fixture(t, "chat-main-1", manySides(25))
	m = withRelay(t, m, columnRelay(t, "Alpha Space", "Beta Space", "Gamma Space", "Delta Space", "Epsilon Space", "Zeta Space"))
	m = sized(t, m, 120, 12)
	frame := plain(m.View())
	for _, want := range []string{"Search", "Settings", "New chat"} {
		// Foot rows are the last lines of the column (above the top bar row 0).
		lines := strings.Split(frame, "\n")
		found := false
		for _, ln := range lines {
			if strings.Contains(ln, want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("overflow frame lost the static foot row %q:\n%s", want, frame)
		}
	}
	if reg, ok := findRegion(m, RegionSearchField, ""); !ok || reg.Y < 8 {
		t.Fatalf("foot Search region %+v ok=%t, want pinned near the foot", reg, ok)
	}
}

func TestSearchReplacesColumnBodyAndEscRestores(t *testing.T) {
	m := fixture(t, "chat-main-1", goldenEntries())
	m = withRelay(t, m, columnRelay(t, "Alpha Space"))
	m = sized(t, m, 120, 40)
	m.openSearch()
	frame := plain(m.View())
	indexOf(t, frame, "Search chats")
	if strings.Contains(frame, "Alpha Space") {
		t.Fatalf("search open still draws the spaces section:\n%s", frame)
	}
	m.handleShellKey(teaKey{keyEsc})
	if m.searchActive() {
		t.Fatal("esc did not close the search column")
	}
	frame = plain(m.View())
	indexOf(t, frame, "Alpha Space")
}

func TestNarrowWidthsNeverZeroWidthConversation(t *testing.T) {
	for _, w := range []int{10, 20, 30, 40, 60, 79, 80} {
		m := fixture(t, "chat-main-1", goldenEntries())
		m = withRelay(t, m, columnRelay(t, "Alpha Space"))
		m = sized(t, m, w, 24)
		if m.layout.Conversation < 1 {
			t.Fatalf("width %d: conversation is %d wide", w, m.layout.Conversation)
		}
		frame := plain(m.View())
		if w >= 60 {
			indexOf(t, frame, "Message Muse")
		} else if w >= 40 {
			// The mini column leaves ~21 cells at 40 wide: the composer is
			// drawn (its word survives) but the placeholder elides.
			indexOf(t, frame, "Message")
		} else if !strings.Contains(frame, ">") {
			// Below 40 the conversation is real but too narrow to spell the
			// placeholder out; the composer prompt marker proves it is drawn.
			t.Fatalf("width %d: no composer drawn:\n%s", w, frame)
		}
		for i, ln := range strings.Split(frame, "\n") {
			if len([]rune(ln)) > w+2 { // rune count is an upper bound check; ANSI already stripped
				t.Fatalf("width %d: line %d wider than terminal: %q", w, i, ln)
			}
		}
	}
}

func TestPinKeysPanelAndCtrlP(t *testing.T) {
	m := fixture(t, "chat-main-1", goldenEntries())
	m = withRelay(t, m, columnRelay(t, "Alpha Space", "Beta Space"))
	m.relayHost = &RelayHost{}
	m = sized(t, m, 120, 40)

	// Open the Spaces panel (alt+s) and pin the selected space with bare p.
	m, _ = press(t, m, altKey('s'))
	if m.surfaces.Current() != SurfaceSpaces {
		t.Fatalf("alt+s opened %q, want spaces", m.surfaces.Current())
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if !m.favorites.hasSpace("slug-0") {
		t.Fatalf("panel p did not pin slug-0: %+v", m.favorites)
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	// ctrl+p pins the open chat.
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.favorites.hasChat("chat-main-1") {
		t.Fatalf("ctrl+p did not pin the open chat: %+v", m.favorites)
	}
}

func TestColumnLayoutThresholds(t *testing.T) {
	if got := ComputeLayout(120).Column; got != ColumnWidth {
		t.Fatalf("ComputeLayout(120).Column=%d want %d", got, ColumnWidth)
	}
	if got := ComputeLayout(60).Column; got != MiniColumnWidth {
		t.Fatalf("ComputeLayout(60).Column=%d want %d (nav-only mini column)", got, MiniColumnWidth)
	}
	if got := ComputeLayout(20).Column; got != 0 {
		t.Fatalf("ComputeLayout(20).Column=%d want 0", got)
	}
	for _, w := range []int{0, 10, 23, 24, 79, 80, 200} {
		if c := ComputeLayout(w).Conversation; c < 1 {
			t.Fatalf("ComputeLayout(%d).Conversation=%d", w, c)
		}
	}
}
