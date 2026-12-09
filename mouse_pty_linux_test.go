//go:build linux

package main

// swarm-7x2p: REAL mouse events in a REAL terminal.
//
// The model tests (internal/ui/mouse_test.go) prove the hit regions and the
// dispatch. They cannot prove that a terminal's mouse reports reach the program
// at all: that depends on the program having turned mouse reporting on, on the
// terminal encoder's SGR sequences surviving Bubble Tea's input parser, and on
// the frame being redrawn. herdr's send-keys cannot click, so this file writes
// the sequences a terminal emulator writes, into a real pty, and reads the
// screen back.
//
// What was clicked is stated per test. What is NOT verified here: no live gadget
// is involved (mock Link, as everywhere in this file's neighbours), and the
// wizard's footer words are covered by the model test rather than here - the
// wizard's first screen on this fixture does not offer "esc" in its footer.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sgrClick is the sequence a terminal sends for a left press and release at a
// cell. SGR mouse reporting is 1-based; the program's coordinates are 0-based.
func sgrClick(x, y int) string {
	return fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x+1, y+1, x+1, y+1)
}

// sgrWheel is one wheel notch at a cell: 64 is up, 65 is down, and wheel events
// have no release in SGR reporting.
func sgrWheel(x, y int, up bool) string {
	button := 65
	if up {
		button = 64
	}
	return fmt.Sprintf("\x1b[<%d;%d;%dM", button, x+1, y+1)
}

// TestTerminalMouseRailClickOpensAndClosesAPanel: click the Feed entry in the
// icon rail, read the Feed panel out of the terminal, then click Chats and read
// the conversation back.
//
// Clicked: (column 2, row 3) - the rail's third row, "Feed" - then (2, 1),
// "Chats". Rows are 0-based here and 1-based on the wire.
func TestTerminalMouseRailClickOpensAndClosesAPanel(t *testing.T) {
	tm, _ := mockTerminalRun(t)

	// The rail must be on screen before a click on it means anything: this is the
	// positive control that the frame the click targets is the frame drawn.
	if !strings.Contains(tm.screen().text(), "Feed") {
		t.Fatalf("the rail is not on screen, so there is nothing at (2,3) to click:\n%s", tm.screen().text())
	}

	tm.send(sgrClick(2, 3))
	// After swarm-7zjr the Feed panel names the relay gap ("never synced") when no
	// sync has landed, so the click is asserted against the surface's own
	// description, not one particular gap sentence: the click opened the panel.
	tm.waitForScreen("Muse's daily briefing", terminalBound)

	tm.send(sgrClick(2, 1))
	tm.waitForScreen(composerLine, terminalBound)
}

// TestTerminalMouseChatClickOpensARecordedChat: click a chat row in the chats
// column and read the opened chat out of the terminal.
//
// Clicked: (column 12, row 8) - the first side-chat row of a seeded chat list at
// 100x30. The app answers by resuming that id and saying so.
func TestTerminalMouseChatClickOpensARecordedChat(t *testing.T) {
	tm := seededTerminalRun(t)

	// Read the row off the frame the program drew rather than assuming it: the
	// column's rows depend on which chats are recorded, and the app adds the chat
	// its own session minted. A person aims at the row they can see.
	row, ok := rowOfWord(tm.screen().text(), "Second seeded chat")
	if !ok {
		t.Fatalf("the seeded chat is not in the column, so there is nothing to click:\n%s",
			tm.screen().text())
	}

	tm.send(sgrClick(12, row))
	tm.waitForScreen("Opened chat", terminalBound)
	if !strings.Contains(tm.screen().text(), "not received now") {
		t.Fatalf("the opened chat did not say its history was replayed:\n%s", tm.screen().text())
	}
}

// TestTerminalMouseWheelScrollsTheConversation: the wheel moves the transcript.
//
// Clicked: nothing; wheeled one notch up at (60, 6), inside the conversation
// pane, after a resize to 12 rows so the transcript is longer than the pane.
func TestTerminalMouseWheelScrollsTheConversation(t *testing.T) {
	tm, _ := mockTerminalRun(t)
	tm.send("a message long enough to fill the panes\r")
	tm.waitFor("[mock core] heard you", terminalBound)

	// A short terminal makes the transcript overflow, which is the only state in
	// which a wheel notch has somewhere to go.
	tm.setSize(100, 12)
	time.Sleep(300 * time.Millisecond)

	before := tm.screen().text()
	tm.send(sgrWheel(60, 6, true))

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if tm.screen().text() != before {
			// The wheel changed the frame and the program is still alive.
			if !strings.Contains(tm.screen().text(), "muse") {
				t.Fatalf("the frame after a wheel notch is not the app's:\n%s", tm.screen().text())
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("a wheel notch over the conversation changed nothing; screen:\n%s", tm.screen().text())
}

// rowOfWord is the screen row containing a phrase, so a test can aim where the
// program actually drew something instead of at a coordinate it assumed.
func rowOfWord(screen, phrase string) (int, bool) {
	for i, line := range strings.Split(screen, "\n") {
		if strings.Contains(line, phrase) {
			return i, true
		}
	}
	return 0, false
}

// seededTerminalRun starts the real program with a chat index already on disk, so
// the chats column has rows a pointer can be aimed at. The ids are deliberately
// not the session id fakecore reports: the row clicked is a chat that is NOT
// open, which is the case the click exists for.
func seededTerminalRun(t *testing.T) *terminal {
	t.Helper()
	program := buildProgram(t)
	core := buildCoreDouble(t, "mock_ok")
	stateDir := t.TempDir()
	index := `{"entries":[
		{"id":"11111111-1111-4111-8111-111111111111","title":"The seeded chat","created":"2026-12-01T00:00:00Z","updated":"2026-12-02T00:00:00Z","main":true},
		{"id":"22222222-2222-4222-8222-222222222222","title":"Second seeded chat","created":"2026-12-01T00:00:00Z","updated":"2026-12-03T00:00:00Z"}
	]}`
	if err := os.WriteFile(filepath.Join(stateDir, "chats.json"), []byte(index), 0o600); err != nil {
		t.Fatalf("seeding the chat index: %v", err)
	}
	argv := []string{program, "--mock", "--tier", "mono", "--state-dir", stateDir, "--core", core}
	tm := startTerminal(t, argv, terminalEnv(stateDir), terminalCols, terminalRows)
	tm.waitFor(composerLine, terminalBound)
	return tm
}
