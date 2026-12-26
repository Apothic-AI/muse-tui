//go:build linux

package main

// Shared support for the real-transport cells (swarm-wd8e).

import (
	"os"
	"strings"
	"testing"
	"time"
)

// blockedOnInstall reports whether the frame ends on the install/run-time step rather
// than on a conversation. That is a STATE the machine is in, and it decides whether a
// turn is even reachable - so the cells report it instead of demanding a composer the
// program has not opened.
func blockedOnInstall(tm *terminal) bool {
	visible := tm.visible()
	return strings.Contains(visible, "installing runtime") ||
		strings.Contains(visible, installPrompt) ||
		strings.Contains(visible, "Registration was skipped")
}

// settleTerminal closes a real TUI and returns its exit code WITHOUT failing the test.
//
// waitExit calls t.Fatalf on a timeout, and a live TUI does not exit in five seconds
// unless it is asked to - so using it in a deferred cleanup turned every real cell red
// on its own shutdown rather than on what it measured. TestRealTransportRegistration-
// Advance failed exactly that way: it asserts nothing, and still failed.
func settleTerminal(tm *terminal) int {
	tm.send("\x03")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-tm.exited:
			return tm.code
		case <-time.After(50 * time.Millisecond):
		}
	}
	return -1 // still running; reported, not fatal
}

// liveTransportEnv names the one explicit opt-in for tests that drive the real
// transport against the operator's provisioned root. Only the exact value "1" enables them.
const liveTransportEnv = "MUSE_TUI_LIVE_TRANSPORT_TESTS"

// requireLiveTransportOptIn skips the calling test unless liveTransportEnv is exactly "1".
// Each real-transport test calls it before anything else, so an unset variable launches
// nothing and sends no prompt.
func requireLiveTransportOptIn(t *testing.T) {
	t.Helper()
	if os.Getenv(liveTransportEnv) != "1" {
		t.Skipf("live-transport test skipped: set %s=1 to run it against the provisioned root; unset, it launches nothing and sends no prompt", liveTransportEnv)
	}
}
