package provision

// The acceptance spine (swarm-erj.47).
//
// These are not unit tests for coverage: each one holds a clause of the bead's
// acceptance to an artifact rather than to a claim. The clauses are
//   AC1 resume at the first unfinished step, without redoing a done one;
//   AC2 every failure class has its exact sentence and a wired action;
//   AC3 every offline/partial state is detected, said and repairable;
//   AC4 no failure path can print a Go error, a bare exit code or a traceback;
//   AC5 a step that needs the operator says what to do and what happens next.
//
// Every test is offline and touches only its own temp dir. No gadget, no
// network, no polkit, no root: the remedies are recorded in a fake hand, so a
// test asserts that an action is *wired* without performing one.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// -- a state root of our own ------------------------------------------------

func stateRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir state root: %v", err)
	}
	return root
}

// clock is a fixed, advancing clock so timestamps are assertable.
func clock() func() time.Time {
	base := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	n := 0
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		n++
		return base.Add(time.Duration(n) * time.Second)
	}
}

// -- AC1: the journal is the resume point -----------------------------------

func TestKillingBetweenP2AndP3ResumesAtP3WithoutRedoingP2(t *testing.T) {
	root := stateRoot(t)
	now := clock()

	// First launch: everything works up to and including "P2 core artifact",
	// then the process dies. The crash is simulated the way a real one looks -
	// the journal on disk has P2 done and P3 untouched, because the journal is
	// written per step and not at the end.
	journal := NewJournal()
	for _, step := range []Step{Preflight, CoreArtifact} {
		journal.Begin(step, now(), StepName(step))
		journal.Finish(step, now(), StepName(step))
	}
	if err := Save(root, journal); err != nil {
		t.Fatalf("save journal: %v", err)
	}

	// Second launch: the runner decides where to start from the file, not from
	// a flag and not from a guess.
	loaded, err := Load(root)
	if err != nil {
		t.Fatalf("load journal: %v", err)
	}
	next, more := loaded.Next()
	if !more {
		t.Fatal("Next() said the run was finished after a crash at P3")
	}
	if next != SDKService {
		t.Fatalf("resumed at %q, want %q", next, SDKService)
	}

	// And it does not re-run the done steps: a run whose map records every call
	// must never see P1 or P2 again.
	var ran []Step
	var mu sync.Mutex
	steps := map[Step]StepFunc{}
	for _, step := range Steps {
		step := step
		steps[step] = func(ctx context.Context, report Report) error {
			mu.Lock()
			ran = append(ran, step)
			mu.Unlock()
			return nil
		}
	}
	runner := Runner{StateRoot: root, Steps: steps, Now: clock()}
	result, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !result.Complete {
		t.Fatal("Run did not complete after resuming")
	}

	mu.Lock()
	defer mu.Unlock()
	for _, step := range ran {
		if step == Preflight || step == CoreArtifact {
			t.Fatalf("resumed run re-ran %q, which the journal already had as done", step)
		}
	}
	want := []Step{SDKService, SDKToken, Pairing, PairingAccess, DropinTools, Verify, Finalize}
	if len(ran) != len(want) {
		t.Fatalf("ran %v, want %v", ran, want)
	}
	for i := range want {
		if ran[i] != want[i] {
			t.Fatalf("ran %v, want %v", ran, want)
		}
	}
}

func TestARecordLeftRunningIsResumedAtThatSameStep(t *testing.T) {
	// The crash-inside-a-step case: Begin() is on disk, Finish() never was.
	root := stateRoot(t)
	now := clock()
	journal := NewJournal()
	journal.Begin(Preflight, now(), StepName(Preflight))
	journal.Finish(Preflight, now(), StepName(Preflight))
	journal.Begin(CoreArtifact, now(), StepName(CoreArtifact))
	if err := Save(root, journal); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	next, more := loaded.Next()
	if !more || next != CoreArtifact {
		t.Fatalf("Next() = %q, %v; want %q, true", next, more, CoreArtifact)
	}
	if got := loaded.Status(CoreArtifact); got != Running {
		t.Fatalf("status = %q, want %q", got, Running)
	}
}

func TestAFailureLeavesTheJournalResumableAtTheFailedStep(t *testing.T) {
	root := stateRoot(t)
	boom := fmt.Errorf("%w: dns lookup failed", ErrNoNetwork)
	steps := map[Step]StepFunc{}
	for _, step := range Steps {
		step := step
		steps[step] = func(ctx context.Context, report Report) error {
			if step == SDKService {
				return boom
			}
			return nil
		}
	}

	runner := Runner{StateRoot: root, Steps: steps, Now: clock()}
	result, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned an error for a classified failure: %v", err)
	}
	if result.Complete {
		t.Fatal("a failed run reported Complete")
	}
	if result.Step != SDKService {
		t.Fatalf("stopped at %q, want %q", result.Step, SDKService)
	}
	if result.Failure == nil || result.Failure.Sentence == "" {
		t.Fatalf("no sentence for the failure: %#v", result.Failure)
	}
	// The error is kept for the log and must be the caller's, not a message
	// invented here.
	if !errors.Is(result.Err, ErrNoNetwork) {
		t.Fatalf("Result.Err = %v, want it to wrap ErrNoNetwork", result.Err)
	}

	// Retry resumes at the same step with the earlier ones still done.
	journal, err := Load(root)
	if err != nil {
		t.Fatalf("load after failure: %v", err)
	}
	if got := journal.Status(Preflight); got != Done {
		t.Fatalf("P1 after a failure at P3: %q, want done", got)
	}
	if got := journal.Status(SDKService); got != Failed {
		t.Fatalf("P3 after failing: %q, want failed", got)
	}
	if next, _ := journal.Next(); next != SDKService {
		t.Fatalf("retry would start at %q, want %q", next, SDKService)
	}
}

func TestACancelIsNotAFailureAndKeepsTheStepRunning(t *testing.T) {
	root := stateRoot(t)
	ctx, cancel := context.WithCancel(context.Background())

	started := make(chan struct{})
	steps := map[Step]StepFunc{}
	for _, step := range Steps {
		step := step
		steps[step] = func(c context.Context, report Report) error {
			if step == CoreArtifact {
				close(started)
				<-c.Done() // blocks until the runner notices the cancel
				return c.Err()
			}
			return nil
		}
	}

	runner := Runner{StateRoot: root, Steps: steps, Now: clock()}
	done := make(chan struct{})
	var result Result
	var err error
	go func() {
		defer close(done)
		result, err = runner.Run(ctx)
	}()
	<-started
	cancel()
	<-done

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
	if result.Failure != nil {
		t.Fatalf("a cancel was dressed as a failure: %#v", result.Failure)
	}
	// The step stays running, which is exactly what makes the next launch
	// resume there instead of skipping unfinished work.
	journal, loadErr := Load(root)
	if loadErr != nil {
		t.Fatalf("load after cancel: %v", loadErr)
	}
	if got := journal.Status(CoreArtifact); got != Running {
		t.Fatalf("cancelled step status = %q, want running", got)
	}
}

func TestTheJournalIsWrittenAtomicallyAndNeverLeavesATempFile(t *testing.T) {
	root := stateRoot(t)
	journal := NewJournal()
	journal.Begin(CoreArtifact, clock()(), StepName(CoreArtifact))
	for i := 0; i < 5; i++ {
		if err := Save(root, journal); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read state root: %v", err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if len(names) != 1 || names[0] != JournalName {
		t.Fatalf("state root holds %v, want only %q", names, JournalName)
	}
	info, err := os.Stat(Path(root))
	if err != nil {
		t.Fatalf("stat journal: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("journal mode = %#o, want 0600", perm)
	}
}

func TestACorruptJournalIsAnErrorAndNotASilentFreshStart(t *testing.T) {
	root := stateRoot(t)
	if err := os.WriteFile(Path(root), []byte("{\"version\": 1, \"records\": [ {\"step\": \"P9 invented\"} ]}"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := Load(root)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load error = %v, want ErrCorrupt", err)
	}
}

func TestStepsAreNamedSoAReorderNeverRenamesACompletedOne(t *testing.T) {
	// A reordered run must not lose a completed step: the journal keys on the
	// name, so the record survives and stays done.
	root := stateRoot(t)
	now := clock()
	journal := NewJournal()
	journal.Begin(HalfExtractedSentinelStep(), now(), "sentinel")
	journal.Finish(HalfExtractedSentinelStep(), now(), "sentinel")
	if err := Save(root, journal); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := loaded.Status(HalfExtractedSentinelStep()); got != Done {
		t.Fatalf("status by name = %q, want done", got)
	}
	if loaded.Status(Finalize) != Pending {
		t.Fatal("a done step leaked into an unfinished one")
	}
}

// HalfExtractedSentinelStep picks a step from the middle of the list without
// depending on its index, so this test keeps meaning if the order changes.
func HalfExtractedSentinelStep() Step {
	for _, step := range Steps {
		if step == Verify {
			return step
		}
	}
	return Finalize
}

// -- AC2: one sentence and one wired action per failure class ---------------

// documentedSentences is the catalogue as provisioning.md section 4.3 states
// it. It is written out in full rather than derived from FailureFor, because a
// test that reads the table it is checking cannot fail.
func documentedSentences() map[Class]string {
	return map[Class]string{
		NoNetwork:         "Can't reach the internet to finish setup.",
		PrivilegeDeclined: "Setup needs administrator permission to install the Muse SDK.",
		ChecksumMismatch:  "The downloaded copy of muse-core is damaged.",
		HalfExtracted:     "The app's copy of muse-core is incomplete.",
		BluetoothUnavailable: "This machine has no Bluetooth adapter, " +
			"so it can't connect to a Muse.",
		TokenRejected: "That token isn't a Muse SDK token " +
			"(it should start with mgst_ and be 48 characters).",
		TrustStoreRefused: "Setup refused to continue because this machine's " +
			"CA certificates are not trusted.",
	}
}

func TestEveryFailureClassHasItsExactDocumentedSentence(t *testing.T) {
	want := documentedSentences()
	covered := map[Class]bool{}
	for class, sentence := range want {
		got := FailureFor(class, "").Sentence
		if got != sentence {
			t.Errorf("class %d sentence:\n got: %q\nwant: %q", int(class), got, sentence)
		}
		covered[class] = true
	}
	// The two sentences that interpolate a fact are asserted separately, but
	// they must still exist for every class: a class with no sentence is a
	// class that would be shown as whatever Go printed.
	for class := Class(0); class < classCount; class++ {
		if strings.TrimSpace(FailureFor(class, "").Sentence) == "" {
			t.Errorf("class %d has no sentence", int(class))
		}
	}
	if len(covered) != len(want) {
		t.Fatalf("documented %d classes, asserted %d", len(want), len(covered))
	}
}

func TestTheInterpolatingSentencesQuoteTheFactAndNeverAGuess(t *testing.T) {
	// no space: the sentence carries the two figures, in the document's words.
	noSpace := FailureFor(NoSpace, "200 MB|40 MB").Sentence
	if noSpace != "Not enough free disk space: 200 MB needed, 40 MB free." {
		t.Fatalf("no-space sentence = %q", noSpace)
	}
	// An unknown figure keeps the sentence true rather than printing a zero.
	unknown := FailureFor(NoSpace, "").Sentence
	if !strings.Contains(unknown, "unknown") {
		t.Fatalf("an unknown free space was not admitted: %q", unknown)
	}
	if strings.Contains(unknown, "0 MB free") {
		t.Fatalf("an unknown free space was reported as a zero figure: %q", unknown)
	}

	// service: the unit journal's first line only, never the whole journal.
	service := FailureFor(ServiceWontStart, "unit musegadget.service failed\nsecond line\nthird").Sentence
	if !strings.Contains(service, "failed") || strings.Contains(service, "second line") {
		t.Fatalf("service sentence did not quote exactly the first line: %q", service)
	}
	empty := FailureFor(ServiceWontStart, "").Sentence
	if !strings.Contains(empty, "journal was empty") {
		t.Fatalf("an empty journal was not said plainly: %q", empty)
	}
}

func TestEveryClassOffersAtLeastOneActionAndEveryActionIsApplyable(t *testing.T) {
	hand := &recordingHand{}
	for class := Class(0); class < classCount; class++ {
		failure := FailureFor(class, "")
		// JournalUnusable is the one class allowed to offer nothing: an unreadable
		// record has no honest action, and the assertion below is what keeps that
		// exception from spreading to a class that only LOOKS hopeless.
		if len(failure.Remedies) == 0 {
			if class != JournalUnusable {
				t.Fatalf("class %d offers no action", int(class))
			}
			continue
		}
		for _, remedy := range failure.Remedies {
			if strings.TrimSpace(remedy.Label) == "" {
				t.Errorf("class %d has an unlabelled action", int(class))
			}
			// Wired means Apply reaches the hand, not that a Kind exists.
			hand.reset()
			if err := Apply(remedy.Kind, hand, &fakeContext{}); err != nil {
				t.Errorf("class %d action %q is not wired: %v", int(class), remedy.Label, err)
			}
			if got := hand.calls(); len(got) != 1 || got[0] != remedy.Kind {
				t.Errorf("class %d action %q reached %v, want [%v]",
					int(class), remedy.Label, hand.named(), kindName(remedy.Kind))
			}
		}
	}
}

func TestAnUnwiredActionIsAnErrorAndNotASilentNoop(t *testing.T) {
	// This is the guard that keeps a "wired" claim honest when a Kind is added
	// to the table without a case in Apply.
	if err := Apply(kindCount, &recordingHand{}, &fakeContext{}); err == nil {
		t.Fatal("Apply(kindCount) returned nil: an unwired action looked wired")
	}
}

func TestValidateHoldsTheWholeCatalogueToTheDocument(t *testing.T) {
	if err := Validate(); err != nil {
		t.Fatalf("catalogue is not valid: %v", err)
	}
}

func TestAnUnknownErrorGetsWordsAndKeepsItselfOutOfThem(t *testing.T) {
	secret := errors.New("open /home/someone/.config/x: permission denied")
	got := failureForError(secret)
	if got.Sentence == "" {
		t.Fatal("an unclassified error produced no sentence")
	}
	for _, leak := range []string{"permission denied", "/home/", "open ", "0x"} {
		if strings.Contains(got.Sentence, leak) {
			t.Fatalf("the unknown-error sentence leaks %q: %q", leak, got.Sentence)
		}
	}
	if len(got.Remedies) == 0 {
		t.Fatal("an unknown error offered no action")
	}
}

// -- AC3: every offline and partial state -----------------------------------

func TestEveryOfflineAndPartialStateIsDetectedSaidAndRepairable(t *testing.T) {
	// Each case is a machine that is in exactly that state, and the detection
	// is asserted to fire for it and for nothing else.
	cases := []struct {
		name   string
		state  State
		facts  Facts
		nobody []State // states that must NOT be reported for these facts
	}{
		{
			name:  "offline, nothing installed",
			state: OfflineNothingInstalled,
			facts: Facts{NetworkUnreachable: true},
		},
		{
			name:  "offline, core installed, service install pending",
			state: OfflineServicePending,
			facts: Facts{NetworkUnreachable: true, CoreCurrentPresent: true, ServiceInstallPending: true},
		},
		{
			name:   "corrupt cache (hash mismatch)",
			state:  CorruptCache,
			facts:  Facts{CoreCurrentPresent: true, ArtifactHashMismatch: true},
			nobody: []State{StaleSDK},
		},
		{
			name:  "corrupt cache (stale .part)",
			state: CorruptCache,
			facts: Facts{CoreCurrentPresent: true, StalePartFile: true},
		},
		{
			name:   "half-extracted artifact (dangling current)",
			state:  HalfExtractedArtifact,
			facts:  Facts{CoreCurrentPresent: true, CoreCurrentDangling: true},
			nobody: []State{OfflineNothingInstalled},
		},
		{
			name:  "half-extracted artifact (manifest will not parse)",
			state: HalfExtractedArtifact,
			facts: Facts{CoreCurrentPresent: true, CoreManifestBroken: true},
		},
		{
			name:   "stale SDK (provenance names another commit)",
			state:  StaleSDK,
			facts:  Facts{CoreCurrentPresent: true, ProvenanceCommit: strings.Repeat("a", 40)},
			nobody: []State{CorruptCache, HalfExtractedArtifact},
		},
		{
			name:   "stale SDK (bundled fileops did not import)",
			state:  StaleSDK,
			facts:  Facts{FileopsBranch: "stand-in"},
			nobody: []State{CorruptCache, HalfExtractedArtifact},
		},
		{
			name:  "stale pairing copy",
			state: StalePairingCopy,
			facts: Facts{LegacyPairingDir: true},
		},
		{
			name:  "service down, paired before",
			state: ServiceDownPaired,
			facts: Facts{ServiceSocketRefused: true, PairingExists: true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			holding, why := tc.facts.Holding(tc.state)
			if !holding {
				t.Fatalf("%s was not detected", StateName(tc.state))
			}
			if strings.TrimSpace(why) == "" {
				t.Fatal("a detection said nothing about which fact tripped")
			}

			sentence, remedies := StateFor(tc.state)
			if strings.TrimSpace(sentence) == "" {
				t.Fatalf("%s has no sentence", StateName(tc.state))
			}
			if len(remedies) == 0 {
				t.Fatalf("%s offers no repair", StateName(tc.state))
			}
			for _, remedy := range remedies {
				hand := &recordingHand{}
				if err := Apply(remedy.Kind, hand, &fakeContext{}); err != nil {
					t.Fatalf("%s repair %q is not wired: %v",
						StateName(tc.state), remedy.Label, err)
				}
			}

			findings := Diagnose(tc.facts)
			found := false
			for _, finding := range findings {
				if finding.State == tc.state {
					found = true
					if finding.Sentence != sentence {
						t.Fatalf("finding sentence %q != table %q", finding.Sentence, sentence)
					}
				}
			}
			if !found {
				t.Fatalf("Diagnose did not report %s; got %v", StateName(tc.state), names(findings))
			}
			for _, other := range tc.nobody {
				for _, finding := range findings {
					if finding.State == other {
						t.Fatalf("these facts also reported %s", StateName(other))
					}
				}
			}
		})
	}
}

func TestNoFactsMeansNothingIsWrongAndNoRepairIsOffered(t *testing.T) {
	// The zero value is what a probe that could not run looks like. It must not
	// invent a repair, or a headless machine would be told to free disk space.
	if findings := Diagnose(Facts{}); len(findings) != 0 {
		t.Fatalf("empty facts produced %v", names(findings))
	}
}

func TestEveryStateIsCoveredByATest(t *testing.T) {
	// A new state with no test would silently join the table, so this fails
	// first. The count is the guard, and the reason is written down: it is not
	// a coverage metric, it is "no state ships unspecified".
	for state := State(0); state < stateCount; state++ {
		sentence, remedies := StateFor(state)
		if sentence == "" || len(remedies) == 0 {
			t.Errorf("state %d (%s) has no sentence or no repair", int(state), StateName(state))
		}
		if StateName(state) == fmt.Sprintf("state %d", int(state)) {
			t.Errorf("state %d has no name", int(state))
		}
	}
}

func TestRepairOrderPutsTheArtifactBeforeTheThingsThatReadIt(t *testing.T) {
	findings := []Finding{
		{State: ServiceDownPaired},
		{State: StaleSDK},
		{State: CorruptCache},
		{State: HalfExtractedArtifact},
	}
	ordered := RepairOrder(findings)
	if ordered[0].State != HalfExtractedArtifact {
		t.Fatalf("first repair is %s, want the artifact repair", StateName(ordered[0].State))
	}
	if ordered[1].State != CorruptCache {
		t.Fatalf("second repair is %s, want the cache entry", StateName(ordered[1].State))
	}
	// The input is not reordered under the caller.
	if findings[0].State != ServiceDownPaired {
		t.Fatal("RepairOrder mutated its input")
	}
}

func TestAStalePairingCopyIsOfferedForDeletionAndNeverDeletedSilently(t *testing.T) {
	// The one repair that destroys something a person owns: it must be an
	// offered action, and it must not run as a side effect of diagnosing.
	dir := t.TempDir()
	legacy := filepath.Join(dir, ".musegadget-state")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	credential := filepath.Join(legacy, "pairing.json")
	if err := os.WriteFile(credential, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	Diagnose(Facts{LegacyPairingDir: true})
	if _, err := os.Stat(credential); err != nil {
		t.Fatalf("diagnosing deleted the operator's file: %v", err)
	}
	_, remedies := StateFor(StalePairingCopy)
	if len(remedies) != 1 || remedies[0].Kind != DeleteStateCopy {
		t.Fatalf("stale pairing remedies = %v, want one delete-it action", remedies)
	}
	if remedies[0].Label != "delete it" {
		t.Fatalf("the delete action is labelled %q, want %q", remedies[0].Label, "delete it")
	}
}

func TestPartIsStaleOnlyOnceTheManifestIsNewer(t *testing.T) {
	manifest := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	if partIsStale(manifest.Add(time.Second), manifest) {
		t.Fatal("a newer .part was called stale")
	}
	if !partIsStale(manifest.Add(-time.Second), manifest) {
		t.Fatal("an older .part was not called stale")
	}
	if partIsStale(time.Time{}, manifest) {
		t.Fatal("an absent .part was called stale")
	}
}

// -- AC4: no Go error, bare exit code or traceback can reach the screen -----

func TestNoFailurePathPrintsAGoErrorAnExitCodeOrATraceback(t *testing.T) {
	// Every sentence the package can put on a screen, from both tables.
	var sentences []string
	for class := Class(0); class < classCount; class++ {
		sentences = append(sentences, FailureFor(class, "200 MB|40 MB").Sentence)
		sentences = append(sentences, FailureFor(class, "unit failed\nmore").Sentence)
	}
	for state := State(0); state < stateCount; state++ {
		sentence, _ := StateFor(state)
		sentences = append(sentences, sentence)
	}
	sentences = append(sentences, failureForError(errors.New("boom")).Sentence)

	// Shapes that mean "the program gave up and dropped its internals on you".
	forbidden := []string{
		"goroutine ", "runtime error", "panic:", ".go:",
		"exit status", "exit code", "errno", "traceback",
		"signal:", "syscall.", "0x", "EOF", "nil pointer",
	}
	for _, sentence := range sentences {
		if strings.TrimSpace(sentence) == "" {
			continue
		}
		lower := strings.ToLower(sentence)
		for _, shape := range forbidden {
			if strings.Contains(lower, strings.ToLower(shape)) {
				t.Errorf("sentence %q contains %q", sentence, shape)
			}
		}
		// A bare number is an exit code without its name, e.g. "failed: 78".
		for _, field := range strings.Fields(sentence) {
			trimmed := strings.Trim(field, ".,:;()'\"")
			if trimmed == "" || strings.ContainsAny(trimmed, "_`/=.\\") {
				continue
			}
			if isAllDigits(trimmed) && trimmed != "200" && trimmed != "40" && trimmed != "48" {
				t.Errorf("sentence %q contains the bare figure %q, which reads as an exit code",
					sentence, trimmed)
			}
		}
	}
}

func TestTheInstallerExit78BecomesTheTrustStoreSentence(t *testing.T) {
	// The specific case the bead calls out: the installer's own exit status
	// must arrive as words plus its line, never as "exit 78".
	wrapped := fmt.Errorf("%w: could not verify CA certificates", ErrTrustStore)
	class, ok := Classify(wrapped)
	if !ok || class != TrustStoreRefused {
		t.Fatalf("exit-78 error classified as %v, %v", class, ok)
	}
	failure := FailureFor(class, DetailOf(wrapped))
	if strings.Contains(failure.Sentence, "78") {
		t.Fatalf("the sentence carries the exit code: %q", failure.Sentence)
	}
	if !strings.Contains(failure.Sentence, "CA certificates") {
		t.Fatalf("the sentence does not name the cause: %q", failure.Sentence)
	}
	var hasLog bool
	for _, remedy := range failure.Remedies {
		if remedy.Kind == ShowLog {
			hasLog = true
		}
	}
	if !hasLog {
		t.Fatal("the trust-store failure offers no way to see the installer's own line")
	}
}

func TestAnUnclassifiableErrorNeverInventsAKnownSentence(t *testing.T) {
	// Classify must refuse rather than guess: a wrong sentence sends a person
	// to the wrong repair, which is worse than "something went wrong".
	if class, ok := Classify(errors.New("some other thing")); ok {
		t.Fatalf("an unrelated error classified as class %d", int(class))
	}
	if _, ok := Classify(nil); ok {
		t.Fatal("nil classified as a failure class")
	}
}

// -- AC5: a step that needs the operator --------------------------------

func TestEveryOperatorStepSaysWhatToDoAndWhatHappensNext(t *testing.T) {
	operatorSteps := 0
	for _, step := range Steps {
		if !NeedsOperator(step) {
			continue
		}
		operatorSteps++
		action, why := OperatorWords(step)
		if strings.TrimSpace(action) == "" {
			t.Errorf("%q needs the operator but says no action", step)
		}
		if strings.TrimSpace(why) == "" {
			t.Errorf("%q needs the operator but says no why", step)
		}
		// "What happens next" is a promise in the action line; it must at least
		// be a sentence a person can act on, not a command to paste.
		if strings.HasPrefix(action, "$ ") || strings.HasPrefix(action, "sudo ") {
			t.Errorf("%q tells the operator to run a command: %q", step, action)
		}
	}
	if operatorSteps < 2 {
		t.Fatalf("only %d operator steps; P4 and P5 both need one", operatorSteps)
	}

	// The steps that need nobody must say nothing, so a widget cannot render an
	// empty instruction box over a step that is working.
	for _, step := range Steps {
		if NeedsOperator(step) {
			continue
		}
		if action, why := OperatorWords(step); action != "" || why != "" {
			t.Errorf("%q needs no operator but has words: %q / %q", step, action, why)
		}
	}
}

func TestProgressNamesTheCurrentStepInWordsAndKeepsTheHeartbeat(t *testing.T) {
	// A step that reports nothing must still produce a visible change at least
	// every Heartbeat (provisioning.md 4.2: never silent for more than 300 ms).
	root := stateRoot(t)
	release := make(chan struct{})
	steps := map[Step]StepFunc{}
	for _, step := range Steps {
		step := step
		steps[step] = func(ctx context.Context, report Report) error {
			if step == CoreArtifact {
				<-release
			}
			return nil
		}
	}

	var mu sync.Mutex
	var seen []Progress
	runner := Runner{
		StateRoot:         root,
		Steps:             steps,
		Now:               clock(),
		HeartbeatInterval: 5 * time.Millisecond,
		OnProgress: func(p Progress) {
			mu.Lock()
			seen = append(seen, p)
			mu.Unlock()
		},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		runner.Run(context.Background())
	}()

	deadline := time.After(2 * time.Second)
	for {
		mu.Lock()
		beats := 0
		for _, p := range seen {
			if p.Step == CoreArtifact && p.Detail != "" && p.Total == 0 {
				beats++
			}
		}
		mu.Unlock()
		if beats >= 3 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("a silent step produced %d heartbeats in 2s", beats)
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(release)
	<-done

	mu.Lock()
	defer mu.Unlock()
	for _, p := range seen {
		if strings.TrimSpace(p.Detail) == "" {
			t.Fatalf("a progress event named no step: %#v", p)
		}
		if p.Step != "" && StepName(p.Step) == "Provisioning" {
			t.Fatalf("step %q has no name of its own", p.Step)
		}
	}
}

func TestTheJournalOnDiskProvesResumption(t *testing.T) {
	// AC5's second half, read as an artifact: after a resume, the file on disk
	// carries a timestamp for the steps that ran before the crash and for the
	// ones after, so resumption is provable after the fact rather than trusted.
	root := stateRoot(t)
	now := clock()

	journal := NewJournal()
	journal.Begin(Preflight, now(), StepName(Preflight))
	journal.Finish(Preflight, now(), StepName(Preflight))
	journal.Begin(CoreArtifact, now(), StepName(CoreArtifact))
	journal.Finish(CoreArtifact, now(), StepName(CoreArtifact))
	if err := Save(root, journal); err != nil {
		t.Fatalf("save: %v", err)
	}

	steps := map[Step]StepFunc{}
	for _, step := range Steps {
		steps[step] = func(ctx context.Context, report Report) error { return nil }
	}
	// One clock for both phases: a resumed run happens after the crash, and a
	// second clock starting over would make the timestamps uncomparable.
	runner := Runner{StateRoot: root, Steps: steps, Now: now}
	if _, err := runner.Run(context.Background()); err != nil {
		t.Fatalf("resume: %v", err)
	}

	raw, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var onDisk struct {
		Version  int  `json:"version"`
		Complete bool `json:"complete"`
		Records  []struct {
			Step       string `json:"step"`
			Status     string `json:"status"`
			Detail     string `json:"detail"`
			StartedAt  string `json:"started_at"`
			FinishedAt string `json:"finished_at"`
		} `json:"records"`
	}
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("journal is not valid JSON: %v", err)
	}
	if onDisk.Version != 1 {
		t.Fatalf("version = %d, want 1", onDisk.Version)
	}
	if !onDisk.Complete {
		t.Fatal("a finished run did not mark the journal complete")
	}
	if len(onDisk.Records) != len(Steps) {
		t.Fatalf("%d records, want %d", len(onDisk.Records), len(Steps))
	}
	// Pre-crash and post-crash steps are distinguishable by their timestamps,
	// which is what makes "it resumed" checkable instead of asserted.
	preCrash := onDisk.Records[1].FinishedAt
	postCrash := onDisk.Records[2].StartedAt
	if preCrash == "" || postCrash == "" {
		t.Fatalf("missing timestamps: P2 finished %q, P3 started %q", preCrash, postCrash)
	}
	pre, err := time.Parse(time.RFC3339, preCrash)
	if err != nil {
		t.Fatalf("P2 finished_at %q: %v", preCrash, err)
	}
	post, err := time.Parse(time.RFC3339, postCrash)
	if err != nil {
		t.Fatalf("P3 started_at %q: %v", postCrash, err)
	}
	if !post.After(pre) {
		t.Fatalf("P3 started at %v, not after P2 finished at %v", post, pre)
	}
	for _, record := range onDisk.Records {
		if record.Status != string(Done) {
			t.Fatalf("step %q is %q after a completed run", record.Step, record.Status)
		}
		if record.Detail == "" {
			t.Fatalf("step %q finished with no detail", record.Step)
		}
	}
}

// -- helpers ---------------------------------------------------------------

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func names(findings []Finding) []string {
	out := make([]string, 0, len(findings))
	for _, finding := range findings {
		out = append(out, finding.Name)
	}
	return out
}

// recordingHand is a Remedies that records instead of acting. Every action a
// table offers must reach it, which is how "wired" is proved without a polkit
// dialog, a systemd unit or a Bluetooth adapter.
type recordingHand struct {
	mu    sync.Mutex
	seen  []Kind
	fail  error
	trail []string
}

func (h *recordingHand) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = nil
}

func (h *recordingHand) note(kind Kind) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = append(h.seen, kind)
	h.trail = append(h.trail, kindName(kind))
	return h.fail
}

func (h *recordingHand) calls() []Kind {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Kind(nil), h.seen...)
}

func (h *recordingHand) named() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.trail...)
}

func (h *recordingHand) Retry(ctx Context) error         { return h.note(Retry) }
func (h *recordingHand) AskAgain(ctx Context) error      { return h.note(AskAgain) }
func (h *recordingHand) DownloadAgain(ctx Context) error { return h.note(DownloadAgain) }
func (h *recordingHand) Repair(ctx Context) error        { return h.note(Repair) }
func (h *recordingHand) ShowLog(ctx Context) error       { return h.note(ShowLog) }
func (h *recordingHand) Quit() error                     { return h.note(Quit) }
func (h *recordingHand) ReopenPaste() error              { return h.note(ReopenPaste) }
func (h *recordingHand) DeleteStateCopy() error          { return h.note(DeleteStateCopy) }
func (h *recordingHand) StartService(ctx Context) error  { return h.note(StartService) }
func (h *recordingHand) ContinueInMock() error           { return h.note(ContinueInMock) }
func (h *recordingHand) Reinstall(ctx Context) error     { return h.note(Reinstall) }
func (h *recordingHand) DeleteCacheEntry(ctx Context) error {
	return h.note(DeleteCacheEntry)
}
func (h *recordingHand) FlipToPrevious(ctx Context) error { return h.note(FlipToPrevious) }
func (h *recordingHand) ResetJournal() error              { return h.note(ResetJournal) }

func kindName(kind Kind) string {
	for name, k := range kindNames {
		if k == kind {
			return name
		}
	}
	return fmt.Sprintf("kind%d", int(kind))
}

// kindNames exists so a failed assertion names the action instead of a number.
var kindNames = map[string]Kind{
	"retry": Retry, "ask again": AskAgain, "download again": DownloadAgain,
	"repair": Repair, "show log": ShowLog, "quit": Quit,
	"reopen paste": ReopenPaste, "delete state copy": DeleteStateCopy,
	"start service": StartService, "continue in mock": ContinueInMock,
	"reinstall": Reinstall, "delete cache entry": DeleteCacheEntry,
	"flip to previous": FlipToPrevious,
	"reset journal":    ResetJournal,
}

// fakeContext is the journal a remedy may amend, backed by a temp root.
type fakeContext struct {
	journal *Journal
	step    Step
	saves   int
}

func (c *fakeContext) Journal() *Journal {
	if c.journal == nil {
		fresh := NewJournal()
		c.journal = &fresh
	}
	return c.journal
}
func (c *fakeContext) Step() Step { return c.step }
func (c *fakeContext) Save() error {
	c.saves++
	return nil
}

// -- the launch path (the second half of AC1/AC3/AC5) ---------------------

func launchEnv(t *testing.T, mock bool) Environment {
	t.Helper()
	dir := t.TempDir()
	env := Environment{
		DataRoot:  filepath.Join(dir, "data"),
		StateRoot: filepath.Join(dir, "state"),
		CacheRoot: filepath.Join(dir, "cache"),
		Home:      filepath.Join(dir, "home"),
		Mock:      mock,
		// A launch environment in a test process always says what its
		// escalation is. Nil would resolve the real pkexec, which the guard
		// refuses (swarm-l47d.11); a test that wants to measure that refusal
		// clears this field deliberately.
		EscalationPrefix: testEscalation,
		// P5b reads the SDK's pairing state, and a test must describe the
		// machine it provisions instead of reading the host's: an empty temp
		// directory is "the SDK is not installed here", so the step skips and
		// no escalation argv names a real path (swarm-okq9). The arms that
		// exercise the repair set this to their own fixture.
		PairingPath: filepath.Join(dir, "musegadget", "pairing.json"),
	}
	for _, d := range []string{env.DataRoot, env.StateRoot, env.CacheRoot, env.Home} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	return env
}

func TestLaunchOfflineSaysTheSentenceAndOffersMock(t *testing.T) {
	// The first row of section 5, at the launch path: no network, no core. The
	// block must carry the catalogue sentence and must offer mock by name,
	// because mock needs no network and a dead end would be a lie.
	env := launchEnv(t, false)
	env.OfflineProbe = func() bool { return true }

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return errors.New("no core anywhere") }, &out)

	if !launch.Fatal {
		t.Fatal("an offline launch with no core did not stop")
	}
	message := out.String()
	if !strings.Contains(message, "Can't reach the internet to finish setup.") {
		t.Fatalf("the offline sentence is absent:\n%s", message)
	}
	if !strings.Contains(message, "mock") {
		t.Fatalf("the offline report does not name the transport that still works:\n%s", message)
	}
	// The raw resolution error must not be the thing shown.
	if strings.Contains(message, "no core anywhere") {
		t.Fatalf("the raw error reached the screen:\n%s", message)
	}
}

func TestLaunchJournalsTheSevenStepsEvenWhenItStops(t *testing.T) {
	// The journal is written at launch, not at the end: that is what makes a
	// stopped run resumable, and it is why a stopped run still leaves evidence.
	env := launchEnv(t, false)
	env.OfflineProbe = func() bool { return true }

	Provision(context.Background(), env, NoInstaller{},
		func() error { return errors.New("no core") }, io.Discard)

	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("no journal after a stopped launch: %v", err)
	}
	for _, step := range Steps {
		if journal.Status(step) == "" {
			t.Fatalf("the journal does not name %q", step)
		}
	}
	if next, more := journal.Next(); !more || next != CoreArtifact {
		t.Fatalf("resume point = %q, %v; want %q, true", next, more, CoreArtifact)
	}
}

func TestLaunchSkippingLiveStepsCompletesAMockRun(t *testing.T) {
	// In mock, P3-P6 do not apply. They must be recorded as skipped - finished
	// for resumption's purposes - and never as failures.
	env := launchEnv(t, true)
	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if launch.Fatal {
		t.Fatalf("a mock launch with a resolvable core stopped: %s", out.String())
	}
	if !launch.Result.Complete {
		t.Fatal("a mock launch did not complete its journal")
	}
	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, step := range []Step{SDKService, SDKToken, Pairing, Verify} {
		if got := journal.Status(step); got != Skipped {
			t.Errorf("%q = %q, want skipped in mock", step, got)
		}
	}
	if got := journal.Status(CoreArtifact); got != Done {
		t.Errorf("P2 = %q, want done", got)
	}
}

func TestLaunchRepairsDanglingCurrentAndSaysSo(t *testing.T) {
	// Section 5's half-extracted row at launch: a dangling current with an
	// intact previous is repaired, and the repair is stated rather than silent.
	env := launchEnv(t, true)
	coreDir := filepath.Join(env.DataRoot, "core")
	good := filepath.Join(coreDir, "0.0.9-1b7e44d0")
	if err := os.MkdirAll(filepath.Join(good, "bin"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	manifest := `{"name":"muse-core","version":"0.0.9","core_protocol":1,` +
		`"artifact":"muse-core-0.0.9.tar.zst","artifact_sha256":"` +
		strings.Repeat("a", 64) + `","source_commit":"1b7e44d0"}`
	if err := os.WriteFile(filepath.Join(good, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	script := "#!/bin/sh\necho 'muse-core 0.0.9 protocol 1'\n"
	if err := os.WriteFile(filepath.Join(good, "bin", "muse-core"), []byte(script), 0o755); err != nil {
		t.Fatalf("core: %v", err)
	}
	if err := os.Symlink("0.0.9-1b7e44d0", filepath.Join(coreDir, "previous")); err != nil {
		t.Fatalf("previous: %v", err)
	}
	if err := os.Symlink("0.1.0-gone", filepath.Join(coreDir, "current")); err != nil {
		t.Fatalf("current: %v", err)
	}

	var out strings.Builder
	launch := Provision(context.Background(), env, NewInstaller(env.DataRoot),
		func() error { return nil }, &out)

	if launch.Repaired == "" {
		t.Fatalf("a dangling current was not repaired:\n%s", out.String())
	}
	target, err := os.Readlink(filepath.Join(coreDir, "current"))
	if err != nil {
		t.Fatalf("readlink current: %v", err)
	}
	if target != "0.0.9-1b7e44d0" {
		t.Fatalf("current points at %q, want the previous version", target)
	}
	if !strings.Contains(launch.Repaired, "0.0.9-1b7e44d0") {
		t.Fatalf("the repair line does not name what it went back to: %q", launch.Repaired)
	}
}

func TestLaunchNamesADamagedCacheEntryAndDeletesOnlyThatEntry(t *testing.T) {
	// Section 5's corrupt-cache row: the damaged entry is named and removed,
	// and a good entry beside it is left alone.
	env := launchEnv(t, true)
	downloads := filepath.Join(env.CacheRoot, "downloads")
	if err := os.MkdirAll(downloads, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	damaged := filepath.Join(downloads, "muse-core-0.1.0-abc12345.tar.zst")
	if err := os.WriteFile(damaged, []byte("not a real archive"), 0o600); err != nil {
		t.Fatalf("write damaged: %v", err)
	}
	good := filepath.Join(downloads, "muse-core-0.1.0-def67890.tar.zst")
	// zstd magic, then nothing: enough to be plausible and left untouched.
	if err := os.WriteFile(good, []byte{0x28, 0xB5, 0x2F, 0xFD, 0x00}, 0o600); err != nil {
		t.Fatalf("write good: %v", err)
	}

	var out strings.Builder
	Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if !strings.Contains(out.String(), "The downloaded copy of muse-core is damaged.") {
		t.Fatalf("the damage sentence is absent:\n%s", out.String())
	}
	if _, err := os.Stat(damaged); !os.IsNotExist(err) {
		t.Fatal("the damaged cache entry was not removed")
	}
	if _, err := os.Stat(good); err != nil {
		t.Fatal("a plausible cache entry was removed as well")
	}
}

func TestLaunchRefusesToPromoteAPreviousThatDisagreesWithItsOwnBinary(t *testing.T) {
	// The defect this catches, stated as the clause: a rollback that DECLARES
	// ITSELF SUCCESSFUL and lands on a backup whose manifest disagrees with its
	// own binary leaves the app unable to start, and replaces the evidence of
	// what happened with a claim that it worked. Validate before flipping.
	env := launchEnv(t, true)
	coreDir := filepath.Join(env.DataRoot, "core")
	bad := filepath.Join(coreDir, "0.0.9-1b7e44d0")
	if err := os.MkdirAll(filepath.Join(bad, "bin"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// The binary says 0.1.0; the manifest says 0.0.9. A real interrupt can leave
	// exactly this: a copied binary beside a manifest from before the copy.
	script := "#!/bin/sh\necho 'muse-core 0.1.0 protocol 1'\n"
	if err := os.WriteFile(filepath.Join(bad, "bin", "muse-core"), []byte(script), 0o755); err != nil {
		t.Fatalf("core: %v", err)
	}
	manifest := `{"name":"muse-core","version":"0.0.9","core_protocol":1,` +
		`"artifact":"muse-core-0.0.9.tar.zst","artifact_sha256":"` +
		strings.Repeat("a", 64) + `","source_commit":"1b7e44d0"}`
	if err := os.WriteFile(filepath.Join(bad, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if err := os.Symlink("0.0.9-1b7e44d0", filepath.Join(coreDir, "previous")); err != nil {
		t.Fatalf("previous: %v", err)
	}
	if err := os.Symlink("0.1.0-gone", filepath.Join(coreDir, "current")); err != nil {
		t.Fatalf("current: %v", err)
	}

	var out strings.Builder
	launch := Provision(context.Background(), env, NewInstaller(env.DataRoot),
		func() error { return nil }, &out)

	// No claim of success, and current untouched.
	if launch.Repaired != "" {
		t.Fatalf("a repair was declared against an unusable backup: %q", launch.Repaired)
	}
	target, err := os.Readlink(filepath.Join(coreDir, "current"))
	if err != nil {
		t.Fatalf("readlink current: %v", err)
	}
	if target != "0.1.0-gone" {
		t.Fatalf("current was flipped to %q despite the backup being unusable", target)
	}

	// And the real state is named: the backup, and why it was refused.
	if !strings.Contains(launch.Sentence, "backup copy of muse-core can't be used") {
		t.Fatalf("the sentence does not name the real state: %q", launch.Sentence)
	}
	if !strings.Contains(launch.Sentence, "0.1.0") || !strings.Contains(launch.Sentence, "0.0.9") {
		t.Fatalf("the sentence does not name the disagreement: %q", launch.Sentence)
	}
	if strings.Contains(out.String(), "Repaired") {
		t.Fatalf("the output claims a repair:\n%s", out.String())
	}
}

// -- P2 adoption of the bundled core (leader decision, 2026-12-02) ----------

// bundledCore puts a consistent core beside an "executable": the shape a release
// ships, and the source P2 must adopt.
func bundledCore(t *testing.T, exeDir, version, commit string) string {
	t.Helper()
	id := version + "-" + commit[:8]
	dir := filepath.Join(exeDir, "core", id)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	script := "#!/bin/sh\necho 'muse-core " + version + " protocol 1'\n"
	if err := os.WriteFile(filepath.Join(dir, "bin", "muse-core"), []byte(script), 0o755); err != nil {
		t.Fatalf("core: %v", err)
	}
	manifest := `{"name":"muse-core","version":"` + version + `","core_protocol":1,` +
		`"artifact":"muse-core-` + version + `.tar.zst","artifact_sha256":"` +
		strings.Repeat("b", 64) + `","source_commit":"` + commit + `"}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(exeDir, "core"), 0o700); err != nil {
		t.Fatalf("mkdir core: %v", err)
	}
	if err := os.Symlink(id, filepath.Join(exeDir, "core", "current")); err != nil {
		t.Fatalf("current: %v", err)
	}
	return dir
}

func TestP2AdoptsTheBundledCoreIntoTheManagedTier(t *testing.T) {
	// The product promise: a release ships the core beside the binary, and P2
	// adopts it - staged, verified, flipped - so the managed tier (and therefore
	// rollback and GC) becomes real on a clean machine with no network and no
	// user step.
	env := launchEnv(t, true)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(env.ExeDir, 0o700); err != nil {
		t.Fatalf("mkdir exedir: %v", err)
	}
	bundled := bundledCore(t, env.ExeDir, "0.1.0", "abc12345")

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if launch.Fatal {
		t.Fatalf("a clean machine with a bundled core did not start:\n%s", out.String())
	}
	managed := filepath.Join(env.DataRoot, "core", "current")
	target, err := os.Readlink(managed)
	if err != nil {
		t.Fatalf("the bundled core was not adopted into the managed tier: %v\n%s", err, out.String())
	}
	if target != "0.1.0-abc12345" {
		t.Fatalf("managed current points at %q, want the adopted version", target)
	}
	// Adopted, not linked: a managed tier that is a symlink into the bundled one
	// would make rollback and GC operate on the app's own installation.
	info, err := os.Lstat(filepath.Join(env.DataRoot, "core", target, "bin", "muse-core"))
	if err != nil {
		t.Fatalf("the adopted core is missing: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatal("the adopted core is not a real file")
	}
	if _, err := os.Stat(filepath.Join(env.DataRoot, "core", target, "manifest.json")); err != nil {
		t.Fatalf("the adopted manifest is missing: %v", err)
	}
	_ = bundled
}

func TestAdoptionFailureStillRunsTheBundledCopyAndSaysSo(t *testing.T) {
	// A working app must not be bricked by a bookkeeping step. The managed tier
	// cannot be created here (the data root's parent is a file), so adoption
	// fails; the bundled copy works, so it runs, and the note says which copy is
	// running. Never claim managed when it is not.
	env := launchEnv(t, true)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(env.ExeDir, 0o700); err != nil {
		t.Fatalf("mkdir exedir: %v", err)
	}
	bundledCore(t, env.ExeDir, "0.1.0", "abc12345")

	// Make the managed root impossible: a regular file where the directory goes.
	if err := os.RemoveAll(env.DataRoot); err != nil {
		t.Fatalf("rm data: %v", err)
	}
	if err := os.WriteFile(env.DataRoot, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if launch.Fatal {
		t.Fatalf("a working bundled core was refused because adoption failed:\n%s", out.String())
	}
	if !strings.Contains(launch.Note, "Running the bundled copy") {
		t.Fatalf("the app did not say which copy is running: %q", launch.Note)
	}
	if !strings.Contains(launch.Note, "could not be created") {
		t.Fatalf("the note does not say what failed: %q", launch.Note)
	}
	// Words, not an errno or a path.
	for _, leak := range []string{"/", "syscall", "errno", "ENOTDIR"} {
		if strings.Contains(launch.Note, leak) {
			t.Fatalf("the note leaks %q: %q", leak, launch.Note)
		}
	}
}

// -- P3 at launch: the privileged install (swarm-erj.48 wiring) ------------

// pinnedInstaller writes a release-shaped installer beside an exedir: the
// script, and its digest in a sibling .sha256 file the app reads.
func pinnedInstaller(t *testing.T, exeDir, body string) string {
	t.Helper()
	if err := os.MkdirAll(exeDir, 0o700); err != nil {
		t.Fatalf("mkdir exedir: %v", err)
	}
	path := filepath.Join(exeDir, "install.sh")
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("write installer: %v", err)
	}
	digest := sha256.Sum256([]byte(body))
	pin := hex.EncodeToString(digest[:]) + "  install.sh\n" // sha256sum format
	if err := os.WriteFile(path+".sha256", []byte(pin), 0o600); err != nil {
		t.Fatalf("write pin: %v", err)
	}
	return path
}

func TestP3InMockPerformsNothingReal(t *testing.T) {
	// The clause that keeps a mock run free of side effects: a mock P3 that ran
	// the installer would install a system service on a developer's machine.
	// The fake Exec would record it, so a single recorded call fails this test.
	env := launchEnv(t, true)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	env.InstallerExec = recorder
	env.PkexecProbe = func() bool { return true }

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if launch.Fatal {
		t.Fatalf("a mock run stopped at P3:\n%s", out.String())
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("mock P3 executed the installer: %v", recorder.argv)
	}
	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := journal.Status(SDKService); got != Skipped {
		t.Fatalf("P3 in mock = %q, want skipped", got)
	}
}

func TestP3RunsThePinnedInstallerWithTheTokenOutOfArgv(t *testing.T) {
	env := launchEnv(t, false)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	path := pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	env.InstallerExec = recorder
	env.PkexecProbe = func() bool { return true }
	env.Token = NewSecret(token())

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if launch.Fatal {
		t.Fatalf("a live P3 with a pinned installer stopped:\n%s", out.String())
	}
	if len(recorder.argv) != 1 {
		t.Fatalf("the installer ran %d times, want 1", len(recorder.argv))
	}
	argv, childEnv := recorder.last()
	if argv[0] != testEscalation[0] || argv[1] != path {
		t.Fatalf("argv = %v, want [%s %s]", argv, testEscalation[0], path)
	}
	for _, arg := range argv {
		if strings.Contains(arg, token()) {
			t.Fatalf("the token is in argv: %v", argv)
		}
	}
	for key, value := range childEnv {
		if strings.Contains(value, token()) {
			t.Fatalf("the token is in the child's environment under %s", key)
		}
	}
	if !answersIncludeToken(recorder.lastAnswers(), token()) {
		t.Fatalf("the token was not the answer to the installer's prompt: %+v", recorder.lastAnswers())
	}
	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := journal.Status(SDKService); got != Done {
		t.Fatalf("P3 = %q, want done", got)
	}
}

func TestP3WithAnUnpinnedInstallerAbortsBeforeTheChildExists(t *testing.T) {
	env := launchEnv(t, false)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nexit 0\n")
	// Corrupt the pin: the bytes no longer match what the release recorded.
	if err := os.WriteFile(filepath.Join(env.ExeDir, "install.sh.sha256"),
		[]byte(strings.Repeat("0", 64)), 0o600); err != nil {
		t.Fatalf("write pin: %v", err)
	}
	recorder := &recordingExec{}
	env.InstallerExec = recorder
	env.PkexecProbe = func() bool { return true }
	env.Token = NewSecret(token())

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if !launch.Fatal {
		t.Fatal("an installer with a wrong digest did not stop the run")
	}
	if len(recorder.argv) != 0 {
		t.Fatal("the installer ran before its digest was checked")
	}
	if !strings.Contains(out.String(), "The downloaded copy of muse-core is damaged.") {
		t.Fatalf("the run did not say the download is damaged:\n%s", out.String())
	}
}

func TestP3RefusalIsOneAttemptAndAResumableSentence(t *testing.T) {
	// A dismissed dialog stops the run once, says what it needs, and leaves the
	// journal resumable at P3 - it does not loop, and it does not lose P2.
	env := launchEnv(t, false)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{code: ExitNotAuthorized}
	env.InstallerExec = recorder
	env.PkexecProbe = func() bool { return true }
	env.Token = NewSecret(token())

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if !launch.Fatal {
		t.Fatal("a refused privilege dialog did not stop the run")
	}
	if len(recorder.argv) != 1 {
		t.Fatalf("the installer was attempted %d times, want exactly 1", len(recorder.argv))
	}
	if !strings.Contains(out.String(), "Setup needs administrator permission to install the Muse SDK.") {
		t.Fatalf("the refusal sentence is absent:\n%s", out.String())
	}
	if strings.Contains(out.String(), "[ask again] [ask again]") {
		t.Fatalf("the sentence was printed twice:\n%s", out.String())
	}
	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := journal.Status(CoreArtifact); got != Done {
		t.Fatalf("P2 = %q after a P3 refusal, want done (it must not be lost)", got)
	}
	if next, _ := journal.Next(); next != SDKService {
		t.Fatalf("resume point = %q, want P3", next)
	}
}

func TestP3WithNoPrivilegeDialogIsASentenceNotASpawn(t *testing.T) {
	env := launchEnv(t, false)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	env.InstallerExec = recorder
	env.PkexecProbe = func() bool { return false } // a machine with no agent
	env.Token = NewSecret(token())

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if !launch.Fatal {
		t.Fatal("a machine with no privilege dialog did not stop")
	}
	if len(recorder.argv) != 0 {
		t.Fatal("something was spawned on a machine with no privilege dialog")
	}
	if !strings.Contains(out.String(), "administrator permission") {
		t.Fatalf("the sentence does not name what is needed:\n%s", out.String())
	}
}

// -- swarm-8jdb: P3 cannot be a launch step --------------------------------

func realEnvWithInstaller(t *testing.T) (Environment, *recordingExec) {
	t.Helper()
	env := launchEnv(t, false) // NOT mock: a live P3
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	env.InstallerExec = recorder
	env.PkexecProbe = func() bool { return true }
	return env, recorder
}

func TestP3WithoutATokenStopsWithANamedStateAndSpawnsNothing(t *testing.T) {
	// AC1 and AC2: the journal STOPS at P3 with a named state, and the launch
	// says so. It must not record P3 as done, and it must not record it as
	// skipped either - a skipped P3 is a machine reported as provisioned with no
	// SDK service, which is the false success .59 exists to prevent.
	env, recorder := realEnvWithInstaller(t)

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if launch.Fatal {
		t.Fatalf("a machine waiting for its token was treated as a failure:\n%s", out.String())
	}
	if !launch.Blocked {
		t.Fatal("the launch did not report that it is waiting for the token")
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("P3 spawned something without a token: %v", recorder.argv)
	}
	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := journal.Status(SDKService); got != Blocked {
		t.Fatalf("P3 = %q, want blocked", got)
	}
	if next, more := journal.Next(); !more || next != SDKService {
		t.Fatalf("resume point = %q, %v; want P3", next, more)
	}
	if journal.Complete {
		t.Fatal("a run blocked at P3 reported itself complete")
	}
	// The named state is in the record and on the screen.
	record, ok, err := journal.record(SDKService)
	if err != nil || !ok {
		t.Fatalf("no P3 record: %v %v", ok, err)
	}
	if !strings.Contains(record.Detail, "SDK token") {
		t.Fatalf("the record does not name what it waits for: %q", record.Detail)
	}
	if !strings.Contains(out.String(), "waiting for your Muse SDK token") {
		t.Fatalf("the launch did not say it is waiting for the token:\n%s", out.String())
	}
}

func TestAResumeAfterS3HandsTheTokenRunsP3AndTheJournalProvesIt(t *testing.T) {
	// AC1's second half: resume from the blocked state once S3 hands the token
	// over, and the RECORD proves P3 ran after the first run, not as a flag.
	env, recorder := realEnvWithInstaller(t)
	// A clock the test moves, so "P3 finished after the blocked record" is a
	// strict fact and not two timestamps inside the same second.
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	env.Now = func() time.Time { return now }

	first := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, io.Discard)
	if !first.Blocked {
		t.Fatalf("the first run was not blocked: %+v", first.Result)
	}
	before, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load after first run: %v", err)
	}
	p3Before, _, _ := before.record(SDKService)

	// S3 happens here: the person pastes the token, then provisioning resumes
	// two minutes later.
	env.Token = NewSecret(token())
	now = now.Add(2 * time.Minute)
	second := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, io.Discard)
	if second.Fatal {
		t.Fatalf("the resumed run failed: %+v", second.Result.Failure)
	}
	if second.Blocked {
		t.Fatal("the resumed run is still blocked after the token was handed over")
	}
	if len(recorder.argv) != 1 {
		t.Fatalf("the installer ran %d times after the handover, want 1", len(recorder.argv))
	}
	argv, childEnv := recorder.last()
	for _, arg := range argv {
		if strings.Contains(arg, token()) {
			t.Fatalf("the token is in argv: %v", argv)
		}
	}
	for key, value := range childEnv {
		if strings.Contains(value, token()) {
			t.Fatalf("the token is in the child's environment under %s", key)
		}
	}
	if !answersIncludeToken(recorder.lastAnswers(), token()) {
		t.Fatal("the token did not reach the installer's terminal prompt")
	}

	after, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load after resumed run: %v", err)
	}
	if got := after.Status(SDKService); got != Done {
		t.Fatalf("P3 after the handover = %q, want done", got)
	}
	p3After, _, _ := after.record(SDKService)
	// The proof of resumption is the STATE MOVING and a later completion, not a
	// rewritten start: the blocked record keeps the start time of the first
	// attempt (that is the point of keeping it), and what changes is that the
	// step then finishes.
	if p3Before.Status != Blocked {
		t.Fatalf("the first run recorded P3 as %q, want blocked", p3Before.Status)
	}
	if p3Before.FinishedAt == "" {
		t.Fatal("the blocked record carried no timestamp, so resumption would not be provable")
	}
	if p3After.FinishedAt == "" || p3After.FinishedAt <= p3Before.FinishedAt {
		t.Fatalf("P3 finished at %q, not after the blocked record at %q",
			p3After.FinishedAt, p3Before.FinishedAt)
	}
	// And P2 was not repeated.
	if got := after.Status(CoreArtifact); got != Done {
		t.Fatalf("P2 = %q after the resume, want done", got)
	}
	if !after.Complete {
		t.Fatal("the journal is not complete after the resumed run finished")
	}
}

func TestARefusedHandoffLeavesP3UnRunAndTheJournalHonest(t *testing.T) {
	// AC3: a sink that cannot hand over must REFUSE. Here the token is present
	// but is not a Muse SDK token, so the step refuses rather than reporting
	// success, and P3 is neither done nor skipped.
	env, recorder := realEnvWithInstaller(t)
	env.Token = NewSecret("not-a-token")

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if !launch.Fatal {
		t.Fatal("a refused handoff was reported as success")
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("the installer ran with a bad token: %v", recorder.argv)
	}
	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := journal.Status(SDKService); got == Done || got == Skipped {
		t.Fatalf("P3 = %q after a refused handoff; it must not look finished", got)
	}
	if next, _ := journal.Next(); next != SDKService {
		t.Fatalf("resume point = %q, want P3", next)
	}
	if journal.Complete {
		t.Fatal("a refused handoff produced a complete journal")
	}
}

func TestP3IsIdempotentByEvidenceAndTheRecordSaysWhichEvidence(t *testing.T) {
	// AC4: running P3 twice must be idempotent by EVIDENCE (unit active and
	// enabled), not by a flag this app remembers. With the evidence present the
	// installer does not run, and the journal records what decided it.
	env, recorder := realEnvWithInstaller(t)
	env.Token = NewSecret(token())
	env.ServiceProbe = func() (bool, bool) { return true, true }

	Provision(context.Background(), env, NoInstaller{}, func() error { return nil }, io.Discard)

	if len(recorder.argv) != 0 {
		t.Fatalf("P3 ran although the service was already active and enabled: %v", recorder.argv)
	}
	journal, err := Load(env.StateRoot)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := journal.Status(SDKService); got != Skipped {
		t.Fatalf("P3 = %q, want skipped by evidence", got)
	}
	record, _, _ := journal.record(SDKService)
	for _, want := range []string{"active", "enabled"} {
		if !strings.Contains(record.Detail, want) {
			t.Fatalf("the record does not name the evidence %q: %q", want, record.Detail)
		}
	}

	// And with no evidence it really runs: the probe is what decides.
	env2, recorder2 := realEnvWithInstaller(t)
	env2.Token = NewSecret(token())
	env2.ServiceProbe = func() (bool, bool) { return false, true }
	Provision(context.Background(), env2, NoInstaller{}, func() error { return nil }, io.Discard)
	if len(recorder2.argv) != 1 {
		t.Fatalf("P3 ran %d times with a half-evidence probe, want 1", len(recorder2.argv))
	}
}

// -- the progress subscription (swarm-h8tp, the wizard drives the provisioner) --

func TestTheLaunchDeliversEveryProgressEventToTheSubscriber(t *testing.T) {
	// The screen subscribes instead of re-reading the journal: step rows and the
	// heartbeat sentence must ARRIVE, not be reconstructable after the fact.
	env := launchEnv(t, false)
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nsleep 0.15\nexit 0\n")
	env.InstallerExec = &recordingExec{} // the helper returns at once; the step still reports
	env.PkexecProbe = func() bool { return true }
	env.Token = NewSecret(token())

	// A heartbeat short enough to fire while the installer step runs.
	env.HeartbeatInterval = 5 * time.Millisecond

	var mu sync.Mutex
	var events []Progress
	env.OnProgress = func(p Progress) {
		mu.Lock()
		events = append(events, p)
		mu.Unlock()
	}

	Provision(context.Background(), env, NoInstaller{}, func() error { return nil }, io.Discard)

	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 {
		t.Fatal("the subscriber received nothing: the screen would have to poll the journal")
	}

	// Every step that ran is named in words, and the event carries what the row
	// draws.
	sawStep := map[Step]bool{}
	sawHeartbeat := false
	for _, p := range events {
		if p.Step == "" {
			t.Errorf("a progress event named no step: %+v", p)
		}
		if strings.TrimSpace(p.Detail) == "" {
			t.Errorf("a progress event carried no detail: %+v", p)
		}
		sawStep[p.Step] = true
		// The heartbeat is the one with no denominator, and its sentence is a
		// fact a person reads: it must not pretend to a percentage it lacks.
		if p.Total == 0 && p.Done < 0 {
			sawHeartbeat = true
			if !strings.Contains(p.Detail, "installer doesn't report progress") {
				t.Errorf("the heartbeat sentence changed: %q", p.Detail)
			}
		}
	}
	if !sawStep[CoreArtifact] {
		t.Errorf("no progress for P2; saw %v", sawStep)
	}
	if !sawHeartbeat {
		t.Error("no heartbeat reached the subscriber: a silent step would look hung")
	}
}

func TestANilProgressSubscriberIsAllowed(t *testing.T) {
	// The launch must not require a watcher: a headless run has nobody to tell.
	env := launchEnv(t, true)
	env.OnProgress = nil
	if launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, io.Discard); launch.Fatal {
		t.Fatalf("a launch with no subscriber failed: %s", launch.Message)
	}
}

// -- which fact a bad journal is (swarm-h8tp, ruled by the leader) --

func TestAVersionMismatchNamesBothNumbersAndTheDirection(t *testing.T) {
	// Item 1: the sentence a person reads carries both numbers - a bug report
	// without them is unactionable - and the direction, because "update the app"
	// and "start over" are different remedies. The direction is ALSO a bool, so
	// the screen picks a remedy without parsing prose.
	cases := []struct {
		name   string
		body   string
		found  int
		newer  bool
		remedy string
	}{
		{"a newer app wrote it", `{"version": 2, "records": []}`, 2, true, "a newer Muse"},
		{"a newer app with steps this build never heard of",
			`{"version": 2, "records": [{"step": "P8 migration"}]}`, 2, true, "a newer Muse"},
		{"a newer app with a status this build never heard of",
			`{"version": 2, "records": [{"step": "P1 preflight", "status": "superseded"}]}`, 2, true, "a newer Muse"},
		{"an older app wrote it", `{"version": 0, "records": []}`, 0, false, "an older Muse"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := stateRoot(t)
			if err := os.WriteFile(Path(root), []byte(c.body), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			_, err := Load(root)

			if !errors.Is(err, ErrJournalVersion) {
				t.Fatalf("Load error = %v, want ErrJournalVersion", err)
			}
			// Item 2: the version case must NOT be reachable as damage.
			if errors.Is(err, ErrJournalDamaged) {
				t.Fatalf("a version mismatch was reported as damage: %v", err)
			}
			// The umbrella still works for a caller that has not learned the split.
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("a version mismatch no longer matches ErrCorrupt: %v", err)
			}
			var mismatch *VersionMismatch
			if !errors.As(err, &mismatch) {
				t.Fatalf("no VersionMismatch in %v", err)
			}
			if mismatch.Found != c.found || mismatch.Want != journalVersion || mismatch.Newer != c.newer {
				t.Fatalf("mismatch = %+v, want found %d want %d newer %v",
					*mismatch, c.found, journalVersion, c.newer)
			}
			for _, want := range []string{fmt.Sprintf("version %d", c.found), fmt.Sprintf("this build reads %d", journalVersion), c.remedy} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("the sentence does not carry %q: %v", want, err)
				}
			}
		})
	}
}

func TestAJournalThatIsActuallyBrokenSaysDamagedAndNotVersion(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"not json at all", `{ records: what`, "damaged"},
		{"json but not an object", `[1, 2, 3]`, "damaged"},
		{"no version", `{"records": []}`, "names no version"},
		{"a step this build does not know at THIS version", `{"version": 1, "records": [{"step": "P9 invented"}]}`, "P9 invented"},
		{"the same step twice", `{"version": 1, "records": [{"step": "P1 preflight", "status": "done"}, {"step": "P1 preflight", "status": "pending"}]}`, "twice"},
		{"a status this build does not know at THIS version", `{"version": 1, "records": [{"step": "P1 preflight", "status": "confused"}]}`, "confused"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := stateRoot(t)
			if err := os.WriteFile(Path(root), []byte(c.body), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			_, err := Load(root)

			if !errors.Is(err, ErrJournalDamaged) {
				t.Fatalf("Load error = %v, want ErrJournalDamaged", err)
			}
			// Item 2, the other direction: damage must not be reachable as a version
			// mismatch, or the screen would offer "update the app" for a broken file.
			if errors.Is(err, ErrJournalVersion) {
				t.Fatalf("damage was reported as a version mismatch: %v", err)
			}
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("damage no longer matches ErrCorrupt: %v", err)
			}
			var mismatch *VersionMismatch
			if errors.As(err, &mismatch) {
				t.Fatalf("damage carried a version fact: %+v", *mismatch)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("the message does not say %q: %v", c.want, err)
			}
		})
	}
}

func TestATruncatedJournalIsDamagedAndTheRunNeverStartsFresh(t *testing.T) {
	// Item 3, measured where it matters. Asserting "the loaded journal looks
	// empty" would be no evidence at all - a zero value looks like a first run
	// too - so the proof is that the RUN stops before any step executes and the
	// file on disk is not rewritten into something a resume would trust.
	root := stateRoot(t)
	full := Journal{Version: journalVersion, Records: []Record{
		{Step: Preflight, Status: Done, StartedAt: "2026-12-02T05:00:00Z", Detail: "ok"},
	}}
	if err := Save(root, full); err != nil {
		t.Fatalf("save: %v", err)
	}
	raw, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := os.WriteFile(Path(root), raw[:len(raw)/2], 0o600); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	_, err = Load(root)
	if !errors.Is(err, ErrJournalDamaged) {
		t.Fatalf("a truncated journal came back as %v, want ErrJournalDamaged", err)
	}
	if errors.Is(err, ErrJournalVersion) {
		t.Fatalf("a truncated journal was reported as a version mismatch: %v", err)
	}

	before, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("read before: %v", err)
	}
	result, err := Runner{StateRoot: root}.Run(context.Background())
	if !errors.Is(err, ErrJournalDamaged) {
		t.Fatalf("the launch error = %v, want ErrJournalDamaged", err)
	}
	if result.Complete {
		t.Fatal("a run over a damaged journal reported itself complete")
	}
	after, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("read after: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the run rewrote a damaged journal:\nbefore %q\nafter  %q", before, after)
	}
}

func TestAnUnreadableJournalIsNotCalledDamaged(t *testing.T) {
	// A file that cannot be READ tells us nothing about its contents: calling it
	// damaged would claim knowledge of bytes nobody saw.
	root := stateRoot(t)
	if err := os.Mkdir(Path(root), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_, err := Load(root)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load error = %v, want ErrCorrupt", err)
	}
	if errors.Is(err, ErrJournalDamaged) || errors.Is(err, ErrJournalVersion) {
		t.Fatalf("an unreadable journal was reported as a content fact: %v", err)
	}
}

// -- the reset archives the record (swarm-ca6x, ruled: evidence survives the button) --

func TestTheResetArchivesTheRecordAndChangesNothingElse(t *testing.T) {
	// Rule 10 demands an EFFECT test, not a label test: press the action and
	// assert what the sentence promised. "start the install over" promises a
	// fresh start and a readable record; it does not promise a clean directory.
	root := stateRoot(t)
	record := []byte(`{"version": 1, "records": [{"step": "P1 preflight", "status": "done"}]}`)
	if err := os.WriteFile(Path(root), record, 0o600); err != nil {
		t.Fatalf("seed journal: %v", err)
	}
	other := filepath.Join(root, "something-else")
	if err := os.WriteFile(other, []byte("not mine to touch"), 0o600); err != nil {
		t.Fatalf("seed other: %v", err)
	}
	before, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}

	archived, err := ArchiveJournal(root)
	if err != nil {
		t.Fatalf("ArchiveJournal: %v", err)
	}
	if archived == "" {
		t.Fatal("the reset named no archived file")
	}

	// What the sentence promised, part one: the install starts over.
	if _, err := os.Stat(Path(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the journal is still at its old path (%v), so the next run would read it again", err)
	}
	loaded, err := Load(root)
	if err != nil {
		t.Fatalf("Load after a reset: %v", err)
	}
	if step, more := loaded.Next(); !more || step != Preflight {
		t.Fatalf("after a reset the run resumes at %q, want a fresh start", step)
	}

	// Part two: the record survives, byte for byte, and is readable.
	kept, err := os.ReadFile(archived)
	if err != nil {
		t.Fatalf("read the archived record: %v", err)
	}
	if !bytes.Equal(kept, record) {
		t.Fatalf("the archived record changed:\ngot  %q\nwant %q", kept, record)
	}
	if info, err := os.Stat(archived); err != nil {
		t.Fatalf("stat archived: %v", err)
	} else if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("archived mode = %#o, want 0600", perm)
	}
	if !strings.HasSuffix(archived, ".reset") {
		t.Fatalf("the archive is named %q, want a .reset suffix a person can recognise", archived)
	}

	// Part three: nothing else in the directory moved, and nothing was added
	// beyond the one archive. The ruler asked for byte-identical, so compare.
	after, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("readdir after: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("the directory went from %d entries to %d, want the same count", len(before), len(after))
	}
	untouched, err := os.ReadFile(other)
	if err != nil {
		t.Fatalf("read other: %v", err)
	}
	if string(untouched) != "not mine to touch" {
		t.Fatalf("a neighbouring file changed: %q", untouched)
	}
}

func TestASecondResetNeverOverwritesTheFirstRecord(t *testing.T) {
	// Two resets on one machine must leave two records: an archive that silently
	// replaced the previous one would destroy exactly the evidence the ruling
	// exists to keep.
	root := stateRoot(t)
	first := []byte(`{"version": 1, "records": [{"step": "P1 preflight", "status": "failed"}]}`)
	second := []byte(`{"version": 1, "records": [{"step": "P2 core artifact", "status": "failed"}]}`)

	if err := os.WriteFile(Path(root), first, 0o600); err != nil {
		t.Fatalf("seed first: %v", err)
	}
	firstArchive, err := ArchiveJournal(root)
	if err != nil {
		t.Fatalf("first archive: %v", err)
	}
	if err := os.WriteFile(Path(root), second, 0o600); err != nil {
		t.Fatalf("seed second: %v", err)
	}
	secondArchive, err := ArchiveJournal(root)
	if err != nil {
		t.Fatalf("second archive: %v", err)
	}
	if firstArchive == secondArchive {
		t.Fatalf("both resets wrote %q, so the first record was lost", firstArchive)
	}
	for path, want := range map[string][]byte{firstArchive: first, secondArchive: second} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s holds %q, want %q", path, got, want)
		}
	}
}

func TestAResetOnAMachineWithNoRecordIsNotAnError(t *testing.T) {
	// Nothing to set aside is not a failure: a person can press the remedy twice,
	// or press it on a machine whose record somebody else already archived.
	root := stateRoot(t)
	archived, err := ArchiveJournal(root)
	if err != nil {
		t.Fatalf("ArchiveJournal on an empty root: %v", err)
	}
	if archived != "" {
		t.Fatalf("a reset with no record named %q", archived)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("a reset with no record created %d entries", len(entries))
	}
}

// -- catalogue: every action has one set of words (rule 10) --

func TestEveryKindHasOneSetOfWords(t *testing.T) {
	// A kind with no label is an action the screen would have to describe itself,
	// which is how a label and a kind came to disagree on main. A new kind cannot
	// be added without words.
	seen := map[string]Kind{}
	for kind := Kind(0); kind < kindCount; kind++ {
		label := KindLabel(kind)
		if strings.TrimSpace(label) == "" {
			t.Errorf("kind %d has no label", int(kind))
			continue
		}
		remedy, ok := RemedyFor(kind)
		if !ok {
			t.Errorf("kind %q has no canonical remedy", label)
			continue
		}
		if remedy.Label != label || remedy.Kind != kind {
			t.Errorf("RemedyFor(%q) = %+v, want its own label and kind", label, remedy)
		}
		// Two kinds may share words only when they perform the same act
		// (Repair and FlipToPrevious both mean "repair"); otherwise the words
		// stop naming an action.
		if other, ok := seen[label]; ok && !sameAct(other, kind) {
			t.Errorf("kinds %d and %d share the label %q but are different acts", int(other), int(kind), label)
		}
		seen[label] = kind
	}
}

// sameAct says whether two kinds are deliberately the same act under two names.
func sameAct(a, b Kind) bool {
	pair := func(x, y Kind) bool {
		return (a == x && b == y) || (a == y && b == x)
	}
	return pair(Repair, FlipToPrevious)
}

func TestApplyReachesTheHandForEveryOfferedKind(t *testing.T) {
	// Every kind the catalogue offers must have a case in Apply: an unhandled
	// kind is where a "wired" claim becomes a silent no-op.
	for kind := Kind(0); kind < kindCount; kind++ {
		hand := &recordingHand{}
		ctx := &fakeContext{}
		if err := Apply(kind, hand, ctx); err != nil {
			t.Errorf("Apply(%s) = %v, want the hand to be reached", KindLabel(kind), err)
			continue
		}
		if len(hand.seen) == 0 || hand.seen[len(hand.seen)-1] != kind {
			t.Errorf("Apply(%s) did not reach the hand (seen %v)", KindLabel(kind), hand.seen)
		}
	}
}

func TestTheJournalFactsCarryCatalogueWordsAndKinds(t *testing.T) {
	// The screen's job is choosing how to draw; it must not have to type the
	// words or pick the action, because that is how they came to disagree.
	cases := []struct {
		name     string
		err      error
		sentence string
		kind     Kind
	}{
		{"newer", versionErr(2), "newer Muse", ResetJournal},
		{"older", versionErr(0), "older Muse", ResetJournal},
		{"damaged", damagedErr(), "damaged", ResetJournal},
		{"unreadable", fmt.Errorf("%w: permission denied", ErrCorrupt), "couldn't be read", Kind(-1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			failure, ok := JournalFailureFor(c.err)
			if !ok {
				t.Fatalf("JournalFailureFor(%v) did not recognise the fact", c.err)
			}
			if !strings.Contains(failure.Sentence, c.sentence) {
				t.Fatalf("sentence %q does not say %q", failure.Sentence, c.sentence)
			}
			if c.kind < 0 {
				// The unreadable fact offers NO action: nothing can honestly be
				// offered for bytes nobody saw, and a button here is the defect
				// rule 10 exists for.
				if len(failure.Remedies) != 0 {
					t.Fatalf("the unreadable fact offers %v, want nothing", failure.Remedies)
				}
				return
			}
			if len(failure.Remedies) != 1 {
				t.Fatalf("remedies = %v, want exactly one for this fact", failure.Remedies)
			}
			got := failure.Remedies[0]
			if got.Kind != c.kind {
				t.Fatalf("action = %s, want %s", KindLabel(got.Kind), KindLabel(c.kind))
			}
			if got.Label != KindLabel(got.Kind) {
				t.Fatalf("label %q disagrees with its kind %s", got.Label, KindLabel(got.Kind))
			}
			if !sentenceNamesAction(failure.Sentence, got.Kind) {
				t.Fatalf("the sentence does not name the action %q it offers:\n%s",
					got.Label, failure.Sentence)
			}
			// Containment is a property of the string; grammar is a property of the
			// sentence, and a containment test cannot see the difference between
			// "X). Start it over" and "X), or start it over" - the second has
			// nothing to be the alternative of. The instruction must therefore
			// begin after a completed sentence, not inside the fact's own clause.
			if !instructionFollowsAFullStop(failure.Sentence, got.Label) {
				t.Fatalf("the instruction %q is spliced into the fact rather than following it:\n%s",
					got.Label, failure.Sentence)
			}
			// And it must not name a mechanism this build does not have: there is
			// no in-app update path, so the sentence says "install", not "update".
			if strings.Contains(failure.Sentence, "Update the app") {
				t.Fatalf("the sentence names an update path this build does not have:\n%s",
					failure.Sentence)
			}
		})
	}
}

func versionErr(found int) error {
	journal := Journal{Version: found, Records: nil}
	_ = journal
	return versionError(found)
}

func damagedErr() error { return damagedError("it names no version") }

func TestTheUnreadableFactCarriesItsPathAsDataAndNeverInTheSentence(t *testing.T) {
	// The catalogue owns the fact; the screen owns the layout. A path inside the
	// sentence wraps with the prose - at 60 columns it broke into two half-paths
	// pointing at neither (wizard's measurement) - so it arrives in File instead,
	// and the sentence must not smuggle it back in.
	root := stateRoot(t)
	err := fmt.Errorf("%w: permission denied", ErrCorrupt)

	plain, ok := JournalFailureFor(err)
	if !ok {
		t.Fatal("the unreadable fact was not recognised")
	}
	if plain.File != "" {
		t.Fatalf("a caller that gave no root was handed the file %q", plain.File)
	}
	if strings.Contains(plain.Sentence, root) {
		t.Fatalf("the root leaked into a sentence: %q", plain.Sentence)
	}

	at, ok := JournalFailureForAt(err, root)
	if !ok {
		t.Fatal("the unreadable fact was not recognised with a root")
	}
	if at.File != Path(root) {
		t.Fatalf("File = %q, want %q", at.File, Path(root))
	}
	// The whole point: the sentence stays prose, and the path has its own row.
	if strings.Contains(at.Sentence, root) || strings.Contains(at.Sentence, "It is at") {
		t.Fatalf("the path was put back inside a sentence that wraps: %q", at.Sentence)
	}
	if at.Class != plain.Class {
		t.Fatalf("the two entry points disagree about the class: %d vs %d", int(plain.Class), int(at.Class))
	}
	if len(at.Remedies) != 0 {
		t.Fatalf("naming the file grew an action: %v", at.Remedies)
	}

	// A fact with an action is not given a file: only the unreadable case has
	// nothing else to offer, and a damaged record is told what is wrong with it.
	damaged, ok := JournalFailureForAt(damagedErr(), root)
	if !ok {
		t.Fatal("the damaged fact was not recognised")
	}
	if damaged.File != "" {
		t.Fatalf("a damaged record grew a file row: %q", damaged.File)
	}
	if len(damaged.Remedies) != 1 || damaged.Remedies[0].Kind != ResetJournal {
		t.Fatalf("the damaged record lost its reset: %v", damaged.Remedies)
	}
}

func sentenceNamesAction(sentence string, kind Kind) bool {
	marker := map[Kind]string{
		ResetJournal: "start",
		ShowLog:      "log",
		Quit:         "quit",
		Retry:        "retry",
	}
	want, ok := marker[kind]
	if !ok {
		return true // no marker defined for this act; the label check still applies
	}
	return strings.Contains(strings.ToLower(sentence), want)
}

// instructionFollowsAFullStop says whether the action's words begin after the fact
// has finished being a sentence. It is a SHAPE check, the neighbour of the
// containment check above: containment says the sentence names the action, this says
// the sentence can be read aloud. "…reads 1), or start the install over" passes
// containment and fails this, which is exactly how the older sentence shipped once.
//
// The rule is deliberately weak enough to permit both good forms - "Fact. Act;
// reason." and "Fact. Do A, or do B; reason." - and strong enough to reject an
// instruction introduced from inside a parenthetical clause. Limitation: a fact
// sentence that itself contains a full stop (a version like 0.1.0) would satisfy it
// early; the journal's facts are integers, so this holds today and the comment is
// here so the next person sees the edge rather than trusting it blindly.
func instructionFollowsAFullStop(sentence, label string) bool {
	i := strings.Index(strings.ToLower(sentence), strings.ToLower(label))
	if i < 0 {
		return false
	}
	return strings.Contains(sentence[:i], ".")
}
