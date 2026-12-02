package release_test

// swarm-gy5x. The release tree used to write a manifest of its own six fields, so
// adoption refused the tree this build had just made. The clauses here are written
// from the two READERS, not from the writer's struct: the seam document names the
// keys either side may use, and coreinstall is invoked for real instead of being
// described.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
	"github.com/Apothic-AI/muse-tui/internal/release"
)

// readerKeys is what docs/design/managed-core-seam.md lists under "The manifest"
// (version, artifact, artifact_sha256, source_commit, core_protocol, requires_python,
// dependencies, builder) plus name, which coreinstall.Manifest.validate requires
// before it will adopt anything. A list taken from a struct is what produced the
// defect: it was complete as far as the writer knew.
var readerKeys = []string{
	"name", "version", "artifact", "artifact_sha256", "source_commit",
	"core_protocol", "requires_python", "dependencies", "builder",
}

func manifestOf(t *testing.T, dir string) (map[string]json.RawMessage, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, release.ManifestName))
	if err != nil {
		t.Fatalf("reading the tree's manifest: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("the tree's manifest is not a JSON object: %v", err)
	}
	return obj, raw
}

// The guard: every key either reader uses is present, the bytes are the ones the
// build recorded copying, and coreinstall - the reader that refused the old shape -
// loads it without complaint.
func TestTheCopiedManifestCarriesEveryKeyTheReadersUse(t *testing.T) {
	tr := tree(t)
	obj, raw := manifestOf(t, tr.VersionDir)
	for _, key := range readerKeys {
		if _, ok := obj[key]; !ok {
			t.Errorf("the tree's manifest is missing %q, which a reader requires: %s", key, raw)
		}
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != tr.ManifestSHA256 {
		t.Errorf("the manifest on disk is not the one the build copied (%s vs %s): it was composed again", got, tr.ManifestSHA256)
	}
	if _, err := coreinstall.LoadManifest(tr.VersionDir); err != nil {
		t.Fatalf("coreinstall refused the manifest its own builder wrote: %v", err)
	}
}

// The clause the bead exists for: a tree this build made must ADOPT, through the
// real installer, into a managed tier that reports the same version. A fixture has
// never exercised this path against a real release tree, which is why the defect
// reached main.
func TestTheBuiltTreeAdoptsThroughCoreinstall(t *testing.T) {
	tr := tree(t)
	// Adoption verifies the staged copy by running its --version, and it inherits this
	// process's PATH rather than lifecycle.ChildEnv's fixed one. The tree was built for
	// the interpreter the CHILD will run (3.13 here), so the verification has to see the
	// same PATH or it reports a real mismatch that production would not have. This also
	// records a product inconsistency worth its own look: coreinstall's verify and the
	// runtime disagree about PATH (flagged in the bead note, not fixed here).
	t.Setenv("PATH", lifecycle.FixedPATH)
	dataRoot := filepath.Join(t.TempDir(), "data")
	if _, err := coreinstall.Install(coreinstall.NewLayout(dataRoot), tr.VersionDir); err != nil {
		t.Fatalf("adopting the tree this build made failed: %v", err)
	}
	current := filepath.Join(dataRoot, "core", "current")
	adopted, err := coreinstall.LoadManifest(current)
	if err != nil {
		t.Fatalf("the adopted manifest is not usable: %v", err)
	}
	if adopted.Version != tr.Version {
		t.Fatalf("the managed copy reports version %q, want %q", adopted.Version, tr.Version)
	}
	if adopted.SourceCommit != tr.SourceCommit {
		t.Fatalf("the managed copy reports commit %q, want %q: the manifest was not carried whole",
			adopted.SourceCommit, tr.SourceCommit)
	}
	entry := filepath.Join(dataRoot, "core", "current", release.EntryPoint)
	info, err := os.Lstat(entry)
	if err != nil {
		t.Fatalf("the adopted core has no entry point: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatal("the adopted entry point is a symlink: adoption must copy, not link into the bundled tree")
	}
}

// The red proof: the same tree with name removed from its manifest is refused, and
// refused by name, so the clause above cannot pass on a manifest that only looks
// right.
func TestAdoptionRefusesAManifestMissingName(t *testing.T) {
	tr := tree(t)
	broken := filepath.Join(t.TempDir(), "broken")
	if err := copyTree(tr.VersionDir, broken); err != nil {
		t.Fatalf("copying the version directory: %v", err)
	}
	obj, _ := manifestOf(t, broken)
	delete(obj, "name")
	encoded, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("encoding the broken manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(broken, release.ManifestName), encoded, 0o644); err != nil {
		t.Fatalf("writing the broken manifest: %v", err)
	}
	_, err = coreinstall.Install(coreinstall.NewLayout(filepath.Join(t.TempDir(), "d")), broken)
	if !errors.Is(err, coreinstall.ErrBadManifest) {
		t.Fatalf("a manifest with no name was accepted, err = %v", err)
	}
	if !strings.Contains(err.Error(), "name is") {
		t.Errorf("the refusal does not name the missing key: %v", err)
	}
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(from, path)
		if rerr != nil {
			return rerr
		}
		dest := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, lerr := os.Readlink(path)
			if lerr != nil {
				return lerr
			}
			return os.Symlink(target, dest)
		}
		src, oerr := os.Open(path)
		if oerr != nil {
			return oerr
		}
		defer src.Close()
		out, cerr := os.Create(dest)
		if cerr != nil {
			return cerr
		}
		defer out.Close()
		_, cerr = io.Copy(out, src)
		return cerr
	})
}
