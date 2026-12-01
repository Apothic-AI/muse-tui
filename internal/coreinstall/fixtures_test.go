package coreinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fakeArtifact describes the artifact directories the tests install. They are
// not wheels: they are the extracted shape the seam cares about - a launcher at
// bin/muse-core that answers the handshake, and the manifest beside it.
type fakeArtifact struct {
	version      string // manifest version
	protocol     int    // manifest protocol
	reportsVer   string // what --version prints; defaults to version
	reportsProto int    // what --version prints; defaults to protocol
	withFile     bool   // ship the artifact file the manifest names
	badHash      bool   // ship a file whose bytes do not match the recorded hash
	commit       string // optional source_commit for the directory name
}

func (spec fakeArtifact) describe(t *testing.T) string {
	t.Helper()
	if spec.version == "" {
		return "artifact"
	}
	return "artifact-" + spec.version
}

func writeArtifact(t *testing.T, dir string, spec fakeArtifact) Manifest {
	t.Helper()
	if spec.version == "" {
		spec.version = "0.1.0"
	}
	if spec.protocol == 0 {
		spec.protocol = 1
	}
	if spec.reportsVer == "" {
		spec.reportsVer = spec.version
	}
	if spec.reportsProto == 0 {
		spec.reportsProto = spec.protocol
	}

	artifactName := fmt.Sprintf("muse_core-%s-py3-none-any.whl", spec.version)
	content := []byte("wheel bytes for " + spec.version)
	digest := sha256.Sum256(content)
	sha := hex.EncodeToString(digest[:])

	manifest := Manifest{
		Name:           "muse-core",
		Version:        spec.version,
		CoreProtocol:   spec.protocol,
		Artifact:       artifactName,
		ArtifactSHA256: sha,
		SourceCommit:   spec.commit,
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	launcher := fmt.Sprintf("#!/bin/sh\n"+
		"if [ \"$1\" = \"--version\" ]; then\n"+
		"  printf 'muse-core %%s protocol %%d\\n' %q %d\n"+
		"  exit 0\n"+
		"fi\n"+
		"echo 'unexpected arguments' >&2\n"+
		"exit 2\n", spec.reportsVer, spec.reportsProto)
	exe := filepath.Join(dir, "bin", "muse-core")
	if err := os.WriteFile(exe, []byte(launcher), 0o755); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	if spec.withFile || spec.badHash {
		bytes := content
		if spec.badHash {
			bytes = []byte("not the artifact the manifest describes")
		}
		if err := os.WriteFile(filepath.Join(dir, artifactName), bytes, 0o644); err != nil {
			t.Fatalf("write artifact file: %v", err)
		}
	}
	return manifest
}

func newLayout(t *testing.T) Layout {
	t.Helper()
	return NewLayout(t.TempDir())
}

func buildArtifact(t *testing.T, spec fakeArtifact) (string, Manifest) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "artifact")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir artifact: %v", err)
	}
	return dir, writeArtifact(t, dir, spec)
}

func mustInstall(t *testing.T, layout Layout, artifactDir string) Result {
	t.Helper()
	result, err := Install(layout, artifactDir)
	if err != nil {
		t.Fatalf("install %s: %v", artifactDir, err)
	}
	return result
}

func mustCurrent(t *testing.T, layout Layout) string {
	t.Helper()
	current, err := layout.CurrentResolution()
	if err != nil {
		t.Fatalf("current: %v", err)
	}
	return current.ID
}

func mustPrevious(t *testing.T, layout Layout) string {
	t.Helper()
	previous, err := layout.PreviousResolution()
	if err != nil {
		t.Fatalf("previous: %v", err)
	}
	return previous.ID
}

// requireNoDir fails when path exists.
func requireNoDir(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist (stat err: %v)", path, err)
	}
}
