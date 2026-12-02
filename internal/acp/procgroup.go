package acp

// The core's process group, docs/design/lifecycle.md 4.1.
//
// The child gets a group of its own (Setpgid) and is stopped by signalling that
// group: SIGTERM, then SIGKILL after CloseGrace. Killing only the direct child
// is safe today purely because run.sh execs python, which is a property of a
// shell script rather than of this code. A bundled artifact may launch through a
// wrapper, and the wrapper's children would survive a direct-child kill.
//
// The group is also what lets a stale-core reap (lifecycle.ReapStale) reach a
// launcher's helpers instead of leaving them behind.

import (
	"syscall"
	"time"
)

// CloseGrace is how long the core has to exit after SIGTERM before it is killed.
const CloseGrace = 2 * time.Second

// InterruptGrace is the shorter grace used when the app itself is being asked to
// exit: long enough for a core to shut down cleanly, short enough that an
// interrupt does not read as a two-second freeze.
const InterruptGrace = 500 * time.Millisecond

// terminateGroup asks the core's process group to stop, then kills it.
//
// It is deliberately separate from close(): close() owns the ordering with the
// reaper, and this owns the signalling, so the same two sentences apply whether
// the client is being closed by the app, by the supervisor after a crash, or by
// a test.
func (c *Client) terminateGroup(grace time.Duration) {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return
	}
	pid := c.cmd.Process.Pid
	if pid <= 1 {
		return
	}
	send := func(sig syscall.Signal) {
		// The child is its own group leader, so -pid reaches its children too.
		// If the group is already gone, fall back to the process itself: ESRCH
		// either way, but a client whose Setpgid failed is still stopped.
		if err := syscall.Kill(-pid, sig); err == nil {
			return
		}
		_ = c.cmd.Process.Signal(sig)
	}
	send(syscall.SIGTERM)
	if c.waited == nil {
		return
	}
	select {
	case <-c.waited:
		// It exited inside the grace. No SIGKILL: a core that shut itself down
		// cleanly should not be recorded as killed.
		return
	case <-time.After(grace):
	}
	send(syscall.SIGKILL)
}

// Interrupt stops the core quickly when the app itself has been asked to exit.
// It does not close the client: the caller is usually a signal handler that exits
// straight after, and closing twice is a no-op anyway.
func (c *Client) Interrupt() { c.terminateGroup(InterruptGrace) }
