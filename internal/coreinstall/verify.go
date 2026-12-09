package coreinstall

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
)

// VersionInfo is what an installed launcher reports about itself.
type VersionInfo struct {
	Name     string
	Version  string
	Protocol int
}

// VerifyTimeout bounds the launcher check. A wrong --version fails in
// milliseconds; a launcher that hangs must not hang an install.
const VerifyTimeout = 30 * time.Second

// VerifyEnv is the environment a verification run gets: the SAME one the app
// spawns the core with. It is not a convenience.
//
// A verifier that runs under a different environment from the runtime decides a
// different fact: it either refuses a tree the app would run (a false negative)
// or accepts one that dies at launch (a false positive, and the worse one,
// because the fault then looks like a broken install). swarm-7jr2 measured the
// negative on this machine: a release built with the PATH's python 3.14 passes
// --version under the builder's PATH and exits 78 under the runtime's
// /usr/bin:/bin, because the launcher checks the python it will actually get.
func VerifyEnv(home string) []string {
	return lifecycle.ChildEnv(home, os.Environ())
}

// VerifyDir runs <dir>/bin/muse-core --version and parses the one line it
// prints: "muse-core <semver> protocol <int>" (muse-core's contract since
// swarm-erj.34).
//
// This is the check that decides whether a directory may become current, so a
// failure names the directory and what was printed rather than saying "invalid".
// It runs under VerifyEnv, so what it proves is what the app will get, and it
// gives the probe the caller's HOME because that is the home the app will give
// the core it launches. A caller with no user session - a build - wants
// VerifyDirAt with a throwaway home instead of inheriting a developer's.
func VerifyDir(dir string) (VersionInfo, error) {
	return VerifyDirAt(dir, os.Getenv(lifecycle.HomeKey))
}

// VerifyDirAt is VerifyDir with the home the probe is given stated explicitly, so
// a build step can verify the artifact without putting a real user's home in
// front of a process it is only asking to print its version.
func VerifyDirAt(dir, home string) (VersionInfo, error) {
	return VerifyDirIn(dir, VerifyEnv(home))
}

// HistoryCheck asks the tree's own entry point, under the runtime environment,
// whether it can open the deterministic chat-history read (swarm-q9vd).
//
// This is a second question from VerifyDirAt, not a stronger form of it. A tree
// whose ``--version`` answers can still be one where every resume degrades to
// the live buffer and shows no earlier messages - that was the shipped defect:
// the release artifact could not import musegadget.link_client at all, so the
// installed core answered "UNAVAILABLE: needs the full musegadget SDK".
//
// It returns the entry point's answer with its "history: " prefix removed, so
// the build prints one aligned line of EVIDENCE (module path, reader built, dry
// read counts) rather than a verdict the reader has to trust. The probe reads
// no pairing file and dials no socket, so it answers the same on a build host.
func HistoryCheck(dir, home string) (string, error) {
	exe := filepath.Join(dir, "bin", "muse-core")
	ctx, cancel := context.WithTimeout(context.Background(), VerifyTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, exe, "--history-check")
	command.Env = VerifyEnv(home)
	output, err := command.CombinedOutput()
	line := strings.TrimSpace(string(output))
	if err != nil {
		if refusal := lifecycle.RefusalFromOutput(output, err); refusal != nil {
			return "", fmt.Errorf("%s could not start: %w", exe, refusal)
		}
		return "", fmt.Errorf("%s --history-check failed: %w (output: %s)",
			exe, err, line)
	}
	if !strings.HasPrefix(line, "history: readable") {
		return "", fmt.Errorf(
			"%s --history-check answered %q, want one line beginning %q",
			exe, line, "history: readable")
	}
	return strings.TrimPrefix(line, "history: "), nil
}

// VerifyDirIn is VerifyDir with an explicit environment, for a caller that has
// already resolved the home the core will be given.
func VerifyDirIn(dir string, env []string) (VersionInfo, error) {
	exe := filepath.Join(dir, "bin", "muse-core")
	ctx, cancel := context.WithTimeout(context.Background(), VerifyTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, exe, "--version")
	command.Env = env
	output, err := command.CombinedOutput()
	if err != nil {
		// The launcher that refuses says why, and that sentence is the whole of
		// what a person can act on. Wrapping it in "(exit status 78)" puts the
		// unactionable part first, which is the defect this bead fixed in the
		// resolver and left here (swarm-9q32, found by shell).
		if refusal := lifecycle.RefusalFromOutput(output, err); refusal != nil {
			return VersionInfo{}, fmt.Errorf("%s could not start: %w", exe, refusal)
		}
		return VersionInfo{}, fmt.Errorf("%s --version failed: %w (output: %s)",
			exe, err, strings.TrimSpace(string(output)))
	}
	info, err := parseVersionOutput(string(output))
	if err != nil {
		return VersionInfo{}, fmt.Errorf("%s: %w", exe, err)
	}
	return info, nil
}

// parseVersionOutput reads the exact line `--version` prints.
func parseVersionOutput(output string) (VersionInfo, error) {
	fields := strings.Fields(output)
	if len(fields) != 4 || fields[2] != "protocol" {
		return VersionInfo{}, fmt.Errorf(
			"unexpected --version output %q (want \"muse-core <version> protocol <int>\")",
			strings.TrimSpace(output))
	}
	protocol, err := strconv.Atoi(fields[3])
	if err != nil || protocol <= 0 {
		return VersionInfo{}, fmt.Errorf("unexpected protocol %q in --version output", fields[3])
	}
	if fields[0] != "muse-core" {
		return VersionInfo{}, fmt.Errorf(
			"unexpected name %q in --version output (want \"muse-core\")", fields[0])
	}
	return VersionInfo{Name: fields[0], Version: fields[1], Protocol: protocol}, nil
}

// verifyAgainst checks a directory against the manifest it came with: the
// launcher must report the version and protocol the manifest promised. A
// directory that fails this may be published but must never become current.
func verifyAgainst(dir string, manifest Manifest) error {
	info, err := VerifyDir(dir)
	if err != nil {
		// Both facts wrap: the artifact is broken, and a launcher that refused
		// keeps its typed sentence for a caller that wants it. %v here would
		// flatten the refusal into text at the exact step every install goes
		// through (swarm-ozw7).
		return fmt.Errorf("%w: %w", ErrBrokenVersion, err)
	}
	if info.Version != manifest.Version {
		return fmt.Errorf("%w: %s reports version %q, manifest says %q",
			ErrBrokenVersion, dir, info.Version, manifest.Version)
	}
	if info.Protocol != manifest.CoreProtocol {
		return fmt.Errorf("%w: %s reports protocol %d, manifest says %d",
			ErrBrokenVersion, dir, info.Protocol, manifest.CoreProtocol)
	}
	return nil
}
