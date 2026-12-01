package ui

// The named component frames the bead asks for, recorded in mono and 256 at
// 80x24. Each fixture is values in, lines out: the same table the wizard and the
// waiting states will call, so a golden here is a golden of the component and not
// of a screenshot taken somewhere else.
//
// The tier is passed explicitly to Tokens, Glyphs and Motion. Nothing in this
// file reads the environment, so "which tier did go test happen to detect" can
// never decide what a golden contains.
//
// Recording is checkGolden's (width_test.go): UPDATE_GOLDEN=1 writes, unset
// compares. There is one switch, and this file does not add a second.

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// componentFixture is one named frame: plain data, no rendering.
type componentFixture struct {
	name   string
	render func(t Tokens, g Glyphs, mo Motion, width int) []string
}

func componentFixtures() []componentFixture {
	return []componentFixture{
		{"progress_det", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Progress{Phase: "installing musegadget", Done: 6, Total: 9, Elapsed: 72 * time.Second}.Line(t, g, mo, w)}
		}},
		{"progress_indet", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Progress{Phase: "reading Devices", Elapsed: 5 * time.Second, Meanwhile: "esc to leave"}.Line(t, g, mo, w)}
		}},
		{"progress_at_timeout", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{Progress{Phase: "registering as homelink-a1b2c3", Elapsed: 10 * time.Second, Meanwhile: "timed out " + g.Text(GlyphSep) + " r to retry"}.Line(t, g, mo, w)}
		}},
		{"notice_info", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			s, _ := Notice{Class: NoticeInfo, What: "mock link keeps a backlog on disk"}.Line(t, g, w)
			return []string{s}
		}},
		{"notice_attention", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			s, _ := Notice{Class: NoticeAttention, What: "pairing window closed", Do: "r to reopen"}.Line(t, g, w)
			return []string{s}
		}},
		{"notice_failure", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			s, _ := Notice{
				Class: NoticeFailure,
				What:  "pairing failed",
				Why:   "Muse rejected the SDK token",
				Do:    "check it at gadgets.muse.ai, then r to try again",
				Kept:  "nothing was paired",
			}.Line(t, g, w)
			return []string{s}
		}},
		{"empty_chats", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Empty{What: "No chats yet.", Do: "Type a message to start one, or /help for commands."}.Lines(t, g, w)
		}},
		{"empty_devices", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return Empty{What: "No devices linked.", Do: "Press l to link a gadget, or keep using mock link for development."}.Lines(t, g, w)
		}},
		{"tag_mock", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{AppendTag("returned from core", TagMock, t, g, w)}
		}},
		{"tag_restored", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return []string{AppendTag("12 events from an earlier run", TagRestored, t, g, w)}
		}},
		{"wizard_frame_step4", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardStep{
				Number: 4, Total: 6, Name: "token", Link: "unlinked",
				Title: "Paste the SDK token Muse gave you",
				Body: []string{
					"It is 48 characters and starts with mgst_.",
					"The core hands it to the gadget, and keeps no copy.",
					"Nothing is verified here: the check happens at pairing.",
				},
				Slot:   []string{"> token: ****************"},
				Footer: "enter to keep it " + g.Text(GlyphSep) + " esc to go back " + g.Text(GlyphSep) + " ctrl+c to quit",
			}.Frame(t, g, mo, w)
		}},
	}
}

// TestComponentGoldens records and compares the named frames.
func TestComponentGoldens(t *testing.T) {
	for _, f := range componentFixtures() {
		for _, tier := range []Tier{TierMono, Tier256} {
			tok, g, mo := NewTokens(tier, Dark), GlyphsFor(tier), NewMotion(tier, false)
			// Pin the clock: every fixture is frame 0, so a golden cannot depend on
			// when the test ran.
			mo = mo.Tick(fixedNow())
			lines := f.render(tok, g, mo, 80)
			got := strings.Join(lines, "\n")
			for i, ln := range strings.Split(got, "\n") {
				if w := ansi.StringWidth(ln); w > 80 {
					t.Errorf("%s/%v: line %d is %d cells wide", f.name, tier, i, w)
				}
			}
			if tier == TierMono && strings.ContainsRune(got, 0x1b) {
				t.Errorf("%s/mono contains escape sequences", f.name)
			}
			checkGolden(t, filepath.Join("components", f.name+"-"+tier.String()+".golden"), got)
		}
	}
}

// glyphToASCII maps a rendered frame onto the mono tier's form: every glyph in
// the table is replaced by its ASCII fallback. It is the table itself, longest
// form first, so no glyph can be half-replaced and no second list can drift.
func glyphToASCII(s string) string {
	pairs := make([][2]string, 0, len(glyphTable))
	for _, g := range glyphTable {
		if g.Text != "" && g.Text != g.ASCII {
			pairs = append(pairs, [2]string{g.Text, g.ASCII})
		}
	}
	sort.Slice(pairs, func(a, b int) bool { return len(pairs[a][0]) > len(pairs[b][0]) })
	for _, p := range pairs {
		s = strings.ReplaceAll(s, p[0], p[1])
	}
	return s
}

// TestComponentTiersSayTheSameWords: a colour tier differs from mono in styling
// and in glyph form only. Strip the styling, map the glyphs through the table, and
// the frame must be byte-identical to mono - so nothing on a component frame is
// ever carried by colour alone, and the mono tier is not a degraded second
// rendering.
func TestComponentTiersSayTheSameWords(t *testing.T) {
	for _, f := range componentFixtures() {
		mono := ansi.Strip(monoFrame(f))
		for _, tier := range []Tier{Tier16, Tier256, TierTruecolor} {
			rich := ansi.Strip(renderFrame(f, tier))
			if got := glyphToASCII(rich); got != mono {
				t.Errorf("%s/%v is not the mono frame in other glyphs:\n--- got ---\n%s\n--- want ---\n%s", f.name, tier, got, mono)
			}
		}
	}
}

// monoFrame and renderFrame name the two renderings this file compares, so the
// fixture table stays data and the tier stays an argument.
func monoFrame(f componentFixture) string {
	return renderFrame(f, TierMono)
}

func renderFrame(f componentFixture, tier Tier) string {
	tok, g, mo := NewTokens(tier, Dark), GlyphsFor(tier), NewMotion(tier, false)
	mo = mo.Tick(fixedNow())
	return strings.Join(f.render(tok, g, mo, 80), "\n")
}
