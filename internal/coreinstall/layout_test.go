package coreinstall

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestManifestIDUsesTheCommitWhenPresentAndTheHashOtherwise(t *testing.T) {
	hashOnly := Manifest{Version: "0.1.0", ArtifactSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	if got, want := hashOnly.ID(), "0.1.0-01234567"; got != want {
		t.Fatalf("ID() = %q, want %q", got, want)
	}
	withCommit := hashOnly
	withCommit.SourceCommit = "ABCDEF1234"
	if got, want := withCommit.ID(), "0.1.0-abcdef12"; got != want {
		t.Fatalf("ID() with commit = %q, want %q", got, want)
	}
	notACommit := hashOnly
	notACommit.SourceCommit = "not-a-commit"
	if got, want := notACommit.ID(), "0.1.0-01234567"; got != want {
		t.Fatalf("ID() with a non-commit = %q, want %q", got, want)
	}
}

func TestSafeIDRejectsAnythingThatCouldEscapeTheLayout(t *testing.T) {
	good := []string{"0.1.0-01234567", "1.2.3+build-abcdef12"}
	for _, id := range good {
		if !safeID(id) {
			t.Fatalf("%q should be a valid version id", id)
		}
	}
	bad := []string{"", ".", "..", "../escape-01234567", "a/b-01234567",
		".staging-0.1.0-01234567", "0.1.0", "0.1.0-xyz", "-01234567"}
	for _, id := range bad {
		if safeID(id) {
			t.Fatalf("%q should be rejected", id)
		}
	}
}

func TestCurrentResolutionStates(t *testing.T) {
	layout := newLayout(t)

	if _, err := layout.CurrentResolution(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("empty layout: %v, want ErrNotInstalled", err)
	}

	if err := os.MkdirAll(layout.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	// Dangling: the link names a version directory that is not there.
	if err := writeLink(layout.Current(), "0.1.0-01234567"); err != nil {
		t.Fatal(err)
	}
	if _, err := layout.CurrentResolution(); !errors.Is(err, ErrBrokenVersion) {
		t.Fatalf("dangling link: %v, want ErrBrokenVersion", err)
	}

	// Unsafe: a link pointing outside the layout is not followed.
	if err := os.Remove(layout.Current()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../etc", layout.Current()); err != nil {
		t.Fatal(err)
	}
	if _, err := layout.CurrentResolution(); !errors.Is(err, ErrUnsafeID) {
		t.Fatalf("escaping link: %v, want ErrUnsafeID", err)
	}
}

func TestPreviousResolutionSaysNoPreviousRatherThanNotInstalled(t *testing.T) {
	layout := newLayout(t)

	if _, err := layout.PreviousResolution(); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("err = %v, want ErrNoPrevious", err)
	}
}

func TestVersionsListsOnlyVersionDirectories(t *testing.T) {
	layout := newLayout(t)
	dir, manifest := buildArtifact(t, fakeArtifact{version: "0.1.0"})
	mustInstall(t, layout, dir)

	for _, name := range []string{stagingPrefix + "0.9.0-deadbeef", "notes.txt"} {
		path := filepath.Join(layout.Root, name)
		if name == "notes.txt" {
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	versions, err := layout.Versions()
	if err != nil {
		t.Fatalf("versions: %v", err)
	}
	if len(versions) != 1 || versions[0] != manifest.ID() {
		t.Fatalf("versions = %v, want [%s]", versions, manifest.ID())
	}
}

func TestLoadManifestRejectsWhatItCannotInstall(t *testing.T) {
	cases := map[string]string{
		"missing":     "",
		"not json":    "not json at all",
		"no name":     `{"version":"0.1.0","core_protocol":1,"artifact":"a.whl","artifact_sha256":"` + testHash + `"}`,
		"no version":  `{"name":"muse-core","core_protocol":1,"artifact":"a.whl","artifact_sha256":"` + testHash + `"}`,
		"no protocol": `{"name":"muse-core","version":"0.1.0","artifact":"a.whl","artifact_sha256":"` + testHash + `"}`,
		"no artifact": `{"name":"muse-core","version":"0.1.0","core_protocol":1,"artifact_sha256":"` + testHash + `"}`,
		"bad sha":     `{"name":"muse-core","version":"0.1.0","core_protocol":1,"artifact":"a.whl","artifact_sha256":"xyz"}`,
		"wrong name":  `{"name":"other","version":"0.1.0","core_protocol":1,"artifact":"a.whl","artifact_sha256":"` + testHash + `"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if body != "" {
				if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := LoadManifest(dir); !errors.Is(err, ErrBadManifest) {
				t.Fatalf("err = %v, want ErrBadManifest", err)
			}
		})
	}
}

const testHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestParseVersionOutput(t *testing.T) {
	info, err := parseVersionOutput("muse-core 0.1.0 protocol 1\n")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Name != "muse-core" || info.Version != "0.1.0" || info.Protocol != 1 {
		t.Fatalf("parsed %+v", info)
	}
	for _, bad := range []string{
		"", "muse-core 0.1.0", "other 0.1.0 protocol 1",
		"muse-core 0.1.0 protocol zero", "muse-core 0.1.0 protocol 0",
		"muse-core 0.1.0 version 1",
	} {
		if _, err := parseVersionOutput(bad); err == nil {
			t.Fatalf("%q should not parse", bad)
		}
	}
}

func TestVerifyDirReportsWhatItObserved(t *testing.T) {
	dir, _ := buildArtifact(t, fakeArtifact{version: "0.2.0", protocol: 3})

	info, err := VerifyDir(dir)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if info.Version != "0.2.0" || info.Protocol != 3 {
		t.Fatalf("verified %+v", info)
	}

	missing := t.TempDir()
	if _, err := VerifyDir(missing); err == nil {
		t.Fatal("a directory with no launcher must not verify")
	}
}
