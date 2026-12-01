package coreinstall

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRollbackRepointsCurrentAtPreviousInOneMotion(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})
	mustInstall(t, layout, secondDir)

	result, err := Rollback(layout)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}

	if result.From != second.ID() || result.To != first.ID() {
		t.Fatalf("rollback reported %+v, want %s -> %s", result, second.ID(), first.ID())
	}
	if got := mustCurrent(t, layout); got != first.ID() {
		t.Fatalf("current %q, want %q", got, first.ID())
	}
	// One motion: `previous` is not touched, so it now names the version that
	// is also current.
	if got := mustPrevious(t, layout); got != first.ID() {
		t.Fatalf("previous %q, want %q (rollback must not move it)", got, first.ID())
	}
}

func TestRollbackWithNothingInstalled(t *testing.T) {
	layout := newLayout(t)

	if _, err := Rollback(layout); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("err = %v, want ErrNotInstalled", err)
	}
}

func TestRollbackWithNoPrevious(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)

	if _, err := Rollback(layout); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("err = %v, want ErrNoPrevious", err)
	}
	if got := mustCurrent(t, layout); got != first.ID() {
		t.Fatalf("current %q, want %q", got, first.ID())
	}
}

func TestRollbackRefusesABrokenPrevious(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})
	mustInstall(t, layout, secondDir)

	brokenLauncher := filepath.Join(layout.VersionDir(first.ID()), "bin", "muse-core")
	if err := os.WriteFile(brokenLauncher, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Rollback(layout); !errors.Is(err, ErrBrokenVersion) {
		t.Fatalf("err = %v, want ErrBrokenVersion", err)
	}
	if got := mustCurrent(t, layout); got != second.ID() {
		t.Fatalf("current moved to %q although the rollback was refused, want %q", got, second.ID())
	}
}

func TestCollectKeepsTheNewestUnreferencedVersion(t *testing.T) {
	layout := newLayout(t)
	var ids []string
	for _, version := range []string{"0.1.0", "0.2.0", "0.3.0"} {
		dir, manifest := buildArtifact(t, fakeArtifact{version: version})
		mustInstall(t, layout, dir)
		ids = append(ids, manifest.ID())
	}
	// current is the last installed, previous is the one before it, and the
	// oldest is referenced by neither. It is also the newest unreferenced one,
	// so the seam keeps it: nothing is collected.
	removed, err := Collect(layout)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	if len(removed) != 0 {
		t.Fatalf("removed %v, want nothing", removed)
	}
	for _, id := range ids {
		if _, err := os.Stat(layout.VersionDir(id)); err != nil {
			t.Fatalf("collect removed %s: %v", id, err)
		}
	}
}

func TestCollectRemovesOnlyVersionsOlderThanTheRetainedThree(t *testing.T) {
	layout := newLayout(t)
	var ids []string
	for _, version := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0"} {
		dir, manifest := buildArtifact(t, fakeArtifact{version: version})
		mustInstall(t, layout, dir)
		ids = append(ids, manifest.ID())
	}
	// current = 0.4.0 (!), previous = 0.3.0 (!), newest unreferenced = 0.2.0.
	// Only 0.1.0 is older than all three.
	removed, err := Collect(layout)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	if len(removed) != 1 || removed[0] != ids[0] {
		t.Fatalf("removed %v, want [%s]", removed, ids[0])
	}
	for _, kept := range ids[1:] {
		if _, err := os.Stat(layout.VersionDir(kept)); err != nil {
			t.Fatalf("collect removed a retained version %s: %v", kept, err)
		}
	}
}

func TestCollectKeepsTheVersionARollbackReplaced(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})
	mustInstall(t, layout, secondDir)

	if _, err := Rollback(layout); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	// A rollback is one motion: current and previous both name the first
	// version, and the second is referenced by neither link. It must survive
	// collection - it is the version the operator rolled back from, and the one
	// they can compare with or return to by hand.
	removed, err := Collect(layout)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	if len(removed) != 0 {
		t.Fatalf("collect removed %v straight after a rollback, want nothing", removed)
	}
	for _, id := range []string{first.ID(), second.ID()} {
		if _, err := os.Stat(layout.VersionDir(id)); err != nil {
			t.Fatalf("version %s is gone after the rollback and collect: %v", id, err)
		}
	}
}

func TestCollectKeepsPreviousEvenWhenItIsTheOldest(t *testing.T) {
	layout := newLayout(t)
	var ids []string
	for _, version := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0"} {
		dir, manifest := buildArtifact(t, fakeArtifact{version: version})
		mustInstall(t, layout, dir)
		ids = append(ids, manifest.ID())
	}
	// Model a rollback followed by an install: the oldest version is current,
	// then a new one is installed and becomes current, leaving the oldest as
	// previous. Nothing about age may make it collectable.
	if err := writeLink(layout.Current(), ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := writeLink(layout.Previous(), ids[0]); err != nil {
		t.Fatal(err)
	}

	removed, err := Collect(layout)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	if len(removed) == 0 {
		t.Fatal("collect removed nothing; the test set up more unreferenced versions than were kept and would hide a bug")
	}
	if _, err := os.Stat(layout.VersionDir(ids[0])); err != nil {
		t.Fatalf("the oldest version, which previous points at, was removed: %v", err)
	}
	// The newest unreferenced version is retained too: that is 0.4.0, not the
	// runner-up, so "newest" cannot be satisfied by keeping an extra arbitrary one.
	if _, err := os.Stat(layout.VersionDir(ids[len(ids)-1])); err != nil {
		t.Fatalf("the newest unreferenced version was removed: %v", err)
	}
}

func TestRetentionSentenceSaysThree(t *testing.T) {
	if RetentionVersions != 3 {
		t.Fatalf("RetentionVersions = %d, want 3", RetentionVersions)
	}
	if !strings.Contains(RetentionSentence(), "three") {
		t.Fatalf("retention sentence does not say three: %q", RetentionSentence())
	}
}

func TestCollectKeepsAnExplicitlyRequestedVersion(t *testing.T) {
	layout := newLayout(t)
	oldestDir, oldest := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, oldestDir)
	for _, version := range []string{"0.2.0", "0.3.0"} {
		dir, _ := buildArtifact(t, fakeArtifact{version: version})
		mustInstall(t, layout, dir)
	}

	removed, err := Collect(layout, oldest.ID())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	if len(removed) != 0 {
		t.Fatalf("removed %v although %s was explicitly kept", removed, oldest.ID())
	}
	if _, err := os.Stat(layout.VersionDir(oldest.ID())); err != nil {
		t.Fatalf("kept version is gone: %v", err)
	}
}

func TestCollectKeepsCurrentWhenPreviousDangles(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})
	mustInstall(t, layout, secondDir)

	// The version `previous` names is gone: a dangling link is a reported state,
	// and collect must still keep what `current` names.
	if err := os.RemoveAll(layout.VersionDir(first.ID())); err != nil {
		t.Fatal(err)
	}

	removed, err := Collect(layout)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	if len(removed) != 0 {
		t.Fatalf("removed %v, want nothing", removed)
	}
	if _, err := os.Stat(layout.VersionDir(second.ID())); err != nil {
		t.Fatalf("current version is gone: %v", err)
	}
}

func TestCollectSweepsAbandonedStagingOnly(t *testing.T) {
	layout := newLayout(t)
	dir, _ := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, dir)

	old := filepath.Join(layout.Root, stagingPrefix+"abandoned")
	fresh := filepath.Join(layout.Root, stagingPrefix+"live")
	for _, path := range []string{old, fresh} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	longAgo := time.Now().Add(-2 * StagingMaxAge)
	if err := os.Chtimes(old, longAgo, longAgo); err != nil {
		t.Fatal(err)
	}

	if _, err := Collect(layout); err != nil {
		t.Fatalf("collect: %v", err)
	}

	requireNoDir(t, old)
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("collect removed a staging directory that may be live: %v", err)
	}
}

func TestCollectRefusesAnUnsafeKeepID(t *testing.T) {
	layout := newLayout(t)

	if _, err := Collect(layout, "../escape"); !errors.Is(err, ErrUnsafeID) {
		t.Fatalf("err = %v, want ErrUnsafeID", err)
	}
}
