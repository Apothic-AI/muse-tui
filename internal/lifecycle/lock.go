package lifecycle

// The single-instance lock, docs/design/lifecycle.md 4.2.
//
// Two TUIs sharing one state root fight over the last-session file and over the
// chat's replies, which do not name the message they answer. So the second one
// refuses: an exclusive flock, a sentence naming the pid that holds it, and exit
// code 2 so a script can tell "already running" apart from "crashed".
//
// flock, not a pid file: the kernel drops the lock when the holder dies, whether
// it exited, crashed or was SIGKILLed. A pid file alone cannot tell a live
// instance from one that left a file behind, and an instance that has to trust
// its own leftover pid is the bug this lock exists to prevent.

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// ErrAlreadyRunning is the refusal a second instance reports.
type ErrAlreadyRunning struct {
	// Path is the lock file that is held.
	Path string
	// HolderPID is the pid the holder recorded, or 0 when it could not be read.
	HolderPID int
}

func (e *ErrAlreadyRunning) Error() string {
	if e.HolderPID > 0 {
		return fmt.Sprintf("Muse is already running in another terminal (pid %d)", e.HolderPID)
	}
	return "Muse is already running in another terminal"
}

// Detail is the second line of the refusal: what the person can do about it.
func (e *ErrAlreadyRunning) Detail() string {
	return "Use that window, or press q there. Start a second, separate instance with --new-instance."
}

// Lock is a held instance lock. Release is idempotent and does not remove the
// file: another process may already have it open, and unlinking a lock path
// races the next holder into a second, unprotected lock file.
type Lock struct {
	path string
	file *os.File
}

// AcquireLock takes the exclusive instance lock at path.
//
// A held lock is reported as *ErrAlreadyRunning; any other error is a filesystem
// problem and says which path failed.
func AcquireLock(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cannot open the instance lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		holder := readHolderPID(path)
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, &ErrAlreadyRunning{Path: path, HolderPID: holder}
		}
		return nil, fmt.Errorf("cannot lock %s: %w", path, err)
	}
	// Record who holds it, for the refusal the next instance prints. A failure
	// to write this is not worth refusing the launch over: the lock itself is
	// what excludes, and the sentence degrades to one without a pid.
	if err := f.Truncate(0); err == nil {
		if _, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err == nil {
			_ = f.Sync()
		}
	}
	return &Lock{path: path, file: f}, nil
}

// Path is the lock file this Lock holds.
func (l *Lock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Release drops the lock. The process's own death drops it too, which is the
// point of flock: there is no path where a crashed instance wedges the next one.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	closeErr := l.file.Close()
	l.file = nil
	if err != nil {
		return fmt.Errorf("cannot unlock %s: %w", l.path, err)
	}
	return closeErr
}

// readHolderPID reads the pid the holder wrote. It is informational only: the
// lock is the exclusion, this number is just what the refusal sentence says.
func readHolderPID(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
