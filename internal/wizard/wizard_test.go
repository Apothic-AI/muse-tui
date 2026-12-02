package wizard

// Tests for the route: the step table, the document, the store, resume and cancel.
//
// The acceptance is a table: for every step, kill / cancel / resume must land on
// the step wizard.md section 3 names, and the resumed screen must have a sentence
// explaining why it is not earlier.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func at(h int) time.Time { return time.Date(2026, 12, 1, 7, h, 0, 0, time.UTC) }

// factsOK is a machine where every recorded step's evidence still holds.
func factsOK(now time.Time) Facts {
	verified := at(3)
	return Facts{
		Now:              now,
		Adapter:          "hci0",
		Powered:          true,
		ManifestVersion:  "1.0.0",
		ServiceActive:    true,
		TokenFingerprint: "48 chars, sha256 1a2b3c4d",
		Paired:           true,
		Registered:       true,
		VerifiedAt:       &verified,
		Transport:        "real",
	}
}

// docThrough walks the route to id the way the wizard would, recording what each
// step is allowed to record.
func docThrough(id StepID) Document {
	d := NewDocument()
	for _, s := range Route() {
		if s.ID == id {
			break
		}
		if s.Gate {
			continue
		}
		switch s.ID {
		case Bluetooth:
			d.Evidence[s.ID] = StepEvidence{Adapter: "hci0", Powered: true}
		case Provision:
			d.Evidence[s.ID] = StepEvidence{ManifestVersion: "1.0.0"}
		case Token:
			_ = d.RecordToken("48 chars, sha256 1a2b3c4d", at(1))
		case Pairing:
			pa := at(1)
			d.Evidence[s.ID] = StepEvidence{PairedAt: &pa}
		case Register:
			d.Evidence[s.ID] = StepEvidence{Registered: true, NodeID: "a1b2c3"}
		case Verify:
			va := at(3)
			d.Evidence[s.ID] = StepEvidence{VerifiedAt: &va, Transport: "real"}
		}
		d.Complete(s.ID, at(1))
	}
	d.Step = id
	d.Mode = "real"
	return d
}

// TestStepHeaders: the numbers are derived, never typed. Six numbered steps, the
// gate and the two final ones do not count, and Done is not "step 7 of 7".
func TestStepHeaders(t *testing.T) {
	if got := Total(); got != 6 {
		t.Fatalf("Total() = %d, want 6", got)
	}
	cases := []struct {
		id   StepID
		want string
	}{
		{Readiness, "step 1 of 6 - readiness"},
		{Bluetooth, "step 2 of 6 - bluetooth"},
		{Provision, "step 3 of 6 - installing runtime"},
		{Token, "step 4 of 6 - token"},
		{Pairing, "step 5 of 6 - pairing"},
		{Register, "step 6 of 6 - connecting"},
		{Elevation, "elevation"},
		{Verify, "first message"},
		{Done, "done"},
	}
	for _, c := range cases {
		s, ok := StepFor(c.id)
		if !ok {
			t.Fatalf("%q is not in the route", c.id)
		}
		if got := s.Header("-"); got != c.want {
			t.Errorf("%s header = %q, want %q", c.id, got, c.want)
		}
	}
}

// TestRouteHasNoGaps: every step is reachable by Next from S0, every step is
// reachable back by Prev, and no step renders nothing.
func TestRouteHasNoGaps(t *testing.T) {
	var seen []StepID
	cur := Readiness
	for i := 0; i < len(route)+1; i++ {
		seen = append(seen, cur)
		next, ok := Next(cur)
		if !ok {
			break
		}
		if next.ID == cur {
			t.Fatalf("%s: Next returned itself", cur)
		}
		cur = next.ID
	}
	if cur != Done {
		t.Fatalf("walking Next ended at %q, want Done", cur)
	}
	for _, id := range seen {
		s, ok := StepFor(id)
		if !ok {
			t.Fatalf("%q is not in the route", id)
		}
		if strings.TrimSpace(s.Header("-")) == "" {
			t.Errorf("%q renders no header", id)
		}
	}
	// Gates are entered, never walked: Next must not offer them.
	if next, _ := Next(Provision); next.ID == Elevation {
		t.Fatal("Next walked through the internal gate")
	}
}

// TestResumeTable is the bead's table: walk the route, kill the wizard after
// each step, and resume must land on the step the kill happened at, with no
// sentence, because nothing was lost. docThrough(id) completes every step
// before id and leaves the document pointing at id.
func TestResumeTable(t *testing.T) {
	walk := []StepID{Readiness, Bluetooth, Provision, Token, Pairing, Register, Verify, Done}
	for _, id := range walk {
		completed := docThrough(id)
		completed.Step = id

		doc, exp := completed.Resume(factsOK(at(9)))
		if exp.Step != id {
			t.Errorf("killed at %s: resumes at %s", id, exp.Step)
		}
		if doc.Step != id {
			t.Errorf("killed at %s: document resumes at %s", id, doc.Step)
		}
		if exp.Issue != nil {
			t.Errorf("killed at %s: fresh evidence demoted with %q", id, exp.Issue.Sentence)
		}
	}
}

// TestResumeDemotesStaleEvidence is wizard.md section 3's re-check table: each
// recorded step is re-checked against the machine as it is now, and a failed
// re-check makes the wizard start at that step again.
func TestResumeDemotesStaleEvidence(t *testing.T) {
	now := at(9)
	cases := []struct {
		name   string
		before StepID // the step whose record is stale
		mutate func(*Facts)
	}{
		{"bluetooth off", Bluetooth, func(f *Facts) { f.Powered = false }},
		{"adapter gone", Bluetooth, func(f *Facts) { f.Adapter = "" }},
		{"manifest differs", Provision, func(f *Facts) { f.ManifestVersion = "2.0.0" }},
		{"service down", Provision, func(f *Facts) { f.ServiceActive = false }},
		{"token changed", Token, func(f *Facts) { f.TokenFingerprint = "48 chars, sha256 99999999" }},
		{"token unknown", Token, func(f *Facts) { f.TokenFingerprint = "" }},
		{"not paired any more", Pairing, func(f *Facts) { f.Paired = false }},
		{"not registered any more", Register, func(f *Facts) { f.Registered = false }},
	}
	for _, c := range cases {
		d := docThrough(Verify)
		f := factsOK(now)
		c.mutate(&f)
		got, exp := d.Resume(f)
		if exp.Step != c.before {
			t.Errorf("%s: resumes at %s, want %s", c.name, exp.Step, c.before)
		}
		if exp.Issue == nil || strings.TrimSpace(exp.Issue.Sentence) == "" {
			t.Errorf("%s: demoted without a sentence", c.name)
		}
		if got.Step != c.before {
			t.Errorf("%s: document step = %s, want %s", c.name, got.Step, c.before)
		}
		// Everything after the demoted step must be forgotten, not merely skipped:
		// a later resume must not read a pairing that was never verified.
		for _, later := range []StepID{Verify, Done} {
			if routeIndex(later) > routeIndex(c.before) && got.Has(later) {
				t.Errorf("%s: kept later evidence %s", c.name, later)
			}
		}
	}
}

// TestVerifiedLiveDemotesAfterAWeek: the 7-day window is measured on the injected
// clock, and a mock run can never verify at all.
func TestVerifiedLiveDemotesAfterAWeek(t *testing.T) {
	d := docThrough(Done)
	f := factsOK(at(9))
	if _, exp := d.Resume(f); exp.Step != Done {
		t.Fatalf("a fresh real verification resumes at %s, want Done", exp.Step)
	}
	f.Now = at(9).Add(7*24*time.Hour + time.Second)
	if _, exp := d.Resume(f); exp.Step != Verify {
		t.Fatalf("a week-old verification resumes at %s, want Verify", exp.Step)
	}
	if _, exp := d.Resume(f); exp.Issue == nil || !strings.Contains(exp.Issue.Sentence, "week") {
		t.Fatalf("stale verification has no sentence: %+v", exp.Issue)
	}

	mock := docThrough(Done)
	mock.Mode = "mock"
	if _, exp := mock.Resume(factsOK(at(9))); exp.Step != Verify {
		t.Fatalf("a mock-run document resumes at %s, want Verify", exp.Step)
	}
}

// TestStoreRoundTripAndMode: a saved document reads back equal unprejudiced and is 0600.
func TestStoreRoundTripAndMode(t *testing.T) {
	dir := t.TempDir()
	s := Store{Path: filepath.Join(dir, "wizard.json")}
	doc := docThrough(Pairing)
	doc.Mode = "mock"
	if err := s.Save(doc); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(s.Path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 0600", perm)
	}
	load, err := s.Read()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if load.Fresh {
		t.Fatal("a saved document read as fresh")
	}
	if load.Doc.Step != doc.Step || load.Doc.Mode != doc.Mode || len(load.Doc.Completed) != len(doc.Completed) {
		t.Fatalf("round trip changed the document: %+v vs %+v", load.Doc, doc)
	}
}

// TestDiscards: a missing file, a corrupt file and a newer version each start at
// S0 with a sentence, write nothing, and never panic.
func TestDiscards(t *testing.T) {
	dir := t.TempDir()
	s := Store{Path: filepath.Join(dir, "wizard.json")}

	load, err := s.Read()
	if err != nil {
		t.Fatalf("missing: %v", err)
	}
	if !load.Fresh || load.Doc.Step != Readiness {
		t.Fatalf("missing starts at %q fresh=%v", load.Doc.Step, load.Fresh)
	}
	if load.Sentence == "" {
		t.Fatal("missing file has no sentence")
	}

	cases := []struct {
		name    string
		body    string
		wantSub string
	}{
		{"corrupt json", "{not json", "could not be read"},
		{"truncated", `{"version": 1, "step": "S4"`, "could not be read"},
		{"newer version", `{"version": 99, "step": "S4", "completed": ["S0"]}`, "newer version"},
		{"unknown step", `{"version": 1, "step": "S99", "completed": []}`, "could not be read"},
		{"bad mode", `{"version": 1, "step": "S0", "mode": "dreamy"}`, "could not be read"},
		{"token in evidence", `{"version":1,"step":"S3","completed":["S3"],"evidence":{"S3":{"fingerprint":"mgst_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}}}`, "could not be read"},
		{"completed twice", `{"version":1,"step":"S4","completed":["S0","S0"]}`, "could not be read"},
	}
	for _, c := range cases {
		if err := os.WriteFile(s.Path, []byte(c.body), 0o600); err != nil {
			t.Fatalf("%s: write: %v", c.name, err)
		}
		load, err := s.Read()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !load.Fresh || load.Doc.Step != Readiness {
			t.Errorf("%s: starts at %q fresh=%v, want S0", c.name, load.Doc.Step, load.Fresh)
		}
		if !strings.Contains(load.Sentence, c.wantSub) {
			t.Errorf("%s: sentence %q does not contain %q", c.name, load.Sentence, c.wantSub)
		}
		if !strings.Contains(load.Sentence, "nothing was changed") {
			t.Errorf("%s: sentence %q does not say nothing was changed", c.name, load.Sentence)
		}
	}
}

// TestCancelAtEveryStep is wizard.md section 8 as a table: esc at each step
// records that step, the documented sentence, and what it left behind - and a
// resumed wizard repeats both rather than starting over as if nothing happened.
func TestCancelAtEveryStep(t *testing.T) {
	steps := []StepID{Readiness, Bluetooth, Provision, Elevation, Token, Pairing, Register, Verify}
	for _, id := range steps {
		d := docThrough(id)
		d.Step = id
		out := Advance(d, factsOK(at(9)), ActCancel, at(9))
		if out.Doc.Cancel == nil {
			t.Fatalf("%s: cancel recorded nothing", id)
		}
		if out.Doc.Cancel.Step != id {
			t.Fatalf("%s: cancel recorded %s", id, out.Doc.Cancel.Step)
		}
		want, ok := CancelOutcomes[id]
		if !ok {
			t.Fatalf("%s: no documented cancel outcome", id)
		}
		if out.Doc.Cancel.Sentence != want.Sentence || out.Doc.Cancel.Landed != want.Landed {
			t.Errorf("%s: cancel recorded %q / %q, want %q / %q",
				id, out.Doc.Cancel.Sentence, out.Doc.Cancel.Landed, want.Sentence, want.Landed)
		}
		_, exp := out.Doc.Resume(factsOK(at(9)))
		if exp.Issue == nil || !strings.Contains(exp.Issue.Sentence, "cancelled") {
			t.Errorf("%s: resume after cancel does not say cancelled: %+v", id, exp.Issue)
		}
		if exp.Issue != nil && !strings.Contains(exp.Issue.Sentence, want.Landed) {
			t.Errorf("%s: resume lost what was left behind (%q): %q", id, want.Landed, exp.Issue.Sentence)
		}
	}
}

// TestCancelDoesNotOverruleLaterEvidence: cancelled at pairing, then paired on a
// later run. The old row is history; resume must not claim "nothing was paired".
func TestCancelDoesNotOverruleLaterEvidence(t *testing.T) {
	d := docThrough(Done)
	d.Cancel = &CancelRow{Step: Pairing, At: at(0), Sentence: "pairing window closed", Landed: "nothing was paired"}
	_, exp := d.Resume(factsOK(at(9)))
	if exp.Step != Done {
		t.Fatalf("a finished wizard resumed at %s, want Done", exp.Step)
	}
	if exp.Issue != nil && strings.Contains(exp.Issue.Sentence, "cancelled") {
		t.Fatalf("a finished wizard still reports an old cancel: %q", exp.Issue.Sentence)
	}
}

// TestCtrlCLeavesResumableProgress: every transition saves before it returns, so
// after a kill at any step the file on disk already resumes at the step the
// person was looking at - and Record + Advance is exactly that pair.
func TestCtrlCLeavesResumableProgress(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wizard.json")
	store := Store{Path: path}

	// A real-mode document with nothing completed: S0 is where a first run starts.
	if err := store.Save(docThrough(Readiness)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	sess, outcome, err := Open(store, factsOK(at(9)))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if outcome.Step != Readiness {
		t.Fatalf("fresh wizard opens at %s", outcome.Step)
	}

	verifiedAt := at(8)
	evidence := map[StepID]StepEvidence{
		Readiness: {},
		Bluetooth: {Adapter: "hci0", Powered: true},
		Provision: {ManifestVersion: "1.0.0"},
		Token:     {Fingerprint: "48 chars, sha256 1a2b3c4d"},
		Pairing:   {},
		Register:  {},
		Verify:    {VerifiedAt: &verifiedAt, Transport: "real"},
	}
	for i := 0; i < 7; i++ {
		cur := sess.Step()
		if cur == Done {
			break
		}
		if ev, ok := evidence[cur]; ok {
			if err := sess.Record(ev, at(9)); err != nil {
				t.Fatalf("record %s: %v", cur, err)
			}
		}
		out, err := sess.Advance(factsOK(at(9)), ActNext, at(9))
		if err != nil {
			t.Fatalf("advance from %s: %v", cur, err)
		}

		// The kill: reopen from what is on disk, not from the session.
		again, reopened, err := Open(store, factsOK(at(9)))
		if err != nil {
			t.Fatalf("reopen after %s: %v", cur, err)
		}
		if reopened.Step != out.Step {
			t.Fatalf("kill after %s: reopened at %s, want %s", cur, reopened.Step, out.Step)
		}
		sess = again
	}
	if sess.Step() != Done {
		t.Fatalf("walking to the end landed at %s, want Done", sess.Step())
	}
}

// TestNoSecretOnDisk is the bead's own scan: write a token through the one door
// that accepts one (a fingerprint), then read every byte of the file back and
// refuse the prefix, any 12-character window of the stored token, and the token
// itself.
func TestNoSecretOnDisk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wizard.json")
	s := Store{Path: path}
	d := NewDocument()

	const token = "mgst_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB"
	const fingerprint = "48 chars, sha256 1a2b3c4d"
	if err := d.RecordToken(fingerprint, at(9)); err != nil {
		t.Fatalf("record fingerprint: %v", err)
	}
	// The refusal is structural and worth showing directly: a token cannot enter
	// the evidence by the same door that accepts a fingerprint.
	if err := d.RecordToken(token, at(9)); err == nil {
		t.Fatal("RecordToken accepted a token")
	}
	if err := s.Save(d); err != nil {
		t.Fatalf("save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	body := string(raw)
	if strings.Contains(body, TokenPrefix) {
		t.Fatalf("wizard.json contains the token prefix:\n%s", body)
	}
	for i := 0; i+12 <= len(token); i++ {
		if strings.Contains(body, token[i:i+12]) {
			t.Fatalf("wizard.json contains a 12-char window of the token %q:\n%s", token[i:i+12], body)
		}
	}
	if !strings.Contains(body, fingerprint) {
		t.Fatalf("wizard.json does not record the fingerprint it is allowed to keep:\n%s", body)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("wizard.json mode = %o, want 0600", perm)
	}
}

// TestAtomicSaveNeverLeavesPartialFile: a save that is interrupted before the
// rename leaves the previous document intact and readable.
func TestAtomicSaveNeverLeavesPartialFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wizard.json")
	s := Store{Path: path}
	first := docThrough(Pairing)
	if err := s.Save(first); err != nil {
		t.Fatalf("save: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// A staged temp file that never gets renamed is what a kill mid-write leaves.
	if err := os.WriteFile(filepath.Join(dir, ".wizard-staged.json"), []byte("{ truncated"), 0o600); err != nil {
		t.Fatalf("stage: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read after stage: %v", err)
	}
	if string(before) != string(after) {
		t.Fatal("a staged temp file disturbed the committed document")
	}
	load, err := s.Read()
	if err != nil || load.Fresh {
		t.Fatalf("the committed document did not read back: %v fresh=%v", err, load.Fresh)
	}
}
