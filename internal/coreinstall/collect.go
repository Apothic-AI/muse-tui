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

// RetentionVersions is how many versions this writer keeps: the one running and
// the one to go back to. docs/design/managed-core-seam.md leaves the number to
// the writer and asks for it to be stated; RetentionSentence is that statement,
// so the UI shows the same words the collector enforces.
const RetentionVersions = 2

// RetentionSentence is the retention policy in words, for the writer's UI.
func RetentionSentence() string {
	return "Keeps two versions of muse-core: the one running (current) and the " +
		"one to go back to (previous). Older versions are removed after a " +
		"successful launch."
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
// It removes every version directory that neither `current` nor `previous`
// resolves to and that is not named in keep. It never removes a version either
// link points at - that is the invariant, and the test for it removes a
// dangling `previous` target and checks `current` survives.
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
