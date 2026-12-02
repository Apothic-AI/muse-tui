package ui

// The install record's three facts and their three remedies (swarm-h8tp, after
// lifecycle's split): a record from a newer app, a record from an older one, and a
// damaged record are different things, and so is a file nobody could read.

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

// Three facts, three sentences, because the safe recovery differs: a newer record
// means update the app and must never be cleared; an older one means starting over
// is safe; damage is neither and starts over only when the person says so.
func TestTheRecordFactDecidesTheRemedy(t *testing.T) {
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
			name:     "a newer record",
			content:  valid(99),
			want:     []string{"newer Muse", "record version 99", "this build reads 1"},
			unwanted: []string{"start the install over"},
		},
		{
			name:     "an older record",
			content:  valid(0),
			want:     []string{"older Muse", "record version 0", "start the install over"},
			unwanted: []string{"update the app"},
		},
		{
			name:     "a damaged record",
			content:  "{not json",
			want:     []string{"is damaged", "start the install over"},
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

// An unreadable file is ErrCorrupt and neither of the other two: the bytes were
// never seen, so nothing here offers to delete them.
func TestAnUnreadableRecordIsNotDamageAndNotAVersion(t *testing.T) {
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
	for _, unwanted := range []string{"is damaged", "start the install over", "delete"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("an unreadable record is reported as %q:\n%s", unwanted, body)
		}
	}
}

// Neither a version mismatch nor damage is a fresh start: the record on disk is
// byte-identical after the screen has looked at it.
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
