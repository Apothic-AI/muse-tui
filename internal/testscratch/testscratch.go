// Package testscratch gives a test process one scratch directory that outlives any
// single test and is removed when the process exits.
//
// WHY IT EXISTS. Three packages in this module build their binaries ONCE per test
// process - a sync.Once - and share those binaries across many tests. The directory
// that holds them therefore cannot be a t.TempDir(): that is removed when the test
// that created it ends, and the next test would find the binaries gone. The
// directory has to live as long as the PROCESS, and the process is what TestMain
// owns.
//
// The shape it replaces was os.MkdirTemp("", "muse-wall-") inside the builder, with
// nothing anywhere removing it. Measured 2026-12-30 on vici: 2,458 such directories
// held 50,178,543,616 B (46.73 GiB) under the harness TMPDIR, the oldest from
// 2026-12-01, and the filesystem said nothing about it - a directory nobody names is
// a directory nobody can reclaim.
//
// A package's TestMain calls Cleanup after m.Run(), so the tree lives exactly as
// long as the test binary that needs it, and not a moment longer.
package testscratch

import (
	"os"
	"sync"
)

var (
	mu   sync.Mutex
	dirs []string
)

// Dir creates a scratch directory with the given prefix and remembers it, so that
// Cleanup removes it. The caller must call Cleanup when the test process is done.
//
// The prefix is what makes the leftovers attributable: a directory named
// "muse-wall-" says which suite made it, so a leak is a name rather than an
// anonymous inode.
func Dir(prefix string) (string, error) {
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", err
	}
	mu.Lock()
	dirs = append(dirs, dir)
	mu.Unlock()
	return dir, nil
}

// Cleanup removes every directory Dir created. It is safe to call more than once,
// and it removes nothing it did not create.
func Cleanup() {
	mu.Lock()
	pending := dirs
	dirs = nil
	mu.Unlock()
	for _, dir := range pending {
		_ = os.RemoveAll(dir)
	}
}
