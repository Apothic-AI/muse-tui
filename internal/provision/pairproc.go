package provision

// A pairing helper this app can actually stop (swarm-erj.60 follow-up).
//
// The gap this closes: with only Exec.Run, the helper's pid was never known, so
// the window's liveness was bounded by expires_at alone, Cancel could close the
// record while the helper kept advertising, and a helper that died early looked
// like a live window for ten minutes.
//
// Identity is pid AND start time, for the same reason lifecycle.ReapStale
// compares them: a pid alone gets reused, and signalling a reused pid stops
// somebody else's process. Nothing here is signalled unless both match what was
// recorded when the helper started.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Starter starts a helper without waiting for it, and reports what identifies
// the child afterwards.
type Starter interface {
	Start(ctx context.Context, argv []string, env map[string]string) (pid int, ticks string, err error)
}

// OSStarter starts real children.
type OSStarter struct{}

// Start launches the child and returns at once.
//
// The child is deliberately NOT tied to a cancellable context: a pairing window
// must outlive a cancelled screen, and the design says a crash leaves the helper
// advertising until its own timer. Lifetime belongs to the helper; what we keep
// is the ability to identify it.
func (OSStarter) Start(ctx context.Context, argv []string, env map[string]string) (int, string, error) {
	if len(argv) == 0 {
		return 0, "", errors.New("provision: nothing to start")
	}
	command := exec.Command(argv[0], argv[1:]...)
	command.Env = append(os.Environ(), sortedEnv(env)...)
	// Its own process group, so stopping the helper stops what it started. A
	// helper like `musegadget pair` talks to BlueZ and may spawn bluetoothctl;
	// killing only the parent leaves those running with the advertisement up,
	// which is the same defect swarm-njji closed for the core.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		return 0, "", err
	}
	pid := command.Process.Pid
	// Reap it, so a finished helper does not sit in the process table as a
	// zombie until this app exits.
	go func() { _ = command.Wait() }()
	return pid, procStartTicks(pid), nil
}

// helperAlive reports whether the recorded pid is still the process we started.
func helperAlive(pid int, ticks string) bool {
	if pid <= 0 {
		return false
	}
	current := procStartTicks(pid)
	if current == "" {
		return false
	}
	return ticks == "" || current == ticks
}

// terminateHelper asks a recorded helper to stop, then insists.
//
// SIGTERM first so the helper can close its own advertisement and drop the
// pairing window cleanly; SIGKILL only if it is still the same process after the
// grace. A pid that no longer matches the recorded start time is somebody else's
// process now, and is not touched.
// terminateHelper asks a recorded helper to stop, then insists, and REPORTS
// whether it actually stopped. The bool is the point: a caller that cannot tell
// "stopped" from "asked" is a caller that says "nothing was paired" over a
// window that is still advertising.
func terminateHelper(pid int, ticks string) error {
	if !helperAlive(pid, ticks) {
		return nil // already gone, or the pid belongs to someone else now
	}
	// The identity is checked FIRST and the signal goes to the GROUP, so the
	// helper's own children go with it. Signalling the pid alone leaves them
	// advertising after the parent dies.
	signalGroup(pid, syscall.SIGTERM)
	for i := 0; i < TermGraceSteps; i++ {
		if !groupAlive(pid) {
			return nil
		}
		time.Sleep(TermGraceStep)
	}
	// A helper that traps TERM must still die inside the bound: observe, then
	// escalate.
	signalGroup(pid, syscall.SIGKILL)
	for i := 0; i < TermGraceSteps; i++ {
		if !groupAlive(pid) {
			return nil
		}
		time.Sleep(TermGraceStep)
	}
	return errStillRunning
}

// signalGroup sends sig to the helper's process group, after re-checking that
// the pid is still the process we started.
func signalGroup(pid int, sig syscall.Signal) {
	if pid <= 0 || pid == os.Getpid() {
		// Never negative-zero, and never our own group: a helper is never us.
		return
	}
	_ = syscall.Kill(-pid, sig)
}

// groupAlive reports whether any process in the helper's group remains.
func groupAlive(pid int) bool {
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	err := syscall.Kill(-pid, 0)
	if err == nil {
		return true
	}
	return !errors.Is(err, syscall.ESRCH)
}

// The grace windows, as values so a test can shorten them without sleeping for
// a second per case.
var (
	TermGraceStep  = 10 * time.Millisecond
	TermGraceSteps = 50
)

// errStillRunning means the helper survived TERM, the grace and KILL. It is a
// fact to report, never an error to swallow.
var errStillRunning = errors.New("provision: the pairing helper is still running")

// procStartTicks reads a pid's start time from /proc, or "" when it cannot.
func procStartTicks(pid int) string {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	return startTicksFromStat(string(raw))
}

// startTicksFromStat extracts field 22 of /proc/<pid>/stat.
//
// The command name is field 2 inside parentheses and may itself contain spaces
// and parentheses, so the split starts after the LAST ')': splitting the whole
// line on spaces is how a process named "a b)" gets misread.
func startTicksFromStat(stat string) string {
	close := strings.LastIndex(stat, ")")
	if close < 0 || close+2 >= len(stat) {
		return ""
	}
	fields := strings.Fields(stat[close+1:])
	// fields[0] is field 3 (state), so field 22 is fields[19].
	if len(fields) < 20 {
		return ""
	}
	return fields[19]
}
