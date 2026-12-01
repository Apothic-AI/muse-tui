package coreinstall

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var errInterrupted = errors.New("interrupted by the test")

func TestInstallMakesTheFirstVersionCurrent(t *testing.T) {
	layout := newLayout(t)
	artifactDir, manifest := buildArtifact(t, fakeArtifact{version: "0.1.0"})

	result := mustInstall(t, layout, artifactDir)

	if result.ID != manifest.ID() {
		t.Fatalf("result id %q, want %q", result.ID, manifest.ID())
	}
	if got := mustCurrent(t, layout); got != manifest.ID() {
		t.Fatalf("current %q, want %q", got, manifest.ID())
	}
	if result.Replaced != "" {
		t.Fatalf("Replaced %q on a first install, want empty", result.Replaced)
	}
	if result.HashVerified {
		t.Fatal("HashVerified is true although the directory carries no artifact file")
	}
	if result.Info.Version != "0.1.0" || result.Info.Protocol != 1 {
		t.Fatalf("handshake reported %+v", result.Info)
	}
	if _, err := layout.PreviousResolution(); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("previous after a first install: %v, want ErrNoPrevious", err)
	}
	if _, err := os.Stat(filepath.Join(layout.VersionDir(manifest.ID()), "manifest.json")); err != nil {
		t.Fatalf("installed manifest: %v", err)
	}
}

func TestInstallSecondVersionKeepsTheFirstAsPrevious(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})

	result := mustInstall(t, layout, secondDir)

	if got := mustCurrent(t, layout); got != second.ID() {
		t.Fatalf("current %q, want %q", got, second.ID())
	}
	if got := mustPrevious(t, layout); got != first.ID() {
		t.Fatalf("previous %q, want %q", got, first.ID())
	}
	if result.Replaced != first.ID() {
		t.Fatalf("Replaced %q, want %q", result.Replaced, first.ID())
	}
	for _, id := range []string{first.ID(), second.ID()} {
		if _, err := os.Stat(layout.VersionDir(id)); err != nil {
			t.Fatalf("version dir %s: %v", id, err)
		}
	}
}

func TestReinstallingTheCurrentVersionChangesNothing(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})
	mustInstall(t, layout, secondDir)

	result := mustInstall(t, layout, secondDir)

	if got := mustCurrent(t, layout); got != second.ID() {
		t.Fatalf("current %q, want %q", got, second.ID())
	}
	if got := mustPrevious(t, layout); got != first.ID() {
		t.Fatalf("previous %q, want %q (a reinstall must not disturb it)", got, first.ID())
	}
	if result.Replaced != "" {
		t.Fatalf("Replaced %q on a reinstall, want empty", result.Replaced)
	}
}

func TestInstallVerifiesTheArtifactFileWhenItShips(t *testing.T) {
	layout := newLayout(t)
	artifactDir, _ := buildArtifact(t, fakeArtifact{version: "0.1.0", withFile: true})

	result := mustInstall(t, layout, artifactDir)

	if !result.HashVerified {
		t.Fatal("HashVerified is false although the artifact file shipped and matched")
	}
}

func TestInstallRefusesAHashMismatch(t *testing.T) {
	layout := newLayout(t)
	artifactDir, _ := buildArtifact(t, fakeArtifact{version: "0.1.0", badHash: true})

	_, err := Install(layout, artifactDir)

	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("err = %v, want ErrHashMismatch", err)
	}
	if _, err := layout.CurrentResolution(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("current after a refused install: %v, want ErrNotInstalled", err)
	}
}

func TestInstallRefusesAVersionThatFailsItsHandshake(t *testing.T) {
	layout := newLayout(t)
	artifactDir, manifest := buildArtifact(t, fakeArtifact{
		version: "0.2.0", reportsVer: "9.9.9",
	})

	_, err := Install(layout, artifactDir)

	if !errors.Is(err, ErrBrokenVersion) {
		t.Fatalf("err = %v, want ErrBrokenVersion", err)
	}
	if _, err := layout.CurrentResolution(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("a version that failed its handshake became current: %v", err)
	}
	requireNoDir(t, layout.VersionDir(manifest.ID()))
}

func TestInstallKeepsTheCurrentCoreWhenTheNewOneIsBroken(t *testing.T) {
	layout := newLayout(t)
	goodDir, good := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, goodDir)
	brokenDir, _ := buildArtifact(t, fakeArtifact{version: "0.2.0", reportsProto: 2})

	_, err := Install(layout, brokenDir)

	if !errors.Is(err, ErrBrokenVersion) {
		t.Fatalf("err = %v, want ErrBrokenVersion", err)
	}
	if got := mustCurrent(t, layout); got != good.ID() {
		t.Fatalf("current moved to %q after a failed install, want %q", got, good.ID())
	}
}

func TestInstallRefusesToReuseABrokenExistingVersion(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})

	// A directory with the right name but a launcher that lies.
	broken := layout.VersionDir(second.ID())
	if err := os.MkdirAll(filepath.Join(broken, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := "#!/bin/sh\nprintf 'muse-core 0.0.0 protocol 1\\n'\n"
	if err := os.WriteFile(filepath.Join(broken, "bin", "muse-core"), []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "manifest.json"), []byte(`{"name":"muse-core"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Install(layout, secondDir)

	if !errors.Is(err, ErrBrokenVersion) {
		t.Fatalf("err = %v, want ErrBrokenVersion", err)
	}
	if got := mustCurrent(t, layout); got != first.ID() {
		t.Fatalf("current %q, want %q", got, first.ID())
	}
}

func TestInterruptedBeforePublishLeavesCurrentWorking(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})

	_, err := install(layout, secondDir, hooks{
		beforePublish: func() error { return errInterrupted },
	})

	if !errors.Is(err, errInterrupted) {
		t.Fatalf("err = %v, want the injected interruption", err)
	}
	if got := mustCurrent(t, layout); got != first.ID() {
		t.Fatalf("current %q, want %q", got, first.ID())
	}
	requireNoDir(t, layout.VersionDir(second.ID()))
}

func TestInterruptedBeforeFlipLeavesBothLinksOnTheOldVersion(t *testing.T) {
	layout := newLayout(t)
	firstDir, first := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, firstDir)
	secondDir, second := buildArtifact(t, fakeArtifact{version: "0.2.0"})

	_, err := install(layout, secondDir, hooks{
		afterPrevious: func() error { return errInterrupted },
	})

	if !errors.Is(err, errInterrupted) {
		t.Fatalf("err = %v, want the injected interruption", err)
	}
	if got := mustCurrent(t, layout); got != first.ID() {
		t.Fatalf("current %q after an interruption, want %q", got, first.ID())
	}
	if got := mustPrevious(t, layout); got != first.ID() {
		t.Fatalf("previous %q after an interruption, want %q (both links on the old core)", got, first.ID())
	}
	// The new version was published before the flip; retrying must complete
	// without needing to be re-copied.
	if _, err := os.Stat(layout.VersionDir(second.ID())); err != nil {
		t.Fatalf("published version dir: %v", err)
	}
	mustInstall(t, layout, secondDir)
	if got := mustCurrent(t, layout); got != second.ID() {
		t.Fatalf("current %q after the retry, want %q", got, second.ID())
	}
}

func TestTheDirectoryNameCarriesTheCommitWhenTheManifestHasOne(t *testing.T) {
	layout := newLayout(t)
	artifactDir, manifest := buildArtifact(t, fakeArtifact{
		version: "0.1.0", commit: "abcdef1234567890",
	})

	result := mustInstall(t, layout, artifactDir)

	if want := "0.1.0-abcdef12"; result.ID != want || manifest.ID() != want {
		t.Fatalf("id = %q / %q, want %q", result.ID, manifest.ID(), want)
	}
}

func TestInstallRejectsAVersionThatWouldEscapeTheLayout(t *testing.T) {
	layout := newLayout(t)
	artifactDir, _ := buildArtifact(t, fakeArtifact{version: "../evil"})

	_, err := Install(layout, artifactDir)

	if !errors.Is(err, ErrUnsafeID) {
		t.Fatalf("err = %v, want ErrUnsafeID", err)
	}
}
