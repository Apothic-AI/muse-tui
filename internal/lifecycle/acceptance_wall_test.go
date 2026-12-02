package lifecycle

// Acceptance wall for the lifecycle contract in docs/design/lifecycle.md 7
// (bead swarm-erj.40). Every clause runs the app as a real process against a
// scripted core built from testdata/fakecore, so a green run is a claim about
// the boundary an operator meets: argv, stdio, exit status, one stderr line.
//
// Clauses this checkout does not satisfy yet are not asserted here pretending to
// pass. They live behind -tags wall in acceptance_wall_unmet_test.go, where they
// fail loudly, and the clauses that need a supervisor this app does not have are
// named in the bead note as gaps with the bead that owes each one.
//
// Each fault is baked into its double at link time with -X. It is deliberately
// not an environment variable: the app's child-environment allowlist would strip
// it, the double would quietly behave, and the wall would pass for a reason that
// has nothing to do with the product.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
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
		dir, err := os.MkdirTemp("", "muse-wall-")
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
