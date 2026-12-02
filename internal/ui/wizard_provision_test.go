package ui

// S2 on screen (docs/design/wizard.md S2; swarm-erj.58). The journal is lifecycle's
// and so are the failure sentences; these tests are about the four things this bead
// owns - the progress row, the slow copy, cancel-as-a-state, and the resume edge -
// plus the rule that progress comes from the journal and never from the clock.

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// journalAt is a journal with the first done steps finished.
func journalAt(done int, status provision.Status, now time.Time) provision.Journal {
	j := provision.NewJournal()
	for i, step := range provision.Steps {
		switch {
		case i < done:
			j.Finish(step, now, "")
		case i == done && status != provision.Pending:
			switch status {
			case provision.Blocked:
				j.Block(step, now, "waiting for the SDK token")
			case provision.Failed:
				j.Fail(step, now, "the download stopped")
			case provision.Running:
				j.Begin(step, now, "")
			}
		}
	}
	return j
}

// The progress row counts finished phases and never advances on elapsed time.
func TestProvisionProgressComesFromTheJournal(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	now := fixedNow()
	body := func(done int, elapsed time.Duration) string {
		return squash(plain(strings.Join(WizardProvisionScreen(tok, g, mo, 80, ProvisionScreen{
			Journal: journalAt(done, provision.Pending, now), Elapsed: elapsed,
		}), "\n")))
	}
	early := body(3, time.Second)
	late := body(3, 5*time.Minute)
	if !strings.Contains(early, "3/7") {
		t.Fatalf("the progress row does not count finished phases:\n%s", early)
	}
	if strings.Contains(early, "%") || strings.Contains(late, "%") {
		t.Fatal("the progress row shows a percentage")
	}
	if !strings.Contains(early, strings.Fields(early)[1]) || early != late {
		// The only difference five minutes may make is the slow line, which lives in
		// the wait row; the count and the rows are the journal's.
		if !strings.Contains(late, "3/7") {
			t.Fatalf("the count changed with the clock:\n%s", late)
		}
	}
}

// Every journal state has its own screen, and none of them is a blank pane.
func TestProvisionScreensForEveryJournalState(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	now := fixedNow()
	cases := []struct {
		name string
		m    Model
		want string
	}{
		{"in progress", provModel(t, journalAt(3, provision.Running, now), false, false), "3/7"},
		{"blocked on the token", provModel(t, journalAt(3, provision.Blocked, now), false, false), "waiting for your SDK token"},
		{"stopped by the person", provModel(t, journalAt(3, provision.Pending, now), true, false), "stopped after 3 of 7 phases"},
		{"empty record", provModel(t, provision.Journal{}, false, false), "no phases"},
	}
	for _, c := range cases {
		body := squash(plain(strings.Join(c.m.provisionFrame(), "\n")))
		if !strings.Contains(body, c.want) {
			t.Fatalf("%s: the screen does not say %q:\n%s", c.name, c.want, body)
		}
	}
	// And the failure screen carries the catalogue's sentence with its actions.
	failure := provision.FailureFor(provision.NoNetwork, "")
	frame := squash(plain(strings.Join(WizardProvisionFailureScreen(tok, g, mo, 80, failure, false), "\n")))
	if !strings.Contains(frame, squash(failure.Sentence)) {
		t.Fatalf("the failure screen does not carry %q:\n%s", failure.Sentence, frame)
	}
	if len(failure.Remedies) > 0 && !strings.Contains(frame, failure.Remedies[0].Label) {
		t.Fatalf("the failure screen does not offer the first remedy:\n%s", frame)
	}
}

// provModel is a model at S2 with a journal already loaded.
func provModel(t *testing.T, journal provision.Journal, stopped, failure bool) Model {
	t.Helper()
	m := launchModel(t, "real", false)
	m.stateDir = "/home/vici/.local/state/muse"
	m.provJournal = journal
	m.provStopped = stopped
	m.provStarted = fixedNow()
	if failure {
		m.provFailure = &provision.Failure{Sentence: "the record could not be read"}
	}
	m.openWizard(wizard.Provision)
	return m
}

// Cancel is a state: the phases that finished stay finished, and resume continues
// at the first incomplete one rather than starting over.
func TestCancelKeepsThePhasesAndResumesAtTheFirstIncomplete(t *testing.T) {
	dir := t.TempDir()
	now := fixedNow()
	journal := journalAt(3, provision.Running, now)
	if err := provision.Save(dir, journal); err != nil {
		t.Fatal(err)
	}
	m := launchModel(t, "real", false)
	m.stateDir = dir
	m.openWizard(wizard.Provision)
	m.enterProvision()
	if done, total := m.provJournal.Progress(); done != 3 || total != 7 {
		t.Fatalf("loaded progress %d/%d, want 3/7", done, total)
	}
	// The person stops it.
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if !m.provStopped {
		t.Fatal("esc did not stop the screen")
	}
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if !strings.Contains(body, "stopped after 3 of 7 phases") {
		t.Fatalf("the stopped screen does not say how far it got:\n%s", body)
	}
	// Nothing was un-finished by stopping: the record on disk is untouched.
	onDisk, err := provision.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if done, _ := onDisk.Progress(); done != 3 {
		t.Fatalf("stopping changed the record: %d done", done)
	}
	if next, ok := onDisk.Next(); !ok || next != provision.Steps[3] {
		t.Fatalf("resume would start at %v, want %v", next, provision.Steps[3])
	}
	// And r resumes the screen without touching the journal.
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if m.provStopped {
		t.Fatal("r did not resume")
	}
	if done, _ := m.provJournal.Progress(); done != 3 {
		t.Fatalf("resuming changed the record: %d done", done)
	}
}

// A blocked journal is not a failure: the screen offers the token step, and it does
// not paint a failure notice over a machine that is fine.
func TestBlockedJournalOffersTheTokenStep(t *testing.T) {
	m := provModel(t, journalAt(3, provision.Blocked, fixedNow()), false, false)
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if strings.Contains(strings.ToLower(body), "stop") && !strings.Contains(body, "waiting") {
		t.Fatalf("the blocked screen reads as a stop:\n%s", body)
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.wizard == nil || m.wizard.step != wizard.Token {
		t.Fatalf("enter went to %v, want the token step", m.wizard.step)
	}
}

// A journal that cannot be read is a named failure, never a fresh start.
func TestCorruptJournalIsANamedFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(provision.Path(dir), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := launchModel(t, "real", false)
	m.stateDir = dir
	m.openWizard(wizard.Provision)
	m.enterProvision()
	if m.provFailure == nil {
		t.Fatal("a corrupt journal did not produce a failure")
	}
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if !strings.Contains(body, "could not be read") {
		t.Fatalf("the corrupt-journal screen does not say what happened:\n%s", body)
	}
}

// The mock path stays available while an install runs: a developer is never blocked
// from it by provisioning.
func TestMockPathStaysAvailableDuringAnInstall(t *testing.T) {
	m := provModel(t, journalAt(2, provision.Running, fixedNow()), false, false)
	m.transport = "mock"
	body := strings.ToLower(squash(plain(strings.Join(m.provisionFrame(), "\n"))))
	if !strings.Contains(body, "mock link stays available") {
		t.Fatalf("the mock-path line is missing:\n%s", body)
	}
	if strings.Contains(body, "%") {
		t.Fatal("a mock provisioning frame shows a percentage")
	}
}

// S2 at every tier.
func TestProvisionGoldens(t *testing.T) {
	now := fixedNow()
	fixtures := []struct {
		name string
		draw func(t Tokens, g Glyphs, mo Motion, w int) []string
	}{
		{"provision_phase6", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionScreen(t, g, mo, w, ProvisionScreen{
				Journal: journalAt(3, provision.Running, now), Elapsed: 72 * time.Second,
			})
		}},
		{"provision_slow_phase", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionScreen(t, g, mo, w, ProvisionScreen{
				Journal: journalAt(3, provision.Running, now), Elapsed: 2*time.Minute + 10*time.Second,
			})
		}},
		{"provision_blocked_token", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionBlockedScreen(t, g, mo, w, ProvisionScreen{Journal: journalAt(3, provision.Blocked, now)})
		}},
		{"provision_cancel_stopped_3_of_7", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionStoppedScreen(t, g, mo, w, ProvisionScreen{Journal: journalAt(3, provision.Pending, now)})
		}},
		{"provision_no_network", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionFailureScreen(t, g, mo, w, provision.FailureFor(provision.NoNetwork, ""), false)
		}},
		{"provision_empty_journal", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionEmptyScreen(t, g, mo, w, ProvisionScreen{})
		}},
		{"provision_mock_path", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardProvisionScreen(t, g, mo, w, ProvisionScreen{
				Journal: journalAt(2, provision.Running, now), Elapsed: 30 * time.Second, Mock: true, MockPath: true,
			})
		}},
	}
	for _, tier := range allTiers {
		for _, f := range fixtures {
			f := f
			frame(t, tier, 80, f.name, func(t Tokens, g Glyphs, mo Motion) []string {
				return f.draw(t, g, mo, 80)
			})
		}
	}
}
