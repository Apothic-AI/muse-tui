package ui

// The restart budget and the give-up notice, proven without a terminal.
//
// The .40 wall could only skip these two clauses: headless runs one prompt and
// exits, so a restart loop has nothing to run in. That was a hole, not a
// finding. Here the supervisor is driven directly with scripted cores from
// testdata/fakecore - real processes, real exit status 17, real spawn counts
// read back from the double's own log - and every event it decides is folded
// through the model's supervision path, so the sentence the reader would see is
// the sentence asserted.
//
// What this does not prove: the terminal rendering around those sentences. That
// is .53's components and .39's crash banner.
//
// The clock is frozen in every clause: a restart budget counted from elapsed
// time would never move, so attempts that still climb are counted from crashes
// consumed.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/supervisor"
	"github.com/Apothic-AI/muse-tui/internal/testscratch"
)

// crashCore is the one scripted core these clauses need: it answers the
// handshake and session/load, then dies with status 17 on its own, so a restart
// happens without anyone typing a prompt.
const crashCore = "crash_after_new"

var (
	coresOnce sync.Once
	coresErr  error
	coresDir  string
)

// scriptedCores builds the doubles once per test process.
func scriptedCores(t *testing.T) string {
	t.Helper()
	coresOnce.Do(func() {
		wd, err := os.Getwd()
		if err != nil {
			coresErr = err
			return
		}
		root := filepath.Clean(filepath.Join(wd, "..", ".."))
		dir, err := testscratch.Dir("muse-scripted-")
		if err != nil {
			coresErr = err
			return
		}
		out := filepath.Join(dir, crashCore)
		cmd := exec.Command("go", "build", "-o", out, "-ldflags", "-X main.fault="+crashCore, "./testdata/fakecore")
		cmd.Dir = root
		if raw, err := cmd.CombinedOutput(); err != nil {
			coresErr = fmt.Errorf("building %s: %v: %s", crashCore, err, raw)
			return
		}
		coresDir = dir
	})
	if coresErr != nil {
		t.Fatalf("building the scripted cores: %v", coresErr)
	}
	return filepath.Join(coresDir, crashCore)
}

// spawner is the launch path the app uses, minus resolution: spawn, handshake,
// re-open the same chat. calls is incremented once per spawn attempt.
func spawner(t *testing.T, core, stateDir string, calls *int) supervisor.SpawnFunc {
	t.Helper()
	return func(ctx context.Context, sessionID string) (*acp.Client, string, error) {
		if calls != nil {
			*calls++
		}
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		c, err := acp.Spawn([]string{core, "--transport", "mock", "--state-dir", stateDir},
			[]string{"HOME=" + stateDir})
		if err != nil {
			return nil, "", err
		}
		if _, err := c.Initialize(); err != nil {
			_ = c.Close()
			return nil, "", err
		}
		if _, err := c.LoadSession(sessionID, ""); err != nil {
			_ = c.Close()
			return nil, "", err
		}
		return c, "muse-core 0.1.0 protocol 1", nil
	}
}

// drive folds every supervision event into the model until the supervisor ends,
// and stops early when stopAt says so. It is bounded: a supervisor that never
// finishes fails the clause instead of hanging the suite.
func drive(t *testing.T, sup *supervisor.Supervisor, m Model, stopAt func([]supervisor.Event) bool) (Model, []supervisor.Event) {
	t.Helper()
	var events []supervisor.Event
	deadline := time.After(20 * time.Second)
	for {
		select {
		case ev, ok := <-sup.Events():
			if !ok {
				return m, events
			}
			events = append(events, ev)
			m, _ = m.applySupervision(ev)
			if stopAt != nil && stopAt(events) {
				sup.Stop()
				return m, events
			}
		case <-deadline:
			t.Fatalf("the supervisor did not finish within 20s; %d events so far: %v", len(events), kinds(events))
			return m, events
		}
	}
}

func kinds(events []supervisor.Event) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Kind.String())
	}
	return out
}

// spawnCount reads the count of real spawns out of the double's own log.
func spawnCount(t *testing.T, stateDir string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stateDir, "fake-core-spawns.log"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatalf("reading the spawn log: %v", err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

// stopCores ends supervision and makes sure no core is still writing into the
// state directory when the test's temporary directory is removed.
//
// A core that started microseconds before the clause ended is enough to fail the
// cleanup with "directory not empty", which says nothing about the product and
// everything about the test: found as one failure in seven full-suite runs, which
// is exactly the load-dependent class the determinism pass exists to catch. The
// pid is only signalled when /proc/<pid>/cmdline still names this test's core, so
// a recycled pid is never touched.
func stopCores(t *testing.T, sup *supervisor.Supervisor, stateDir, core string) {
	t.Helper()
	t.Cleanup(func() {
		sup.Stop()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			raw, err := os.ReadFile(filepath.Join(stateDir, "mock", "fake-core.pid"))
			if err != nil {
				return
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil || pid <= 0 {
				return
			}
			cmdline, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
			if err != nil || !strings.Contains(string(cmdline), core) {
				return
			}
			_ = syscall.Kill(pid, syscall.SIGKILL)
			time.Sleep(20 * time.Millisecond)
		}
	})
}

func frozenClock() func() time.Time {
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	return func() time.Time { return at }
}

// TestScriptedCoreRestartCountsAttemptsNotTime is the (1/5) then (2/5) clause.
// The clock never moves, so an attempt number derived from elapsed time could
// not climb: these two are crashes consumed.
func TestScriptedCoreRestartCountsAttemptsNotTime(t *testing.T) {
	core := scriptedCores(t)
	stateDir := t.TempDir()
	spawn := spawner(t, core, stateDir, nil)
	sup := supervisor.New(supervisor.Options{
		Spawn: spawn,
		Sleep: func(context.Context, time.Duration) bool { return true },
		Now:   frozenClock(),
	})
	first, version, err := spawn(context.Background(), "chat-1")
	if err != nil {
		t.Fatalf("the first spawn: %v", err)
	}
	stopCores(t, sup, stateDir, core)
	sup.Attach(first, "chat-1", version)

	m, events := drive(t, sup, convModel(t, false), func(evs []supervisor.Event) bool {
		for _, ev := range evs {
			if ev.Kind == supervisor.Restarting && ev.Attempt >= 2 {
				return true
			}
		}
		return false
	})

	var attempts []int
	for _, ev := range events {
		if ev.Kind == supervisor.Restarting {
			attempts = append(attempts, ev.Attempt)
			if ev.Max != 5 {
				t.Errorf("restart attempt %d reports max %d, want 5", ev.Attempt, ev.Max)
			}
		}
	}
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
		t.Fatalf("restart attempts = %v, want [1 2] with the clock frozen: %v", attempts, kinds(events))
	}
	got := transcript(m)
	for _, want := range []string{"restarting (1/5)", "restarting (2/5)"} {
		if !strings.Contains(got, want) {
			t.Errorf("the transcript does not contain %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "its last words: fake core: dying after the handshake now") {
		t.Errorf("the crash sentence does not carry the core's last words:\n%s", got)
	}
}

// TestScriptedCoreSixCrashesGiveUpWithTheNotice is the budget clause: six
// crashes inside the window end the loop with the four fields a failure owes the
// reader, and the sixth spawns nothing. The spawn count is read from the
// double's own log, not from a boolean the supervisor set.
func TestScriptedCoreSixCrashesGiveUpWithTheNotice(t *testing.T) {
	core := scriptedCores(t)
	stateDir := t.TempDir()
	spawn := spawner(t, core, stateDir, nil)
	sup := supervisor.New(supervisor.Options{
		Spawn: spawn,
		Sleep: func(context.Context, time.Duration) bool { return true },
		Now:   frozenClock(),
	})
	first, version, err := spawn(context.Background(), "chat-1")
	if err != nil {
		t.Fatalf("the first spawn: %v", err)
	}
	stopCores(t, sup, stateDir, core)
	sup.Attach(first, "chat-1", version)

	m := convModel(t, false)
	m.messages = append(m.messages, "what I asked before the core crashed")
	m, events := drive(t, sup, m, nil)

	var gaveUp []supervisor.Event
	for _, ev := range events {
		if ev.Kind == supervisor.GaveUp {
			gaveUp = append(gaveUp, ev)
		}
	}
	if len(gaveUp) != 1 {
		t.Fatalf("gave up %d times, want once: %v", len(gaveUp), kinds(events))
	}
	ev := gaveUp[0]
	if !errors.Is(ev.Err, supervisor.ErrBudget) {
		t.Errorf("gave-up cause = %v, want ErrBudget", ev.Err)
	}
	if ev.Attempt != 5 || ev.Max != 5 {
		t.Errorf("gave-up attempt = %d/%d, want 5/5", ev.Attempt, ev.Max)
	}
	if ev.Permanent {
		t.Errorf("a spent budget is not a permanent cause")
	}

	// Six spawns: the attached core plus five restarts. The sixth crash must not
	// produce a seventh.
	if got := spawnCount(t, stateDir); got != 6 {
		t.Errorf("spawned %d cores, want 6 (one per crash, none after the budget)", got)
	}
	time.Sleep(300 * time.Millisecond)
	if got := spawnCount(t, stateDir); got != 6 {
		t.Errorf("spawned %d cores after the budget was spent, want 6: something kept retrying", got)
	}

	got := transcript(m)
	for _, want := range []string{
		"muse-core stopped and will not be restarted",
		"the restart budget is spent",
		"read /logs, repair the core, or press ctrl+c to quit",
		"the transcript above and this chat are kept",
		"what I asked before the core crashed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the transcript is missing %q:\n%s", want, got)
		}
	}
	if !m.gaveUp {
		t.Errorf("the model does not record that no further spawn is coming")
	}
}

// TestScriptedCorePermanentSpawnFailureGivesUpAtOnce is the permanent clause: a
// cause that retrying cannot fix is reported after the first failed spawn, not
// after five more.
func TestScriptedCorePermanentSpawnFailureGivesUpAtOnce(t *testing.T) {
	core := scriptedCores(t)
	stateDir := t.TempDir()
	initial := spawner(t, core, stateDir, nil)
	first, version, err := initial(context.Background(), "chat-1")
	if err != nil {
		t.Fatalf("the first spawn: %v", err)
	}

	attempts := 0
	sup := supervisor.New(supervisor.Options{
		Spawn: func(ctx context.Context, sessionID string) (*acp.Client, string, error) {
			attempts++
			return nil, "", acp.Permanent(fmt.Errorf("could not start /nonexistent/muse-core (override): no such file"))
		},
		Sleep: func(context.Context, time.Duration) bool { return true },
		Now:   frozenClock(),
	})
	stopCores(t, sup, stateDir, core)
	sup.Attach(first, "chat-1", version)
	m, events := drive(t, sup, convModel(t, false), nil)

	if attempts != 1 {
		t.Fatalf("paid %d failed spawns, want 1: a permanent cause is not retried", attempts)
	}
	var gaveUp []supervisor.Event
	for _, ev := range events {
		if ev.Kind == supervisor.GaveUp {
			gaveUp = append(gaveUp, ev)
		}
	}
	if len(gaveUp) != 1 {
		t.Fatalf("gave up %d times, want once: %v", len(gaveUp), kinds(events))
	}
	if !gaveUp[0].Permanent {
		t.Errorf("the give-up is not marked permanent")
	}
	if gaveUp[0].Attempt != 1 {
		t.Errorf("gave up after attempt %d, want 1", gaveUp[0].Attempt)
	}
	got := transcript(m)
	for _, want := range []string{"retrying cannot fix it", "no such file"} {
		if !strings.Contains(got, want) {
			t.Errorf("the notice is missing %q:\n%s", want, got)
		}
	}
}
