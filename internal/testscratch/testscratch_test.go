package testscratch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCleanupRemovesEveryScratchDirectory is the unit half of the control. The
// end-to-end half is scripts/verify-temp-cleanup.sh, which runs the three suites
// that leak with TMPDIR pointed at a directory it owns and counts what survives;
// this is the part that can say exactly which step failed.
func TestCleanupRemovesEveryScratchDirectory(t *testing.T) {
	dir, err := Dir("muse-scratch-control-")
	if err != nil {
		t.Fatalf("creating the scratch directory: %v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the scratch directory was not created: %v", err)
	}
	if !strings.HasPrefix(filepath.Base(dir), "muse-scratch-control-") {
		t.Fatalf("the scratch directory does not carry its prefix: %s", dir)
	}
	Cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("Cleanup did not remove the scratch directory %s: %v", dir, err)
	}
}

// TestCleanupIsIdempotentAndRemovesNothingElse: Cleanup is called from TestMain,
// and a second call must not fail, and it must not remove a directory it did not
// create - a cleanup that reaches outside its own bookkeeping is a cleanup that can
// delete something that matters.
func TestCleanupIsIdempotentAndRemovesNothingElse(t *testing.T) {
	elsewhere := t.TempDir()
	marker := filepath.Join(elsewhere, "keepme")
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatalf("writing the marker: %v", err)
	}
	if _, err := Dir("muse-scratch-idempotent-"); err != nil {
		t.Fatalf("creating the scratch directory: %v", err)
	}
	Cleanup()
	Cleanup()
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("Cleanup removed something it did not create: %v", err)
	}
}

// TestTheLeakedShapeIsStillDetectable is the control, in the other direction. The
// end-to-end control counts what survives a suite run; if the probe could not see a
// leftover, that count would be zero for the wrong reason. This is the pre-fix
// shape - os.MkdirTemp with nothing removing it - running as a subprocess with
// TMPDIR pointed at a directory this test owns, so the probe is shown a real leak.
func TestTheLeakedShapeIsStillDetectable(t *testing.T) {
	owned := t.TempDir()
	prog := filepath.Join(t.TempDir(), "leaky.go")
	src := "package main\n\nimport \"os\"\n\nfunc main() {\n\t// The pre-fix shape: create the directory, never remove it.\n\t_, _ = os.MkdirTemp(\"\", \"muse-wall-leaky-\")\n}\n"
	if err := os.WriteFile(prog, []byte(src), 0o644); err != nil {
		t.Fatalf("writing the leaky program: %v", err)
	}
	cmd := exec.Command("go", "run", prog)
	cmd.Env = append(os.Environ(), "TMPDIR="+owned)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("running the leaky program: %v\n%s", err, out)
	}
	left, err := filepath.Glob(filepath.Join(owned, "muse-wall-leaky-*"))
	if err != nil {
		t.Fatalf("globbing the owned directory: %v", err)
	}
	if len(left) == 0 {
		t.Fatal("the pre-fix shape left nothing behind, so a passing count proves nothing")
	}
}
