package lifecycle

// The pid record's contract, docs/design/lifecycle.md 4.1: a core left behind by
// an earlier run is reaped by identity — pid and start time and cmdline — and a
// pid that does not match is never signalled.
//
// The negative cases are the point. A record trusted on its pid alone eventually
// kills an unrelated process that inherited the number; a name match is worse,
// because every other lane's core on the machine answers to "muse-core".

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// liveChild starts a process owned by this test and returns it, its record, and
// a cleanup that reaps it whatever the assertions did.
func liveChild(t *testing.T) (*exec.Cmd, CoreRecord) {
	t.Helper()
	cmd := exec.Command("/bin/sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the stand-in core: %v", err)
	}
	start, err := procStart(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		t.Fatalf("reading the child's start time: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	})
	return cmd, CoreRecord{Pid: cmd.Process.Pid, Start: start, Artifact: "/bin/sleep"}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestCoreRecordRoundTripsWithTheKernelsStartTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.pid")
	_, rec := liveChild(t)
	if err := WriteCoreRecord(path, rec.Pid, "/bin/sleep"); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, ok, err := ReadCoreRecord(path)
	if err != nil || !ok {
		t.Fatalf("read: ok=%v err=%v", ok, err)
	}
	if got.Pid != rec.Pid {
		t.Fatalf("record pid = %d, want %d", got.Pid, rec.Pid)
	}
	if got.Artifact != "/bin/sleep" {
		t.Fatalf("record artifact = %q", got.Artifact)
	}
	if got.Start == "" || got.Start != rec.Start {
		t.Fatalf("record start = %q, want %q", got.Start, rec.Start)
	}

	// The start time is field 22 of /proc/<pid>/stat, in clock ticks since boot,
	// so for a just-spawned process it must sit near uptime*100. A neighbouring
	// column (num_threads is 1, priority 20) would not.
	ticks, err := strconv.ParseInt(got.Start, 10, 64)
	if err != nil {
		t.Fatalf("start time is not a number: %q", got.Start)
	}
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		t.Skipf("no /proc/uptime here: %v", err)
	}
	up, err := strconv.ParseFloat(strings.Fields(string(raw))[0], 64)
	if err != nil {
		t.Skipf("cannot parse /proc/uptime: %v", err)
	}
	if delta := float64(ticks)/100 - up; delta < -5 || delta > 5 {
		t.Fatalf("start time %s is %.1fs from uptime %.1fs: wrong field", got.Start, float64(ticks)/100, up)
	}
}

func TestReapWithNoRecordDoesNothing(t *testing.T) {
	out, err := ReapStale(filepath.Join(t.TempDir(), "core.pid"))
	if err != nil {
		t.Fatalf("reap with no record: %v", err)
	}
	if out != ReapNone {
		t.Fatalf("outcome = %v, want ReapNone", out)
	}
}

func TestReapOfADeadPidRemovesTheRecord(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "core.pid")
	cmd, rec := liveChild(t)
	pid := rec.Pid
	if err := WriteCoreRecord(path, pid, rec.Artifact); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	deadline := time.Now().Add(time.Second)
	for alive(pid) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	out, err := ReapStale(path)
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if out != ReapAlreadyGone {
		t.Fatalf("outcome = %v, want ReapAlreadyGone", out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the record of a gone core was kept: %v", err)
	}
}

func TestReusedPidIsNotSignalled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.pid")
	_, rec := liveChild(t)
	// The pid is live and matches; the start time is from another process's life,
	// which is what a reused pid looks like.
	raw := `{"pid":` + strconv.Itoa(rec.Pid) + `,"start":"1","artifact":"/bin/sleep"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("planting the stale record: %v", err)
	}

	out, err := ReapStale(path)
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if out != ReapPidReused {
		t.Fatalf("outcome = %v, want ReapPidReused", out)
	}
	if !alive(rec.Pid) {
		t.Fatal("a process whose pid was reused was signalled")
	}
}

func TestMatchingPidAndStartButWrongCmdlineIsNotSignalled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.pid")
	_, rec := liveChild(t)
	raw := `{"pid":` + strconv.Itoa(rec.Pid) + `,"start":"` + rec.Start + `","artifact":"/opt/somewhere/muse-core"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("planting the record: %v", err)
	}

	out, err := ReapStale(path)
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if out != ReapNotOurs {
		t.Fatalf("outcome = %v, want ReapNotOurs", out)
	}
	if !alive(rec.Pid) {
		t.Fatal("a live process whose cmdline does not match the record was signalled")
	}
}

// A record naming this very process is never acted on. It is either a bug or a
// planted file, and both cases end with the app killing itself if trusted.
func TestRecordNamingThisProcessIsNotSignalled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.pid")
	start, err := procStart(os.Getpid())
	if err != nil {
		t.Fatalf("start time of self: %v", err)
	}
	// The cmdline matches on purpose: the self check must be what stops it, not
	// the artifact comparison.
	self, err := os.Executable()
	if err != nil {
		t.Skipf("cannot read own executable: %v", err)
	}
	raw := `{"pid":` + strconv.Itoa(os.Getpid()) + `,"start":"` + start + `","artifact":"` + self + `"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("planting the record: %v", err)
	}
	out, err := ReapStale(path)
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if out != ReapNotOurs {
		t.Fatalf("outcome = %v, want ReapNotOurs for a record naming this process", out)
	}
}

// The positive case: a record that really does identify the core left behind is
// acted on, and the process stops.
func TestMatchingRecordStopsTheStaleCore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.pid")
	cmd, rec := liveChild(t)
	if err := WriteCoreRecord(path, rec.Pid, rec.Artifact); err != nil {
		t.Fatalf("write: %v", err)
	}

	out, err := ReapStale(path)
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if out != ReapSignalled {
		argv, _ := procCmdline(rec.Pid)
		start, _ := procStart(rec.Pid)
		t.Fatalf("outcome = %v, want ReapSignalled (pid %d, argv %q, start %q want %q)",
			out, rec.Pid, argv, start, rec.Start)
	}
	// Wait for the exit, not for the pid to vanish: this process is the child's
	// parent, so a killed child stays in the table as a zombie until we reap it,
	// and a liveness probe on the pid would call that "still running".
	exited := make(chan struct{})
	go func() { _, _ = cmd.Process.Wait(); close(exited) }()
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("the stale core is still running after being reaped")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the record survived a successful reap: %v", err)
	}
}

// A record that cannot be parsed identifies nothing, so it is reported and not
// acted on rather than treated as "no stale core".
func TestCorruptRecordIsReportedAndIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.pid")
	if err := os.WriteFile(path, []byte("not json at all"), 0o600); err != nil {
		t.Fatalf("planting: %v", err)
	}
	out, err := ReapStale(path)
	if err == nil {
		t.Fatal("a corrupt record was read as a usable one")
	}
	if out != ReapNone {
		t.Fatalf("outcome = %v, want ReapNone", out)
	}
}

func TestEmptyArtifactIdentifiesNothing(t *testing.T) {
	if containsArtifact([]string{"/bin/sleep", "30"}, "") {
		t.Fatal("an empty artifact matched an argument")
	}
	if containsArtifact([]string{"/bin/sleep"}, "/bin/sl") {
		t.Fatal("a prefix of an argument was accepted as the artifact")
	}
	if !containsArtifact([]string{"/bin/sleep", "30"}, "/bin/sleep") {
		t.Fatal("the artifact in argv was not recognised")
	}
}
