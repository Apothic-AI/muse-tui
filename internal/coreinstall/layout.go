// Package coreinstall installs, rolls back and collects versioned muse-core
// artifacts under the app's data root.
//
// The layout this package owns is:
//
//	<data root>/core/
//	    <version>-<sha8>/      one installed version: bin/muse-core, manifest.json, …
//	    current  -> <version>-<sha8>
//	    previous -> <version>-<sha8>
//
// Contract with resolution (swarm-erj.35): `core/current` *is* the managed
// install in the resolution order (bundled, then managed, then an explicit
// override). Resolution only reads that symlink; this package is its only
// writer. So "managed" and "current" are the same thing, and there is exactly
// one owner of the flip.
//
// Three invariants hold by construction, and each has a test:
//
//   - A new version is written in full, verified, and only then published and
//     flipped. Nothing is installed in place, so an interrupted install leaves
//     `current` pointing at a core that was already working.
//   - A version directory whose own `--version` disagrees with its manifest
//     never becomes `current`.
//   - Collection never removes what `current` or `previous` resolves to.
package coreinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Sentinel errors the caller turns into sentences.
var (
	// ErrNotInstalled means nothing is installed in this layout yet.
	ErrNotInstalled = errors.New("no core is installed")
	// ErrNoPrevious means there is nothing to roll back to.
	ErrNoPrevious = errors.New("no previous core to roll back to")
	// ErrBrokenVersion means a version directory failed its own --version check.
	ErrBrokenVersion = errors.New("the core artifact fails its own --version check")
	// ErrHashMismatch means the artifact beside the manifest is not the one the
	// manifest describes.
	ErrHashMismatch = errors.New("the artifact does not match its manifest hash")
	// ErrBadManifest means manifest.json is missing or unusable.
	ErrBadManifest = errors.New("manifest.json is missing or invalid")
	// ErrUnsafeID means a version id would not stay inside the layout.
	ErrUnsafeID = errors.New("unsafe version id")
)

// CurrentName and PreviousName are the two symlinks in the layout.
const (
	CurrentName  = "current"
	PreviousName = "previous"
	// stagingPrefix marks a version directory being built. It never resolves
	// through either symlink and is removed by Collect once it is abandoned.
	stagingPrefix = ".staging-"
)

// Manifest is the metadata written beside the wheel by
// muse-core/scripts/build_artifact.py, whose keys docs/design/managed-core-seam.md
// lists as the only metadata either side trusts.
//
// The seam names the version directory <version>-<sha8> where sha8 is the first
// eight hex characters of the commit the artifact was built from. The landed
// builder does not emit a commit, so this struct reads one when a build adds it
// (`source_commit`) and otherwise identifies the build by the first eight hex of
// artifact_sha256 - the only build identity .42's manifest carries. That
// deviation is reported to the seam's owner rather than hidden: see the bead
// note and the DM. No other part of the layout depends on which was used.
type Manifest struct {
	Name           string `json:"name"`
	Version        string `json:"version"`
	CoreProtocol   int    `json:"core_protocol"`
	Artifact       string `json:"artifact"`
	ArtifactSHA256 string `json:"artifact_sha256"`
	// SourceCommit is optional today: the commit the artifact was built from.
	SourceCommit string `json:"source_commit,omitempty"`
}

// ID is this artifact's version directory name: <version>-<sha8>.
func (m Manifest) ID() string {
	return m.Version + "-" + m.sha8()
}

// sha8 is the eight-hex build identity the directory name carries.
func (m Manifest) sha8() string {
	if commit := strings.TrimSpace(m.SourceCommit); commitHex.MatchString(commit) {
		return strings.ToLower(commit)[:8]
	}
	return m.ArtifactSHA256[:8]
}

var commitHex = regexp.MustCompile(`^[0-9a-fA-F]{8,40}$`)

// validate rejects a manifest this package cannot install from, naming the
// field rather than the JSON.
func (m Manifest) validate() error {
	switch {
	case m.Name != "muse-core":
		return fmt.Errorf("%w: name is %q, want \"muse-core\"", ErrBadManifest, m.Name)
	case m.Version == "":
		return fmt.Errorf("%w: no version", ErrBadManifest)
	case m.CoreProtocol <= 0:
		return fmt.Errorf("%w: no core_protocol", ErrBadManifest)
	case m.Artifact == "":
		return fmt.Errorf("%w: no artifact file name", ErrBadManifest)
	case !sha256Hex.MatchString(m.ArtifactSHA256):
		return fmt.Errorf("%w: artifact_sha256 is not a sha256", ErrBadManifest)
	}
	return nil
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// safeID reports whether id can be used as a single path element inside the
// versions directory. A version can carry dots, dashes and plus signs; it must
// end in -<8 hex> and must not be able to escape the directory.
func safeID(id string) bool {
	if id == "" || strings.HasPrefix(id, ".") || strings.ContainsAny(id, `/\`) {
		return false
	}
	return versionedID.MatchString(id)
}

var versionedID = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*-[0-9a-f]{8}$`)

// Layout is the core directory inside the app's data root.
type Layout struct {
	// Root is the directory holding the versions and the two symlinks.
	Root string
}

// NewLayout returns the layout under an app data root (session.Roots.Data).
func NewLayout(dataRoot string) Layout {
	return Layout{Root: filepath.Join(dataRoot, "core")}
}

// VersionsDir is where version directories live.
func (l Layout) VersionsDir() string { return l.Root }

// Current is the path of the current symlink.
func (l Layout) Current() string { return filepath.Join(l.Root, CurrentName) }

// Previous is the path of the previous symlink.
func (l Layout) Previous() string { return filepath.Join(l.Root, PreviousName) }

// VersionDir is the install path for one version id.
func (l Layout) VersionDir(id string) string { return filepath.Join(l.Root, id) }

// Resolution is what a symlink points at, checked.
type Resolution struct {
	ID  string
	Dir string
}

// IsZero reports whether nothing is installed.
func (r Resolution) IsZero() bool { return r.ID == "" }

// Current resolves `current`. Nothing installed is ErrNotInstalled; a symlink
// whose version directory is gone is reported as broken rather than silently
// treated as empty, because the difference matters to the person seeing it.
func (l Layout) CurrentResolution() (Resolution, error) {
	return l.resolve(l.Current())
}

// PreviousResolution resolves `previous`. A missing symlink is ErrNoPrevious.
func (l Layout) PreviousResolution() (Resolution, error) {
	res, err := l.resolve(l.Previous())
	if errors.Is(err, ErrNotInstalled) {
		return Resolution{}, ErrNoPrevious
	}
	return res, err
}

func (l Layout) resolve(link string) (Resolution, error) {
	target, err := os.Readlink(link)
	if os.IsNotExist(err) {
		return Resolution{}, ErrNotInstalled
	}
	if err != nil {
		return Resolution{}, fmt.Errorf("cannot read %s: %w", link, err)
	}
	id := filepath.Base(target)
	if !safeID(id) {
		return Resolution{}, fmt.Errorf("%w: %s points at %q", ErrUnsafeID, link, target)
	}
	dir := l.VersionDir(id)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return Resolution{}, fmt.Errorf(
			"%w: %s points at %s, which is gone", ErrBrokenVersion, link, id)
	}
	return Resolution{ID: id, Dir: dir}, nil
}

// Versions lists installed version ids, sorted. Staging directories and files
// are not versions.
func (l Layout) Versions() ([]string, error) {
	entries, err := os.ReadDir(l.Root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", l.Root, err)
	}
	var ids []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, stagingPrefix) {
			continue
		}
		if safeID(name) {
			ids = append(ids, name)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// LoadManifest reads and validates <dir>/manifest.json.
func LoadManifest(dir string) (Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrBadManifest, err)
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrBadManifest, err)
	}
	if err := manifest.validate(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// hashFile is the sha256 of a file, in the spelling manifest.json uses.
func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// writeLink points link at id atomically: a fresh symlink is made beside it and
// renamed over it, so a reader never sees a half-written link and a crash
// leaves either the old target or the new one.
func writeLink(link, id string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return fmt.Errorf("cannot create %s: %w", filepath.Dir(link), err)
	}
	tmp := fmt.Sprintf("%s.tmp-%d", link, os.Getpid())
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("cannot clear %s: %w", tmp, err)
	}
	if err := os.Symlink(id, tmp); err != nil {
		return fmt.Errorf("cannot link %s -> %s: %w", tmp, id, err)
	}
	if err := os.Rename(tmp, link); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("cannot publish %s: %w", link, err)
	}
	return nil
}

// newestUnreferenced returns the highest installed version id that is not in
// kept, or "" when every installed version is kept. It is the third version the
// seam's retention rule names: after a rollback the replaced version is
// unreferenced, and it is the one an operator compares with or returns to.
func newestUnreferenced(versions []string, kept map[string]bool) string {
	newest := ""
	for _, id := range versions {
		if kept[id] {
			continue
		}
		if newest == "" || newerVersion(id, newest) {
			newest = id
		}
	}
	return newest
}

// newerVersion reports whether a names a newer version than b.
func newerVersion(a, b string) bool {
	cmp, ok := compareVersions(versionPart(a), versionPart(b))
	if !ok {
		return versionPart(a) > versionPart(b)
	}
	return cmp > 0
}

// versionPart strips the -<sha8> suffix the layout appends.
func versionPart(id string) string {
	if strings.HasSuffix(id, "-") || len(id) < 9 {
		return id
	}
	tail := id[len(id)-8:]
	if !isHex8(tail) || id[len(id)-9] != '-' {
		return id
	}
	return id[:len(id)-9]
}

func isHex8(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return len(s) == 8
}

// compareVersions compares dotted numeric versions (0.9.0 < 0.10.0). ok is
// false when either side is not numeric-dotted, and the caller falls back to
// text order.
func compareVersions(a, b string) (int, bool) {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		an, bn := 0, 0
		var err error
		if i < len(as) {
			an, err = strconv.Atoi(as[i])
			if err != nil {
				return 0, false
			}
		}
		if i < len(bs) {
			bn, err = strconv.Atoi(bs[i])
			if err != nil {
				return 0, false
			}
		}
		if an != bn {
			if an < bn {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}
