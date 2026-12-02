//go:build wall

package lifecycle

// The clauses of docs/design/lifecycle.md 7 that this checkout does not satisfy
// yet. They are here, behind -tags wall, for two reasons: they are part of the
// contract and dropping them would make the wall a description of the product
// instead of a test of it; and each one names the bead that owes it, so a red
// run is a status report rather than a mystery.
//
//	go test -tags wall ./internal/lifecycle -run TestWall -v
//
// A clause that headless cannot honestly express is a Skip with the reason, not
// a fake green. The restart loop and the conversation it preserves live in the
// interactive TUI; inventing a headless assertion for them would prove nothing.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestWallHandshakeProtocolBeatsVersionLine (swarm-erj.38): the core's --version
// line says protocol 1, its initialize result advertises protocol 2. The
// handshake is the authoritative claim, so this must be refused with the same
// one sentence a mismatched version line gets. Today the app runs a full turn
// against a core speaking a protocol it never checked.
func TestWallHandshakeProtocolBeatsVersionLine(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	r := run(t, app, []string{"HOME=" + st}, headless(cores["version_lies"], st, "hi")...)
	if r.killed {
		t.Fatalf("hung for %s; output:\n%s", wallClock, r.out)
	}
	if r.code == 0 {
		t.Fatalf("swarm-erj.38 owes this: the app completed a turn against a core whose handshake says protocol 2; output:\n%s", r.out)
	}
	if !strings.Contains(r.out, "protocol 2") {
		t.Errorf("the sentence does not name the handshake's protocol:\n%s", r.out)
	}
	if got := spawns(t, st); got != 0 {
		t.Errorf("the core was asked to speak ACP %d times after a handshake mismatch, want 0", got)
	}
}

// TestWallSilentHandshakeIsBounded (swarm-erj.38, and .36 for the deadline): a
// core that accepts the spawn and then says nothing must not wedge the app. The
// bound is the assertion: a hang is the failure, and today it hangs until the
// wall clock kills it.
func TestWallSilentHandshakeIsBounded(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	r := run(t, app, []string{"HOME=" + st}, headless(cores["handshake_silent"], st, "hi")...)
	t.Logf("took %s, exit %d, killed %v", r.took, r.code, r.killed)
	if r.killed {
		t.Fatalf("swarm-erj.38 owes this: a silent handshake wedged the app for the whole %s wall clock; the client's Call has no deadline", wallClock)
	}
	if r.code == 0 {
		t.Errorf("exit 0 after a silent handshake; output:\n%s", r.out)
	}
	if !strings.Contains(r.out, "muse-tui: ") {
		t.Errorf("no sentence for the operator:\n%s", r.out)
	}
}

// TestWallGarbageHandshakeIsBounded (swarm-erj.38): the core prints lines that
// are not JSON-RPC. Unparsable input must end in a sentence, not be skipped
// forever by a read loop that continues on every error.
func TestWallGarbageHandshakeIsBounded(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	r := run(t, app, []string{"HOME=" + st}, headless(cores["handshake_garbage"], st, "hi")...)
	t.Logf("took %s, exit %d, killed %v", r.took, r.code, r.killed)
	if r.killed {
		t.Fatalf("swarm-erj.38 owes this: unparsable handshake output wedged the app for the whole %s wall clock", wallClock)
	}
	if r.code == 0 {
		t.Errorf("exit 0 after garbage on the wire; output:\n%s", r.out)
	}
}

// holder starts one instance that stays in flight, and returns it with a stop
// that kills the whole group. Used where a clause is about two instances or a
// record that must exist while a core is alive.
func holder(t *testing.T, app, core, stateDir string) (*exec.Cmd, *bytes.Buffer, func()) {
	t.Helper()
	cmd := exec.Command(app, headless(core, stateDir, "hi")...)
	cmd.Env = []string{"HOME=" + stateDir}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the holder: %v", err)
	}
	stop := func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	}
	t.Cleanup(stop)
	return cmd, &buf, stop
}

// TestWallRestartAfterMidTurnDeath (swarm-erj.36): the conversation survives the
// core dying mid-turn: the TUI stays up, reports "restarting (1/5)", the
// interrupted turn is labelled rather than rewritten as success, and the next
// prompt reaches a new core. Headless is one prompt and exit, so it cannot
// honestly express any of that; this is a Skip until the supervisor exists.
func TestWallRestartAfterMidTurnDeath(t *testing.T) {
	t.Skip("swarm-erj.36 owes the supervisor: restart, interrupted-turn labelling and the next prompt are interactive-TUI behaviour, and headless exits after one prompt")
}

// TestWallGiveUpAfterExhaustion (swarm-erj.36): six kills in a bounded window
// end in a give-up banner and no further spawns. Same reason as above: the
// assertion is about a process that keeps running.
func TestWallGiveUpAfterExhaustion(t *testing.T) {
	t.Skip("swarm-erj.36 owes the supervisor: exhaustion is a property of the restart loop, which headless does not have")
}

// TestWallSecondInstanceRefused (swarm-erj.39): while one instance is live in a
// state root, a second with the same state root must refuse to start rather than
// race it for the core. Asserted against the lock the contract names.
func TestLifecycleSecondInstance(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	holder(t, app, cores["handshake_silent"], st)

	lock := filepath.Join(st, "tui.lock")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(lock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("swarm-erj.39 owes this: no %s while an instance was in flight (%v)", lock, err)
	}
	r := run(t, app, []string{"HOME=" + st}, headless(cores["mock_ok"], st, "hi")...)
	if r.code != 2 {
		t.Errorf("the second instance exited %d, want 2 (refused); output:\n%s", r.code, r.out)
	}
}

// TestWallCorePidRecordWritten (swarm-erj.39): the contract keeps a core.pid in
// the state root carrying the pid, its start time and the artifact path, so a
// stale core can be reaped by identity rather than by pattern. Nothing writes
// one today.
func TestWallCorePidRecordWritten(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	holder(t, app, cores["handshake_silent"], st)

	record := filepath.Join(st, "core.pid")
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("swarm-erj.39 owes this: no core.pid while a core was alive (%v)", err)
	}
	text := string(raw)
	if !strings.Contains(text, "start") {
		t.Errorf("core.pid has no start time, so a reused pid cannot be told from the original:\n%s", text)
	}
}

// TestLifecycleSIGINTLeavesNoCore (swarm-erj.36): an interrupt to the app must
// take the core with it. The child is only in a group of its own if the app put
// it there; today the core is orphaned and outlives its parent.
func TestLifecycleSIGINTLeavesNoCore(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	cmd := exec.Command(app, headless(cores["handshake_silent"], st, "hi")...)
	cmd.Env = []string{"HOME=" + st}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the app: %v", err)
	}
	// The whole group, so a clause that goes red does not leak a sleeping core.
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })

	rec := filepath.Join(st, "mock", "fake-core.pid")
	corePID := 0
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(rec); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && n > 0 {
				corePID = n
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if corePID == 0 {
		t.Fatalf("the double never recorded its pid; output:\n%s", buf.String())
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signalling the app: %v", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatalf("the app ignored SIGINT for 2s")
	}

	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := syscall.Kill(corePID, 0); err != nil {
			return // the core is gone: the clause holds
		}
	}
	t.Fatalf("swarm-erj.36 owes this: the core (pid %d) was still alive 2s after SIGINT; the app does not put the core in its own process group", corePID)
}
