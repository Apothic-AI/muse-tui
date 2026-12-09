package ui

// The search column is invoked, never permanent (swarm-dv5g: Tom, "I noticed the
// search column was open by default. It should only be visible when searching").
//
// Two structural arms, both required: a negative arm that the column is absent
// when no search is open, and a positive arm that it is present while one is.
// The negative arm alone would be satisfied by a blank frame, so every absence
// assertion here also asserts the chat list that should be there instead - the
// positive control that the instrument could have seen the column.

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// searchMarkers are the strings only the search column draws. "Search chats" is
// the empty-field header and "menu: archived" is the search field's own menu;
// neither belongs in a frame where no search is open.
var searchMarkers = []string{"Search chats", "menu: archived", "Search: ", "RESULTS"}

// layoutWidths are a full, the two advertised screens, and one below the full
// threshold where the chats column is collapsed — the widths where a search has
// to reflow rather than draw into a pane with no width.
var layoutWidths = [][2]int{{200, 60}, {120, 40}, {80, 24}, {40, 12}, {20, 10}}

// TestSearchColumnAbsentUntilSearchInvoked is the negative arm: on launch, and
// after both endings, the frame carries the chat list and none of the search
// column's markers, at every tier and every width.
func TestSearchColumnAbsentUntilSearchInvoked(t *testing.T) {
	for _, tier := range allTiers {
		for _, size := range layoutWidths {
			w, h := size[0], size[1]
			m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), w, h)

			frames := map[string]string{"launch": plain(m.View())}

			// Search, then finish it: enter is the completed ending.
			opened := m
			opened.handleShellKey(teaKey{keyCtrlF})
			opened.input.SetValue("plan")
			opened.handleShellKey(teaKey{keyEnter})
			frames["after enter"] = plain(opened.View())

			// Search, then dismiss it: esc is the other ending.
			escaped := m
			escaped.handleShellKey(teaKey{keyCtrlF})
			escaped.input.SetValue("plan")
			escaped.handleShellKey(teaKey{keyEsc})
			frames["after esc"] = plain(escaped.View())

			for name, frame := range frames {
				// Positive control first: the frame is a drawn app, not a blank one,
				// so the absence below can be seen to be an absence. The control line
				// under the composer is drawn at every width and clips rather than
				// vanishes, so it does not depend on the column being there.
				if !strings.Contains(frame, "enter send") {
					t.Fatalf("%v %dx%d: %s frame has no composer control line, so nothing rendered and the search absence would prove nothing:\n%s",
						tier, w, h, name, frame)
				}
				if w >= FullFrom && !strings.Contains(frame, "MAIN CHAT") {
					t.Fatalf("%v %dx%d: %s frame has no chat list where the column exists:\n%s",
						tier, w, h, name, frame)
				}
				if w >= RailOnlyFrom && !strings.Contains(frame, " Search") {
					t.Fatalf("%v %dx%d: %s frame has no Search row in the rail:\n%s",
						tier, w, h, name, frame)
				}
				for _, marker := range searchMarkers {
					if strings.Contains(frame, marker) {
						t.Fatalf("%v %dx%d: %s frame draws the search column (%q) with no search open:\n%s",
							tier, w, h, name, marker, frame)
					}
				}
			}
		}
	}
}

// TestSearchColumnRendersWhileSearching is the positive arm: while a search is
// open the column is on screen at every tier and width — in the chats column's
// place when it exists, and in the conversation pane's place when the column is
// collapsed, so a search key never draws into nothing.
func TestSearchColumnRendersWhileSearching(t *testing.T) {
	for _, tier := range allTiers {
		for _, size := range layoutWidths {
			w, h := size[0], size[1]
			m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), w, h)

			// The named seam the pointer path will call (swarm-7x2p) and the
			// keybinding must land on the same state.
			clicked := m
			clicked.openSearch()
			viaKey := m
			viaKey.handleShellKey(teaKey{keyCtrlF})
			if plain(clicked.View()) != plain(viaKey.View()) {
				t.Fatalf("%v %dx%d: openSearch() and ctrl+F draw different frames:\n--- seam ---\n%s\n--- key ---\n%s",
					tier, w, h, plain(clicked.View()), plain(viaKey.View()))
			}

			viaKey.input.SetValue("plan")
			frame := plain(viaKey.View())
			if !strings.Contains(frame, "Search: plan") {
				t.Fatalf("%v %dx%d: the open search column does not name the query:\n%s", tier, w, h, frame)
			}
			if !strings.Contains(frame, "menu: archived (1)") {
				t.Fatalf("%v %dx%d: the open search column does not carry the archived menu:\n%s", tier, w, h, frame)
			}
			if !strings.Contains(frame, "Read the plan") && w >= FullFrom {
				t.Fatalf("%v %dx%d: the open search column does not list the matching chat:\n%s", tier, w, h, frame)
			}
			if w < FullFrom && !strings.Contains(frame, "RESULTS (1)") {
				// Below the full width the column, and this pane, are narrow enough
				// that a title clips; the result count is the same statement and it
				// survives the clip.
				t.Fatalf("%v %dx%d: the open search column does not report its result count:\n%s", tier, w, h, frame)
			}
			if strings.Contains(frame, "Fix the build") && w >= FullFrom {
				// At full width the conversation still names the open chat in its
				// header, so the frame may carry the non-matching title outside the
				// column. The column's own list is asserted below on its own.
				t.Logf("%v %dx%d: the non-matching chat appears outside the column; the column list is checked directly", tier, w, h)
			}
			less := m
			less.openSearch()
			less.input.SetValue("plan")
			block := plain(less.chatsBlock(ChatsWidth, 20))
			if strings.Contains(block, "Fix the build") {
				t.Fatalf("%v %dx%d: the search column lists a non-matching chat:\n%s", tier, w, h, block)
			}

			// The rail's own Search row is the marker that says the column is
			// open; a person scanning the rail must see it, at every width with
			// a rail.
			if w >= RailOnlyFrom {
				if !strings.Contains(frame, ">Search") {
					t.Fatalf("%v %dx%d: the rail does not mark Search active while the search column is open:\n%s",
						tier, w, h, frame)
				}
			}
		}
	}
}

// TestSearchColumnRailRowIsTheSeam pins the rail row a pointer hit region maps a
// click to, so swarm-7x2p can name the row by meaning instead of counting, and a
// future rail row cannot silently shift the Search target.
func TestSearchColumnRailRowIsTheSeam(t *testing.T) {
	m := fixture(t, "chat-main-1", goldenEntries())
	items := m.railItems()
	if got := items[railSearchIndex].label; got != "Search" {
		t.Fatalf("rail row %d is %q, and railSearchIndex says it is Search; a pointer hit region would open the wrong panel",
			railSearchIndex, got)
	}
}

// TestSearchColumnClickOnRailOpensIt is the pointer path, exercised without a
// mouse: the row's index is what a click resolves to, and the action it maps to
// is openSearch. This is the seam swarm-7x2p wires a real click into.
func TestSearchColumnClickOnRailOpensIt(t *testing.T) {
	m := sized(t, fixtureTier(t, Tier256, "chat-main-1", goldenEntries()), 120, 40)
	if m.searchActive() {
		t.Fatal("the fixture opened with a search already active")
	}
	if m.railItems()[railSearchIndex].label != "Search" {
		t.Fatalf("rail row %d is not Search", railSearchIndex)
	}
	m.openSearch() // what the rail click will call
	if !m.searchActive() {
		t.Fatal("openSearch() did not open the search column")
	}
	if !strings.Contains(plain(m.View()), "Search chats") {
		t.Fatalf("the opened search column draws no search header:\n%s", plain(m.View()))
	}
}

// The search column at the three advertised widths, recorded at all four tiers
// (swarm-dv5g). This is the SHOWN side of the layout; main-* is the hidden side.
func TestSearchScreensAtTheThreeWidths(t *testing.T) {
	for _, tier := range allTiers {
		for _, size := range threeWidths {
			w, h := size[0], size[1]
			m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), w, h)
			m.openSearch()
			m.input.SetValue("plan")
			name := fmt.Sprintf("search-%dx%d", w, h)
			frame(t, tier, w, name, func(Tokens, Glyphs, Motion) []string {
				return splitView(m.View())
			})
		}
	}
}

// The search column below the full threshold, where the chats column is
// collapsed: it takes the conversation pane's place rather than drawing into a
// pane with no width.
func TestSearchScreenWhenTheColumnIsCollapsed(t *testing.T) {
	for _, tier := range allTiers {
		m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), 40, 12)
		m.openSearch()
		m.input.SetValue("plan")
		frame(t, tier, 40, "search-collapsed-40x12", func(Tokens, Glyphs, Motion) []string {
			return splitView(m.View())
		})
	}
}

// The keybinding itself must reach the column through Update, not only through a
// direct handleShellKey call: that is the route a person's ctrl+F takes.
func TestSearchKeyArrivesThroughUpdate(t *testing.T) {
	for _, tier := range allTiers {
		m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), 120, 40)
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
		got := next.(Model)
		if got.panel != "chats" && got.surfacesOpen() {
			t.Fatalf("%v: a surface opened instead of the search column", tier)
		}
		if !got.searchActive() {
			t.Fatalf("%v: ctrl+F through Update did not open the search column", tier)
		}
		if !strings.Contains(plain(got.View()), "Search chats") {
			t.Fatalf("%v: the frame after ctrl+F does not draw the search column:\n%s", tier, plain(got.View()))
		}
		next, _ = got.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if closed := next.(Model); closed.searchActive() {
			t.Fatalf("%v: esc through Update did not close the search column", tier)
		}
	}
}
