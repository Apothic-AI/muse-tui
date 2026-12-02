package ui

// Self-tests for the one golden recorder (swarm-erj.55). Each of these names a rule
// the old four recorders disagreed about, so the rule is a test and not a comment.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestGoldenFlagTakesExactlyTwoSpellings(t *testing.T) {
	for _, tc := range []struct {
		when string
		want goldenMode
		err  bool
	}{
		{"", goldenCompare, false},
		{"1", goldenWrite, false},
		{"0", 0, true},
		{"true", 0, true},
		{"-f", 0, true},
		{" 1", 0, true},
	} {
		got, err := parseGoldenMode(tc.when)
		if tc.err {
			if err == nil {
				t.Errorf("UPDATE_GOLDEN=%q was accepted as %v; it must be refused", tc.when, got)
				continue
			}
			if !strings.Contains(err.Error(), tc.when) || !strings.Contains(err.Error(), "\"1\"") {
				t.Errorf("UPDATE_GOLDEN=%q: the refusal must name the value and the legal ones: %v", tc.when, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("UPDATE_GOLDEN=%q: %v", tc.when, err)
			continue
		}
		if got != tc.want {
			t.Errorf("UPDATE_GOLDEN=%q: got %v, want %v", tc.when, got, tc.want)
		}
	}
}

func TestGoldenPathKeepsTheTierInTheDirectory(t *testing.T) {
	path, err := goldenPath(Tier256, "devices-loading")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("testdata", "256", "devices-loading.golden"); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	for _, name := range []string{"", "surfaces/devices", "..", "."} {
		if _, err := goldenPath(TierMono, name); err == nil {
			t.Errorf("name %q was accepted; a name is one segment and cannot be empty", name)
		}
	}
}

func TestRecordFrameReportsWhatItWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "256", "frame.golden")
	header := goldenHeader(Tier256, 80)
	record := func(text string) string {
		t.Helper()
		report, err := recordFrame(goldenWrite, path, header, text, 80)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}

	report := record("one\ntwo\n")
	for _, want := range []string{path, "3 lines", "tier=256 width=80", "none (new file)"} {
		if !strings.Contains(report, want) {
			t.Errorf("the write report does not say %q: %q", want, report)
		}
	}
	have, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := header + "\n" + "one\ntwo\n"; string(have) != want {
		t.Fatalf("file = %q, want %q", have, want)
	}
	if again := record("one\ntwo\n"); !strings.Contains(again, "identical") {
		t.Errorf("rewriting an unchanged frame does not say so: %q", again)
	}
	if changed := record("one\nthree\n"); !strings.Contains(changed, "different") {
		t.Errorf("overwriting a changed frame does not say so: %q", changed)
	}
}

func TestRecordFrameRefusesAFrameWiderThanItClaims(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mono", "wide.golden")
	if _, err := recordFrame(goldenWrite, path, goldenHeader(TierMono, 5), "abcdef\n", 5); err == nil {
		t.Fatal("an over-wide frame was recorded")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused frame left a file behind: %v", err)
	}
}

func TestTheTierPinsTheColourProfile(t *testing.T) {
	before := lipgloss.ColorProfile()
	plain := func(Tokens, Glyphs, Motion) []string { return []string{"plain"} }
	styled := func(tk Tokens, _ Glyphs, _ Motion) []string {
		return []string{tk.Style(RoleAccent).Render("accent")}
	}

	mono := renderGoldenFrame(t, TierMono, 80, styled)
	if strings.ContainsRune(mono, 0x1b) {
		t.Fatalf("a mono frame carried an escape: %q", mono)
	}
	rich := renderGoldenFrame(t, Tier256, 80, styled)
	if !strings.ContainsRune(rich, 0x1b) {
		t.Fatalf("a 256 frame carried no escape, so the tier never reached the renderer: %q", rich)
	}
	if mono == rich {
		t.Fatal("mono and 256 rendered the same bytes for a styled frame")
	}
	if got := renderGoldenFrame(t, TierMono, 80, plain); got != "plain\n" {
		t.Fatalf("a plain frame = %q, want %q", got, "plain\n")
	}
	if renderGoldenFrame(t, TierMono, 80, styled) != mono {
		t.Fatal("two renders in one process differ, so the frame is not deterministic")
	}
	if after := lipgloss.ColorProfile(); after != before {
		t.Fatalf("the colour profile leaked out of the recorder: %v -> %v", before, after)
	}
}

// -- the caller guard's own tests (swarm-z4qj) ------------------------------

// TestTheCallerGuardNamesAFrameNoTestDraws is the guard's red proof, run on a
// throwaway tree: a frame in a tier directory that nothing drew is named, with the
// path, the tier count it claimed and both remedies. Without this, the guard's only
// evidence would be whatever the real tree happens to contain.
func TestTheCallerGuardNamesAFrameNoTestDraws(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		filepath.Join("256", "drawn.golden"),
		filepath.Join("256", "orphan.golden"),
		filepath.Join("16", "orphan.golden"),
		filepath.Join("mono", "orphan.golden"),
		filepath.Join("truecolor", "orphan.golden"),
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("# golden\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	drawn := map[string]bool{filepath.ToSlash(filepath.Join(root, "256", "drawn.golden")): true}
	problems, err := goldenOrphanProblems(root, func(p string) bool { return drawn[p] })
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 4 {
		t.Fatalf("want 4 orphans reported, got %d: %v", len(problems), problems)
	}
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"orphan.golden", "recorded at 4 of 4 tiers", "wire it", "delete it"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the guard's message does not say %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "drawn.golden") {
		t.Errorf("the guard reported a frame a test drew:\n%s", joined)
	}
}

// TestTheCallerGuardWaitsForAFullRun: a filtered run draws only what ran, and a
// recording run is writing rather than verifying. Judging callers in either state
// would report every other frame as an orphan.
func TestTheCallerGuardWaitsForAFullRun(t *testing.T) {
	cases := []struct {
		update string
		args   []string
		want   bool
	}{
		{"", []string{"-test.paniconexit0"}, true},
		{"1", []string{"-test.paniconexit0"}, false},
		{"", []string{"-test.run=TestThing"}, false},
		{"", []string{"-test.run="}, true},
		{"", []string{"-test.skip=TestSlow"}, false},
	}
	for _, tc := range cases {
		if got := goldenCallerGuardApplies(tc.update, tc.args); got != tc.want {
			t.Errorf("update=%q args=%v: applies=%v, want %v", tc.update, tc.args, got, tc.want)
		}
	}
}
