// Package diagnostics keeps the core's stderr on disk.
//
// The in-memory ring in internal/acp dies with the process, and the failure that
// matters most is the one where the core is gone before anyone can look — an
// unexplained -32603 with the process already dead. A file is the difference
// between a code and a cause, and the only way a user can send a crash report.
//
// So each core process gets one append-only file under the app's state root
// (<state>/logs, created 0700, files 0600). At start the ring rotates down to the
// newest Keep files, oldest deleted by mtime; rotation never runs mid-write, so a
// running session's log is never truncated.
//
// The file is the core's stderr and nothing else. No prompt text, no transcript,
// nothing from the Link payload is written here — diagnostics are not the
// conversation, and a log that carried a user's words would be a different thing
// to protect.
//
// Finally, diagnostics must never be the reason a session fails. A read-only root,
// a full disk or a vanished directory leaves the session running with the
// in-memory ring intact: Open returns the reason, Write swallows the error and
// records it, and the UI says the log is unavailable instead of the app dying.
package diagnostics

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/session"
)

// Keep is how many core runs' logs are retained. The number is stated wherever
// the log is shown, because "last 5 runs" and "everything" are different claims.
const Keep = 5

// Info is what the UI can say about the on-disk ring at launch.
type Info struct {
	// Path is the file this process appends to; empty when nothing is on disk.
	Path string
	// Dir is the log directory.
	Dir string
	// Keep is how many files are retained.
	Keep int
	// Retained is the total size of the retained files after rotation.
	Retained int64
}

// Log is one core process's append-only stderr file.
//
// Write never returns an error: the ACP client copies stderr through it, and a
// diagnostics write that failed must not stop the copy or the session. The error
// is recorded instead, for the UI to state.
type Log struct {
	mu      sync.Mutex
	path    string
	f       *os.File
	written int64
	err     error
}

// OpenApp opens this process's log under the app's state root: <state>/logs, 0700,
// rotated to the newest Keep files, with a new 0600 append-only file for this run.
//
// An error means no file could be created (read-only root, permissions, a full
// disk). The caller keeps running without one and shows the reason; nothing about
// the session depends on this succeeding.
func OpenApp(roots session.Roots, now time.Time, pid int) (*Log, Info, error) {
	dir := filepath.Join(roots.State, "logs")
	info := Info{Dir: dir, Keep: Keep}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, info, fmt.Errorf("cannot create the log directory %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, info, fmt.Errorf("cannot set 0700 on the log directory %s: %w", dir, err)
	}

	name := fmt.Sprintf("core-%s-%d.log", now.UTC().Format("20060102T150405Z"), pid)
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, info, fmt.Errorf("cannot open the core log %s: %w", path, err)
	}
	// O_CREATE's mode only applies to a new file; a pre-existing one is corrected
	// rather than inherited, so no log is ever group- or world-readable.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = f.Close()
		return nil, info, fmt.Errorf("cannot set 0600 on the core log %s: %w", path, err)
	}

	info.Path = path
	info.Retained = rotate(dir, path, Keep)
	return &Log{path: path, f: f}, info, nil
}

// logFile is one candidate for rotation.
type logFile struct {
	path string
	mod  time.Time
	size int64
}

// rotate keeps the newest keep log files in dir and deletes the rest, oldest by
// mtime first. The file this process just opened is never a candidate for
// deletion, whatever the clocks on disk say.
//
// It reports the total bytes retained. It is called once, at start: a running
// session's log is never truncated under it.
func rotate(dir, current string, keep int) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var files []logFile
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".log" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if path == current {
			continue // ours; never deleted, and its size is added below
		}
		stat, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, logFile{path: path, mod: stat.ModTime(), size: stat.Size()})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].mod.Equal(files[j].mod) {
			return files[i].path < files[j].path
		}
		return files[i].mod.Before(files[j].mod)
	})

	// The current file counts against the budget, so at most keep-1 older files
	// remain. Deletion failures are not fatal: a log we could not remove costs
	// disk, while failing the launch costs the session.
	if keep < 1 {
		keep = 1
	}
	retained := int64(0)
	if stat, err := os.Stat(current); err == nil {
		retained = stat.Size()
	}
	older := keep - 1
	if older < 0 {
		older = 0
	}
	for len(files) > older {
		victim := files[0]
		files = files[1:]
		if err := os.Remove(victim.path); err != nil {
			retained += victim.size // still there, so still part of the cost
			continue
		}
	}
	for _, f := range files {
		retained += f.size
	}
	return retained
}

// Write appends the core's stderr bytes. It always reports success and always
// consumes the whole slice: a full disk or a read-only root must not stop the
// stderr copy, and diagnostics must never be the reason a session fails. The
// first failure is kept for the UI (see Err), and no further writes are tried.
func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil || l.err != nil {
		return len(p), nil
	}
	n, err := l.f.Write(p)
	l.written += int64(n)
	if err != nil {
		l.err = fmt.Errorf("writing the core log %s: %w", l.path, err)
		_ = l.f.Close()
		l.f = nil
	}
	return len(p), nil
}

// Path is the file this process appends to.
func (l *Log) Path() string { return l.path }

// Err is the first write failure, if the log stopped being written. The session
// continues either way; this is what the UI reports.
func (l *Log) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Written is how many bytes this process appended.
func (l *Log) Written() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.written
}

// Close closes the file. A second Close is harmless.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// HumanBytes formats a byte count for a sentence a person reads.
func HumanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
