package coreinstall

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Result describes a completed install.
type Result struct {
	// ID is the installed version directory name, <version>-<sha8>.
	ID string
	// Dir is the installed version directory.
	Dir string
	// Replaced is the id that was current before the flip ("" if there was none).
	Replaced string
	// HashVerified is true when the artifact file named by the manifest was
	// present and matched artifact_sha256. False means the directory did not
	// carry that file, so only the launcher check applied - it never means a
	// mismatch was ignored (a mismatch is an error).
	HashVerified bool
	// Info is what the installed launcher reported about itself.
	Info VersionInfo
}

// Install installs the artifact directory and makes it current.
//
// The sequence is deliberate and is what makes an interrupted install safe:
//
//  1. read and validate manifest.json;
//  2. verify the artifact file's sha256 when the directory carries it;
//  3. copy the tree to a staging directory inside the layout;
//  4. run <staging>/bin/muse-core --version and require it to match the
//     manifest;
//  5. publish the staging directory under its version id (an atomic rename);
//  6. point `previous` at what `current` was, then flip `current`.
//
// Steps 1-4 happen before anything visible changes. A failure there leaves the
// layout exactly as it was. A failure at step 6 leaves `current` on the core
// that was already working, because `previous` is written first: an
// interruption between the two leaves both links on the old version, which is
// consistent rather than half-old and half-new.
//
// An artifact directory that is already installed is verified and reused, never
// rewritten: nothing inside a version directory is modified after install.
func Install(l Layout, artifactDir string) (Result, error) {
	return install(l, artifactDir, hooks{})
}

// hooks are test seams. Production installs pass the zero value.
type hooks struct {
	beforePublish func() error // after staging verifies, before it is published
	beforeFlip    func() error // after publish, before either link moves
	afterPrevious func() error // between writing `previous` and flipping `current`
}

func install(l Layout, artifactDir string, h hooks) (Result, error) {
	manifest, err := LoadManifest(artifactDir)
	if err != nil {
		return Result{}, err
	}
	id := manifest.ID()
	if !safeID(id) {
		return Result{}, fmt.Errorf("%w: %q", ErrUnsafeID, id)
	}

	hashVerified := false
	artifactPath := filepath.Join(artifactDir, manifest.Artifact)
	if info, statErr := os.Stat(artifactPath); statErr == nil && info.Mode().IsRegular() {
		got, err := hashFile(artifactPath)
		if err != nil {
			return Result{}, fmt.Errorf("cannot hash %s: %w", artifactPath, err)
		}
		if !strings.EqualFold(got, manifest.ArtifactSHA256) {
			return Result{}, fmt.Errorf("%w: %s has sha256 %s…, the manifest says %s…",
				ErrHashMismatch, manifest.Artifact, got[:12], manifest.ArtifactSHA256[:12])
		}
		hashVerified = true
	}

	final := l.VersionDir(id)
	if info, statErr := os.Stat(final); statErr == nil && info.IsDir() {
		// Already installed. Reuse only what still passes its own check: a
		// directory that fails it must not become current, and must not be
		// silently replaced either.
		if err := verifyAgainst(final, manifest); err != nil {
			return Result{}, err
		}
		return flip(l, id, manifest, Result{
			ID: id, Dir: final, HashVerified: hashVerified,
		}, h)
	}

	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		return Result{}, fmt.Errorf("cannot create %s: %w", l.Root, err)
	}
	staging := filepath.Join(l.Root, fmt.Sprintf("%s%s-%d", stagingPrefix, id, os.Getpid()))
	// A staging directory with this pid can only be a leftover from this
	// process; anything else is left to Collect.
	if err := os.RemoveAll(staging); err != nil {
		return Result{}, fmt.Errorf("cannot clear %s: %w", staging, err)
	}
	if err := copyTree(artifactDir, staging); err != nil {
		os.RemoveAll(staging)
		return Result{}, err
	}
	if err := verifyAgainst(staging, manifest); err != nil {
		os.RemoveAll(staging)
		return Result{}, err
	}
	if h.beforePublish != nil {
		if err := h.beforePublish(); err != nil {
			os.RemoveAll(staging)
			return Result{}, err
		}
	}
	if err := os.Rename(staging, final); err != nil {
		os.RemoveAll(staging)
		// A concurrent install may have published the same id first; that is
		// fine as long as what landed verifies.
		if info, statErr := os.Stat(final); statErr != nil || !info.IsDir() {
			return Result{}, fmt.Errorf("cannot publish %s: %w", final, err)
		}
		if err := verifyAgainst(final, manifest); err != nil {
			return Result{}, err
		}
	}
	return flip(l, id, manifest, Result{
		ID: id, Dir: final, HashVerified: hashVerified,
	}, h)
}

// flip makes id current, recording the displaced version as previous first.
func flip(l Layout, id string, manifest Manifest, result Result, h hooks) (Result, error) {
	info, err := VerifyDir(result.Dir)
	if err != nil {
		// Both facts wrapped, so a caller can branch on either: the artifact is
		// broken (ErrBrokenVersion) AND, when the launcher refused and said why,
		// the *lifecycle.Refusal is still reachable with errors.As. Flattening the
		// second with %v loses the sentence's type at the one place a caller is
		// most likely to be (swarm-ozw7).
		return Result{}, fmt.Errorf("%w: %w", ErrBrokenVersion, err)
	}
	result.Info = info

	old, oldErr := l.CurrentResolution()
	switch {
	case oldErr == nil && old.ID == id:
		return result, nil // reinstalling the current version changes nothing
	case oldErr != nil && !errors.Is(oldErr, ErrNotInstalled) && !errors.Is(oldErr, ErrBrokenVersion):
		// An unreadable or unsafe link is not something to guess around.
		return Result{}, oldErr
	}

	if h.beforeFlip != nil {
		if err := h.beforeFlip(); err != nil {
			return Result{}, err
		}
	}
	if oldErr == nil {
		// Previous first: if this succeeds and the process dies here, both
		// links point at the old version and the app still starts.
		if err := writeLink(l.Previous(), old.ID); err != nil {
			return Result{}, err
		}
		result.Replaced = old.ID
	}
	if h.afterPrevious != nil {
		if err := h.afterPrevious(); err != nil {
			return Result{}, err
		}
	}
	if err := writeLink(l.Current(), id); err != nil {
		return Result{}, err
	}
	return result, nil
}

// copyTree copies an artifact directory, preserving modes and symlinks.
//
// The artifact must be relocatable: its launcher is run from the install path,
// so a launcher that hardcodes the path it was built at would break here. That
// is a property of the packaging step (muse-core/scripts/build_artifact.py and
// the wheel it produces), not something this copy can repair.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, relative)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			// Owner-writable even when the artifact was read-only: publishing
			// renames this tree, and a later Collect must be able to remove it.
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(path, target, info.Mode().Perm())
		default:
			return fmt.Errorf("cannot install %s: unsupported file type %s",
				path, info.Mode().Type())
		}
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, mode)
}
