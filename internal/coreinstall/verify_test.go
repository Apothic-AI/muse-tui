package coreinstall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
)

// launcherThatNeedsTheRuntimePATH reports success only under the PATH the app
// will actually give it. It is the shape of swarm-7jr2's launcher: the check
// passes under a builder's PATH and exits 78 under /usr/bin:/bin.
const launcherThatNeedsTheRuntimePATH = `#!/bin/sh
case "$PATH" in
` + lifecycle.FixedPATH + `) echo "muse-core 0.1.0 protocol 1"; exit 0 ;;
esac
echo "muse-core: this core was built for python 3.14 and this machine has python 3.13. [reinstall]: reinstall Muse." >&2
exit 78
`

func launcherTree(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	entry := filepath.Join(dir, "bin", "muse-core")
	if err := os.WriteFile(entry, []byte(script), 0o755); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	return dir
}

func TestVerificationUsesThePathTheCoreWillActuallyGet(t *testing.T) {
	// THE SEAM: verification and launch must decide one fact from one environment.
	// A verifier that inherits the caller's PATH accepts a tree this machine
	// refuses to run, which is what a release built with a PATH'd python 3.14 did
	// (swarm-7jr2). The red proof for this test is setting command.Env = nil in
	// VerifyDirIn: it then inherits the test's PATH and the launcher refuses.
	dir := launcherTree(t, launcherThatNeedsTheRuntimePATH)

	// A builder's PATH: the tree must still verify, because that is not the PATH
	// the app runs it with.
	t.Setenv("PATH", filepath.Join(t.TempDir(), "builder-bin")+":/usr/local/bin")

	info, err := VerifyDir(dir)
	if err != nil {
		t.Fatalf("a tree the app would run failed verification: %v", err)
	}
	if info.Version != "0.1.0" || info.Protocol != 1 {
		t.Fatalf("version info = %+v", info)
	}
}

func TestVerificationRefusesWhatTheRuntimeWouldRefuse(t *testing.T) {
	// The other direction, and the worse one: a launcher that refuses under the
	// runtime PATH must fail verification, or the app adopts a copy that cannot
	// start and the fault surfaces later as "isn't installed yet".
	dir := launcherTree(t, `#!/bin/sh
echo "muse-core: this core was built for python 3.14 and this machine has python 3.13. [reinstall]: reinstall Muse." >&2
exit 78
`)

	_, err := VerifyDir(dir)
	if err == nil {
		t.Fatal("a launcher that refuses at runtime passed verification")
	}
	// And the refusal's own sentence survives into the error: it is the only
	// detail a person can act on.
	if !strings.Contains(err.Error(), "built for python 3.14") {
		t.Fatalf("the verifier dropped the launcher's sentence: %v", err)
	}
}

func TestVerifyEnvIsTheRuntimeEnvironment(t *testing.T) {
	// Proof that the verifier's environment is built by the same code the spawn
	// path uses, rather than looking similar by hand. HOME is the caller's, so a
	// build can supply a throwaway instead of a developer's.
	home := filepath.Join(t.TempDir(), "throwaway-home")
	env := VerifyEnv(home)
	for _, want := range []string{"PATH=" + lifecycle.FixedPATH, "HOME=" + home} {
		found := false
		for _, entry := range env {
			if entry == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("VerifyEnv lacks %q: %v", want, env)
		}
	}
}

func TestTheBuildCanVerifyWithoutTouchingAnyonesHome(t *testing.T) {
	// A build has no user session. It must be able to rehearse the launch under
	// the runtime PATH while giving the probe a home that is not somebody's, and
	// the probe must actually receive what it was handed - otherwise "throwaway"
	// is a comment rather than a fact.
	script := `#!/bin/sh
if [ "$HOME" != "` + "__HOME__" + `" ]; then
	echo "muse-core: wrong home" >&2
	exit 78
fi
echo "muse-core 0.1.0 protocol 1"
`
	dir := launcherTree(t, script)
	throwaway := filepath.Join(t.TempDir(), "build-probe-home")
	if err := os.MkdirAll(throwaway, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// The real launcher cannot know a temp path in advance, so write it in now.
	entry := filepath.Join(dir, "bin", "muse-core")
	if err := os.WriteFile(entry, []byte(strings.ReplaceAll(script, "__HOME__", throwaway)), 0o755); err != nil {
		t.Fatalf("write launcher: %v", err)
	}

	if _, err := VerifyDirAt(dir, throwaway); err != nil {
		t.Fatalf("verification with a throwaway home failed: %v", err)
	}
	// And the home is not decorative: a different one is a different result.
	if _, err := VerifyDirAt(dir, filepath.Join(t.TempDir(), "other")); err == nil {
		t.Fatal("the probe accepted a home it was not built for, so HOME is not being passed")
	}
}
