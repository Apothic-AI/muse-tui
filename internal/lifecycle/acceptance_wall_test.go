package lifecycle

// Acceptance wall for the lifecycle contract in docs/design/lifecycle.md 7
// (bead swarm-erj.40). Every clause runs the app as a real process against a
// scripted core built from testdata/fakecore, so a green run is a claim about
// the boundary an operator meets: argv, stdio, exit status, one stderr line.
//
// This file is the gate: a plain go test ./... runs every clause. The clauses
// that once sat behind -tags wall as red debt (handshake negotiation, the
// single-instance lock, the pid record, SIGINT teardown) all turned green as
// their beads landed, so they were moved here and deleted from the tagged set.
// Lifecycle has no unmet assertions left, which is why acceptance_wall_unmet_test.go
// no longer exists: the tag means the unmet assertions, not "the slow ones".
//
// -short is the iteration escape hatch: it skips the clauses that build and run
// the real binaries, so the fast suite stays fast, and the full suite keeps the
// gate. It is Go's own switch; there is deliberately no second build tag.
//
// Each fault is baked into its double at link time with -X. It is deliberately
// not an environment variable: the app's child-environment allowlist would strip
// it, the double would quietly behave, and the wall would pass for a reason that
// has nothing to do with the product.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/testscratch"
)

const (
	// wallClock bounds every run: a clause that hangs is a red, not a wait.
	wallClock = 12 * time.Second
	// killGrace bounds the wait for a killed process group to be reaped.
	killGrace = 3 * time.Second
)

// faultNames are the doubles built from testdata/fakecore, one per behaviour
// the contract has to answer for.
var faultNames = []string{
	"mock_ok", "protocol_too_old", "protocol_too_new", "version_lies",
	"handshake_silent", "handshake_garbage", "exit_immediately", "exit_17",
	"die_mid_turn",
}

var (
	wallOnce  sync.Once
	wallErr   error
	wallApp   string
	wallCores map[string]string
)

// TestMain removes the scratch tree the wall's binaries were built into.
//
// The build happens ONCE per test process (wallOnce) and the binaries are shared by
// every clause, so the tree cannot be a t.TempDir(): that is removed when the test
// that created it ends, and the next clause would find the binaries gone. The tree
// has to live as long as the PROCESS, and the process is what TestMain owns.
//
// Before this, the tree was os.MkdirTemp("", "muse-wall-") and nothing removed it:
// measured 2026-12-30 on vici, 2,458 such directories held 50,178,543,616 B
// (46.73 GiB) under the harness TMPDIR, the oldest from 2026-12-01.
func TestMain(m *testing.M) {
	code := m.Run()
	testscratch.Cleanup()
	os.Exit(code)
}

// uuidLine is a session id minted by a real core, not the double's fixed one.
var uuidLine = regexp.MustCompile("session: [0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")

// moduleRoot is the muse-tui module, two directories above this package.
func moduleRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("no go.mod at %s: %v", root, err)
	}
	return root
}

// goBuild builds one package into out.
func goBuild(root, out, pkg string, extra ...string) error {
	args := append([]string{"build", "-o", out}, extra...)
	args = append(args, pkg)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build %s: %v: %s", pkg, err, buf.String())
	}
	return nil
}

// wallBinaries builds the app and every double once per test process.
func wallBinaries(t *testing.T) (string, map[string]string) {
	t.Helper()
	if testing.Short() {
		t.Skip("-short: this clause builds the app and a scripted core and runs them")
	}
	wallOnce.Do(func() {
		root, err := func() (string, error) {
			wd, err := os.Getwd()
			if err != nil {
				return "", err
			}
			return filepath.Clean(filepath.Join(wd, "..", "..")), nil
		}()
		if err != nil {
			wallErr = err
			return
		}
		dir, err := testscratch.Dir("muse-wall-")
		if err != nil {
			wallErr = err
			return
		}
		app := filepath.Join(dir, "muse-tui")
		if wallErr = goBuild(root, app, "."); wallErr != nil {
			return
		}
		cores := map[string]string{}
		for _, name := range faultNames {
			out := filepath.Join(dir, name)
			if wallErr = goBuild(root, out, "./testdata/fakecore", "-ldflags", "-X main.fault="+name); wallErr != nil {
				return
			}
			cores[name] = out
		}
		wallApp, wallCores = app, cores
	})
	if wallErr != nil {
		t.Fatalf("building the wall: %v", wallErr)
	}
	return wallApp, wallCores
}

// runner is one bounded run of the app: the exit status, everything it printed,
// and whether the wall clock had to kill it.
type runner struct {
	out    string
	code   int
	killed bool
	took   time.Duration
}

// run executes the app with exactly env. It is never inherited: passing a nil
// environment to exec would hand the child this process's environment and
// quietly undo the clean-env clause. The child gets its own process group so a
// core it spawned dies with it.
func run(t *testing.T, app string, env []string, args ...string) runner {
	t.Helper()
	cmd := exec.Command(app, args...)
	if env == nil {
		env = []string{}
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting %s: %v", app, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	r := runner{}
	select {
	case err := <-done:
		r.took = time.Since(start)
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			r.code = ee.ExitCode()
		} else if err != nil {
			t.Fatalf("waiting for %s: %v", app, err)
		}
	case <-time.After(wallClock):
		r.killed = true
		r.took = time.Since(start)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(killGrace):
			t.Logf("process group %d did not die within %s", cmd.Process.Pid, killGrace)
		}
	}
	// Whatever happened, nothing this clause started outlives it.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	r.out = buf.String()
	return r
}

// headless is the argv every clause uses: one prompt, no TUI, mock Link only.
func headless(core, stateDir, prompt string) []string {
	return []string{"--core", core, "--headless", "--mock", "--state-dir", stateDir, "--prompt", prompt}
}

// TestLifecycleCleanEnvMockTurn is 7 step 1: with no environment at all the app
// resolves its own roots, spawns the app's own core, mints a session and gets a
// labelled mock reply. HOME is absent on purpose: the app must find it from
// passwd and hand it to the child, which is what makes env -i survive.
func TestLifecycleCleanEnvMockTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real core: not a short test")
	}
	app, _ := wallBinaries(t)
	core := filepath.Join(moduleRoot(t), "..", "muse-core", "run.sh")
	if _, err := os.Stat(core); err != nil {
		t.Skipf("no muse-core checkout beside this module: %v", err)
	}
	r := run(t, app, nil, headless(core, t.TempDir(), "hello Muse")...)
	t.Logf("took %s, exit %d, %d bytes", r.took, r.code, len(r.out))
	if r.killed {
		t.Fatalf("did not finish within %s; output:\n%s", wallClock, r.out)
	}
	if r.code != 0 {
		t.Fatalf("exit %d, want 0; output:\n%s", r.code, r.out)
	}
	if !uuidLine.MatchString(r.out) {
		t.Errorf("no minted session id in the output:\n%s", r.out)
	}
	if !strings.Contains(r.out, "stopReason: end_turn") {
		t.Errorf("no end_turn stop reason:\n%s", r.out)
	}
	if !strings.Contains(r.out, "[mock link]") {
		t.Errorf("the reply is not labelled as the mock transport:\n%s", r.out)
	}
	if !strings.Contains(r.out, "device.health hostname: ") {
		t.Errorf("no device.health line:\n%s", r.out)
	}
}

// spawns counts how many times the double was started for one state root. The
// double writes one line per spawn, so this is a count of real spawns, not a
// claim about them.
func spawns(t *testing.T, stateDir string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stateDir, "mock", "fake-core-spawns.log"))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatalf("reading the spawn log: %v", err)
	}
	return strings.Count(strings.TrimSpace(string(raw)), "\n") + 1
}

// TestLifecycleCoreMissing is the permanent-fault clause's simplest case: no
// core exists at all. It must fail once, loudly, with a sentence that names the
// paths it looked at and the override that would fix it, and it must not have
// spawned anything.
func TestLifecycleCoreMissing(t *testing.T) {
	app, _ := wallBinaries(t)
	dir := t.TempDir()
	env := []string{
		"HOME=" + dir,
		"XDG_DATA_HOME=" + filepath.Join(dir, "data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "state"),
	}
	st := filepath.Join(dir, "appstate")
	r := run(t, app, env, "--headless", "--mock", "--state-dir", st, "--prompt", "hi")
	t.Logf("took %s, exit %d", r.took, r.code)
	if r.killed {
		t.Fatalf("hung for %s with no core installed; output:\n%s", wallClock, r.out)
	}
	if r.code != 1 {
		t.Errorf("exit %d, want 1: a missing core is a permanent fault; output:\n%s", r.code, r.out)
	}
	if got := strings.Count(r.out, "muse-tui: "); got != 1 {
		t.Errorf("%d sentences, want exactly 1; output:\n%s", got, r.out)
	}
	for _, want := range []string{"muse-core isn't installed yet", "--core"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("the sentence does not name %q:\n%s", want, r.out)
		}
	}
	if got := spawns(t, st); got != 0 {
		t.Errorf("spawned %d times with no core on disk, want 0", got)
	}
}

// TestLifecycleNoEnvLeak reads the child's own environment as the kernel gave it
// to the core: the allowlist .6 built has to hold through the real spawn path,
// not only in a unit test of ChildEnv.
func TestLifecycleNoEnvLeak(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	poison := []string{
		"MUSE_LINK_TRANSPORT=real",
		"MUSE_SDK_TOKEN=secret",
		"MUSEGADGET_STATE_DIR=/tmp/never",
		"MUSEGADGET_SOCKET=/tmp/never.sock",
		"PYTHONPATH=/tmp/never",
		"HOME=" + st,
	}
	r := run(t, app, poison, headless(cores["mock_ok"], st, "hi")...)
	if r.code != 0 {
		t.Fatalf("exit %d; output:\n%s", r.code, r.out)
	}
	raw, err := os.ReadFile(filepath.Join(st, "mock", "fake-core-environ"))
	if err != nil {
		t.Fatalf("the double did not record its environment: %v", err)
	}
	env := string(raw)
	for _, banned := range []string{"MUSE_LINK_TRANSPORT", "MUSE_SDK_TOKEN", "MUSEGADGET_STATE_DIR", "MUSEGADGET_SOCKET", "PYTHONPATH"} {
		if strings.Contains(env, banned+"=") {
			t.Errorf("the core inherited %s; the child saw:\n%s", banned, env)
		}
	}
	for _, want := range []string{"HOME=" + st, "PATH=/usr/bin:/bin"} {
		if !strings.Contains(env, want) {
			t.Errorf("the core did not get %q; the child saw:\n%s", want, env)
		}
	}
}

// TestLifecycleVersionMismatch is 7's companion: a core whose *version line*
// disagrees with this app is refused once, with one sentence naming both
// protocols, and the core is never asked to speak ACP.
func TestLifecycleVersionMismatch(t *testing.T) {
	app, cores := wallBinaries(t)
	cases := []struct {
		fault     string
		wantsText string
	}{
		{"protocol_too_old", "protocol 0"},
		{"protocol_too_new", "protocol 2"},
	}
	for _, c := range cases {
		t.Run(c.fault, func(t *testing.T) {
			st := t.TempDir()
			r := run(t, app, []string{"HOME=" + st}, headless(cores[c.fault], st, "hi")...)
			t.Logf("took %s, exit %d", r.took, r.code)
			if r.killed {
				t.Fatalf("hung for %s; output:\n%s", wallClock, r.out)
			}
			if r.code != 1 {
				t.Errorf("exit %d, want 1; output:\n%s", r.code, r.out)
			}
			if !strings.Contains(r.out, c.wantsText) {
				t.Errorf("the sentence does not name %q:\n%s", c.wantsText, r.out)
			}
			if !strings.Contains(r.out, "this app speaks 1") {
				t.Errorf("the sentence does not name this app's protocol:\n%s", r.out)
			}
			if strings.Contains(r.out, "ACP error") || strings.Contains(r.out, "-326") {
				t.Errorf("a JSON-RPC failure leaked into the UI:\n%s", r.out)
			}
			if got := spawns(t, st); got != 0 {
				t.Errorf("spawned the core %d times after refusing its version, want 0", got)
			}
		})
	}
}

// TestLifecycleMidTurnDeathIsOneSentence is 7 step 3's red: the core dies while
// a prompt is in flight. The app must end within the wall clock, exit nonzero,
// and say what happened in one sentence that names the exit status and carries
// the core's stderr tail. What it must not do is hang or print a bare code.
func TestLifecycleMidTurnDeathIsOneSentence(t *testing.T) {
	app, cores := wallBinaries(t)
	cases := []struct {
		fault     string
		wantsText string
	}{
		{"die_mid_turn", "signal: killed"},
		{"exit_17", "exit status 17"},
	}
	for _, c := range cases {
		t.Run(c.fault, func(t *testing.T) {
			st := t.TempDir()
			r := run(t, app, []string{"HOME=" + st}, headless(cores[c.fault], st, "hi")...)
			t.Logf("took %s, exit %d", r.took, r.code)
			if r.killed {
				t.Fatalf("hung for %s when the core died mid-turn; output:\n%s", wallClock, r.out)
			}
			if r.code == 0 {
				t.Errorf("exit 0 after the core died mid-turn; output:\n%s", r.out)
			}
			if !strings.Contains(r.out, c.wantsText) {
				t.Errorf("the sentence does not name %q:\n%s", c.wantsText, r.out)
			}
			if !strings.Contains(r.out, "core stderr: fake core: dying mid-turn now") {
				t.Errorf("the sentence does not carry the core's stderr tail:\n%s", r.out)
			}
			if strings.Contains(r.out, "-32603") {
				t.Errorf("a bare JSON-RPC internal error reached the operator:\n%s", r.out)
			}
			if got := strings.Count(r.out, "muse-tui: "); got != 1 {
				t.Errorf("%d failure sentences, want exactly 1; output:\n%s", got, r.out)
			}
		})
	}
}

// TestLifecyclePermanentFaultFailsOnce is the permanent-fault clause: a core
// that cannot ever work must fail once with its sentence, and the app must not
// spin. One spawn, one exit, inside the wall clock.
func TestLifecyclePermanentFaultFailsOnce(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	r := run(t, app, []string{"HOME=" + st}, headless(cores["exit_immediately"], st, "hi")...)
	t.Logf("took %s, exit %d", r.took, r.code)
	if r.killed {
		t.Fatalf("hung for %s against a core that exits at once; output:\n%s", wallClock, r.out)
	}
	if r.code != 1 {
		t.Errorf("exit %d, want 1; output:\n%s", r.code, r.out)
	}
	if got := spawns(t, st); got > 1 {
		t.Errorf("spawned %d times: a permanent fault must not be retried", got)
	}
	if !strings.Contains(r.out, "exit status 1") {
		t.Errorf("the sentence does not name the exit status:\n%s", r.out)
	}
}

// TestLifecycleStalePidRecordNotTrusted plants a core.pid in the state root that
// names this test process, then runs a turn. A stale record whose pid has been
// reused must be neither trusted nor signalled: if the app killed what the file
// named, this process would die. Nothing writes core.pid yet (that is .39's
// record), so this asserts the half that holds today, from outside.
func TestLifecycleStalePidRecordNotTrusted(t *testing.T) {
	app, cores := wallBinaries(t)
	st := t.TempDir()
	record := filepath.Join(st, "core.pid")
	if err := os.WriteFile(record, []byte(fmt.Sprint(os.Getpid())), 0o600); err != nil {
		t.Fatalf("writing the stale record: %v", err)
	}
	r := run(t, app, []string{"HOME=" + st}, headless(cores["mock_ok"], st, "hi")...)
	if r.code != 0 {
		t.Fatalf("exit %d with a stale pid record present; output:\n%s", r.code, r.out)
	}
	if err := syscall.Kill(os.Getpid(), 0); err != nil {
		t.Fatalf("this process was signalled by the stale record: %v", err)
	}
}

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
		t.Fatalf("a silent handshake wedged the app for the whole %s wall clock: the handshake has no deadline (swarm-erj.38)", wallClock)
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
		t.Fatalf("unparsable handshake output wedged the app for the whole %s wall clock (swarm-erj.38)", wallClock)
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
		t.Fatalf("no %s while an instance was in flight, so a second instance is not refused (%v)", lock, err)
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
	t.Fatalf("the core (pid %d) was still alive 2s after SIGINT: the app does not put the core in its own process group (swarm-njji)", corePID)
}
