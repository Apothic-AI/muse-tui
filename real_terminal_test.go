//go:build linux

package main

// swarm-wd8e: the TUI on the REAL transport, inside the repo's own pty harness.
//
// The earlier measurements (swarm-ht7n, cell four) drove the installed binary through
// script(1) and got no turn. This file uses startTerminal, so the drive is no longer
// a variable.
//
// THE MARKER WAS WRONG, which is why this cell opens a chat. Once the state root is
// provisioned and paired the program reaches the CHATS panel - "link: real -
// paired: yes", "MAIN CHAT" - and the composer line "Message Muse" is not drawn
// there. Waiting for it therefore tested a surface the program had not opened. The
// mock cells open straight into a conversation, which is why they never met this.

import (
	"os"
	"strings"
	"testing"
	"time"
)

// provisionedRoot is the state root the earlier real cell used.
const provisionedRoot = "/home/bitnom/.local/state/muse-for-linux"

// realTurnBound is the ceiling for one turn. The earlier cells used 150 s, 260 s and
// staged keys with the same result.
const realTurnBound = 120 * time.Second

// mainChatRow is what the Chats panel draws.
const mainChatRow = "MAIN CHAT"

// coreCandidates are EXECUTABLES, tried in order. --core takes an executable and
// refuses a directory, so the installed core is named at bin/muse-core.
var coreCandidates = []string{
	"/home/bitnom/.local/share/muse-for-linux/core/current/bin/muse-core",
	"/home/bitnom/.herdr/worktrees/muse-for-linux/qwen4-clearing/muse-core/run.sh",
}

// pollUntil reports whether want appears within bound WITHOUT failing the test, so a
// negative result is a measurement rather than an abort.
func pollUntil(tm *terminal, want string, bound time.Duration) bool {
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if strings.Contains(tm.visible(), want) {
			return true
		}
		select {
		case <-tm.exited:
			return strings.Contains(tm.visible(), want)
		case <-time.After(25 * time.Millisecond):
		}
	}
	return strings.Contains(tm.visible(), want)
}

func TestRealTransportTurnUnderThePtyHarness(t *testing.T) {
	requireLiveTransportOptIn(t)
	if _, err := os.Stat(provisionedRoot); err != nil {
		t.Skipf("no provisioned root at %s: %v - a real cell needs one, and the absence is named rather than skipped silently", provisionedRoot, err)
	}
	program := buildProgram(t)

	argv := []string{program, "--real", "--tier", "mono", "--state-dir", provisionedRoot}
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

	// The program's first frame is whatever its state calls for: a conversation, the
	// Chats panel, or the wizard. All three are results, and the cell reports which one
	// arrived rather than demanding one.
	composer := pollUntil(tm, composerLine, terminalBound)
	chats := pollUntil(tm, mainChatRow, 2*time.Second)
	t.Logf("FIRST_FRAME composer=%v chats=%v", composer, chats)

	// A Chats panel has no composer, so open the chat the panel is offering.
	if !composer && chats {
		tm.send("\r")
		composer = pollUntil(tm, composerLine, terminalBound)
		t.Logf("AFTER_ENTER composer=%v", composer)
	}

	if !composer && blockedOnInstall(tm) {
		// The machine is not registered, so the program is on the install step and no
		// conversation exists to type into. That is a state, not a failed promise: it is
		// reported as such, and the turn claim is left unmade rather than asserted.
		// The frame is logged too, because WHICH state matched decides what blocks the
		// turn (swarm-wd8e.1: an install state and a skipped-registration note are not
		// the same blocker).
		t.Logf("BLOCKED_FRAME:\n%s", tm.visible())
		t.Skipf("the real transport sits on the install step (COMPOSER=%v); a turn is not reachable until registration completes", composer)
	}
	if !composer {
		t.Fatalf("the program never reached a composer; the frame it drew:\n%s", tm.tail())
	}

	mark := tm.mark()
	tm.send("hello from the pty\r")
	answered := pollUntil(tm, composerLine, realTurnBound)
	visible := tm.since(mark)
	t.Logf("ANSWERED=%v BYTES_SINCE_SEND=%d", answered, len(visible))
	t.Logf("SINCE_SEND:\n%s", visible)

	if !answered {
		t.Errorf("no turn completed on the real transport through the repo pty harness within %s", realTurnBound)
	}
}
