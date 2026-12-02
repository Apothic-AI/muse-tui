package acp

// Teardown, swarm-njji: the core runs in its own process group and the group is
// signalled as a unit, so quitting the app leaves no core behind.
//
// The assertions read /proc rather than a boolean this package set. A field that
// says "terminated" proves only that some code ran; /proc/<pid> proves a process
// is gone, which is what an operator means by "no core left behind".
//
// The grandchild is the point. Killing the direct child is safe today only
// because run.sh execs python; a launcher's children would survive it. A shell
// that backgrounds a sleeper and waits is the cheapest honest stand-in for that
// launcher.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// aliveProc reports whether /proc still knows the pid. A killed child that this
// process has not reaped lingers as a zombie, which is still "in the table", so
// callers that care about reaping must wait on their own child instead.
func aliveProc(pid int) bool {
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid)))
	return err == nil
}

// waitGone waits until every pid is absent from /proc, or reports which survived.
func waitGone(t *testing.T, within time.Duration, pids ...int) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		var left []int
		for _, pid := range pids {
			if aliveProc(pid) {
				left = append(left, pid)
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("processes still alive %s after teardown: %v", within, left)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// readPid waits for a pid file the child writes, so the test never guesses.
func readPid(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(path); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && n > 0 {
				return n
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the stand-in core never recorded a pid at %s", path)
	return 0
}

// TestCloseTakesTheWholeProcessGroup closes a client whose child spawned a
// grandchild, and asserts both are gone: the group was signalled as a unit.
func TestCloseTakesTheWholeProcessGroup(t *testing.T) {
	dir := t.TempDir()
	grandchild := filepath.Join(dir, "grandchild.pid")
	// The shell is the direct child and the sleeper is its child, in the same
	// process group because the app put the whole thing in one.
	script := fmt.Sprintf("sleep 30 & echo $! > %s; wait", grandchild)
	c, err := Spawn([]string{"/bin/sh", "-c", script}, nil)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	child := c.Pid()
	gc := readPid(t, grandchild)
	if gc == child {
		t.Fatalf("the grandchild shares the child's pid (%d): nothing to prove", gc)
	}
	if !aliveProc(gc) {
		t.Fatalf("the grandchild (%d) was not running before teardown", gc)
	}

	// A signalled child exits non-zero, and Close reports that status; it is the
	// expected result of teardown, not a failure to tear down.
	var exitErr *exec.ExitError
	if err := c.Close(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("close: %v", err)
	}
	// The app reaps its own child; the orphaned grandchild is reparented, so
	// only /proc can answer for it.
	waitGone(t, 2*time.Second, gc)
}

// TestTermIgnoringCoreIsEscalated proves the bounded escalation: a core that
// ignores SIGTERM still does not outlive the app, and it is not silently
// hard-killed first — SIGTERM is sent, then SIGKILL after the grace.
func TestTermIgnoringCoreIsEscalated(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	// Ignore SIGTERM, announce readiness, then sleep: only SIGKILL can end this.
	script := "trap '' TERM; echo ok > " + ready + "; while :; do sleep 1; done"
	c, err := Spawn([]string{"/bin/sh", "-c", script}, nil)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	pid := c.Pid()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stand-in core never became ready")
		}
		time.Sleep(10 * time.Millisecond)
	}

	start := time.Now()
	_ = c.Close()
	took := time.Since(start)
	// SIGTERM cannot work here, so the close must have escalated: it takes at
	// least the grace, and it must not take unbounded time.
	if took < CloseGrace/2 {
		t.Fatalf("close returned in %s with a SIGTERM-ignoring core: no grace was given before SIGKILL", took)
	}
	if took > CloseGrace+3*time.Second {
		t.Fatalf("close took %s with a SIGTERM-ignoring core: the wait is not bounded", took)
	}
	// The child was reaped by Close, so its absence from /proc is meaningful.
	waitGone(t, time.Second, pid)
}
