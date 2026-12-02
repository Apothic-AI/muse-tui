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
// There are no Skips: the clauses headless could not express were promoted into
// internal/ui's scripted-core tests (swarm-ldb4), which drive the supervisor
// with real cores instead of a terminal.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestWallHandshakeProtocolBeatsVersionLine (swarm-erj.38): the core's --version
// line says protocol 1, its initialize result advertises protocol 2. The
// handshake is the authoritative claim, so this is refused with the same one
// sentence a mismatched version line gets.
//
// The spawn count is 1, not 0, and 1 is the honest number. A handshake can only
// be read from a core that was spawned, and the --version probe that precedes it
// is not counted, because the double returns from that probe before it writes
// its spawn line. Zero was the wrong assertion: it can only be satisfied by a
// clause that never reached a core, which would pass for the wrong reason. One
// is right while a second spawn, or a retry after the refusal, would be wrong.
// The turn is excluded separately, by the methods the core was actually asked
// for: initialize, and no session/new or session/prompt after it.
func TestWallHandshakeProtocolBeatsVersionLine(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	r := run(t, app, []string{"HOME=" + st}, headless(cores["version_lies"], st, "hi")...)
	if r.killed {
		t.Fatalf("hung for %s; output:\n%s", wallClock, r.out)
	}
	if r.code == 0 {
		t.Fatalf("the app completed a turn against a core whose handshake says protocol 2; output:\n%s", r.out)
	}
	if !strings.Contains(r.out, "protocol 2") {
		t.Errorf("the sentence does not name the handshake's protocol:\n%s", r.out)
	}
	if got := spawns(t, st); got != 1 {
		t.Errorf("spawned %d ACP cores for a handshake mismatch, want exactly 1: zero means the clause never read a handshake, more means a retry after a refusal that cannot heal", got)
	}
	asked := methods(t, st)
	if !slices.Contains(asked, "initialize") {
		t.Fatalf("the core was never asked to initialize, so the handshake was not read: %v", asked)
	}
	for _, banned := range []string{"session/new", "session/prompt"} {
		if slices.Contains(asked, banned) {
			t.Errorf("the app asked for %s after refusing the handshake: %v", banned, asked)
		}
	}
}

// methods lists the JSON-RPC methods the double was asked for, in order.
func methods(t *testing.T, stateDir string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stateDir, "mock", "fake-core-methods.log"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the methods log: %v", err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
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
// the state root carrying the pid, the kernel's start time and the artifact
// path, so a stale core can be reaped by identity rather than by pattern.
//
// The record cannot exist until the child exists, so this polls for it exactly
// as its sibling polls for tui.lock: an immediate read is a race, and a fixed
// sleep would be a guess about someone else's timing. What is asserted after the
// wait is identity, not presence: the recorded pid is the child that was
// spawned, its start time is what the kernel reports for that pid, and the
// artifact is the entry point the app was told to use.
func TestWallCorePidRecordWritten(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	holder(t, app, cores["handshake_silent"], st)

	record := filepath.Join(st, "core.pid")
	var raw []byte
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		data, err := os.ReadFile(record)
		if err == nil && len(data) > 0 {
			raw = data
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if raw == nil {
		t.Fatalf("no core.pid within 3s of the core being spawned, so a stale core cannot be reaped by identity")
	}

	var rec struct {
		Pid      int    `json:"pid"`
		Start    string `json:"start"`
		Artifact string `json:"artifact"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("core.pid is not the record the contract describes: %v\n%s", err, raw)
	}
	if rec.Pid <= 0 {
		t.Fatalf("core.pid records pid %d: %s", rec.Pid, raw)
	}
	if rec.Artifact != cores["handshake_silent"] {
		t.Errorf("core.pid records artifact %q, want the entry point that was spawned (%q)", rec.Artifact, cores["handshake_silent"])
	}

	// The two files are written by two processes: the app records the pid after
	// spawning, the child writes its own pid when it starts. Either may land
	// first, so this polls for the child's file rather than reading it once -
	// the same race the record itself has, one layer down.
	childPID := 0
	childFile := filepath.Join(st, "mock", "fake-core.pid")
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if data, err := os.ReadFile(childFile); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && n > 0 {
				childPID = n
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatalf("the double never recorded its own pid within 3s, so the record cannot be checked against it")
	}
	if rec.Pid != childPID {
		t.Errorf("core.pid names pid %d but the core that was spawned is %d", rec.Pid, childPID)
	}
	if got := kernelStart(t, childPID); got != rec.Start {
		t.Errorf("core.pid records start %q but the kernel reports %q for pid %d: a reused pid could not be told from the original", rec.Start, got, childPID)
	}
	if info, err := os.Stat(record); err == nil {
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("core.pid is %o, want 600", got)
		}
	}
}

// kernelStart reads field 22 of /proc/<pid>/stat: the start time the kernel
// reports, in clock ticks since boot.
func kernelStart(t *testing.T, pid int) string {
	t.Helper()
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatalf("reading the kernel's stat for pid %d: %v", pid, err)
	}
	// The command name is parenthesised and may contain spaces, so the fields
	// after it are counted from the last ')': start time is the 20th of those.
	text := string(raw)
	i := strings.LastIndex(text, ")")
	if i < 0 {
		t.Fatalf("unparsable stat line for pid %d: %q", pid, text)
	}
	fields := strings.Fields(text[i+1:])
	if len(fields) < 20 {
		t.Fatalf("stat line for pid %d has %d fields after the command name, want at least 20", pid, len(fields))
	}
	return fields[19]
}

// TestLifecycleSIGINTLeavesNoCore (swarm-njji): an interrupt to the app must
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
	t.Fatalf("swarm-njji owes this: the core (pid %d) was still alive 2s after SIGINT; the app does not put the core in its own process group", corePID)
}
