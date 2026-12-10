package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAFailedLookupNamesTheMissingThing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cli.ts")
	if err := os.WriteFile(file, []byte("// stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSE_PI_ROOMS_CLI", file)
	t.Setenv("PI_ROOMS_CLI", "")
	t.Setenv("MUSE_NODE", filepath.Join(t.TempDir(), "absent-node"))
	factory, how := piRoomsStreamFactory()
	// MUSE_NODE is an explicit value, so it wins; the absence surfaces later, when the
	// stream is started, rather than being silently answered by a PATH lookup.
	if factory == nil {
		t.Fatal("an explicit MUSE_NODE must not be replaced by a PATH lookup")
	}
	if !strings.Contains(how, "MUSE_NODE") {
		t.Fatalf("the route must be named: %q", how)
	}
}

func TestAPathNodeIsUsedWhenNothingIsOverridden(t *testing.T) {
	t.Setenv("MUSE_NODE", "")
	path, how := nodeInterpreter()
	switch how {
	case "PATH":
		if path == "" {
			t.Fatal("want the located node, got an empty path")
		}
	case "no node found; set MUSE_NODE":
		// Stated rather than guessed, which is the property under test.
	default:
		t.Fatalf("want the route named, got %q", how)
	}
}

func TestAnExplicitNodeBeatsAPATHLookup(t *testing.T) {
	t.Setenv("MUSE_NODE", "/opt/node/bin/node")
	path, how := nodeInterpreter()
	if path != "/opt/node/bin/node" || how != "MUSE_NODE" {
		t.Fatalf("want the override to win: %q / %q", path, how)
	}
}

func TestTheInboxNameIsStated(t *testing.T) {
	t.Setenv("PI_ROOMS_NAME", "qwen4-vast-leader")
	if got := piRoomsIdentity(); got != "qwen4-vast-leader" {
		t.Fatalf("want the pinned name, got %q", got)
	}
	t.Setenv("PI_ROOMS_NAME", "")
	if got := piRoomsIdentity(); got != "muse" {
		t.Fatalf("want the named default, got %q", got)
	}
}

func TestAMissingCLIIsReportedRatherThanGuessed(t *testing.T) {
	t.Setenv("MUSE_PI_ROOMS_CLI", "")
	t.Setenv("PI_ROOMS_CLI", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MUSE_NODE", "/opt/node/bin/node")
	_, how := piRoomsStreamFactory()
	if !strings.Contains(how, "no pi-rooms CLI") && !strings.Contains(how, "default ") {
		t.Fatalf("want the lookup result named: %q", how)
	}
}
