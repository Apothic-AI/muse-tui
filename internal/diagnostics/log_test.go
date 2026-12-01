package diagnostics

// The on-disk ring is the difference between "a code" and "the last thing the
// core said before it died", so these tests hold its contract: one private
// append-only file per run under the app root, the last five kept, and no failure
// of the log itself ever able to take the session down.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/session"
)

func stateRoot(t *testing.T) session.Roots {
	t.Helper()
	return session.Roots{State: filepath.Join(t.TempDir(), "state")}
}

var launch = time.Date(2026, 12, 1, 4, 30, 0, 0, time.UTC)

// One private file per core process, in a 0700 directory, appended in order.
func TestOpenAppCreatesAPrivateLogUnderTheStateRoot(t *testing.T) {
	roots := stateRoot(t)
	log, info, err := OpenApp(roots, launch, 1234)
	if err != nil {
		t.Fatalf("OpenApp: %v", err)
	}
	defer log.Close()

	wantPath := filepath.Join(roots.State, "logs", "core-20261201T043000Z-1234.log")
	if info.Path != wantPath {
		t.Fatalf("path = %q, want %q", info.Path, wantPath)
	}
	if info.Keep != Keep || info.Dir != filepath.Join(roots.State, "logs") {
		t.Fatalf("info = %+v, want dir and keep named", info)
	}
	if dir, err := os.Stat(info.Dir); err != nil {
		t.Fatalf("stat log dir: %v", err)
	} else if perm := dir.Mode().Perm(); perm != 0o700 {
		t.Fatalf("log dir is %04o, want 0700", perm)
	}
	if file, err := os.Stat(info.Path); err != nil {
		t.Fatalf("stat log file: %v", err)
	} else if perm := file.Mode().Perm(); perm != 0o600 {
		t.Fatalf("log file is %04o, want 0600", perm)
	}

	for _, line := range []string{"first line\n", "second line\n"} {
		if n, err := log.Write([]byte(line)); err != nil || n != len(line) {
			t.Fatalf("Write(%q) = %d, %v", line, n, err)
		}
	}
	got := readFile(t, info.Path)
	if got != "first line\nsecond line\n" {
		t.Fatalf("log = %q, want the lines in order", got)
	}
	if log.Written() != int64(len(got)) {
		t.Fatalf("Written = %d, want %d", log.Written(), len(got))
	}
}

// A second process (or a second handle on the same file) appends; it never
// truncates what the earlier run wrote.
func TestSecondHandleAppendsToTheSameFile(t *testing.T) {
	roots := stateRoot(t)
	first, info, err := OpenApp(roots, launch, 1234)
	if err != nil {
		t.Fatalf("first OpenApp: %v", err)
	}
	defer first.Close()
	if _, err := first.Write([]byte("run one\n")); err != nil {
		t.Fatalf("first write: %v", err)
	}

	second, info2, err := OpenApp(roots, launch, 1234) // the same file name
	if err != nil {
		t.Fatalf("second OpenApp: %v", err)
	}
	defer second.Close()
	if info2.Path != info.Path {
		t.Fatalf("second handle on %q, want %q", info2.Path, info.Path)
	}
	if _, err := second.Write([]byte("run two\n")); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if got := readFile(t, info.Path); got != "run one\nrun two\n" {
		t.Fatalf("log = %q, want both runs appended", got)
	}
}

// Rotation runs at start and keeps the newest five, deleting the oldest, and
// says how many bytes that costs.
func TestRotationKeepsTheNewestFive(t *testing.T) {
	roots := stateRoot(t)
	dir := filepath.Join(roots.State, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Seven earlier runs, oldest first by mtime.
	base := launch.Add(-7 * time.Hour)
	var oldSizes int64
	for i := 0; i < 7; i++ {
		path := filepath.Join(dir, "core-old-"+string(rune('a'+i))+".log")
		body := strings.Repeat("x", 10+i)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("seed %s: %v", path, err)
		}
		mod := base.Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatalf("chtimes %s: %v", path, err)
		}
		// The newest four survive alongside ours; the newest four are i=3..6.
		if i >= 3 {
			oldSizes += int64(len(body))
		}
	}

	log, info, err := OpenApp(roots, launch, 4321)
	if err != nil {
		t.Fatalf("OpenApp: %v", err)
	}
	defer log.Close()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != Keep {
		t.Fatalf("kept %d files, want %d", len(entries), Keep)
	}
	for _, gone := range []string{"core-old-a.log", "core-old-b.log", "core-old-c.log"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); err == nil {
			t.Fatalf("%s should have been rotated away", gone)
		}
	}
	for _, kept := range []string{"core-old-d.log", "core-old-f.log", "core-old-g.log"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Fatalf("%s should have been kept: %v", kept, err)
		}
	}
	if _, err := os.Stat(info.Path); err != nil {
		t.Fatalf("the current run's log was rotated away: %v", err)
	}
	if info.Retained != oldSizes {
		t.Fatalf("Retained = %d, want %d (the four older files)", info.Retained, oldSizes)
	}
}

// The file this process is writing is never a rotation victim, whatever its mtime
// says.
func TestRotationNeverDeletesTheCurrentLog(t *testing.T) {
	roots := stateRoot(t)
	dir := filepath.Join(roots.State, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Six files dated in the future, so a naive oldest-first sweep would prefer
	// the file we are about to open.
	for i := 0; i < 6; i++ {
		path := filepath.Join(dir, "core-future-"+string(rune('a'+i))+".log")
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatalf("seed: %v", err)
		}
		mod := launch.Add(time.Duration(24+i) * time.Hour)
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
	}

	log, info, err := OpenApp(roots, launch, 7)
	if err != nil {
		t.Fatalf("OpenApp: %v", err)
	}
	defer log.Close()
	if _, err := os.Stat(info.Path); err != nil {
		t.Fatalf("the current log was deleted by rotation: %v", err)
	}
	if n, err := log.Write([]byte("still writable\n")); err != nil || n == 0 {
		t.Fatalf("writing after rotation = %d, %v", n, err)
	}
}

// A root that cannot hold a log is a reason to say diagnostics are unavailable,
// not a reason to fail the launch. This stands in for a read-only filesystem: the
// log path exists but is not a directory, so creating it fails exactly the way a
// read-only mount does — with the directory named in the error.
func TestUnusableLogRootIsReportedNotFatal(t *testing.T) {
	roots := stateRoot(t)
	if err := os.MkdirAll(roots.State, 0o700); err != nil {
		t.Fatalf("mkdir state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(roots.State, "logs"), []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("seed blocking file: %v", err)
	}

	log, info, err := OpenApp(roots, launch, 99)
	if err == nil {
		log.Close()
		t.Fatal("an unusable log root should be reported")
	}
	if !strings.Contains(err.Error(), "cannot create the log directory") {
		t.Fatalf("error = %v, want the reason named", err)
	}
	if info.Path != "" {
		t.Fatalf("info.Path = %q, want empty when nothing is on disk", info.Path)
	}
	if info.Keep != Keep {
		t.Fatalf("info.Keep = %d, want %d stated even without a file", info.Keep, Keep)
	}
}

// A write that fails is swallowed — the caller must never see an error — and
// recorded for the UI.
func TestWriteFailureIsSwallowedAndRecorded(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("/dev/full is not available on this system")
	}
	f, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("cannot open /dev/full: %v", err)
	}
	log := &Log{path: "/dev/full", f: f}

	if n, err := log.Write([]byte("anything\n")); err != nil || n != len("anything\n") {
		t.Fatalf("Write = %d, %v — a failing log must never fail its caller", n, err)
	}
	if log.Err() == nil {
		t.Fatal("the write failure was not recorded for the UI")
	}
	// Once it has failed, further writes are ignored rather than retried forever.
	before := log.Err()
	if n, err := log.Write([]byte("more\n")); err != nil || n != len("more\n") {
		t.Fatalf("second Write = %d, %v", n, err)
	}
	if log.Err().Error() != before.Error() {
		t.Fatal("the first failure should be the one reported")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}
