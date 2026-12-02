package release_test

// swarm-gmh0. The build side of the PATH seam: a tree must be built for the
// interpreter the RUNTIME will use, not the one on the builder's PATH. Measured
// before the fix: a default build on a mise host shipped a core whose launcher
// exited 78 under the runtime PATH, so the build reported success and the app could
// not run its own core.

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
	"github.com/Apothic-AI/muse-tui/internal/release"
)

// The default: no -python, and the tree is built for the interpreter the child will
// look up, then proves it by answering --version under the runtime PATH.
func TestTheBuildDefaultsToTheRuntimeInterpreter(t *testing.T) {
	want, err := release.RuntimePython()
	if err != nil {
		t.Skipf("this machine has no runtime python3 to default to: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	tr, err := release.Build(ctx, release.Options{
		ModuleDir: "../..", CoreDir: "../../../muse-core", OutDir: filepath.Join(t.TempDir(), "tree"),
	})
	if err != nil {
		t.Fatalf("the default build failed: %v", err)
	}
	if tr.RuntimePython != want {
		t.Fatalf("the tree records runtime python %q, want %q", tr.RuntimePython, want)
	}
	// The claim that matters: it runs where the runtime will run it.
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Minute)
	defer cancel2()
	cmd := exec.CommandContext(ctx2, filepath.Join(tr.VersionDir, release.EntryPoint), "--version")
	cmd.Env = []string{"PATH=" + lifecycle.FixedPATH, "HOME=" + t.TempDir()}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the default build produced a core the runtime PATH refuses: %v: %s", err, out)
	}
	if !strings.HasPrefix(string(out), "muse-core ") {
		t.Fatalf("the entry point did not answer the handshake: %s", out)
	}
}

// An explicit foreign interpreter is refused by name, before any dependency is
// installed, rather than silently shipping a tree this machine cannot run.
func TestTheBuildRefusesAForeignInterpreter(t *testing.T) {
	runtime, rerr := release.RuntimePython()
	if rerr != nil {
		t.Skipf("no runtime python3 to disagree with: %v", rerr)
	}
	foreign, lerr := exec.LookPath("python3")
	if lerr != nil {
		t.Skipf("no python3 on the builder PATH: %v", lerr)
	}
	if samePython(t, runtime, foreign) {
		t.Skipf("the builder PATH python (%s) is the runtime one: the disagreement this clause needs does not exist here", foreign)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	_, err := release.Build(ctx, release.Options{
		ModuleDir: "../..", CoreDir: "../../../muse-core", OutDir: filepath.Join(t.TempDir(), "tree"),
		Python: foreign,
	})
	if err == nil {
		t.Fatalf("a build for %s was accepted while the runtime runs %s: it would ship a tree this machine refuses", foreign, runtime)
	}
	if !strings.Contains(err.Error(), runtime) || !strings.Contains(err.Error(), foreign) {
		t.Errorf("the refusal does not name both interpreters: %v", err)
	}
}

func samePython(t *testing.T, a, b string) bool {
	t.Helper()
	version := func(path string) string {
		out, err := exec.Command(path, "--version").CombinedOutput()
		if err != nil {
			return "unknown"
		}
		return strings.TrimSpace(string(out))
	}
	return version(a) == version(b)
}
