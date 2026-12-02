// Package release_test asks the question the bead actually asks: does a person who
// builds this app get a working first run, or only a developer who knows --core?
//
// Every clause here runs the BUILT TREE, not the source tree: the binary from
// <root>/muse-tui, the core from <root>/core/current, and an empty data root, under
// an environment that carries nothing but PATH and a temporary HOME. A fixture that
// hand-places a core cannot fail the way a missing artifact fails.
package release_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
	"github.com/Apothic-AI/muse-tui/internal/release"
)

var (
	buildOnce  sync.Once
	buildTree  release.Tree
	buildErr   error
	releaseTmp string
)

// TestMain builds one tree for the package: pip install dominates the cost, and
// every clause is about the same tree. The build lives outside t.TempDir because it
// must outlive the first test that asks for it.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "muse-release-test-")
	if err != nil {
		panic(err)
	}
	releaseTmp = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func tree(t *testing.T) release.Tree {
	t.Helper()
	buildOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		buildTree, buildErr = release.Build(ctx, release.Options{
			ModuleDir: "../..", CoreDir: "../../../muse-core",
			OutDir: filepath.Join(releaseTmp, "tree"),
			// Built with the interpreter the CHILD will run it with, not the one running
			// this test: lifecycle.ChildEnv gives the core PATH=/usr/bin:/bin, and pip
			// installs wheels for the ABI of whichever python built them. Measured: a
			// cp314 pydantic-core cannot import under 3.13.
			Python: "/usr/bin/python3",
		})
	})
	if buildErr != nil {
		t.Fatalf("building the release tree: %v", buildErr)
	}
	return buildTree
}

// runHeadless runs the built binary the way a release user would: no repo on the
// path, no XDG variables pointing at this machine, an empty data root.
func runHeadless(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(root, release.BinaryName), args...)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_DATA_HOME=" + filepath.Join(home, "data"),
		"XDG_STATE_HOME=" + filepath.Join(home, "state"),
		"XDG_RUNTIME_DIR=" + filepath.Join(home, "run"),
		"TMPDIR=" + home,
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// The layout exists to satisfy this reader, so the reader is what proves it.
func TestTheResolverAcceptsTheBuiltTree(t *testing.T) {
	tr := tree(t)
	if release.EntryPoint != lifecycle.EntryPoint {
		t.Fatalf("release.EntryPoint = %q, lifecycle.EntryPoint = %q: the writer and the reader disagree",
			release.EntryPoint, lifecycle.EntryPoint)
	}
	core, err := lifecycle.Resolve(lifecycle.Options{
		ExeDir:           tr.Root,
		DataRoot:         filepath.Join(t.TempDir(), "no-managed-install"),
		RequiredProtocol: tr.CoreProtocol,
	})
	if err != nil {
		t.Fatalf("the resolver rejected the tree it exists for: %v", err)
	}
	if core.Source != lifecycle.SourceBundled {
		t.Fatalf("source = %q, want %q: the first run must find the bundled core", core.Source, lifecycle.SourceBundled)
	}
	if core.Manifest.Version != tr.Version {
		t.Fatalf("resolved version %q, want %q", core.Manifest.Version, tr.Version)
	}
	if want := "muse-core " + tr.Version + " protocol "; !strings.HasPrefix(core.VersionLine, want) {
		t.Fatalf("version line %q, want it to start %q", core.VersionLine, want)
	}
}

// The clause the bead names: the built tree, an empty data root, env -i, and the
// four facts that mean the conversation happened.
func TestTheReleaseTreeRunsHeadlessInMock(t *testing.T) {
	tr := tree(t)
	out, err := runHeadless(t, tr.Root, "--headless", "--mock", "--prompt", "hello Muse")
	if err != nil {
		t.Fatalf("the built tree could not run: %v; output: %s", err, out)
	}
	session := regexp.MustCompile("session: [0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")
	for _, want := range []string{"stopReason: end_turn", "reply: ", "device.health hostname: vici"} {
		if !strings.Contains(out, want) {
			t.Errorf("the run did not report %q; output: %s", want, out)
		}
	}
	if !session.MatchString(out) {
		t.Errorf("no session UUID in the run: %s", out)
	}
}

// A release tree may be copied to another machine, so nothing inside it may point
// outside it. The interpreter is the platform, not a pointer into a home directory.
func TestTheReleaseTreeIsSelfContained(t *testing.T) {
	tr := tree(t)
	root := tr.Root + string(os.PathSeparator)
	checked := 0
	err := filepath.WalkDir(tr.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		checked++
		target, err := os.Readlink(path)
		if err != nil {
			t.Errorf("cannot read the link %s: %v", path, err)
			return nil
		}
		if filepath.IsAbs(target) {
			t.Errorf("%s points at the absolute path %s: a copied tree would break", path, target)
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Errorf("%s does not resolve: %v", path, err)
			return nil
		}
		if !strings.HasPrefix(resolved, root) {
			t.Errorf("%s resolves outside the tree, to %s", path, resolved)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the tree: %v", err)
	}
	if checked == 0 {
		t.Fatal("no links found: current is the link this guard exists for, so a tree with none is not the tree built here")
	}
	launcher, err := os.ReadFile(filepath.Join(tr.VersionDir, release.EntryPoint))
	if err != nil {
		t.Fatalf("reading the launcher: %v", err)
	}
	for _, bad := range []string{"/home/", "/Users/", filepath.Dir(tr.Root)} {
		if strings.Contains(string(launcher), bad) {
			t.Errorf("the launcher carries %q, which ties the tree to one machine", bad)
		}
	}
}

// The ABI contract, stated and enforced: a tree built for one python minor must say
// [reinstall] when run under another, not fail as an ImportError inside a shared
// object. The test puts a different python3 first on PATH and asserts the sentence.
func TestTheLauncherRefusesADifferentInterpreter(t *testing.T) {
	tr := tree(t)
	shim := t.TempDir()
	link := filepath.Join(shim, "python3")
	if err := os.Symlink("/bin/sh", link); err != nil {
		t.Fatalf("making the shim: %v", err)
	}
	launcher := filepath.Join(tr.VersionDir, release.EntryPoint)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, launcher, "--version")
	cmd.Env = []string{"PATH=" + shim, "HOME=" + t.TempDir()}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("the launcher accepted an interpreter it was not built for; output: %s", out)
	}
	if !strings.Contains(string(out), "[reinstall]") {
		t.Errorf("the mismatch does not tell the user to reinstall: %s", out)
	}
	if strings.Contains(string(out), "pass --core") {
		t.Errorf("a release user was told to pass a checkout path: %s", out)
	}
}

// The red proof the bead asks for: no core/current must give the resolver's
// sentence, not a panic and not a hang.
func TestDeletingCurrentGivesTheResolverSentence(t *testing.T) {
	tr := tree(t)
	current := filepath.Join(tr.Root, release.CoreDir, release.CurrentLink)
	away := current + ".away"
	if err := os.Rename(current, away); err != nil {
		t.Fatalf("moving current aside: %v", err)
	}
	t.Cleanup(func() { os.Rename(away, current) })

	out, err := runHeadless(t, tr.Root, "--headless", "--mock", "--prompt", "hello Muse")
	if err == nil {
		t.Fatalf("the binary exited 0 with no core installed; output: %s", out)
	}
	if !strings.Contains(out, "muse-core isn't installed yet") {
		t.Errorf("the failure does not use the resolver's sentence: %s", out)
	}
	if !strings.Contains(out, "no core at "+current) {
		t.Errorf("the failure does not name the path it tried: %s", out)
	}
	if strings.Contains(out, "panic:") || strings.Contains(out, "goroutine ") {
		t.Errorf("a missing core produced a panic, not a sentence: %s", out)
	}
}
