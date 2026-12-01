package coreinstall

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// StagingMaxAge is how old an abandoned staging directory must be before
// Collect removes it. A live install's staging directory is younger than this,
// and the app's single-instance lock (swarm-erj.39) means two installs do not
// run at once anyway; the age is a second guard so a long install is not
// deleted from under itself.
const StagingMaxAge = time.Hour

// RetentionVersions is how many versions this writer keeps a hand on: the one
// running, the one to go back to, and the newest other one.
// docs/design/managed-core-seam.md leaves the number to the writer and asks for
// it to be stated; RetentionSentence is that statement, so the UI shows the same
// words the collector enforces.
const RetentionVersions = 3

// RetentionSentence is the retention policy in words, for the writer's UI.
func RetentionSentence() string {
	return "Keeps three versions of muse-core: the one running (current), the " +
		"one to go back to (previous), and the newest other version - after a " +
		"rollback, the one it replaced, so you can compare or return by hand. " +
		"Anything older is removed after a successful launch."
}

// Status is a read-only summary of the layout, for /doctor and corectl.
type Status struct {
	Root        string
	Current     Resolution
	CurrentErr  error
	Previous    Resolution
	PreviousErr error
	Versions    []string
}

// Status reads the layout without changing it. The errors are kept beside the
// values rather than returned, because "nothing installed" is an answer, not a
// failure: the caller decides which sentence to show.
func (l Layout) Status() Status {
	current, currentErr := l.CurrentResolution()
	previous, previousErr := l.PreviousResolution()
	versions, _ := l.Versions()
	return Status{
		Root:        l.Root,
		Current:     current,
		CurrentErr:  currentErr,
		Previous:    previous,
		PreviousErr: previousErr,
		Versions:    versions,
	}
}

// Collect is garbage collection for installed versions.
//
// It keeps three of them: whatever `current` resolves to, whatever `previous`
// resolves to, and the newest unreferenced version (see docs/design/
// managed-core-seam.md). The last clause is what makes a rollback safe to run
// GC after - a rollback is one motion, so the version it replaced is named by
// neither link, and without the clause GC's first pass would be the moment it
// disappeared. Everything else is removed.
//
// It never removes a version either link points at, even when that version is
// the oldest one on disk.
//
// Ids in keep are for a caller that knows about another reference (the
// provisioning journal, swarm-erj.47, records the version it installed).
func Collect(l Layout, keep ...string) ([]string, error) {
	kept := map[string]bool{}
	if current, err := l.CurrentResolution(); err == nil {
		kept[current.ID] = true
	}
	if previous, err := l.PreviousResolution(); err == nil {
		kept[previous.ID] = true
	}
	for _, id := range keep {
		if !safeID(id) {
			return nil, fmt.Errorf("%w: %q", ErrUnsafeID, id)
		}
		kept[id] = true
	}

	versions, err := l.Versions()
	if err != nil {
		return nil, err
	}
	// Retain the newest unreferenced version. It is the one an operator compares
	// with or returns to after a rollback, and the rollback itself leaves it
	// referenced by neither link.
	if newest := newestUnreferenced(versions, kept); newest != "" {
		kept[newest] = true
	}
	removed := make([]string, 0, len(versions))
	for _, id := range versions {
		if kept[id] {
			continue
		}
		dir := l.VersionDir(id)
		if err := os.RemoveAll(dir); err != nil {
			return removed, fmt.Errorf("cannot remove %s: %w", dir, err)
		}
		removed = append(removed, id)
	}
	if err := sweepStaging(l); err != nil {
		return removed, err
	}
	return removed, nil
}

// sweepStaging removes staging directories abandoned by a crash.
func sweepStaging(l Layout) error {
	entries, err := os.ReadDir(l.Root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", l.Root, err)
	}
	cutoff := time.Now().Add(-StagingMaxAge)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), stagingPrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		path := filepath.Join(l.Root, entry.Name())
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("cannot remove abandoned staging %s: %w", path, err)
		}
	}
	return nil
}
