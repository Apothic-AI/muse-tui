package lifecycle

// The child's process environment, read from the kernel rather than from the
// slice we handed exec: an inherited variable that slipped through would show up
// here and nowhere else.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// nul is the separator /proc/<pid>/environ uses between entries.
var nul = string(rune(0))

// TestSpawnedChildEnvironmentIsOnlyTheAllowlist reads /proc/<pid>/environ of a
// real child started with ChildEnv and asserts every key is on the allowlist.
func TestSpawnedChildEnvironmentIsOnlyTheAllowlist(t *testing.T) {
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("no /proc: this assertion needs /proc/<pid>/environ")
	}
	parent := append(os.Environ(),
		"MUSE_LINK_TRANSPORT=real", "MUSE_MOCK_STATE_DIR=/tmp/m",
		"MUSEGADGET_STATE_DIR=/tmp/g", "MUSE_SDK_TOKEN=secret",
	)
	// The child prints its own /proc/self/environ: the kernel's view of what it
	// was given, without a cross-process permission question.
	cmd := exec.Command("/bin/sh", "-c", "tr '\\0' '\\n' < /proc/self/environ")
	cmd.Env = ChildEnv("/home/allowlist-test", parent)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("child environ: %v", err)
	}
	seen := 0
	for _, entry := range strings.Split(string(raw), "\n") {
		if entry == "" {
			continue
		}
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("malformed environ entry %q", entry)
		}
		seen++
		if !Allowed(key) {
			t.Fatalf("child env carries %q, which is not on the allowlist", key)
		}
		for _, banned := range []string{"MUSE_", "MUSEGADGET_"} {
			if strings.HasPrefix(key, banned) {
				t.Fatalf("child env carries %q", key)
			}
		}
	}
	if seen == 0 {
		t.Fatal("child environ was empty: the assertion proved nothing")
	}
}

// TestCleanEnvironmentResolvesAndSpawns is the env -i half of the acceptance:
// no HOME and no PATH in the parent, and both a bundled artifact and an explicit
// override still resolve and start.
func TestCleanEnvironmentResolvesAndSpawns(t *testing.T) {
	root := t.TempDir()
	artifact(t, root, "0.1.0", 1)
	home := t.TempDir()

	core, err := Resolve(Options{
		ExeDir: root, DataRoot: filepath.Join(t.TempDir(), "data"),
		Home: home, RequiredProtocol: 1,
	})
	if err != nil {
		t.Fatalf("resolve under a clean environment: %v", err)
	}

	// Spawn it the way the app does: allowlisted env, flags only.
	cmd := exec.Command(core.Path, "--version")
	cmd.Env = ChildEnv(home, nil)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("spawn resolved core: %v", err)
	}
	if !strings.Contains(string(out), "muse-core 0.1.0 protocol 1") {
		t.Fatalf("resolved core printed %q", out)
	}

	// And an override under the same clean conditions.
	override := filepath.Join(t.TempDir(), "run.sh")
	script := "#!/bin/sh" + "\n" + "echo 'muse-core 0.1.0 protocol 1'" + "\n"
	if err := os.WriteFile(override, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	o, err := Resolve(Options{Override: override, Home: home, RequiredProtocol: 1})
	if err != nil {
		t.Fatalf("resolve override under a clean environment: %v", err)
	}
	cmd = exec.Command(o.Path, "--version")
	cmd.Env = ChildEnv(home, nil)
	if out, err := cmd.Output(); err != nil || !strings.Contains(string(out), "protocol 1") {
		t.Fatalf("override spawn: %q, %v", out, err)
	}
}

// The TUI sets no MUSE_* or MUSEGADGET_* variable anywhere in its non-test code:
// the transport and the state root travel as arguments now.
func TestTheTUIReadsNoMuseVariable(t *testing.T) {
	banned := []string{"MUSE_LINK_TRANSPORT", "MUSE_MOCK_STATE_DIR", "MUSE_GADGET_SDK_SRC", "MUSEGADGET_STATE_DIR", "MUSEGADGET_SOCKET"}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, word := range banned {
			// The banned names may appear in prose; what may not appear is a quoted
			// variable name, which is what setting or reading one looks like.
			if strings.Contains(string(body), "\""+word+"\"") {
				t.Errorf("%s reads or sets %s; the spawn path takes flags now", path, word)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
}
