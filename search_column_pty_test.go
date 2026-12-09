//go:build linux

package main

// The search column in the REAL program, in a REAL terminal (swarm-dv5g).
//
// The model arms in internal/ui assert the frames the model draws. They cannot
// see the program: Tom's report ("the search column was open by default") came
// from a launch, not a model. So this clause drives the built binary on a pty,
// in mock Link, and reads the screen a person would read.
//
// THE FIRST VERSION OF THIS CLAUSE WAS WRONG, and how it was wrong is the point
// (swarm-dv5g review). It read tm.screen().text() the moment the composer
// appeared, and the composer is drawn BEFORE the chats column reaches its steady
// state, so the assertion ran against a frame that predated the search rows. A
// passing frame proves nothing about the screen a person sees. Every read here
// is now a SETTLED screen - two captures a quiet window apart, identical - and
// the launch read is taken at the age a person looks at it (>= 6s), not at the
// first frame that contains anything.
//
// Both directions are asserted, and each with a positive control, because an
// absence over a blank or half-drawn screen is satisfiable by nothing at all:
//
//   - launch: no search marker, AND the chat list and composer are on screen;
//   - ctrl+F: the column is there and filters live;
//   - esc: every search marker is GONE from the settled screen, and the chat
//     list and composer are back.
//
// MOCK EVERY TIME: the core is the scripted double, no gadget is paired and
// nothing here touches Muse. It is not a live-Link result.

import (
	"strings"
	"testing"
	"time"
)

// settleQuiet is how long the screen must be unchanged before it counts as the
// steady state. A terminal writes diffs, so "unchanged for a while" is the only
// way to know a frame is finished rather than mid-draw.
const settleQuiet = 800 * time.Millisecond

// settleBound bounds the wait for that steady state.
const settleBound = 15 * time.Second

// launchAge is the age at which the launch screen is judged. A person reads the
// frame seconds after it appears; the review found the defect at 6s and it was
// still there at 18s. Judging earlier than this is what let the first version of
// this clause pass a frame nobody ever sees.
const launchAge = 6 * time.Second

// settledScreen returns the screen once it has stopped changing: two reads a
// quiet window apart are identical. It fails rather than returning a frame that
// never settled, because a screen that never stops moving at idle is its own
// defect and must not be silently read as a steady state.
func (tm *terminal) settledScreen() string {
	tm.t.Helper()
	deadline := time.Now().Add(settleBound)
	prev := tm.screen().text()
	stableSince := time.Now()
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		cur := tm.screen().text()
		if cur != prev {
			prev = cur
			stableSince = time.Now()
			continue
		}
		if time.Since(stableSince) >= settleQuiet {
			return cur
		}
	}
	tm.t.Fatalf("the screen never settled within %s; last screen:\n%s", settleBound, prev)
	return prev
}

// waitUntilAge waits until the program has been running for d, so a read can be
// taken at the age a person actually looks at the frame. The wait IS the
// measurement here, not a pause before one: the review's capture schedule is
// what found the defect, so the clause has to read the same moment.
func waitUntilAge(start time.Time, d time.Duration) {
	for time.Since(start) < d {
		time.Sleep(50 * time.Millisecond)
	}
}

// assertNoSearchColumn fails if any search marker is on the settled screen. The
// markers are the strings only the search column draws; "Search chats" is its
// empty-field header, "menu: archived" is the search field's own menu and
// "RESULTS" is its result set.
func assertNoSearchColumn(t *testing.T, when, screen string) {
	t.Helper()
	for _, marker := range []string{"Search chats", "menu: archived", "RESULTS"} {
		if strings.Contains(screen, marker) {
			t.Fatalf("%s: the settled screen still draws the search column (%q):\n%s", when, marker, screen)
		}
	}
}

// assertChatListPresent is the positive control for every absence above: the
// chat list and the composer are what a frame WITHOUT a search column must
// carry, so an absence can be told from a screen that drew nothing.
func assertChatListPresent(t *testing.T, when, screen string) {
	t.Helper()
	if !strings.Contains(screen, "MAIN CHAT") {
		t.Fatalf("%s: no chat list on the settled screen, so the search absence would prove nothing:\n%s", when, screen)
	}
	if !strings.Contains(screen, "Message Muse") {
		t.Fatalf("%s: no composer on the settled screen:\n%s", when, screen)
	}
}

func TestTerminalSearchColumnIsInvokedNotPermanent(t *testing.T) {
	program := buildProgram(t)
	core := buildCoreDouble(t, "mock_ok")
	state := t.TempDir()
	start := time.Now()
	tm := startTerminal(t, []string{program, "--mock", "--tier", "mono", "--state-dir", state, "--core", core},
		terminalEnv(state), terminalCols, terminalRows)

	// The launch screen at the age a person reads it.
	waitUntilAge(start, launchAge)
	launch := tm.settledScreen()
	assertChatListPresent(t, "launch", launch)
	assertNoSearchColumn(t, "launch", launch)

	// ctrl+F puts the column on screen, and it filters while it is open.
	tm.send("\x06")
	tm.waitForScreen("Search chats", terminalBound)
	tm.send("new")
	tm.waitForScreen("Search: new", terminalBound)
	searching := tm.settledScreen()
	if !strings.Contains(searching, "menu: archived") {
		t.Fatalf("the open search column does not carry the archived menu:\n%s", searching)
	}
	if !strings.Contains(searching, "RESULTS (1)") || !strings.Contains(searching, "New chat") {
		t.Fatalf("the open search column does not list the matching chat:\n%s", searching)
	}

	// esc takes it away again. A terminal writes diffs, so the settled screen is
	// the only honest subject: "Search: new is absent" was satisfiable by a
	// redraw that had not yet repainted the header.
	tm.send("\x1b")
	tm.waitForScreen("MAIN CHAT", terminalBound)
	after := tm.settledScreen()
	assertChatListPresent(t, "after esc", after)
	assertNoSearchColumn(t, "after esc", after)

	tm.send("\x03") // ctrl+C quits
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Fatalf("the program exited %d after esc then ctrl+C", code)
	}
}
