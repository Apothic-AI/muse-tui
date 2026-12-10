package ui

// Construction records what the rooms lookup found. The observable is piRoomsWhy:
// it is set on BOTH outcomes, so "no stream" and "nothing looked" never read the same.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConstructionRecordsTheRoomsRoute(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cli.ts")
	if err := os.WriteFile(file, []byte("// stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSE_PI_ROOMS_CLI", file)
	t.Setenv("PI_ROOMS_CLI", "")
	t.Setenv("MUSE_NODE", filepath.Join(t.TempDir(), "absent-node"))
	t.Setenv("PI_ROOMS_NAME", "qwen4-vast-leader")

	m := New(nil, Start{})
	if m.piRoomsWhy == "" {
		t.Fatal("the route must be recorded on success too")
	}
	if m.piRoomsStart == nil {
		t.Fatal("an available factory must be held")
	}
	if !strings.Contains(m.piRoomsWhy, "MUSE_NODE") {
		t.Fatalf("the route must name the interpreter: %q", m.piRoomsWhy)
	}
}

func TestAUnavailableStreamIsStillRecorded(t *testing.T) {
	t.Setenv("MUSE_PI_ROOMS_CLI", filepath.Join(t.TempDir(), "absent.ts"))
	t.Setenv("PI_ROOMS_CLI", "")
	t.Setenv("MUSE_NODE", "/opt/node/bin/node")
	t.Setenv("PI_ROOMS_NAME", "")

	m := New(nil, Start{})
	if m.piRoomsStart != nil {
		t.Fatal("a failed lookup must not hold a factory")
	}
	if m.piRoomsWhy == "" {
		t.Fatal("a failed lookup must say why, so absence is not silent")
	}
}
