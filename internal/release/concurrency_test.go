package release_test

// swarm-tp3r. Two clauses about the same defect seen from two sides: a person must be
// told which STEP failed, with which INTERPRETER, and where its log is - and two
// concurrent build invocations must not turn that into an unreadable exit status.
//
// The underlying contention (setuptools writing build/ and src/*.egg-info inside the
// shared muse-core checkout) is a muse-core bead on muse-real-ask. This package does
// not fix it: it makes the failure legible and states the contract that a caller with
// two builds at once is entitled to.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/release"
)

// fakeCore returns a muse-core-shaped directory whose builder always fails the way
// the real one does under contention, so the failure sentence can be judged without
// depending on a race actually happening.
func fakeCore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	script := "#!/usr/bin/env python3\n" +
		"import sys\n" +
		"print(\"build failed.\")\n" +
		"print(\"  error: [Errno 17] File exists: build/bdist.linux-x86_64/wheel/muse_core-0.1.0.dist-info\")\n" +
		"sys.exit(1)\n"
	if err := os.WriteFile(filepath.Join(dir, "scripts", "build_artifact.py"), []byte(script), 0o755); err != nil {
		t.Fatalf("write builder: %v", err)
	}
	return dir
}

// The refusal must carry its own action: the step, the interpreter, and the log.
func TestAFailedArtifactBuildNamesTheStepInterpreterAndLog(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	_, err := release.Build(ctx, release.Options{
		ModuleDir: "../..", CoreDir: fakeCore(t), OutDir: filepath.Join(t.TempDir(), "tree"),
		// A build for another series, so the interpreter check does not fail first and
		// the artifact step is the one that has to speak.
		AllowForeignPython: true,
	})
	if err == nil {
		t.Fatal("a failing artifact build reported success")
	}
	var refusal *release.StepFailure
	if !errors.As(err, &refusal) {
		t.Fatalf("the failure is not a typed refusal, so a caller cannot branch on it: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"artifact build", refusal.Interpreter, refusal.Log} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal does not name %q: %s", want, msg)
		}
	}
	if refusal.Interpreter == "" || refusal.Log == "" {
		t.Fatalf("the refusal left a field empty: interpreter=%q log=%q", refusal.Interpreter, refusal.Log)
	}
	logBytes, readErr := os.ReadFile(refusal.Log)
	if readErr != nil {
		t.Fatalf("the log the refusal names cannot be read: %v", readErr)
	}
	if !strings.Contains(string(logBytes), "build failed") {
		t.Fatalf("the log does not hold what the step said: %q", logBytes)
	}
	// The unactionable parts of the old sentence must be gone.
	if strings.Contains(msg, "exit status") {
		t.Errorf("the refusal leads with an exit status: %s", msg)
	}
}

// Two builds at once are a contract, not a coin flip: each must succeed, or fail with
// a refusal that says which step and where its log is. Never a bare exit status.
func TestTwoConcurrentBuildsBothSucceedOrBothFailTyped(t *testing.T) {
	type outcome struct {
		tree release.Tree
		err  error
	}
	// BOTH builds use the REAL checkout: that is the configuration a user has when two
	// app instances start at once, and it is the only one that can catch a regression in
	// the core's build script.
	//
	// It used to run against a copy per build, because setuptools wrote build/ and
	// src/*.egg-info INSIDE the checkout and two builds of one directory damaged it. That
	// cause is fixed in muse-core (swarm-0oja: the wheel is built in a TemporaryDirectory
	// copy), so the copy came OUT. Keeping it would keep this clause green while the
	// product path regressed - a belt that hides the missing braces.
	const rounds = 1
	for round := 0; round < rounds; round++ {
		results := make([]outcome, 2)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
				defer cancel()
				results[i].tree, results[i].err = release.Build(ctx, release.Options{
					ModuleDir: "../..", CoreDir: "../../../muse-core",
					OutDir: filepath.Join(t.TempDir(), "tree"),
					Python: "/usr/bin/python3",
				})
			}(i)
		}
		wg.Wait()
		for i, r := range results {
			if r.err == nil {
				continue
			}
			var refusal *release.StepFailure
			if !errors.As(r.err, &refusal) {
				t.Fatalf("round %d build %d failed without a typed refusal, so a caller learns nothing: %v", round, i, r.err)
			}
			if refusal.Log == "" || refusal.Interpreter == "" || refusal.Step == "" {
				t.Fatalf("round %d build %d refusal is missing a field: %+v", round, i, *refusal)
			}
			// Visible evidence: when contention does hit, this is what the caller gets.
			t.Logf("round %d build %d was refused, actionably: %s", round, i, refusal.Error())
		}
	}

	// The property swarm-0oja made true, measured from the caller side: two concurrent
	// builds leave the checkout exactly as they found it. build/ and src/*.egg-info are
	// GITIGNORED, so git status cannot see them, and a stale one poisons the NEXT build -
	// which is how swarm-tp3r's second finding surfaced. The caller clears them before
	// running this, so the check measures these builds and not history.
	if _, statErr := os.Stat("../../../muse-core/build"); statErr == nil {
		t.Errorf("the checkout was written to: build/ exists after two concurrent builds")
	}
	if eggs, globErr := filepath.Glob("../../../muse-core/src/*.egg-info"); globErr != nil {
		t.Fatalf("globbing for egg-info: %v", globErr)
	} else if len(eggs) > 0 {
		t.Errorf("the checkout was written to: %v", eggs)
	}
}

var _ = exec.Command
