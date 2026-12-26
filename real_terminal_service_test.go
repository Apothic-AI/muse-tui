//go:build linux

package main

// swarm-wd8e.1: the TUI on the LIVE transport the frame itself names.
//
// The turn cell above runs --real, the direct Link, which the installed core
// refuses with a NAMED reason (core log, 2026-12-11T01:36Z): the direct
// transport opens the Link itself and needs the full SDK, which ships with the
// musegadget service rather than inside this app. The remedy in that error is
// --transport service, and the TUI's own mapping (transportFor, main.go) sends
// the FLAGLESS run to "service" — the running musegadget service socket.
//
// This cell is the turn cell with --real removed: same state root, same core,
// same pty drive. The turn predicate is the program's own completion marker,
// "last turn ended (<stopReason>)" (conversation.go WaitIdle), because the
// first version of this cell polled for the composer line and passed
// vacuously — the composer is persistent chrome and was already drawn before
// the keystroke (measured: ANSWERED=true with BYTES_SINCE_SEND=0). The screen
// change measured next was ALSO not the turn: it was the session/load history
// replay, which the TUI names — "still reading earlier messages - your message
// is still in the box, nothing was sent" (model.go). So the cell waits for the
// replay to clear, sends, and waits for the stop marker.

import (
	"os"
	"strings"
	"testing"
	"time"
)

// replayLine is what the resuming state draws while session/load replays the
// chat's stored history; the send is held while it is up.
const replayLine = "reading earlier messages"

// turnEndedLine is the WaitIdle detail the TUI draws once a turn has stopped.
const turnEndedLine = "last turn ended"

func TestRealTransportTurnViaService(t *testing.T) {
	requireLiveTransportOptIn(t)
	if _, err := os.Stat(provisionedRoot); err != nil {
		t.Skipf("no provisioned root at %s: %v", provisionedRoot, err)
	}
	program := buildProgram(t)

	// FLAGLESS transport: transportFor maps no flag to "service".
	argv := []string{program, "--tier", "mono", "--state-dir", provisionedRoot}
	for _, candidate := range coreCandidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			argv = append(argv, "--core", candidate)
			t.Logf("CORE_OVERRIDE=%s", candidate)
			break
		}
	}

	tm := startTerminal(t, argv, terminalEnv(provisionedRoot), terminalCols, terminalRows)
	defer func() {
		t.Logf("exit code %d", settleTerminal(tm))
	}()

	composer := pollUntil(tm, composerLine, terminalBound)
	chats := pollUntil(tm, mainChatRow, 2*time.Second)
	t.Logf("FIRST_FRAME composer=%v chats=%v", composer, chats)
	// The banner carries "link: <transport> - paired: <yes/no>", the program's
	// own statement of which transport this turn runs on, so it is recorded on
	// every path rather than only when something fails.
	t.Logf("BANNER:\n%s", tm.visible())

	if !composer && chats {
		// A Chats panel has no composer, so open the chat the panel is offering.
		tm.send("\r")
		composer = pollUntil(tm, composerLine, terminalBound)
		t.Logf("AFTER_ENTER composer=%v", composer)
	}

	if !composer && blockedOnInstall(tm) {
		t.Logf("BLOCKED_FRAME:\n%s", tm.visible())
		t.Skipf("the service transport also sits on the install step; COMPOSER=%v", composer)
	}
	if !composer {
		t.Fatalf("the program never reached a composer; the frame it drew:\n%s", tm.tail())
	}

	// The send is held while session/load replays the stored history, so the
	// replay is waited out BEFORE the keystroke: a message typed into the
	// resuming state stays in the box and never becomes a turn. The wait is
	// bounded and its outcome is reported either way. Measured (2026-12-11):
	// even after the replay line left the screen the state was still resuming,
	// so one Enter is not enough — the submit is retried until the turn marker
	// appears. An Enter on an empty composer is a no-op, so retries are safe.
	replayCleared := false
	deadline := time.Now().Add(realTurnBound)
	for time.Now().Before(deadline) {
		if !strings.Contains(tm.visible(), replayLine) {
			replayCleared = true
			break
		}
		select {
		case <-tm.exited:
			replayCleared = !strings.Contains(tm.visible(), replayLine)
		case <-time.After(25 * time.Millisecond):
		}
	}
	t.Logf("REPLAY_CLEARED=%v", replayCleared)

	// Type the message once; the retries below only press Enter, so the text
	// is never duplicated by a retry.
	tm.send("hello from the pty")

	mark := tm.mark()
	ended := false
	submitAttempts := 0
	deadline = time.Now().Add(realTurnBound)
	for time.Now().Before(deadline) {
		if strings.Contains(tm.visible(), turnEndedLine) {
			ended = true
			break
		}
		tm.send("\r")
		submitAttempts++
		settle := time.Now().Add(2 * time.Second)
		for time.Now().Before(settle) {
			select {
			case <-tm.exited:
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	visible := tm.since(mark)
	t.Logf("TURN_ENDED=%v SUBMIT_ATTEMPTS=%d BYTES_SINCE_SEND=%d", ended, submitAttempts, len(visible))
	t.Logf("SINCE_SEND:\n%s", visible)

	if !ended {
		t.Errorf("no turn completed via the service transport within %s: no %q line appeared (REPLAY_CLEARED=%v, SUBMIT_ATTEMPTS=%d)", realTurnBound, turnEndedLine, replayCleared, submitAttempts)
		t.Logf("TAIL_ON_FAILURE:\n%s", tm.tail())
	}
}
