//go:build linux

package main

// swarm-wd8e: the TUI on the REAL transport, inside the repo's own pty harness.
//
// The earlier measurements (swarm-ht7n, cell four) drove the installed binary
// through script(1) and got no turn. This file changes ONE thing - the drive - so the
// two readings separate: if the real transport completes here, the stall was
// script(1); if it stalls here too, the TUI's interactive path over a real link is
// what fails and the apparatus is exonerated.
//
// MEASURED BEFORE ASSERTED. Whether a turn completes is not known yet, so the test
// prints the bytes written, the newest core log and the transcript tail whatever the
// answer is, and asserts only what is true of every cell: the program reaches its
// composer. waitFor() calls t.Fatalf itself, so a poll is used for the second half -
// a fatal abort would discard the measurement that was being taken.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// provisionedRoot is the state root the earlier real cell used, so this cell and that
// one differ only in the drive.
const provisionedRoot = "/home/bitnom/.local/state/muse-for-linux"

// realTurnBound is the ceiling for one turn. The earlier cells used 150 s, 260 s and
// staged keys with the same result, so this is not a timeout question.
const realTurnBound = 120 * time.Second

// installedCore is the core lifecycle.Resolve already understands.
// coreCandidates are EXECUTABLES, tried in order. --core takes an executable and
// refuses a directory, so the installed core is named at bin/muse-core rather
// than at the version directory, and the checkout's own launcher is the
// fallback. Both were probed with ls -l, not assumed executable.
var coreCandidates = []string{
	"/home/bitnom/.local/share/muse-for-linux/core/current/bin/muse-core",
	"/home/bitnom/.herdr/worktrees/muse-for-linux/qwen4-clearing/muse-core/run.sh",
}

// newestCoreLog returns the most recent core log path and its size. Logs are named
// core-<stamp>-<pid>.log, so sorting by name orders by time; there is no core.log.
func newestCoreLog(root string) (string, int, error) {
	dir := filepath.Join(root, "logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0, err
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "core-") && strings.HasSuffix(e.Name(), ".log") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return "", 0, os.ErrNotExist
	}
	sort.Strings(names)
	latest := filepath.Join(dir, names[len(names)-1])
	info, err := os.Stat(latest)
	if err != nil {
		return latest, 0, err
	}
	return latest, int(info.Size()), nil
}

// pollUntil reports whether want appears within bound WITHOUT failing the test.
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
	if _, err := os.Stat(provisionedRoot); err != nil {
		t.Skipf("no provisioned root at %s: %v - a real cell needs one, and the absence is named rather than skipped silently", provisionedRoot, err)
	}
	program := buildProgram(t)
	// The installed core, PROBED rather than assumed: the freshly built binary has no
	// core beside it, and terminalEnv sets HOME under the state root, so the default
	// resolves to a path that does not exist. --core is the supported override.
	argv := []string{program, "--real", "--tier", "mono", "--state-dir", provisionedRoot}
	for _, candidate := range coreCandidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			argv = append(argv, "--core", candidate)
			t.Logf("CORE_OVERRIDE=%s", candidate)
			break
		}
	}

	before, beforeSize, beforeErr := newestCoreLog(provisionedRoot)
	t.Logf("CORE LOG BEFORE: %s (%d bytes, err=%v)", before, beforeSize, beforeErr)

	tm := startTerminal(t, argv, terminalEnv(provisionedRoot), terminalCols, terminalRows)
	defer func() {
		if code := tm.waitExit(5 * time.Second); code != 0 {
			t.Logf("exit code %d", code)
		}
	}()

	// The same first-frame promise every terminal cell asserts.
	tm.waitFor(composerLine, terminalBound)

	mark := tm.mark()
	tm.send("hello from the pty\r")
	answered := pollUntil(tm, composerLine, realTurnBound)

	after, afterSize, afterErr := newestCoreLog(provisionedRoot)
	t.Logf("CORE LOG AFTER: %s (%d bytes, err=%v)", after, afterSize, afterErr)
	visible := tm.since(mark)
	t.Logf("ANSWERED=%v BYTES_SINCE_SEND=%d", answered, len(visible))
	t.Logf("SINCE_SEND:\n%s", visible)

	if !answered {
		t.Errorf("no turn completed on the real transport through the repo pty harness within %s", realTurnBound)
	}
}
