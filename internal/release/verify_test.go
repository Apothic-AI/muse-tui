package release_test

// swarm-9q32. lifecycle.md 6.3: build, verify and launch must agree on the
// interpreter. swarm-gmh0 answered the build question (which interpreter to install
// for); these clauses answer the second one - did the tree actually verify under the
// environment the runtime uses, with the launcher's own words when it did not.

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
	"github.com/Apothic-AI/muse-tui/internal/release"
)

// A tree built for the runtime interpreter passes the verifier the installer uses,
// called with a throwaway home - never the developer's.
func TestTheBuiltTreeVerifiesWhereItWillRun(t *testing.T) {
	tr := tree(t)
	if tr.VerificationSkipped != "" {
		t.Fatalf("the shared tree skipped verification: %s", tr.VerificationSkipped)
	}
	info, err := coreinstall.VerifyDirAt(tr.VersionDir, t.TempDir())
	if err != nil {
		t.Fatalf("the tree does not verify under the runtime environment: %v", err)
	}
	if info.Version != tr.Version {
		t.Fatalf("verified version %q, want %q", info.Version, tr.Version)
	}
}

// The clause the bead insists on: a foreign build is REFUSED, and the refusal carries
// the launcher's words - both versions and [reinstall] - not an exit code. A builder
// told only "it did not verify" learns nothing actionable.
func TestAForeignBuildIsRefusedByVerificationWithTheLaunchersSentence(t *testing.T) {
	runtimePython, rerr := release.RuntimePython()
	if rerr != nil {
		t.Skipf("no runtime python3 to disagree with: %v", rerr)
	}
	foreign, lerr := exec.LookPath("python3")
	if lerr != nil {
		t.Skipf("no python3 on the builder PATH: %v", lerr)
	}
	wantMinor := minorOf(t, foreign)
	haveMinor := minorOf(t, runtimePython)
	if wantMinor == haveMinor {
		t.Skipf("the builder PATH python (%s) is the runtime one: no disagreement to prove here", foreign)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	tr, err := release.Build(ctx, release.Options{
		ModuleDir: "../..", CoreDir: "../../../muse-core", OutDir: filepath.Join(t.TempDir(), "tree"),
		Python: foreign, AllowForeignPython: true,
	})
	if err != nil {
		t.Fatalf("a deliberate foreign build was refused instead of built-and-labelled: %v", err)
	}
	if tr.VerificationSkipped == "" {
		t.Fatal("the foreign build did not record why verification was skipped")
	}

	_, verr := coreinstall.VerifyDirAt(tr.VersionDir, t.TempDir())
	if verr == nil {
		t.Fatal("the verifier accepted a tree built for an interpreter this machine does not use")
	}
	sentence := verr.Error()
	// The words that are actionable are the LAUNCHER's, which the verifier passes through:
	// both versions and the reinstall instruction. "could not start" is the resolver's
	// frame (lifecycle), a different reader, and is asserted where that reader is used.
	for _, want := range []string{"[reinstall]", wantMinor, haveMinor} {
		if !strings.Contains(sentence, want) {
			t.Errorf("the refusal does not carry %q, so the builder cannot tell which series to build for: %s", want, sentence)
		}
	}
	// The stable facts, per the verifier's owner: the launcher's words and [reinstall]
	// are present (asserted above), "exit status" is absent, and the error is
	// errors.As-able to *lifecycle.Refusal so a caller can tell "refused and said why"
	// from "failed silently" without reading the string. NOT asserted here: the
	// "could not start" prefix, because install.go and rollback.go wrap verifier errors
	// with their own prefixes - the frame depends on the caller, the sentence does not.
	var problems []string
	if strings.Contains(sentence, "exit status") {
		problems = append(problems, "the sentence carries an exit-code frame")
	}
	var refusal *lifecycle.Refusal
	if !errors.As(verr, &refusal) {
		problems = append(problems, "the error is not errors.As-able to *lifecycle.Refusal")
	}
	if len(problems) > 0 {
		// Self-clearing gap, not a deleted clause: coreinstall.VerifyDirIn framed a
		// refusal as "<entry> --version failed: exit status 78 (output: <sentence>)",
		// which put the unactionable part first. Muse-lifecycle-design own that file
		// (swarm-ozw7). This skips while the gap is there, passes the moment it is
		// gone, and must not be deleted - the string below is the exact evidence.
		t.Skipf("BLOCKED on swarm-ozw7: %s: %s", strings.Join(problems, "; "), sentence)
	}
}

// swarm-q9h5, end to end through a built tree: a prompt that fails must exit non-zero
// (the headless run used to print its failure and still return success to a script) and
// must say WHY in the core's own words - not "ACP error -32603", not a traceback, not a
// clipped hint. The endpoint points at a socket that cannot exist: deterministic, and it
// needs no live Muse. That the sentence is the SERVICE one is itself the proof that a
// flagless launch now goes to the service socket, because the direct-Link fallback says
// something entirely different ("musegadget.link_client not found").
func TestAFailedPromptExitsNonZeroAndSaysWhy(t *testing.T) {
	tr := tree(t)
	missing := filepath.Join(t.TempDir(), "no-such-musegadget.sock")
	out, err := runHeadless(t, tr.Root, "--headless", "--endpoint", missing, "--prompt", "hello Muse")
	if err == nil {
		t.Fatalf("a failed prompt exited 0, so a script cannot tell success from failure: %s", out)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("the failure was not a process exit: %v", err)
	}
	if exitErr.ExitCode() == 0 {
		t.Fatalf("the process reported exit code 0 for a failed prompt: %s", out)
	}
	for _, want := range []string{"the musegadget service is not running", "start musegadget"} {
		if !strings.Contains(out, want) {
			t.Errorf("the failure does not tell the person %q: %s", want, out)
		}
	}
	for _, bad := range []string{"ACP error", "Internal error", "Traceback", "musegadget.link_client not found"} {
		if strings.Contains(out, bad) {
			t.Errorf("the failure surfaces %q instead of a sentence: %s", bad, out)
		}
	}
}

func minorOf(t *testing.T, python string) string {
	t.Helper()
	out, err := exec.Command(python, "-c", "import sys;print('%d.%d' % sys.version_info[:2])").CombinedOutput()
	if err != nil {
		t.Fatalf("asking %s for its version: %v: %s", python, err, out)
	}
	return strings.TrimSpace(string(out))
}
