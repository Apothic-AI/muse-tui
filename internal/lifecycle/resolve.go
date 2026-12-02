// Package lifecycle resolves and validates the muse-core process this app
// spawns, and describes the environment it is spawned in.
//
// It implements the reader half of docs/design/managed-core-seam.md, in full:
//
//   - the layout is <app root>/core/<version>-<sha8> with current -> that
//     directory; the reader reads current/manifest.json and never enumerates
//     version directories to guess which one is current;
//   - a candidate is a working core if and only if its own entry point prints
//     "muse-core <version> protocol <int>" for --version and exits 0;
//   - the reader never creates, flips, repairs or deletes anything under core/;
//   - every cause is one sentence naming the path tried, and the next tier is
//     then considered — except an explicit override, which fails loudly;
//   - a missing core directory is not an error by itself: a developer checkout
//     is a legitimate state.
//
// It also builds the child's environment from an allowlist (never os.Environ)
// and the spawn argv from flags (never an inherited variable).
package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Source is the tier that produced a resolved core.
type Source string

const (
	// SourceBundled is a core that ships beside the app's own binary.
	SourceBundled Source = "bundled"
	// SourceManaged is the app-managed install under the app data root, written
	// by the provisioning half (swarm-erj.73).
	SourceManaged Source = "managed"
	// SourceOverride is an explicit --core or [core] path in config.toml.
	SourceOverride Source = "override"
)

// Manifest is the part of <current>/manifest.json the reader trusts. The writer
// may add keys; the reader ignores what it does not name here.
type Manifest struct {
	Version        string `json:"version"`
	ArtifactSHA256 string `json:"artifact_sha256"`
	CoreProtocol   int    `json:"core_protocol"`
}

// Core is one validated core: the entry point to spawn, where it came from, and
// the version line this app actually observed.
type Core struct {
	// Path is the absolute entry point.
	Path string
	// Args are extra argv words before the spawn flags. They are non-empty only
	// for an override, which may be a command with arguments.
	Args []string
	// Dir is the versioned directory a tier resolved to, or the override's own
	// directory.
	Dir string
	// Source is the tier that produced this core.
	Source Source
	// Manifest is what current/manifest.json said (zero for an override that
	// has no manifest beside it).
	Manifest Manifest
	// VersionLine is the --version output observed, exactly as printed.
	VersionLine string
}

// Options is one launch's resolution input.
type Options struct {
	// Override is --core or [core] path in config.toml. It may name a command
	// with arguments ("python3 fake_agent.py").
	Override string
	// ExeDir is the directory the app's own binary lives in; a packaged app may
	// ship a core beside it (the bundled tier).
	ExeDir string
	// DataRoot is the app data root; the managed install is DataRoot/core.
	DataRoot string
	// Home is the home directory the handshake and the child are given.
	Home string
	// RequiredProtocol is the protocol integer this app speaks.
	RequiredProtocol int
}

// handshakeTimeout bounds one --version probe. A core that cannot answer in
// five seconds is not a candidate.
const handshakeTimeout = 5 * time.Second

// versionLine is the handshake's only accepted shape (swarm-erj.37).
var versionLine = regexp.MustCompile(`^muse-core (\S+) protocol ([0-9]+)$`)

// EntryPoint names the artifact's own entry point inside a versioned directory.
const EntryPoint = "bin/muse-core"

// Resolve returns the core to spawn.
//
// An explicit override is tried first and never falls through: a user who asked
// for a path is told what is wrong with that path. Otherwise the bundled tier is
// tried, then the managed one; each failure contributes one sentence naming the
// path, and a launch with no core at all says so with the paths it tried.
func Resolve(o Options) (Core, error) {
	if strings.TrimSpace(o.Override) != "" {
		core, err := validateOverride(o)
		if err != nil {
			return Core{}, err
		}
		return core, nil
	}

	var causes []string
	for _, tier := range []struct {
		source Source
		root   string
	}{
		{SourceBundled, filepath.Join(o.ExeDir, "core")},
		{SourceManaged, filepath.Join(o.DataRoot, "core")},
	} {
		core, fault, err := validateArtifact(tier.source, tier.root, o)
		if err != nil {
			return Core{}, err
		}
		if fault == "" {
			return core, nil
		}
		causes = append(causes, fault)
	}
	return Core{}, fmt.Errorf(
		"muse-core isn't installed yet: %s. Pass --core <path> to use a checkout.",
		strings.Join(causes, "; "))
}

// validateOverride checks the explicit tier. Its failures are final.
func validateOverride(o Options) (Core, error) {
	fields := strings.Fields(o.Override)
	if len(fields) == 0 {
		return Core{}, errors.New("--core was given with no path")
	}
	path := fields[0]
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return Core{}, fmt.Errorf(
			"No muse-core at %s (from --core). Remove the flag to use the app's own copy.", path)
	}
	if info.IsDir() {
		return Core{}, fmt.Errorf(
			"%s is a directory (from --core). Point --core at an executable, or drop the flag.", path)
	}
	if err := runnable(path); err != nil {
		return Core{}, fmt.Errorf(
			"%s is not executable (from --core). chmod +x it, or drop --core.", path)
	}
	// The override gets the same handshake as any other candidate: a path that
	// cannot say what it is is not a core, however explicitly it was named.
	line, err := probe(path, fields[1:], o.Home)
	if err != nil {
		var refusal *Refusal
		if errors.As(err, &refusal) {
			return Core{}, fmt.Errorf("%s could not start (from --core): %s", path, refusal.Sentence)
		}
		return Core{}, fmt.Errorf("%s did not answer --version (from --core): %v", path, err)
	}
	if _, proto, ok := parseVersionLine(line); !ok {
		return Core{}, fmt.Errorf(
			"%s printed %q (from --core), not %q. Drop the flag to use the app's own copy.",
			path, line, "muse-core <version> protocol <int>")
	} else if o.RequiredProtocol > 0 && proto != o.RequiredProtocol {
		return Core{}, fmt.Errorf(
			"%s speaks protocol %d (from --core) but this app speaks %d. Update one of them.",
			path, proto, o.RequiredProtocol)
	}
	return Core{
		Path:        path,
		Args:        fields[1:],
		Dir:         filepath.Dir(path),
		Source:      SourceOverride,
		VersionLine: line,
	}, nil
}

// validateArtifact checks one automatic tier. It returns (core, "", nil) on
// success, (zero, sentence, nil) when the tier has no usable core, and an error
// only for something the caller cannot continue past (nothing today).
func validateArtifact(source Source, root string, o Options) (Core, string, error) {
	current := filepath.Join(root, "current")
	info, err := os.Stat(current)
	if errors.Is(err, os.ErrNotExist) {
		if dangling(current) {
			return Core{}, fmt.Sprintf("%s is a dangling link", current), nil
		}
		return Core{}, fmt.Sprintf("no core at %s", current), nil
	}
	if err != nil {
		return Core{}, fmt.Sprintf("%s cannot be read (%v)", current, err), nil
	}
	if !info.IsDir() {
		return Core{}, fmt.Sprintf("%s is not a directory", current), nil
	}

	manifest, fault := readManifest(current)
	if fault != "" {
		return Core{}, fmt.Sprintf("%s: %s", current, fault), nil
	}

	entry := filepath.Join(current, EntryPoint)
	if err := runnable(entry); err != nil {
		return Core{}, fmt.Sprintf("%s is missing or not executable", entry), nil
	}
	line, err := probe(entry, nil, o.Home)
	if err != nil {
		// A launcher that refuses and says why is not "did not answer": it
		// answered with the reason, and that reason is the only part a person can
		// act on. An exit code is not a sentence anybody can use (swarm-7jr2).
		var refusal *Refusal
		if errors.As(err, &refusal) {
			return Core{}, fmt.Sprintf("%s could not start: %s", entry, refusal.Sentence), nil
		}
		return Core{}, fmt.Sprintf("%s did not answer --version (%v)", entry, err), nil
	}
	version, proto, ok := parseVersionLine(line)
	if !ok {
		return Core{}, fmt.Sprintf("%s printed %q, not %q", entry, line, "muse-core <version> protocol <int>"), nil
	}
	if manifest.Version != "" && manifest.Version != version {
		return Core{}, fmt.Sprintf(
			"%s says version %s but its manifest says %s", entry, version, manifest.Version), nil
	}
	if manifest.CoreProtocol != 0 && manifest.CoreProtocol != proto {
		return Core{}, fmt.Sprintf(
			"%s says protocol %d but its manifest says %d", entry, proto, manifest.CoreProtocol), nil
	}
	if o.RequiredProtocol > 0 && proto != o.RequiredProtocol {
		return Core{}, fmt.Sprintf(
			"%s speaks protocol %d, this app needs %d", entry, proto, o.RequiredProtocol), nil
	}
	dir, _ := filepath.EvalSymlinks(current)
	return Core{
		Path:        entry,
		Dir:         dir,
		Source:      source,
		Manifest:    manifest,
		VersionLine: line,
	}, "", nil
}

// readManifest reads current/manifest.json. Its failure is one sentence.
func readManifest(current string) (Manifest, string) {
	path := filepath.Join(current, "manifest.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, "manifest.json cannot be read (" + err.Error() + ")"
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, "manifest.json does not parse (" + err.Error() + ")"
	}
	if m.Version == "" {
		return Manifest{}, "manifest.json has no version"
	}
	if m.CoreProtocol == 0 {
		return Manifest{}, "manifest.json has no core_protocol"
	}
	return m, ""
}

// dangling reports whether path is a symlink whose target does not exist.
func dangling(path string) bool {
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	_, err = os.Stat(target)
	return errors.Is(err, os.ErrNotExist)
}

// runnable reports whether path is a regular file this process may execute.
func runnable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory", path)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("%s has no execute bit", path)
	}
	return nil
}

// Refusal is a launcher that would not start and said why. Sentence is the
// launcher's own words - "this core was built for python 3.14 and this machine
// has python 3.13. [reinstall]: ..." - and it is what a person is shown, because
// an exit code names nothing they can act on.
type Refusal struct {
	Sentence string
	Err      error
}

func (r *Refusal) Error() string { return r.Sentence }
func (r *Refusal) Unwrap() error { return r.Err }

// RefusalFromOutput is the launcher's refusal as an error, for any caller that
// runs a core and reads what it said. It is exported because there are two such
// callers - resolution and installation - and one of them reporting an exit code
// where the other reports the sentence is the same seam bug this rule exists for
// (swarm-9q32).
//
// It returns nil when the output holds no sentence, so a caller can fall back to
// its own description of the failed check rather than inventing words.
func RefusalFromOutput(out []byte, err error) error {
	sentence := lastSentence(out)
	if sentence == "" {
		return nil
	}
	return &Refusal{Sentence: sentence, Err: err}
}

// lastSentence is the launcher's own account of a refusal: the last non-empty
// line it printed. The launcher writes its sentence to stderr after any earlier
// noise, so the last line is the one that states the reason.
func lastSentence(out []byte) string {
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// probe runs entry --version with the child's own environment and returns the
// first non-empty line of what it printed.
func probe(path string, extra []string, home string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), handshakeTimeout)
	defer cancel()
	argv := append([]string{path}, extra...)
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:], "--version")...)
	cmd.Env = ChildEnv(home, os.Environ())
	// CombinedOutput, not Output: a launcher that refuses says WHY on stderr and
	// exits 78, and stderr is the half a person can act on. Discarding it left
	// "exit status 78" as the whole report of a tree that could not start
	// (swarm-7jr2).
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("no answer in %s", handshakeTimeout)
		}
		if refused := RefusalFromOutput(out, err); refused != nil {
			return "", refused
		}
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line, nil
		}
	}
	return "", errors.New("printed nothing")
}

// parseVersionLine parses "muse-core <version> protocol <int>".
func parseVersionLine(line string) (version string, proto int, ok bool) {
	m := versionLine.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1], n, true
}
