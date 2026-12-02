package lifecycle

// The core.pid record and stale-core reaping, docs/design/lifecycle.md 4.1.
//
// The TUI records the pid it spawned, the process start time the kernel reports,
// and the artifact path it spawned. On the next launch that record is only
// acted on when all three agree: the recorded start time must equal the one
// /proc/<pid>/stat reports now (a reused pid has a different one), and the
// recorded artifact path must appear in /proc/<pid>/cmdline. A pid file trusted
// on its number alone will eventually kill an unrelated process that inherited
// the number, and a name match is worse: every other lane's core on the machine
// answers to "muse-core".
//
// Nothing here signals by name or pattern. The only identity this file accepts is
// what the kernel says about the specific pid.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ReapGrace is how long a stale core gets between SIGTERM and SIGKILL.
const ReapGrace = 2 * time.Second

// CoreRecord is what the TUI writes when it spawns a core.
type CoreRecord struct {
	// Pid is the child's process id.
	Pid int `json:"pid"`
	// Start is the kernel's start time for that pid, field 22 of
	// /proc/<pid>/stat: the number that makes a reused pid distinguishable.
	Start string `json:"start"`
	// Artifact is the entry point that was spawned, as resolved. It must appear
	// in the candidate's cmdline before anything is signalled.
	Artifact string `json:"artifact"`
}

// WriteCoreRecord records the spawned core at path, atomically and 0600.
//
// A record that cannot be written is reported but never fatal: the app is
// already running, and reaping next time is a convenience, not this session's
// correctness.
func WriteCoreRecord(path string, pid int, artifact string) error {
	start, err := procStart(pid)
	if err != nil {
		return fmt.Errorf("cannot read the start time of pid %d: %w", pid, err)
	}
	body, err := json.MarshalIndent(CoreRecord{Pid: pid, Start: start, Artifact: artifact}, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return fmt.Errorf("cannot write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("cannot replace %s: %w", path, err)
	}
	return nil
}

// ReadCoreRecord reads a record. A missing file is not an error: it means no
// earlier run recorded a core, which is every first launch.
func ReadCoreRecord(path string) (CoreRecord, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return CoreRecord{}, false, nil
	}
	if err != nil {
		return CoreRecord{}, false, fmt.Errorf("cannot read %s: %w", path, err)
	}
	var rec CoreRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		// A corrupt record cannot identify anything, so it is not acted on. Say
		// so; silence here would look like "no stale core" when it means "no
		// usable record".
		return CoreRecord{}, false, fmt.Errorf("%s is not a core record: %w", path, err)
	}
	if rec.Pid <= 0 {
		return CoreRecord{}, false, fmt.Errorf("%s does not name a process", path)
	}
	return rec, true, nil
}

// RemoveCoreRecord deletes the record; a missing file is fine.
func RemoveCoreRecord(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ReapOutcome is what happened to a recorded core.
type ReapOutcome int

const (
	// ReapNone: nothing was recorded.
	ReapNone ReapOutcome = iota
	// ReapAlreadyGone: the recorded pid no longer exists.
	ReapAlreadyGone
	// ReapPidReused: a live process has the pid but not its start time.
	ReapPidReused
	// ReapNotOurs: a live process matches the pid and start time but its cmdline
	// is not the recorded artifact, so it is not this app's core.
	ReapNotOurs
	// ReapSignalled: the record identified a stale core and it was terminated.
	ReapSignalled
)

// String names the outcome for a log line or a test failure.
func (o ReapOutcome) String() string {
	switch o {
	case ReapNone:
		return "no record"
	case ReapAlreadyGone:
		return "already gone"
	case ReapPidReused:
		return "pid reused"
	case ReapNotOurs:
		return "cmdline does not match"
	case ReapSignalled:
		return "signalled"
	}
	return "unknown"
}

// ReapStale terminates a core left behind by an earlier run, but only when the
// record identifies it beyond doubt.
//
// Every rejection is reported as an outcome rather than an error: "the pid was
// reused" is the expected case after a reboot, not a fault. The record is removed
// in every case except a write/read failure, so a rejection is not retried
// forever.
func ReapStale(path string) (ReapOutcome, error) {
	rec, ok, err := ReadCoreRecord(path)
	if err != nil || !ok {
		return ReapNone, err
	}
	out := identity(rec)
	if out != ReapSignalled {
		_ = RemoveCoreRecord(path)
		return out, nil
	}
	if err := terminate(rec.Pid, ReapGrace); err != nil {
		return ReapSignalled, fmt.Errorf("cannot terminate the stale core %d: %w", rec.Pid, err)
	}
	_ = RemoveCoreRecord(path)
	return ReapSignalled, nil
}

// identity decides whether rec names the core this app spawned. It returns
// ReapSignalled only when the pid, its start time and its cmdline all agree.
func identity(rec CoreRecord) ReapOutcome {
	// A record naming this process is never a stale core: it is either a bug or
	// a file planted to make the app kill itself. Either way, do not signal it.
	if rec.Pid == os.Getpid() {
		return ReapNotOurs
	}
	start, err := procStart(rec.Pid)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ReapAlreadyGone
		}
		return ReapNotOurs
	}
	if rec.Start != "" && start != rec.Start {
		return ReapPidReused
	}
	argv, err := procCmdline(rec.Pid)
	if err != nil {
		// The process can exit between the two reads. That is "already gone", not
		// "someone else's process": calling it not-ours would leave a record of a
		// core that no longer exists looking like a live stranger.
		if _, statErr := procStart(rec.Pid); errors.Is(statErr, os.ErrNotExist) {
			return ReapAlreadyGone
		}
		return ReapNotOurs
	}
	if !containsArtifact(argv, rec.Artifact) {
		return ReapNotOurs
	}
	return ReapSignalled
}

// containsArtifact reports whether the recorded entry point is among the
// candidate's arguments. An empty artifact matches nothing: a record that does
// not say what it spawned cannot identify anything.
func containsArtifact(argv []string, artifact string) bool {
	artifact = strings.TrimSpace(artifact)
	if artifact == "" {
		return false
	}
	for _, arg := range argv {
		if arg == artifact {
			return true
		}
	}
	return false
}

// procStart reads field 22 (starttime) of /proc/<pid>/stat.
//
// The comm field is parenthesised and may itself contain spaces and parentheses,
// so the fields after it are found from the last ')' rather than by splitting the
// whole line. Getting this wrong is how a pid check silently stops working.
func procStart(pid int) (string, error) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", err
	}
	line := string(raw)
	end := strings.LastIndex(line, ")")
	if end < 0 || end+2 > len(line) {
		return "", fmt.Errorf("/proc/%d/stat is not in the expected form", pid)
	}
	// After "pid (comm) " the fields are state, ppid, ... ; starttime is the
	// 22nd field overall, so it is at index 19 from here.
	fields := strings.Fields(line[end+1:])
	const startIndex = 19
	if len(fields) <= startIndex {
		return "", fmt.Errorf("/proc/%d/stat has %d fields, need %d", pid, len(fields), startIndex+1)
	}
	return fields[startIndex], nil
}

// procCmdline reads a process's own argv, which the kernel keeps NUL-separated.
func procCmdline(pid int) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	if len(parts) == 1 && parts[0] == "" {
		return nil, nil
	}
	return parts, nil
}

// terminate asks the stale core to stop, then kills it if it has not gone inside
// grace. It signals the process group when the core is its own group leader, so a
// launcher's children go with it; otherwise just the process.
func terminate(pid int, grace time.Duration) error {
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		pgid = 0
	}
	target := pid
	group := false
	if pgid == pid && pid > 1 {
		target, group = -pid, true
	}
	signal := func(sig syscall.Signal) error {
		if group {
			return syscall.Kill(-target, sig)
		}
		return syscall.Kill(target, sig)
	}
	if err := signal(syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := signal(syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
