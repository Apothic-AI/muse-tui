//go:build linux

package main

// Shared support for the real-transport cells (swarm-wd8e).

import (
	"strings"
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
