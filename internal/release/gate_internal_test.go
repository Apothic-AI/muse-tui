package release

// swarm-9q32, the half that cannot be seen from outside: the gate must FAIL CLOSED,
// and it must fail before current is written. A verification that runs after the
// symlink would leave a tree that looks runnable while the build is reporting
// failure - the state where someone retries by hand and gets a different answer.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
)

func TestAFailedVerificationStopsTheBuildBeforeCurrentExists(t *testing.T) {
	original := verifyTree
	verifyTree = func(string, string) (coreinstall.VersionInfo, error) {
		return coreinstall.VersionInfo{}, errors.New("muse-core: this core was built for python 9.9 [reinstall]: probe stub")
	}
	defer func() { verifyTree = original }()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	out := filepath.Join(t.TempDir(), "tree")
	_, err := Build(ctx, Options{ModuleDir: "../..", CoreDir: "../../../muse-core", OutDir: out})
	if err == nil {
		t.Fatal("a tree that failed verification was reported as built")
	}
	if !strings.Contains(err.Error(), "does not verify") || !strings.Contains(err.Error(), "probe stub") {
		t.Errorf("the failure does not carry the verifier's sentence: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(out, CoreDir, CurrentLink)); statErr == nil {
		t.Fatal("current was written before verification: the tree looks runnable while the build reports failure")
	}
}
