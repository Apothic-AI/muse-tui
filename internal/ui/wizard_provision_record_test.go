package ui

// The install record's three facts and their remedies (swarm-h8tp, swarm-ca6x).
//
// A record from a newer app, a record from an older one, a damaged record and a file
// nobody could read are four different things, and the safe recovery differs. What
// no longer happens here is a hand-typed action: a remedy's label and its kind are
// two facts that must agree, and the only way to keep them agreeing is to stop
// writing labels at the call site. Until provision's catalogue carries a
// journal-fault entry, the screens describe the recovery in words and offer no
// button at all - which is honest, where a button that deletes the wrong thing is
// not.

import (
	"os"
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// recordScreen opens S2 against a state root holding content.
func recordScreen(t *testing.T, content string) Model {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(provision.Path(dir), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	m := launchModel(t, "real", false)
	m.stateDir = dir
	m.openWizard(wizard.Provision)
	m.enterProvision()
	return m
}

// recordPlain is the frame as plain text.
func recordPlain(m Model) string {
	return squash(plain(strings.Join(m.provisionFrame(), "\n")))
}

// The fact decides the sentence, and the sentence names the numbers a person needs.
func TestTheRecordFactDecidesTheSentence(t *testing.T) {
	valid := func(version int) string {
		return `{"version":` + itoaPlain(version) + `,"complete":false,"records":[{"step":"P1 preflight","status":"done"}]}`
	}
	cases := []struct {
		name     string
		content  string
		want     []string
		unwanted []string
	}{
		{
			name:    "a newer record",
			content: valid(99),
			want: []string{
				"newer Muse", "record version 99", "this build reads 1",
				"Update the app", "nothing on disk has been changed",
			},
		},
		{
			name:    "an older record",
			content: valid(0),
			want: []string{
				"older Muse", "record version 0", "this build reads 1",
				"Starting over writes a new record", "nothing on disk has been changed",
			},
			unwanted: []string{"Update the app"},
		},
		{
			name:     "a damaged record",
			content:  "{not json",
			want:     []string{"is damaged", "Starting over writes a new record"},
			unwanted: []string{"newer Muse", "older Muse"},
		},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			m := recordScreen(t, c.content)
			if m.provFailure == nil {
				t.Fatal("no failure for a record that cannot be used")
			}
			body := recordPlain(m)
			for _, want := range c.want {
				if !strings.Contains(body, want) {
					t.Fatalf("the screen does not say %q:\n%s", want, body)
				}
			}
			for _, unwanted := range c.unwanted {
				if strings.Contains(body, unwanted) {
					t.Fatalf("the screen offers %q for the wrong cause:\n%s", unwanted, body)
				}
			}
		})
	}
}

// An unreadable file is ErrCorrupt and neither damage nor a version: the bytes were
// never seen, so nothing offers to delete them. The sentence names the file.

func TestAnUnreadableRecordNamesTheFileAndOffersNoDeletion(t *testing.T) {
	dir := t.TempDir()
	path := provision.Path(dir)
	if err := os.WriteFile(path, []byte(`{"version":1,"complete":false,"records":[]}`), 0o600); err != nil {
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
	m.stateDir = dir
	m.openWizard(wizard.Provision)
	m.enterProvision()
	body := recordPlain(m)
	if !strings.Contains(body, "could not be read") {
		t.Fatalf("the unreadable screen does not say what happened:\n%s", body)
	}
	// The path is drawn (it is wrapped at 80 columns, so the file name is checked as
	// the fragment that survives): a person checking permissions needs the location.
	if !strings.Contains(body, "It is at /tmp/") {
		t.Fatalf("the unreadable screen does not name the file:\n%s", body)
	}
	for _, unwanted := range []string{"is damaged", "delete", "Starting over"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("an unreadable record is reported as %q:\n%s", unwanted, body)
		}
	}
}

// Neither a version mismatch nor damage is a fresh start: the record is byte
// identical after the screen has looked at it.
func TestLookingAtABadRecordChangesNothingOnDisk(t *testing.T) {
	for _, content := range []string{"{not json", `{"version":99,"complete":false,"records":[]}`} {
		dir := t.TempDir()
		path := provision.Path(dir)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		m := launchModel(t, "real", false)
		m.stateDir = dir
		m.openWizard(wizard.Provision)
		m.enterProvision()
		_ = m.provisionFrame()
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("the record disappeared after the screen read it: %v", err)
		}
		if string(before) != string(after) {
			t.Fatalf("the record changed while the screen read it:\nbefore %s\nafter  %s", before, after)
		}
	}
}

// NO SCREEN TYPES A REMEDY LABEL (swarm-ca6x, testing.md rule 10).
//
// A remedy's label and its kind are two facts, and a hand-written label can describe
// an effect its kind does not have - which is how "start the install over" ended up
// wired to an action that deletes a download cache entry. The way to make that class
// of defect impossible rather than fixed is for the label to come from the catalogue
// with the kind. Until the catalogue carries a journal fault, no screen may construct
// a Remedy at all, and this scan says so by reading the source.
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
		text := string(src)
		for i, line := range strings.Split(text, "\n") {
			if !strings.Contains(line, "provision.Remedy{") && !strings.Contains(line, "Remedy{Label") {
				continue
			}
			t.Errorf("%s:%d constructs a remedy; take the label from the catalogue so it cannot "+
				"describe an effect its kind does not have:\n\t%s", name, i+1, strings.TrimSpace(line))
		}
	}
	if scanned == 0 {
		t.Fatal("no source was scanned; the guard would pass on nothing")
	}
	// Anti-vacuity: the catalogue itself does construct remedies, and it is not a
	// screen, so the scan's shape is "screens must not", not "nobody may".
	dir := "../provision"
	cat, err := os.ReadFile(dir + "/failure.go")
	if err != nil {
		t.Fatalf("cannot read the catalogue: %v", err)
	}
	if !strings.Contains(string(cat), "Remedy{") {
		t.Fatal("the catalogue constructs no remedies, so the scan proves nothing")
	}
}
