package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const pyProbe = "import sys;" +
	"sys.path.insert(0, sys.argv[1]);" +
	"from muse_core.dropins import rooms;" +
	"path, how = rooms.resolve_cli();" +
	// str() on both sides: resolve_cli returns (Path | None, str), so concatenating
	// an empty str with a PosixPath raises TypeError and reads as a resolver fault.
	"print(str(path) if path else '', '|', str(how))"

func TestAnOverrideWinsAndIsNamed(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cli.ts")
	if err := os.WriteFile(file, []byte("// stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSE_PI_ROOMS_CLI", file)
	t.Setenv("PI_ROOMS_CLI", "")
	path, how := resolvePiRoomsCLI()
	if path != file || how != "MUSE_PI_ROOMS_CLI" {
		t.Fatalf("want the override named, got %q / %q", path, how)
	}
}

func TestASetButMissingOverrideDoesNotFallThrough(t *testing.T) {
	t.Setenv("MUSE_PI_ROOMS_CLI", filepath.Join(t.TempDir(), "absent.ts"))
	t.Setenv("PI_ROOMS_CLI", "")
	path, how := resolvePiRoomsCLI()
	if path != "" {
		t.Fatalf("want no path when the override is broken, got %q", path)
	}
	if !strings.Contains(how, "is set but is not a file") {
		t.Fatalf("want the broken override named: %q", how)
	}
}

func TestTheDefaultIsReportedAsADefault(t *testing.T) {
	t.Setenv("MUSE_PI_ROOMS_CLI", "")
	t.Setenv("PI_ROOMS_CLI", "")
	path, how := resolvePiRoomsCLI()
	if !strings.HasPrefix(how, "default ") {
		t.Fatalf("want the route named, got %q", how)
	}
	if path == "" {
		t.Fatalf("want a path when the default exists: %q", how)
	}
}

// The two resolvers must agree. This runs the Python one and the Go one over the
// SAME environment and compares the answers, so agreement is measured rather than
// assumed from reading both files.
func TestBothResolversAgree(t *testing.T) {
	python := filepath.Join(os.Getenv("HOME"), ".venvs", "muse-core", "bin", "python")
	// internal/ui -> muse-tui -> the worktree root, so the sibling package is three
	// levels up. The first version used two and resolved INSIDE muse-tui, which made
	// the probe exit 1 for a reason that had nothing to do with the resolver.
	core := strings.Join([]string{"..", "..", "..", "muse-core", "src"}, string(filepath.Separator))
	if _, err := os.Stat(python); err != nil {
		t.Skipf("no muse-core venv at %s: %v", python, err)
	}
	for _, env := range []string{"MUSE_PI_ROOMS_CLI", "PI_ROOMS_CLI"} {
		t.Run(env, func(t *testing.T) {
			for _, value := range []string{"", "/nonexistent/cli.ts", "/etc/hostname"} {
				t.Setenv("MUSE_PI_ROOMS_CLI", "")
				t.Setenv("PI_ROOMS_CLI", "")
				if value != "" {
					t.Setenv(env, value)
				}
				cmd := exec.Command(python, "-c", pyProbe, core)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("the Python resolver did not run: %v\n%s", err, out)
				}
				// The two fields are compared SEPARATELY. Concatenating them into one
				// string produced a PHANTOM disagreement: an empty path joined with " | "
				// yields a leading space that print's own separator does not add. The
				// resolvers agreed in every case and the comparison disagreed with both.
				parts := strings.SplitN(strings.TrimSpace(string(out)), "|", 2)
				if len(parts) != 2 {
					t.Fatalf("the Python resolver did not answer in two fields: %q", out)
				}
				wantPath := strings.TrimSpace(parts[0])
				wantHow := strings.TrimSpace(parts[1])
				gotPath, gotHow := resolvePiRoomsCLI()
				if wantPath != gotPath {
					t.Fatalf("paths disagree: python=%q go=%q", wantPath, gotPath)
				}
				if wantHow != gotHow {
					t.Fatalf("routes disagree: python=%q go=%q", wantHow, gotHow)
				}
			}
		})
	}
}
