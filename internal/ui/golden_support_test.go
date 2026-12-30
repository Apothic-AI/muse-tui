package ui

// One place a recorded frame lives (swarm-erj.55).
//
// The tree had four recorders: golden in surfaces_test.go, an inline loop in
// TestWaitGolden, an inline loop in TestGoldenChromeAtFourTiers, and checkGolden in
// width_test.go. They disagreed on all three axes that decide what a golden means:
//
//	path      surfaces/ and wait/ and tokens/ embed the directory; checkGolden takes it
//	          from the caller's "components/..." string, so the rule lives at two call
//	          sites and nowhere in the helper.
//	newline   golden writes one and compares with TrimRight("\n"); the others compare
//	          exact bytes. A frame recorded by one and compared by the other differs by
//	          one byte forever, and the diff says only "changed".
//	flag      golden writes when UPDATE_GOLDEN == "1"; the others write when it is merely
//	          non-empty - so "0", which a person types to mean "do not write", writes.
//
// This file is the one recorder. The tier is a required parameter: there is no default,
// no ambient detection, no second spelling for it. A test that cannot name its tier cannot
// record. That is what retires fixture256/loadingModel256: the frame names the tier once,
// at the call site.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/testscratch"
)

// goldenMode is what a run was asked to do with the recordings.
type goldenMode int

const (
	// goldenCompare is the default: read the recording and hold the frame to it.
	goldenCompare goldenMode = iota
	// goldenWrite re-records every frame a run reaches.
	goldenWrite
)

// parseGoldenMode reads UPDATE_GOLDEN. Exactly two values are accepted: "1" writes,
// unset or empty compares. Anything else is refused by name.
//
// The old helpers accepted any non-empty value, so "0" - which a person types to mean
// do not write - wrote, and a run that meant to check a frame re-recorded it instead.
// An escape hatch that silently accepts "0" eventually writes when someone meant to
// check; that is why this returns an error rather than a default.
func parseGoldenMode(when string) (goldenMode, error) {
	switch when {
	case "":
		return goldenCompare, nil
	case "1":
		return goldenWrite, nil
	}
	return goldenCompare, fmt.Errorf(
		"UPDATE_GOLDEN=%q: the only values that mean anything are \"1\" (record) and "+
			"unset or \"\" (compare). Nothing was written and nothing was compared.",
		when)
}

// goldenModeNow is parseGoldenMode over the environment, fatal on a bad value.
func goldenModeNow(t *testing.T) goldenMode {
	t.Helper()
	mode, err := parseGoldenMode(os.Getenv("UPDATE_GOLDEN"))
	if err != nil {
		t.Fatal(err)
	}
	return mode
}

// goldenProfile is the lipgloss colour profile a tier is recorded at.
//
// A tier has to be pinned here or it is not a tier: lipgloss resolves its profile from
// the environment, and under go test stdout is not a terminal, so it resolves to Ascii
// and renders colourless text at every tier. Without this pin "256" and "mono" differ
// only in the glyph table, and a recording whose path says 256 is claiming colour no
// test ever drew. The pin is the reason the mono frame can also be asserted escape-free.
func goldenProfile(tier Tier) termenv.Profile {
	switch tier {
	case TierTruecolor:
		return termenv.TrueColor
	case Tier256:
		return termenv.ANSI256
	case Tier16:
		return termenv.ANSI
	}
	return termenv.Ascii
}

// goldenPath is the one path rule: testdata/<tier>/<name>.golden. The tier is in the
// path so a frame cannot be filed under a tier it was not drawn at, and the name is
// one segment so a caller cannot recreate the old "directory lives in the caller"
// arrangement by hand.
func goldenPath(tier Tier, name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("golden: an unnamed frame")
	}
	if strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		return "", fmt.Errorf("golden name %q: a name is one segment; the tier is the directory", name)
	}
	return filepath.Join("testdata", tier.String(), name+".golden"), nil
}

// goldenHeader is the claim on the first line of every file: which tier drew it and
// how wide the pane was. Reading the file tells you both without reading the test.
func goldenHeader(tier Tier, width int) string {
	return fmt.Sprintf("# golden tier=%s width=%d", tier.String(), width)
}

// checkGoldenWidth is the advertising rule, enforced before a byte is written: a
// recording that claims width N and then holds a line wider than N is lying to its
// own reader, and the lie survives review because nobody measures a text file.
func checkGoldenWidth(body string, width int) error {
	for i, line := range strings.Split(body, "\n") {
		if got := ansi.StringWidth(line); got > width {
			return fmt.Errorf("line %d is %d cells wide, and the frame claims %d: %q",
				i+1, got, width, line)
		}
	}
	return nil
}

// renderGoldenFrame draws one frame at exactly the tier it names, and at no other.
//
// The colour profile is pinned for the duration of the draw and put back afterwards.
// Without the pin a tier is not a tier: lipgloss resolves its profile from the
// environment and under go test stdout is a pipe, so it resolves to Ascii and every
// tier renders colourless text. The pin is also what makes the mono escape assertion
// mean something - mono is proved to carry no escapes, and 256 is proved to carry
// the ones it draws.
func renderGoldenFrame(t *testing.T, tier Tier, width int, draw func(Tokens, Glyphs, Motion) []string) string {
	t.Helper()
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(goldenProfile(tier))
	defer lipgloss.SetColorProfile(previous)

	tokens := NewTokens(tier, Dark)
	glyphs := GlyphsFor(tier)
	motion := NewMotion(tier, false)

	body := strings.Join(draw(tokens, glyphs, motion), "\n")
	if tier == TierMono {
		for i, line := range strings.Split(body, "\n") {
			for _, r := range line {
				if r > 0x7f {
					t.Fatalf("the mono frame draws %q (U+%04X) on line %d: mono is ASCII only, so it needs a fallback", r, r, i+1)
				}
				if r == 0x1b {
					t.Fatalf("the mono frame carries an escape sequence on line %d: %q", i+1, line)
				}
			}
		}
	}
	return body + "\n"
}

// frame records or compares one frame. tier is the tier the frame is drawn at and
// filed under; width is the pane width the frame claims. Both are required: there is
// no default for either, because a golden's whole meaning is "this frame, at this
// tier, in this much room".
func frame(t *testing.T, tier Tier, width int, name string, draw func(Tokens, Glyphs, Motion) []string) {
	t.Helper()
	path, err := goldenPath(tier, name)
	if err != nil {
		t.Fatal(err)
	}
	noteGoldenDrawn(path)
	mode := goldenModeNow(t)
	body := renderGoldenFrame(t, tier, width, draw)
	if mode == goldenWrite {
		if again := renderGoldenFrame(t, tier, width, draw); again != body {
			t.Fatalf("%s: two renders in one process differ, so the frame is not deterministic", path)
		}
	}
	recordGolden(t, mode, path, goldenHeader(tier, width), body, width)
}

// recordGolden is the one writer. It reports on stdout when it writes, because a
// regeneration nobody can see is how a real change arrives disguised as a refresh.
func recordGolden(t *testing.T, mode goldenMode, path, header, body string, width int) {
	t.Helper()
	if _, err := recordFrame(mode, path, header, body, width); err != nil {
		t.Fatal(err)
	}
}

// recordFrame is the filesystem half. It returns an error rather than failing the
// test so that the width refusal can be proved by a test: a frame wider than the pane
// it claims must leave no file behind, and "nothing was written" is only checkable
// when the refusal is a value.
func recordFrame(mode goldenMode, path, header, body string, width int) (string, error) {
	if err := checkGoldenWidth(strings.TrimSuffix(body, "\n"), width); err != nil {
		return "", fmt.Errorf("%s: refusing to record a frame that exceeds the width it claims: %w", path, err)
	}
	want := header + "\n" + body
	previous, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", path, readErr)
	}
	switch mode {
	case goldenWrite:
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		state := "none (new file)"
		if readErr == nil {
			state = "identical"
			if !bytes.Equal(previous, []byte(want)) {
				state = "different"
			}
		}
		report := fmt.Sprintf("golden %s: %d lines, %s, previous content %s",
			path, strings.Count(want, "\n"), header[2:], state)
		fmt.Println(report)
		return report, nil
	case goldenCompare:
		if readErr != nil {
			return "", fmt.Errorf("%s: %w (record it with UPDATE_GOLDEN=1)", path, readErr)
		}
		if !bytes.Equal(previous, []byte(want)) {
			return "", fmt.Errorf("%s: the frame differs. %s", path, goldenDiff(string(previous), want))
		}
		return "", nil
	}
	return "", fmt.Errorf("golden %s: unknown mode %d", path, mode)
}

// goldenDiff names the first place the recording and the frame disagree, so a failure
// is a sentence about a line rather than a wall of bytes.
func goldenDiff(recorded, drawn string) string {
	have := strings.Split(recorded, "\n")
	want := strings.Split(drawn, "\n")
	for i := 0; i < len(have) && i < len(want); i++ {
		if have[i] != want[i] {
			return fmt.Sprintf("first difference at line %d:\n  recorded: %q\n  drawn:    %q",
				i+1, have[i], want[i])
		}
	}
	return fmt.Sprintf("the recording has %d lines and the frame has %d", len(have), len(want))
}

// splitView is a rendered view as frame lines. A View may or may not end in a newline;
// that newline is not part of the frame, so it is removed before splitting.
func splitView(view string) []string {
	return strings.Split(strings.TrimRight(view, "\n"), "\n")
}

// -- every frame must have a caller (swarm-z4qj) ----------------------------
//
// A golden is a recording of something a test draws. The tier invariant walks the
// frames ON DISK, so a frame nobody draws is enforced as if it were coverage: six
// .58 families recorded a screen .58 then replaced, and the invariant held them in
// place for weeks. A rule meant to prove coverage made the absence of coverage
// permanent, because it asked "is every frame at four tiers" and never "is every
// frame drawn at all".
//
// This is the missing question. frame() notes the path it drew; after the whole
// suite has run, TestMain compares the tree against what was drawn and names every
// frame that nothing drew. It is a runtime check on purpose: a name can be built
// ("reply-" + itoa(w) + "x" + itoa(h)) or reached through a fixture table, so a
// grep for the literal would both miss real callers and invent fake ones.

var (
	goldenDrawnMu sync.Mutex
	goldenDrawn   = map[string]bool{}
)

// noteGoldenDrawn records that a test drew this frame in this run.
func noteGoldenDrawn(path string) {
	goldenDrawnMu.Lock()
	defer goldenDrawnMu.Unlock()
	goldenDrawn[filepath.ToSlash(path)] = true
}

// goldenOrphanProblems walks testdata and returns one sentence per frame that no
// test drew. drawn is the set of paths frame() saw.
func goldenOrphanProblems(root string, drawn func(string) bool) ([]string, error) {
	var problems []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".golden") {
			return nil
		}
		rel := filepath.ToSlash(path)
		if drawn(rel) {
			return nil
		}
		// The tier count is part of the message because it is the reason the orphan
		// survived: the tier invariant walks the disk, so a family nobody draws but
		// recorded at every tier passes there as if it were coverage. Reporting the
		// count here is what stops the two rules masking each other.
		tiers := 0
		for _, tier := range allTiers {
			if _, err := os.Stat(filepath.Join(root, tier.String(), d.Name())); err == nil {
				tiers++
			}
		}
		problems = append(problems, fmt.Sprintf(
			"%s is a frame no test draws (recorded at %d of %d tiers, which the tier invariant "+
				"counts as coverage): either wire it with a test that draws that screen, or delete "+
				"it - a golden nothing draws is a screenshot of a screen that does not exist",
			rel, tiers, len(allTiers)))
		return nil
	})
	sort.Strings(problems)
	return problems, err
}

// goldenCallerGuardApplies reports whether this run can judge callers at all. A
// filtered run (-run/-skip) draws only the frames its filter selected, so every
// other frame would look orphaned; a recording run (UPDATE_GOLDEN=1) is writing,
// not verifying.
func goldenCallerGuardApplies(update string, args []string) bool {
	if update != "" {
		return false
	}
	for _, a := range args {
		for _, flag := range []string{"-test.run=", "-test.skip="} {
			if strings.HasPrefix(a, flag) && strings.TrimPrefix(a, flag) != "" {
				return false
			}
		}
	}
	return true
}

// TestMain is where the orphan check runs: it must see the whole suite, not one
// test.
func TestMain(m *testing.M) {
	// The Devices panel's drop-in row reads provision.CommandsDir(), which is
	// /etc/musegadget/commands.d unless MUSEGADGET_COMMANDS_DIR overrides it. That
	// directory is a fact about the machine, not about the code: this host gained
	// 11 drop-ins at 23:16 on 2026-12-10 and four frame tests went red with no code
	// change - measured by stashing the working tree and re-running the same four
	// at HEAD, which fails identically. Pinning it to a path that does not exist
	// gives the row the value every frame was recorded with ("not read: no such
	// file or directory"), so the recordings stay byte-identical and a frame stops
	// asserting a fact about whoever runs it. The readable branches are not lost:
	// test_dropins_panel_test.go holds the installed, empty and non-tool cases and
	// passes each directory explicitly.
	os.Setenv(provision.CommandsDirEnv, filepath.Join(os.TempDir(), "muse-golden-absent-commands.d"))
	// The same pinning, second instance, measured the same day. The Devices panel
	// also draws the ROOMS identity, and identityField() reads PI_ROOMS_NAME from the
	// environment. This lane's shell carries PI_ROOMS_NAME=qwen4-clearing, so four
	// frames went red on "rooms identity qwen4-clearing" against a recorded "rooms
	// identity - unset: derived from cwd+pid" - with no code change, and green again
	// in a shell that does not set it. A frame must not assert who happens to be
	// running it, so the value is pinned here too; empty takes the same branch unset
	// does (identityField trims and tests for ""), and rooms_panel_test.go still
	// drives both branches explicitly.
	os.Setenv(roomsNameEnv, "")
	code := m.Run()
	if code == 0 && goldenCallerGuardApplies(os.Getenv("UPDATE_GOLDEN"), os.Args) {
		problems, err := goldenOrphanProblems("testdata", func(p string) bool {
			goldenDrawnMu.Lock()
			defer goldenDrawnMu.Unlock()
			return goldenDrawn[p]
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "golden caller guard: %v\n", err)
			code = 1
		}
		for _, p := range problems {
			fmt.Fprintf(os.Stderr, "golden caller guard: %s\n", p)
		}
		if len(problems) > 0 {
			code = 1
		}
	}
	// The scratch tree the scripted cores were built into is removed here, not
	// earlier: the cores are built ONCE per test process and shared by every clause,
	// so the tree has to live as long as the process. Before this it was
	// os.MkdirTemp("", "muse-scripted-") and nothing removed it - measured 2026-12-30
	// on vici, 878 such directories held 3,494,535,168 B (3.25 GiB) under the harness
	// TMPDIR, the oldest from 2026-12-01.
	testscratch.Cleanup()
	os.Exit(code)
}
