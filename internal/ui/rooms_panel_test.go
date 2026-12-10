package ui

// Each row has to state which branch it took. An empty value column would read as
// "nothing here" whether the answer was unset, absent or merely unreadable, so
// every case asserts on the text rather than on emptiness.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIdentityNamesThePinWhenSet(t *testing.T) {
	t.Setenv("PI_ROOMS_NAME", "qwen4-vast-leader")
	line := identityField()
	if line.text != "qwen4-vast-leader" {
		t.Fatalf("want the pinned name, got %q", line.text)
	}
}

func TestIdentitySaysUnsetRatherThanBlank(t *testing.T) {
	t.Setenv("PI_ROOMS_NAME", "")
	line := identityField()
	if line.text == "" {
		t.Fatal("an unset identity must be stated, not left blank")
	}
	for _, needle := range []string{"unset", "cwd+pid"} {
		if !strings.Contains(line.text, needle) {
			t.Fatalf("want %q in %q", needle, line.text)
		}
	}
}

func TestStoreReportsTheDefaultRoot(t *testing.T) {
	t.Setenv("PI_ROOMS_DIR", "")
	t.Setenv("HOME", t.TempDir())
	line := storeField()
	// The row abbreviates the home prefix, so the assertion follows the abbreviation.
	want := "~/.pi/agent/rooms"
	if !strings.Contains(line.text, want) {
		t.Fatalf("want %q named in %q", want, line.text)
	}
	if !strings.Contains(line.text, "absent") {
		t.Fatalf("a missing store must be named as absent: %q", line.text)
	}
}

func TestStoreMarksAnOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_ROOMS_DIR", dir)
	line := storeField()
	if !strings.Contains(line.text, dir) || !strings.Contains(line.text, "override") {
		t.Fatalf("want the override named and marked: %q", line.text)
	}
}

func TestStoreSeparatesAbsentFromNotADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rooms")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_ROOMS_DIR", file)
	line := storeField()
	if !strings.Contains(line.text, "not a directory") {
		t.Fatalf("want the distinction stated: %q", line.text)
	}
}

func TestTheRowsReachTheDevicesPanel(t *testing.T) {
	// Positive control that the rows are wired into the panel and not merely
	// defined. A row that exists but is never appended reads exactly like one that
	// is missing once the frame is drawn.
	t.Setenv("PI_ROOMS_NAME", "qwen4-vast-leader")
	s := &Surfaces{}
	lines := s.devicesLines(surface{id: SurfaceDevices, title: "Devices"})
	found := false
	for _, line := range lines {
		if strings.Contains(line.text, "qwen4-vast-leader") {
			found = true
		}
	}
	if !found {
		t.Fatal("the identity row must appear in the Devices panel")
	}
}
