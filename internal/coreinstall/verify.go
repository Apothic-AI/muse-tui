package coreinstall

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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

// VerifyDir runs <dir>/bin/muse-core --version and parses the one line it
// prints: "muse-core <semver> protocol <int>" (muse-core's contract since
// swarm-erj.34).
//
// This is the check that decides whether a directory may become current, so a
// failure names the directory and what was printed rather than saying "invalid".
func VerifyDir(dir string) (VersionInfo, error) {
	exe := filepath.Join(dir, "bin", "muse-core")
	ctx, cancel := context.WithTimeout(context.Background(), VerifyTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, exe, "--version")
	output, err := command.CombinedOutput()
	if err != nil {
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
		return fmt.Errorf("%w: %v", ErrBrokenVersion, err)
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
