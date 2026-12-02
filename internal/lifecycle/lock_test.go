package lifecycle

// The instance lock's contract, docs/design/lifecycle.md 4.2: one instance per
// state root, a refusal that names the holder, and a release that leaves the next
// launch free to start.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecondInstanceIsRefusedWhileTheLockIsHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tui.lock")
	first, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	defer func() { _ = first.Release() }()

	second, err := AcquireLock(path)
	if err == nil {
		_ = second.Release()
		t.Fatal("a second instance took the lock the first one holds")
	}
	var held *ErrAlreadyRunning
	if !errors.As(err, &held) {
		t.Fatalf("second lock error = %v, want *ErrAlreadyRunning", err)
	}
	if held.HolderPID != os.Getpid() {
		t.Fatalf("refusal names pid %d, want the holder %d", held.HolderPID, os.Getpid())
	}
	// The two lines the person reads: what happened, and what to do.
	if !strings.Contains(held.Error(), "already running in another terminal") {
		t.Fatalf("refusal does not say what happened: %q", held.Error())
	}
	if !strings.Contains(held.Detail(), "--new-instance") {
		t.Fatalf("refusal names no second-instance route: %q", held.Detail())
	}
}

func TestReleasingTheLockLetsTheNextInstanceStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tui.lock")
	first, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	// Release is idempotent: the app defers it and a signal path may have run.
	if err := first.Release(); err != nil {
		t.Fatalf("second release: %v", err)
	}
	next, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("the next instance could not take a released lock: %v", err)
	}
	_ = next.Release()
	// The lock file stays: another process may already have it open, and
	// unlinking the path would race the next holder into a second lock file.
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the lock file was removed: %v", err)
	}
}

func TestLockRecordsItsHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tui.lock")
	l, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	defer func() { _ = l.Release() }()
	if l.Path() != path {
		t.Fatalf("lock path = %q, want %q", l.Path(), path)
	}
	if got := readHolderPID(path); got != os.Getpid() {
		t.Fatalf("recorded holder = %d, want %d", got, os.Getpid())
	}
}
