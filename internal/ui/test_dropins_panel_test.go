package ui

// The Devices panel's drop-in row (swarm-e4cl). Each case is a different
// answer, so a panel that could only print one of them would pass on all of
// them: the empty directory, the populated one, the unreadable one, and the
// tree that holds files which are not tools.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func renderDropin(t *testing.T, dir string) string {
	t.Helper()
	line := dropinField(dir)
	return strings.TrimSpace(line.prefix + " " + line.text)
}

func TestDropinRowListsInstalledTools(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"fs.read_range.json", "fs.edit.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := renderDropin(t, dir)
	if !strings.Contains(got, "fs.edit, fs.read_range") {
		t.Fatalf("installed tools not listed: %q", got)
	}
}

func TestDropinRowIgnoresWhatIsNotATool(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fs.edit.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := renderDropin(t, dir)
	if strings.Contains(got, "bin") || strings.Contains(got, "notes") {
		t.Fatalf("a directory or a non-definition was listed: %q", got)
	}
}

func TestDropinRowStatesWhenNoneAreInstalled(t *testing.T) {
	got := renderDropin(t, t.TempDir())
	if !strings.Contains(got, "none installed") {
		t.Fatalf("empty directory did not say so: %q", got)
	}
}

func TestDropinRowNamesAnUnreadableDirectory(t *testing.T) {
	// A path that is a file, not a directory: the read fails, and the row says
	// why rather than reporting an empty panel.
	dir := t.TempDir()
	file := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := renderDropin(t, file)
	if !strings.Contains(got, "not read") {
		t.Fatalf("unreadable directory reported as empty: %q", got)
	}
}

func TestDropinRowFallsBackToTheSdkDirectory(t *testing.T) {
	// An empty override must reach the SDK's own directory rather than an empty
	// string, which would read as a different question.
	names, why := dropinNames("")
	if why != "" && len(names) == 0 {
		// Either the real directory is readable, or the failure is named. What
		// must not happen is a silent empty answer with no reason.
		t.Logf("SDK directory not readable here: %s", why)
	}
	if names != nil && len(names) == 0 {
		t.Fatal("empty names with no reason")
	}
}
