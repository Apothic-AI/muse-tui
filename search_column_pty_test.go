//go:build linux

package main

// The search column in the REAL program, in a REAL terminal (swarm-dv5g).
//
// The model arms in internal/ui assert the frames the model draws. They cannot
// see the program: Tom's report ("the search column was open by default") came
// from a launch, not a model. So this clause drives the built binary on a pty,
// in mock Link, and reads the screen a person would read:
//
//   - at launch the column is NOT there and the chat list is (the positive
//     control — an absence over a blank screen would prove nothing);
//   - ctrl+F puts it on screen, with the query filtering live;
//   - esc takes it away again and the chat list comes back.
//
// MOCK EVERY TIME: the core is the scripted double, no gadget is paired and
// nothing here touches Muse. It is not a live-Link result and must never be
// reported as one.

import (
	"strings"
	"testing"
)

func TestTerminalSearchColumnIsInvokedNotPermanent(t *testing.T) {
	program := buildProgram(t)
	core := buildCoreDouble(t, "mock_ok")
	state := t.TempDir()
	tm := startTerminal(t, []string{program, "--mock", "--tier", "mono", "--state-dir", state, "--core", core},
		terminalEnv(state), terminalCols, terminalRows)
	tm.waitFor(composerLine, terminalBound)

	launch := tm.screen().text()
	if strings.Contains(launch, "Search chats") || strings.Contains(launch, "menu: archived") {
		t.Fatalf("the launch screen draws the search column:\n%s", launch)
	}
	if !strings.Contains(launch, "MAIN CHAT") {
		t.Fatalf("the launch screen has no chat list, so the search absence would prove nothing:\n%s", launch)
	}

	tm.send("\x06") // ctrl+F
	tm.waitFor("Search chats", terminalBound)
	tm.send("new")
	tm.waitFor("Search: new", terminalBound)
	searching := tm.screen().text()
	if !strings.Contains(searching, "RESULTS (1)") || !strings.Contains(searching, "New chat") {
		t.Fatalf("the search screen does not list the matching chat:\n%s", searching)
	}

	// A terminal writes diffs, so "the column is gone" is only observable through
	// something that changes when it goes: the composer's placeholder comes back.
	before := strings.Count(tm.visible(), "Message Muse")
	tm.send("\x1b")
	tm.waitForCount("Message Muse", before+1, terminalBound)
	after := tm.screen().text()
	if strings.Contains(after, "Search: new") || strings.Contains(after, "menu: archived") || strings.Contains(after, "RESULTS") {
		t.Fatalf("esc left the search column on screen:\n%s", after)
	}
	if !strings.Contains(after, "MAIN CHAT") {
		t.Fatalf("esc did not put the chat list back:\n%s", after)
	}

	tm.send("\x03") // ctrl+C quits
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Fatalf("the program exited %d after esc then ctrl+C", code)
	}
}
