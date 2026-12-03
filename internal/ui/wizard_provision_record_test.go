package ui

// The install record's four facts, their sentences and their actions
// (swarm-h8tp -> ca6x -> x1n2).
//
// The catalogue owns the words AND the action: provision.JournalFailureFor returns
// both, with every label produced by RemedyFor(kind), so nothing in this package
// types a label or decides which recovery is safe. These tests hold the screen to
// that: the sentence drawn is the catalogue's, the button's label is the catalogue's,
// and the key the footer names performs exactly the kind the catalogue offered.

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// recordScreen opens S2 against a state root holding content.
func recordScreen(t *testing.T, content string) (Model, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(provision.Path(dir), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	m := launchModel(t, "real", false)
	m = sized(t, m, 100, 30)
	m.stateDir = dir
	m.openWizard(wizard.Provision)
	m.enterProvision()
	return m, dir
}

// recordPlain is the frame as plain text.
func recordPlain(m Model) string {
	return squash(plain(strings.Join(m.provisionFrame(), "\n")))
}

// fragment is the first part of a sentence the frame must carry: wrapping can break
// a sentence across rows, so a whole-sentence match would fail for reasons that have
// nothing to do with the assertion.
func fragment(sentence string) string {
	fields := strings.Fields(sentence)
	if len(fields) <= 4 {
		return strings.Join(fields, " ")
	}
	return strings.Join(fields[:4], " ")
}

// validRecord is a journal of the given version with one finished step.
func validRecord(version int) string {
	return `{"version":` + itoaPlain(version) + `,"complete":false,"records":[{"step":"P1 preflight","status":"done"}]}`
}

// An older and a damaged record: the catalogue's sentence and the catalogue's
// archive button, which the footer names.
func TestTheCatalogueWordsAnOlderOrDamagedRecord(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"an older record", validRecord(0), "older Muse"},
		{"a damaged record", "{not json", "damaged"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			m, dir := recordScreen(t, c.content)
			if m.provFailure == nil {
				t.Fatal("no failure for a record that cannot be used")
			}
			// The catalogue is the source: what it says is what the frame must draw.
			catalogue, ok := provision.JournalFailureFor(mustLoadError(t, dir))
			if !ok {
				t.Fatal("the catalogue did not recognise a journal fault")
			}
			body := recordPlain(m)
			if !strings.Contains(body, fragment(catalogue.Sentence)) {
				t.Fatalf("the frame does not carry the catalogue's sentence %q:\n%s", catalogue.Sentence, body)
			}
			if !strings.Contains(body, c.want) {
				t.Fatalf("the frame does not say %q:\n%s", c.want, body)
			}
			if len(catalogue.Remedies) == 0 {
				t.Fatal("the catalogue offered no remedy for an older or damaged record")
			}
			// The label is the catalogue's, by construction.
			if !strings.Contains(body, catalogue.Remedies[0].Label) {
				t.Fatalf("the frame does not show the catalogue's label %q:\n%s", catalogue.Remedies[0].Label, body)
			}
			// And the footer names the key that performs that kind.
			if catalogue.Remedies[0].Kind == provision.ResetJournal && !strings.Contains(body, "enter starts over") {
				t.Fatalf("the footer does not name the key for the archive action:\n%s", body)
			}
		})
	}
}

// mustLoadError loads the record and returns the error, which the catalogue reads.
func mustLoadError(t *testing.T, dir string) error {
	t.Helper()
	_, err := provision.Load(dir)
	if err == nil {
		t.Fatal("the record loaded, so there is no fault to classify")
	}
	return err
}

// A newer record now comes from the catalogue like the other three facts: it names
// the two options that exist (install the newer Muse, or start this machine's setup
// over), offers the archive it names, and never says "update the app" - this build has
// no update path. The screen's own override for this case was deleted in the same
// commit that took the catalogue's sentence.
func TestANewerRecordUsesTheCataloguesSentenceAndAction(t *testing.T) {
	m, dir := recordScreen(t, validRecord(99))
	catalogue, ok := provision.JournalFailureFor(mustLoadError(t, dir))
	if !ok {
		t.Fatal("the catalogue did not recognise a newer record")
	}
	body := recordPlain(m)
	for _, want := range []string{"newer Muse", "record version 99", "this build reads 1", "Install the newer Muse"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the frame does not say %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, fragment(catalogue.Sentence)) {
		t.Fatalf("the frame does not carry the catalogue's sentence %q:\n%s", catalogue.Sentence, body)
	}
	if strings.Contains(body, "Update the app") || strings.Contains(body, "update the app") {
		t.Fatalf("the frame promises an update path this build does not have:\n%s", body)
	}
	// The sentence names starting over, so the archive it names is offered and bound.
	if len(catalogue.Remedies) != 1 || catalogue.Remedies[0].Kind != provision.ResetJournal {
		t.Fatalf("the newer record does not offer exactly the archive: %+v", catalogue.Remedies)
	}
	if !strings.Contains(body, catalogue.Remedies[0].Label) {
		t.Fatalf("the frame does not show the catalogue's label %q:\n%s", catalogue.Remedies[0].Label, body)
	}
	if !strings.Contains(body, "enter starts over") {
		t.Fatalf("the footer does not name the key for the archive:\n%s", body)
	}
}

// An unreadable record: the catalogue offers nothing, the screen offers nothing, and
// the file's path is drawn as a fact so a person can look at it.
func TestAnUnreadableRecordOffersNoActionAndNamesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := provision.Path(dir)
	if err := os.WriteFile(path, []byte(validRecord(1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Skipf("cannot make the record unreadable here: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("this account can read a 000 file (root?), so the case cannot be tested")
	}
	m := launchModel(t, "real", false)
	m = sized(t, m, 100, 30)
	m.stateDir = dir
	m.openWizard(wizard.Provision)
	m.enterProvision()
	body := recordPlain(m)
	if !strings.Contains(body, "couldn't be read") {
		t.Fatalf("the frame does not say what happened:\n%s", body)
	}
	if !strings.Contains(body, "provision.json") {
		t.Fatalf("the frame does not name the file:\n%s", body)
	}
	for _, unwanted := range []string{"enter starts over", "damaged", "delete"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("an unreadable record is reported as %q:\n%s", unwanted, body)
		}
	}
}

// Pressing the archive action archives the record and reloads: the record is kept,
// and the screen no longer complains about it.
func TestTheResetActionArchivesAndReloads(t *testing.T) {
	m, dir := recordScreen(t, "{not json")
	if m.provFailure == nil {
		t.Fatal("no failure to act on")
	}
	if _, ok := resetRemedy(*m.provFailure); !ok {
		t.Fatal("a damaged record offered no archive action")
	}
	m, _ = press(t, m, teaKeyEnter())
	if m.provFailure != nil {
		t.Fatalf("the screen still shows a failure after the archive: %v", m.provFailure)
	}
	// The record is gone from its old name, and an archive is on disk.
	if _, err := os.Stat(provision.Path(dir)); !os.IsNotExist(err) {
		t.Fatalf("the record is still at its old path: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	archived := 0
	for _, e := range entries {
		if strings.Contains(e.Name(), ".reset") {
			archived++
		}
	}
	if archived != 1 {
		t.Fatalf("the archive is %d files, want exactly 1 (entries: %v)", archived, entries)
	}
	// Pressing it twice is safe: there is nothing left to archive.
	m, _ = press(t, m, teaKeyEnter())
	if m.provFailure != nil {
		t.Fatalf("a second press produced a failure: %v", m.provFailure)
	}
}

// A remedy's label, its kind and the screen's effect must all agree (swarm-x1n2).
//
// The label cannot disagree with the kind, because the catalogue generates it from the
// kind. So the assertion that catches a wrong wiring is the third leg: the kind the
// catalogue offers for a record fault must be the archive, because the archive is the
// only action this screen performs. Pointing the damaged flow at the cache-entry kind
// (the pre-ca6x wiring) fails HERE, and the message names the disagreement.
func TestEveryJournalRemedyKindMatchesTheScreensAction(t *testing.T) {
	for _, content := range []string{validRecord(0), "{not json", validRecord(99)} {
		m, dir := recordScreen(t, content)
		catalogue, ok := provision.JournalFailureFor(mustLoadError(t, dir))
		if !ok {
			t.Fatal("the catalogue did not recognise a journal fault")
		}
		if len(catalogue.Remedies) != 1 {
			t.Fatalf("%s: the catalogue offers %d remedies; a record fault has one way out",
				content, len(catalogue.Remedies))
		}
		offered := catalogue.Remedies[0]
		if offered.Kind != provision.ResetJournal {
			t.Fatalf("%s: the catalogue offers kind %d (%q), but this screen's only action is "+
				"the archive (%d, %q): the button would say one thing and do another",
				content, int(offered.Kind), offered.Label, int(provision.ResetJournal), provision.KindLabel(provision.ResetJournal))
		}
		if want := provision.KindLabel(offered.Kind); offered.Label != want {
			t.Fatalf("%s: remedy %q has kind %d whose label is %q", content, offered.Label, int(offered.Kind), want)
		}
		// And the screen binds the key only for that kind.
		found, ok := resetRemedy(catalogue)
		if !ok || found.Kind != provision.ResetJournal {
			t.Fatalf("%s: the reset path is unreachable or performs another kind", content)
		}
		if m.provFailure == nil {
			t.Fatal("the screen cleared the failure without being asked")
		}
	}
}

// NO SCREEN TYPES A REMEDY LABEL (swarm-ca6x, testing.md rule 10).
func TestNoScreenTypesARemedyLabel(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	scanned := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		for i, line := range strings.Split(string(src), "\n") {
			// Only a composite literal carrying a label is a hand-typed label; a zero
			// value (provision.Remedy{}) is how a lookup says "no remedy".
			if !strings.Contains(line, "Remedy{Label") && !strings.Contains(line, "Remedy{ Label") {
				continue
			}
			t.Errorf("%s:%d constructs a remedy; take the label from the catalogue so it cannot "+
				"describe an effect its kind does not have:\n\t%s", name, i+1, strings.TrimSpace(line))
		}
	}
	if scanned == 0 {
		t.Fatal("no source was scanned; the guard would pass on nothing")
	}
	cat, err := os.ReadFile("../provision/failure.go")
	if err != nil {
		t.Fatalf("cannot read the catalogue: %v", err)
	}
	if !strings.Contains(string(cat), "Remedy{") {
		t.Fatal("the catalogue constructs no remedies, so the scan proves nothing")
	}
}

// teaKeyEnter is the enter key, so the test does not import bubbletea just for it.
func teaKeyEnter() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyEnter} }

// recordFixtures are the four record facts as frames, recorded at every tier so the
// sentences and their buttons are held to the same rules as every other screen.
func recordFixtures() []wizardFixture {
	return []wizardFixture{
		{"provision_record_older", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			f, _ := provision.JournalFailureFor(&provision.VersionMismatch{Found: 0, Want: 1})
			return WizardProvisionFailureScreen(t, g, mo, w, f, false)
		}},
		{"provision_record_newer", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			f, _ := provision.JournalFailureFor(&provision.VersionMismatch{Found: 99, Want: 1, Newer: true})
			return WizardProvisionFailureScreen(t, g, mo, w, f, false)
		}},
		{"provision_record_damaged", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			f, _ := provision.JournalFailureFor(provision.ErrJournalDamaged)
			return WizardProvisionFailureScreen(t, g, mo, w, f, false)
		}},
		{"provision_record_unreadable", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			// The At form is what fills File; the screen draws it and types nothing.
			f, _ := provision.JournalFailureForAt(provision.ErrCorrupt, "/home/you/.local/state/muse-tui")
			return WizardProvisionFailureScreen(t, g, mo, w, f, false)
		}},
	}
}

// TestWizardRecordGoldens records the four record facts at every tier.
func TestWizardRecordGoldens(t *testing.T) {
	for _, tier := range allTiers {
		for _, f := range recordFixtures() {
			f := f
			frame(t, tier, 80, f.name, func(t Tokens, g Glyphs, mo Motion) []string {
				return f.draw(t, g, mo, 80)
			})
		}
	}
}

// The path is never broken mid-token at any width, and the sentence survives as far
// as the body allows.
//
// This is a measured design decision, not a preference: the catalogue's
// JournalFailureForAt appends " It is at <path>." to the sentence, and at 60 and 40
// columns the wrap breaks that path across rows ("muse-" / "tui/provision.json"), which
// reads as two paths and points at neither. So the screen takes the sentence from
// JournalFailureFor (same class, same action, same labels) and draws the path as one
// middle-clipped row of its own.
func TestTheRecordPathIsNeverBrokenAcrossRows(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	f, ok := provision.JournalFailureForAt(provision.ErrCorrupt, "/home/you/.local/state/muse-tui")
	if !ok {
		t.Fatal("the catalogue did not recognise an unreadable record")
	}
	if strings.Contains(f.Sentence, "It is at") || strings.Contains(f.Sentence, f.File) {
		t.Fatalf("the path is back inside the sentence, so the row below draws it twice: %q", f.Sentence)
	}
	if f.File == "" {
		t.Fatal("the catalogue did not fill File, so the screen has nothing to draw")
	}
	for _, width := range []int{80, 60, 40} {
		rows := WizardProvisionFailureScreen(tok, g, mo, width, f, false)
		body := squash(plain(strings.Join(rows, "\n")))
		if !strings.Contains(body, "couldn't be read") {
			t.Fatalf("width %d: the sentence did not survive:\n%s", width, body)
		}
		// Exactly one row carries the path, and it carries the whole of what was drawn.
		carrying := 0
		for _, row := range rows {
			cell := strings.TrimSpace(plain(row))
			if !strings.Contains(cell, "/home") && !strings.Contains(cell, "provision.json") && !strings.Contains(cell, "state/muse") {
				continue
			}
			carrying++
			if strings.HasSuffix(cell, "muse-") || strings.HasSuffix(cell, "provision.") || strings.HasSuffix(cell, "state/") {
				t.Fatalf("width %d: the path was broken mid-token: %q", width, cell)
			}
		}
		if carrying != 1 {
			t.Fatalf("width %d: the path is drawn on %d rows, want 1:\n%s", width, carrying, body)
		}
	}
}

// A record that parses and lists no phases is DAMAGED, and the screen says so from the
// bytes on disk rather than from a journal a fixture constructed (swarm-9e5v).
//
// provision.Load used to return zero records and no error for this file, which made the
// old "no phases" screen reachable from a model and from nowhere real: a screen a run
// cannot reach is a claim about a machine that does not exist. The rule now lives in
// decode, and this is its screen-side half - same root, same bytes, the damaged screen
// with the catalogue's archive action.
func TestARecordWithNoPhasesIsDamagedOnTheScreen(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(provision.Path(dir), []byte(`{"version":1,"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := launchModel(t, "real", false)
	m = sized(t, m, 100, 40)
	m.SetStateDir(dir)
	m.openWizard(wizard.Provision)
	m.enterProvision()

	if m.provFailure == nil {
		t.Fatalf("a record with no phases produced no failure; the screen would draw progress for a "+
			"journal no run wrote (record at %s)", provision.Path(dir))
	}
	body := recordPlain(m)
	if !strings.Contains(body, "damaged") {
		t.Fatalf("the screen does not call a phase-less record damaged:\n%s", body)
	}
	if !strings.Contains(body, "start the install over") {
		t.Fatalf("the damaged record offers no archive action:\n%s", body)
	}
}
