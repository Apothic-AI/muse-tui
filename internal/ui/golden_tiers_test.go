package ui

// 16 and truecolor are first-class (swarm-jrbn).
//
// mono became honest when it was asserted (swarm-mueb, .69) and 256 became honest
// when it was recorded (.55). 16 and truecolor had almost no frames, so their
// behaviour was BELIEVED — and the mono work proved that a believed tier hides
// real defects: a rounded composer box, a placeholder ellipsis and U+00B7
// separators all looked fine until a mechanical assertion disagreed.
//
// Two properties make a tier claim mean something:
//
//  1. Coverage: a frame that does not vary by tier is recorded at all four. A tier
//     with no recording is a tier nobody has looked at.
//  2. Parity modulo colour: the four recordings carry the same TEXT. Colour codes
//     may differ (that is what a tier is), but a non-colour byte may not, because
//     that is a layout or wording difference the reader would see as "the app
//     looks different on my terminal".
//
// A frame that legitimately varies says so in its name, as "-pertier-<reason>", so
// a difference is documented rather than tolerated.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The tier list is tier_view_test.go's allTiers: one definition of "every tier
// the app can resolve", so a fifth tier cannot be added in one place and missed
// in another.

// parityTiers are the tiers whose frames must agree modulo colour. Mono is out of
// the comparison on purpose, not by oversight: mono draws ASCII fallbacks for
// every glyph (swarm-mueb), so its text differs from the colour tiers where a
// glyph appears - "✦" becomes "\*". That difference is deliberate and is asserted
// by the recorder's 0x7F rule instead. Requiring it here would force every frame to
// be named "-pertier-..." for a difference that is already documented once, in
// the glyph table.
var parityTiers = []Tier{Tier16, Tier256, TierTruecolor}

// pendingFourTierCoverage is a RATCHET, not an exemption list.
//
// TARGET REACHED (swarm-erj.71 recorded the last two families): the map is EMPTY.
// The machinery around it stays, on purpose. An empty map means "nothing is owed";
// it must never come to mean "nothing is checked", and the next family that needs
// deferring needs a reviewed home rather than a comment. So the shrink test, the
// rules test and the value-returning decision below all remain, and
// TestTheCoverageDetectorStillTripsWithNoDebt fails if an unlisted family ever
// loses a tier while the list sits empty. A tier nobody recorded is a tier nobody
// looked at, and the whole point of swift-jrbn was that a believed tier hides real
// defects (a rounded composer box, a placeholder ellipsis, U+00B7 separators, all
// of which looked fine). Every entry here is a family whose frames are drawn at
// fewer than four tiers because the TEST THAT DRAWS THEM loops over fewer tiers.
// UPDATE_GOLDEN cannot create them; the owning test must draw them.
//
// The two edges that make it a ratchet rather than a bin of excuses:
//
//   - it cannot GROW silently. A family that is not listed and is not recorded at
//     all four tiers still fails, so adding a two-tier family means editing this
//     map in a reviewed change, which is the point of review.
//   - it must SHRINK. An entry that is no longer needed is a red, not a comment
//     (see TestPendingTierCoverageOnlyShrinks): once the owning bead extends its
//     loop, the recordings appear and the stale entry fails until it is removed.
//
// The owner is required and must name a bead, because "we know" is not
// attributable and a debt without a debtor is how tolerance creeps in.
var pendingFourTierCoverage = map[string]string{
	// The .52 families came off when wizard-ux recorded them at 16 and truecolor
	// (1717af6). shell-devices-failed and shell-devices-loading came off when
	// swarm-erj.71 (surfaces) extended its shell test to all four tiers. Nothing was
	// left behind to excuse either set.
}

// tierVariantReason reports whether a frame name declares a legitimate per-tier
// difference, and why. The reason is required: "-pertier-" alone documents
// nothing, and a marker without a reason is how tolerance creeps in.
func tierVariantReason(name string) (string, bool) {
	const marker = "-pertier-"
	i := strings.Index(name, marker)
	if i < 0 {
		return "", false
	}
	reason := name[i+len(marker):]
	if strings.TrimSpace(reason) == "" {
		return "", false
	}
	return reason, true
}

// frameNamesAt returns the frame names recorded at one tier.
func frameNamesAt(t *testing.T, tier Tier) []string {
	t.Helper()
	dir := filepath.Join("testdata", tier.String())
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("reading %s: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".golden") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".golden"))
	}
	sort.Strings(names)
	return names
}

// tierBody reads one frame's body without its header line.
func tierBody(t *testing.T, tier Tier, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", tier.String(), name+".golden"))
	if err != nil {
		t.Fatalf("%s at %s: %v", name, tier, err)
	}
	text := string(raw)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return text[i+1:]
	}
	return ""
}

// firstDifference reports where two bodies first differ, and which byte it is, so
// a parity failure names the defect instead of printing two walls of text.
func firstDifference(a, b string) (line, column int, got, want string, ok bool) {
	la := strings.Split(a, "\n")
	lb := strings.Split(b, "\n")
	for i := 0; i < len(la) && i < len(lb); i++ {
		if la[i] == lb[i] {
			continue
		}
		ra, rb := []rune(la[i]), []rune(lb[i])
		for j := 0; j < len(ra) && j < len(rb); j++ {
			if ra[j] != rb[j] {
				return i + 1, j + 1, string(ra[j]), string(rb[j]), true
			}
		}
		// One line is a prefix of the other: the difference is the extra runes.
		short, long := ra, rb
		if len(ra) > len(rb) {
			short, long = rb, ra
		}
		return i + 1, len(short) + 1, strings.Join(strings.Fields(string(long[len(short):])), ""), "", true
	}
	if len(la) != len(lb) {
		long, shortLen := la, len(lb)
		if len(la) < len(lb) {
			long, shortLen = lb, len(la)
		}
		return shortLen + 1, 1, long[shortLen], "", true
	}
	return 0, 0, "", "", false
}

// normaliseTierSelfReference cuts the top bar's tier segment: a frame printed at
// 256 says "quality: 256" and one printed at 16 says "quality: 16", and because
// that segment differs in LENGTH the truncation at the end of a narrow line lands
// one column apart. That is the one legitimate text difference between colour
// tiers - a frame honestly reporting which tier drew it - so the segment is cut
// rather than the whole frame being exempted, and every other line stays under
// strict comparison. The recorder already guarantees the claim itself: a frame is
// drawn at exactly the tier it is filed under.
func normaliseTierSelfReference(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if j := strings.Index(line, "quality:"); j >= 0 {
			lines[i] = line[:j] + "quality:<tier>"
		}
	}
	return strings.Join(lines, "\n")
}

// checkParity compares one frame's bodies, modulo colour, and reports the first
// non-colour byte that differs. It is a value-returning function so the rules can
// be proved by a test instead of only exercised by one.
func checkParity(name string, bodies map[Tier]string) error {
	if _, variant := tierVariantReason(name); variant {
		return nil
	}
	var baseline *struct {
		tier Tier
		text string
	}
	for _, tier := range parityTiers {
		body, ok := bodies[tier]
		if !ok {
			continue
		}
		text := normaliseTierSelfReference(ansi.Strip(body))
		if baseline == nil {
			baseline = &struct {
				tier Tier
				text string
			}{tier, text}
			continue
		}
		if text == baseline.text {
			continue
		}
		line, col, got, want, _ := firstDifference(text, baseline.text)
		return fmt.Errorf(
			"%s: %s and %s differ in a non-colour byte at line %d column %d: %q vs %q "+
				"(a tier may change colour, not text; if this frame really varies by tier, name it '%s-pertier-<reason>')",
			name, tier, baseline.tier, line, col, got, want, name)
	}
	return nil
}

// TestEveryTierInvariantFrameIsRecordedAtAllFourTiers is acceptance 1. The 256
// directory is the canonical family list; a name there must exist at the other
// three unless it declares a per-tier variation.
//
// It walks the DISK, so it cannot tell a frame a test draws from one nothing
// draws: a family of orphans recorded at all four tiers satisfies this test as
// well as a live one does, which is how six .58 families stayed in the tree for
// weeks (swarm-z4qj). The caller guard in golden_support_test.go is the other
// half - it fails on any frame no test draws and states how many tiers that
// orphan claimed, so a frame cannot be kept alive by this invariant while
// nothing draws it.
func TestEveryTierInvariantFrameIsRecordedAtAllFourTiers(t *testing.T) {
	names := frameNamesAt(t, Tier256)
	if len(names) == 0 {
		t.Fatal("no frames recorded at 256: the canonical family list is empty")
	}
	for _, name := range names {
		if reason, variant := tierVariantReason(name); variant {
			t.Logf("%s varies by tier: %s", name, reason)
			continue
		}
		owner, missing := fourTierGap(name, func(tier Tier) bool {
			_, err := os.Stat(filepath.Join("testdata", tier.String(), name+".golden"))
			return err == nil
		})
		if owner != "" {
			// One debt line, not one per missing tier: the debt is per family.
			t.Logf("DEBT %s: four-tier coverage owed by %s (target: this list empty before v1)", name, owner)
			continue
		}
		for _, tier := range missing {
			path := filepath.Join("testdata", tier.String(), name+".golden")
			_, statErr := os.Stat(path)
			t.Errorf("%s is not recorded at %s: a tier with no recording is a tier nobody has looked at (%v)",
				name, tier, statErr)
		}
	}
}

// fourTierGap decides one family's four-tier coverage: who owes it, or which tiers
// are missing. It returns values rather than calling t.Errorf so the decision can be
// proved by a test while the debt list is empty — otherwise the only evidence that
// the detector still trips would be whatever the tree happens to contain today.
func fourTierGap(name string, recorded func(Tier) bool) (owner string, missing []Tier) {
	if owner, owed := pendingFourTierCoverage[name]; owed {
		return owner, nil
	}
	for _, tier := range allTiers {
		if !recorded(tier) {
			missing = append(missing, tier)
		}
	}
	return "", missing
}

// TestTheCoverageDetectorStillTripsWithNoDebt is the anti-vacuity check for the
// emptied ratchet. With nothing owed, an unlisted family that loses a tier must
// STILL be a failure: an empty list means "nothing is deferred", never "nothing is
// compared".
func TestTheCoverageDetectorStillTripsWithNoDebt(t *testing.T) {
	if len(pendingFourTierCoverage) != 0 {
		t.Fatalf("this test describes the empty-debt state; the list has %d entries", len(pendingFourTierCoverage))
	}
	none := func(Tier) bool { return false }
	if owner, missing := fourTierGap("status_idle", none); owner != "" || len(missing) != len(allTiers) {
		t.Fatalf("a family missing every tier was not flagged: owner=%q missing=%v", owner, missing)
	}
	onlySixteenMissing := func(tier Tier) bool { return tier != Tier16 }
	owner, missing := fourTierGap("status_idle", onlySixteenMissing)
	if owner != "" {
		t.Fatalf("an unlisted family was treated as owed by %q", owner)
	}
	if len(missing) != 1 || missing[0] != Tier16 {
		t.Fatalf("a family missing only 16 was reported as missing %v", missing)
	}
	all := func(Tier) bool { return true }
	if _, missing := fourTierGap("status_idle", all); len(missing) != 0 {
		t.Fatalf("a fully recorded family was reported missing %v", missing)
	}
}

// TestTierParityModuloColour is acceptance 2 over the recorded frames.
func TestTierParityModuloColour(t *testing.T) {
	names := frameNamesAt(t, Tier256)
	for _, name := range names {
		bodies := map[Tier]string{}
		for _, tier := range allTiers {
			if _, err := os.Stat(filepath.Join("testdata", tier.String(), name+".golden")); err != nil {
				continue // coverage is the previous test's business
			}
			bodies[tier] = tierBody(t, tier, name)
		}
		if err := checkParity(name, bodies); err != nil {
			t.Error(err)
		}
	}
}

// The parity rule has teeth: an unnamed difference is reported with the byte, and
// a named one is not. Proved on synthetic bodies so the assertion cannot pass just
// because today's frames happen to agree.
func TestParityRuleReportsTheByteAndHonoursNamedVariants(t *testing.T) {
	differing := map[Tier]string{
		Tier256: "\x1b[38;5;245mchat\x1b[0m",
		Tier16:  "\x1b[34mchat!\x1b[0m",
	}
	err := checkParity("plain-frame", differing)
	if err == nil {
		t.Fatal("a non-colour difference between two tiers was accepted")
	}
	msg := err.Error()
	for _, want := range []string{"16", "256", "line 1", "column 5", `"!"`, "-pertier-"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the parity failure does not name %q:\n%s", want, msg)
		}
	}

	// Same bytes, different colour codes: that is exactly what a tier may do.
	bothColoured := map[Tier]string{
		Tier256: "\x1b[38;5;245mchat\x1b[0m",
		Tier16:  "\x1b[34mchat\x1b[0m",
	}
	if err := checkParity("plain-frame", bothColoured); err != nil {
		t.Fatalf("colour-only difference was rejected: %v", err)
	}

	// Named variation with a reason is documented, so it is allowed.
	if err := checkParity("tier-swatch-pertier-shows-its-own-palette", differing); err != nil {
		t.Fatalf("a named per-tier frame was rejected: %v", err)
	}
	// A marker with no reason documents nothing, so it is not allowed.
	if reason, ok := tierVariantReason("tier-swatch-pertier-"); ok || reason != "" {
		t.Fatal("the per-tier marker was accepted with an empty reason")
	}
}

// escapeFamilies returns the SGR colour codes a body carries, by family, so the
// assertion is about what the terminal is actually sent rather than about intent.
func escapeFamilies(body string) (basic, palette256, truecolor int) {
	for i := 0; i < len(body); i++ {
		if body[i] != 0x1b || i+1 >= len(body) || body[i+1] != '[' {
			continue
		}
		j := i + 2
		for j < len(body) && (body[j] < '@' || body[j] > '~') {
			j++
		}
		if j >= len(body) {
			break
		}
		seq := body[i+2 : j]
		switch {
		case strings.Contains(seq, "38;2") || strings.Contains(seq, "48;2"):
			truecolor++
		case strings.Contains(seq, "38;5") || strings.Contains(seq, "48;5"):
			palette256++
		case strings.HasSuffix(string(body[j]), "m"):
			if strings.ContainsAny(seq, "0123456789") {
				basic++
			}
		}
		i = j
	}
	return basic, palette256, truecolor
}

// TestFrameEscapesBelongToTheirTierFamily is acceptance 5's companion: the parity
// rule is blind to colour, so the colour itself needs one assertion per family.
//
// The palette is written in 256-colour indices and the truecolor tier reuses them
// (tokens.go: "there is no second hex table to keep in sync"), so a truecolor frame
// carries palette codes rather than 24-bit ones. That is the documented design, and
// this assertion is what will notice if the palette gains hex: a 24-bit code in a
// non-truecolor frame, or a palette code in a frame that claims to be 24-bit, fails
// by name.
func TestFrameEscapesBelongToTheirTierFamily(t *testing.T) {
	names := frameNamesAt(t, Tier256)
	for _, name := range names {
		for _, tier := range allTiers {
			path := filepath.Join("testdata", tier.String(), name+".golden")
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			body := string(raw)
			if i := strings.IndexByte(body, '\n'); i >= 0 {
				body = body[i+1:]
			}
			basic, palette, truec := escapeFamilies(body)
			switch tier {
			case TierMono:
				if basic+palette+truec != 0 || strings.ContainsRune(body, 0x1b) {
					t.Errorf("%s at mono carries an escape sequence: mono is text only", name)
				}
			case Tier16:
				if palette != 0 || truec != 0 {
					t.Errorf("%s at 16 carries %d palette and %d 24-bit codes: a 16-colour terminal gets the base palette, not 256 or truecolor",
						name, palette, truec)
				}
				// Anti-vacuity: "no 256 codes at 16" is trivially true for a frame with
				// no colour at all. If the same frame is coloured at 256, the 16 frame
				// must be coloured too, or the tier is silently degrading to mono.
				if sibling, err := os.ReadFile(filepath.Join("testdata", Tier256.String(), name+".golden")); err == nil {
					if _, sibPalette, _ := escapeFamilies(string(sibling)); sibPalette > 0 && basic == 0 {
						t.Errorf("%s is coloured at 256 but carries no 16-colour code at 16: the 16 tier degraded to plain text", name)
					}
				}
			case Tier256:
				if truec != 0 {
					t.Errorf("%s at 256 carries %d 24-bit codes", name, truec)
				}
			case TierTruecolor:
				// Documented: the palette is 256-based, so truecolor reuses indices.
				if truec != 0 && palette == 0 {
					t.Errorf("%s at truecolor carries only 24-bit codes; the palette is 256-based (see tokens.go colour256)", name)
				}
			}
		}
	}
}

// TestPendingTierCoverageOnlyShrinks is the ratchet's closing edge.
//
// A debt entry is only allowed while it is BOTH attributable and still owed:
//
//   - the owner must name a bead, because "we know" is not attributable;
//   - the family must still exist at 256, or the entry is a ghost;
//   - the family must STILL be missing at least one tier. The moment the owning
//     bead extends its loop, the recordings appear, and this entry becomes a red
//     telling the next person to delete it. That is what stops the list becoming
//     a permanent home for families nobody will ever finish: a ratchet with no
//     closing rule is just tolerance with better manners.
//
// The growing edge is enforced in the coverage test: an unlisted family that is
// not recorded at all four tiers fails there, so the only way onto this list is a
// reviewed edit to the map above.
func TestPendingTierCoverageOnlyShrinks(t *testing.T) {
	recordedAt := func(tier Tier, name string) bool {
		_, err := os.Stat(filepath.Join("testdata", tier.String(), name+".golden"))
		return err == nil
	}
	names := map[string]bool{}
	for _, n := range frameNamesAt(t, Tier256) {
		names[n] = true
	}
	// Bead ids in this space look like swarm-erj.52, swarm-51sj and swarm-njji, so
	// the pattern allows letters, digits, dots and hyphens after the prefix.
	for family, owner := range pendingFourTierCoverage {
		if problem := pendingEntryProblem(family, owner, names[family], func(tier Tier) bool {
			return recordedAt(tier, family)
		}); problem != "" {
			t.Errorf("%s", problem)
		}
	}
}

// beadIDPattern is what an attributable owner looks like. Bead ids in this space
// are swarm-erj.52, swarm-51sj and swarm-njji, so letters, digits, dots and hyphens
// are allowed after the prefix.
var beadIDPattern = regexp.MustCompile("^swarm-[a-z0-9][a-z0-9.-]*$")

// pendingEntryProblem returns what is wrong with one debt entry, or "". It is a
// value-returning function so the closing rules can be proved by a test rather
// than only exercised by whatever the tree happens to contain today.
func pendingEntryProblem(family, owner string, existsAt256 bool, recorded func(Tier) bool) string {
	if !beadIDPattern.MatchString(owner) {
		return family + ": owner " + strconv.Quote(owner) +
			" does not name a bead; a debt without a debtor is how tolerance creeps in"
	}
	if !existsAt256 {
		return family + " is on the pending list but has no frame at 256: a ghost entry must be removed"
	}
	missing := 0
	for _, tier := range allTiers {
		if !recorded(tier) {
			missing++
		}
	}
	if missing == 0 {
		return family + " is now recorded at all four tiers: remove it from pendingFourTierCoverage " +
			"(the list only shrinks - target: empty before v1)"
	}
	return ""
}

// The closing rules have teeth: a stale entry, a ghost and an unattributable owner
// are all reported by name, so the ratchet cannot quietly become a permanent home.
func TestPendingEntryRulesCatchStaleGhostAndUnattributed(t *testing.T) {
	all := func(Tier) bool { return true }
	none := func(Tier) bool { return false }

	stale := pendingEntryProblem("status_idle", "swarm-erj.52", true, all)
	if !strings.Contains(stale, "remove it from pendingFourTierCoverage") {
		t.Fatalf("a fully recorded family was not reported as stale: %q", stale)
	}
	ghost := pendingEntryProblem("no_such_frame", "swarm-erj.52", false, none)
	if !strings.Contains(ghost, "ghost") {
		t.Fatalf("a missing family was not reported as a ghost: %q", ghost)
	}
	unowned := pendingEntryProblem("status_idle", "someone-said-so", true, none)
	if !strings.Contains(unowned, "does not name a bead") {
		t.Fatalf("an unattributable owner was accepted: %q", unowned)
	}
	if ok := pendingEntryProblem("status_idle", "swarm-erj.52", true, none); ok != "" {
		t.Fatalf("a live, attributable, still-owed entry was reported as a problem: %q", ok)
	}
}
