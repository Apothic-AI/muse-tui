package provision

// swarm-erj.60's mechanics acceptance: the elevation chain, the window's
// lifecycle, and the helper's outcome vocabulary.
//
// These tests are deliberately at the mechanics layer, not the screen: they
// assert what the wizard is handed (a path, a sentence, a command, times) and
// what a crash or a cancel leaves behind. No goldens, no rendering, no D-Bus.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// -- the elevation chain ---------------------------------------------------

func TestElevationPlansEachDocumentedPath(t *testing.T) {
	cases := []struct {
		name    string
		facts   ElevationFacts
		path    ElevationPath
		command bool
		polling bool
	}{
		{
			name:  "pre-authorised, no prompt at all",
			facts: ElevationFacts{PkexecPresent: true, AgentPresent: true, Preauthorised: true},
			path:  PathPreauthorised,
		},
		{
			name:  "OS dialog mediates",
			facts: ElevationFacts{PkexecPresent: true, AgentPresent: true},
			path:  PathDialog,
		},
		{
			name:    "no agent: print the exact command and poll",
			facts:   ElevationFacts{PkexecPresent: true, AgentPresent: false},
			path:    PathNoAgent,
			command: true,
			polling: true,
		},
		{
			name:  "no way to ask at all",
			facts: ElevationFacts{},
			path:  PathDeclined,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := PlanElevation(tc.facts, "")
			if plan.Path != tc.path {
				t.Fatalf("path = %q, want %q", plan.Path, tc.path)
			}
			if strings.TrimSpace(plan.Sentence) == "" {
				t.Fatal("no sentence for the path")
			}
			if got := plan.Command != ""; got != tc.command {
				t.Fatalf("a command was offered: %v (want %v): %q", got, tc.command, plan.Command)
			}
			if plan.NeedsPolling != tc.polling {
				t.Fatalf("NeedsPolling = %v, want %v", plan.NeedsPolling, tc.polling)
			}
		})
	}
}

func TestTheElevationCommandIsFixedAndCarriesNothingFromTheTokenOrThePerson(t *testing.T) {
	// The seam is invoked with exactly one fixed command and no arguments
	// derived from the token or any user input. This is asserted at the argv the
	// helper would actually receive, not at the plan.
	plan := PlanElevation(ElevationFacts{PkexecPresent: true, AgentPresent: false}, "")
	if plan.Command == "" {
		t.Fatal("the no-agent path offered no command")
	}
	if !strings.Contains(plan.Command, "musegadget pair") {
		t.Fatalf("the printed command is not the fixed pairing command: %q", plan.Command)
	}
	for _, forbidden := range []string{"mgst_", token(), "$TOKEN", "--token", "="} {
		if strings.Contains(plan.Command, forbidden) {
			t.Fatalf("the command carries %q: %q", forbidden, plan.Command)
		}
	}

	// And the argv itself, through the real runner.
	recorder := &recordingExec{}
	if err := RunPairing(context.Background(), Privilege{Prefix: PkexecPrefix(), Token: NewSecret(token())}, recorder); err != nil {
		t.Fatalf("run pairing: %v", err)
	}
	argv, env := recorder.last()
	want := []string{"pkexec", "musegadget", "pair"}
	if len(argv) != len(want) {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
	for i := range want {
		if argv[i] != want[i] {
			t.Fatalf("argv = %v, want %v", argv, want)
		}
	}
	if len(env) != 0 {
		t.Fatalf("the pairing child got environment additions %v; the fixed command needs none", env)
	}
}

func TestEveryPairOutcomeHasItsOwnSentence(t *testing.T) {
	outcomes := []PairOutcome{
		PairPaired, PairWindowClosed, PairAlreadyPaired, PairInvalidSDKToken,
		PairAuthFailed, PairStorageError, PairTrustStore, PairServiceUnreachable,
	}
	seen := map[string]PairOutcome{}
	for _, outcome := range outcomes {
		sentence := PairSentence(outcome)
		if strings.TrimSpace(sentence) == "" {
			t.Fatalf("%s has no sentence", outcome)
		}
		if other, dup := seen[sentence]; dup {
			t.Fatalf("%s and %s share a sentence: %q", other, outcome, sentence)
		}
		seen[sentence] = outcome
		// The sentences are drawn by the TUI's mono tier too.
		for _, r := range sentence {
			if r > 0x7F {
				t.Fatalf("%s sentence is not ASCII: %q", outcome, sentence)
			}
		}
	}
	// The cancelled window says the one thing a person needs to hear.
	if got := PairSentence(PairWindowClosed); !strings.Contains(got, "nothing was paired") {
		t.Fatalf("the closed-window sentence does not say nothing happened: %q", got)
	}
}

func TestTheHelperVocabularyIsClassifiedBeforeTheExitCode(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
		stderr string
		code   int
		want   PairOutcome
	}{
		{"paired", "status: PAIRED\n", "", 0, PairPaired},
		{"already", "ALREADY_PAIRED", "", 0, PairAlreadyPaired},
		{"token", "", "INVALID_SDK_TOKEN: mgst_x", 1, PairInvalidSDKToken},
		{"auth", "auth_failed", "", 1, PairAuthFailed},
		{"storage", "error_storage", "", 1, PairStorageError},
		{"trust", "trust_store", "", ExitTrustStore, PairTrustStore},
		{"service", "service_unreachable", "", 1, PairServiceUnreachable},
		{"closed", "window_closed", "", 1, PairWindowClosed},
		// Exit 78 must never be read as a plain failure when the vocabulary is
		// silent, because it is the one code with an explanation of its own.
		{"bare 78", "", "", ExitTrustStore, PairTrustStore},
		{"dismissed", "", "", ExitNotAuthorized, PairAuthFailed},
		{"no agent", "", "", ExitNoAgent, PairAuthFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyPairOutput(tc.stdout, tc.stderr, tc.code); got != tc.want {
				t.Fatalf("classified %q, want %q", got, tc.want)
			}
		})
	}
}

// -- the window's lifecycle ------------------------------------------------

func windowAt(t *testing.T) (PairWindow, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	window := PairWindow{
		StateRoot: t.TempDir(),
		Exec:      &recordingExec{},
		Now:       clock,
	}
	return window, &now
}

// openRecord writes a window record the way a previous run would have left it,
// so a resume can be tested without pretending a synchronous helper is still
// running.
func openRecord(t *testing.T, window PairWindow, startedAt time.Time) {
	t.Helper()
	if err := window.save(windowRecord{
		StartedAt: startedAt.UTC().Format(time.RFC3339),
		ExpiresAt: startedAt.Add(PairWindowDuration).UTC().Format(time.RFC3339),
		Helper:    true,
	}); err != nil {
		t.Fatalf("write window record: %v", err)
	}
}

func TestAResumeReattachesToAnOpenWindowInsteadOfOpeningASecond(t *testing.T) {
	// The rule this protects: two advertisements is how a phone pairs with the
	// wrong instance. A record already open means nothing new is started, and
	// the screen is told it reattached.
	window, now := windowAt(t)
	recorder := window.Exec.(*recordingExec)
	openRecord(t, window, *now)

	state, outcome, err := window.Start(context.Background())
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if outcome != "" {
		t.Fatalf("resume reported an outcome %q; nothing was started", outcome)
	}
	if !state.Open || !state.Reattached {
		t.Fatalf("resume did not reattach: %+v", state)
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("resume started a second helper: %v", recorder.argv)
	}
	// The facts the screen needs are times, not a rendering.
	if got := state.ExpiresAt.Sub(state.OpenedAt); got != PairWindowDuration {
		t.Fatalf("window is %v long, want %v", got, PairWindowDuration)
	}
	if want := int(PairWindowDuration / time.Second); state.SecondsLeft != want {
		t.Fatalf("SecondsLeft = %d, want %d", state.SecondsLeft, want)
	}
	*now = now.Add(2 * time.Minute)
	if state := window.State(); state.SecondsLeft != 8*60 {
		t.Fatalf("after two minutes SecondsLeft = %d, want 480", state.SecondsLeft)
	}
}

func TestASuccessfulHelperClosesTheWindowAndReportsPaired(t *testing.T) {
	window, _ := windowAt(t)
	recorder := window.Exec.(*recordingExec)
	_, outcome, err := window.Start(context.Background())
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if outcome != PairPaired {
		t.Fatalf("outcome = %q, want PAIRED", outcome)
	}
	if len(recorder.argv) != 1 {
		t.Fatalf("the helper ran %d times, want 1", len(recorder.argv))
	}
	// The helper runs for the length of the window, so a returned helper is a
	// finished window: nothing may be left that a later launch reattaches to.
	if state := window.State(); state.Open {
		t.Fatalf("a returned helper left the window open: %+v", state)
	}
}

func TestACrashedAppReattachesUntilTheHelpersOwnTimerRunsOut(t *testing.T) {
	// The crash rule from the design: a crash leaves the helper advertising
	// until its own timer, so resume reattaches rather than opening a second
	// window - and once the timer is out, the window is over and a fresh one is
	// allowed. Liveness is bounded by expires_at because that is the only fact
	// this app has; see windowRecord for why there is no pid.
	window, now := windowAt(t)
	recorder := window.Exec.(*recordingExec)
	openRecord(t, window, *now)

	// Inside the window: reattach, start nothing.
	state, _, err := window.Start(context.Background())
	if err != nil {
		t.Fatalf("resume inside the window: %v", err)
	}
	if !state.Open || !state.Reattached {
		t.Fatalf("resume did not reattach: %+v", state)
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("resume started a helper: %v", recorder.argv)
	}

	// Past the helper's own timer: the window is over, so a fresh one is right.
	*now = now.Add(PairWindowDuration + time.Second)
	if state := window.State(); state.Open {
		t.Fatalf("an expired window still reported open: %+v", state)
	}
	_, outcome, err := window.Start(context.Background())
	if err != nil {
		t.Fatalf("start after expiry: %v", err)
	}
	if outcome != PairPaired {
		t.Fatalf("outcome = %q, want PAIRED from the fresh window", outcome)
	}
	if len(recorder.argv) != 1 {
		t.Fatalf("the helper started %d times, want 1 fresh window", len(recorder.argv))
	}
}

func TestAnExpiredWindowIsClosedWithoutTheScreenDoingArithmetic(t *testing.T) {
	window, now := windowAt(t)
	openRecord(t, window, *now)
	*now = now.Add(PairWindowDuration + time.Second)
	if state := window.State(); state.Open {
		t.Fatalf("an expired window reported open: %+v", state)
	}
}

func TestCancellingStopsTheWindowAndSaysNothingWasPaired(t *testing.T) {
	window, now := windowAt(t)
	openRecord(t, window, *now)
	outcome := window.Cancel()
	if outcome != PairWindowClosed {
		t.Fatalf("cancel outcome = %q", outcome)
	}
	if !strings.Contains(PairSentence(outcome), "nothing was paired") {
		t.Fatalf("cancel sentence = %q", PairSentence(outcome))
	}
	if state := window.State(); state.Open {
		t.Fatal("the window is still open after cancel")
	}
	if _, err := os.Stat(filepath.Join(window.StateRoot, windowFile)); !os.IsNotExist(err) {
		t.Fatal("the window record survived a cancel")
	}
	// Cancelling twice is not an error.
	if again := window.Cancel(); again != PairWindowClosed {
		t.Fatalf("second cancel = %q", again)
	}
}

func TestAFailedHelperClosesTheRecordSoTheNextLaunchDoesNotReattachToNothing(t *testing.T) {
	window, _ := windowAt(t)
	window.Exec = &recordingExec{code: ExitNotAuthorized}
	_, outcome, err := window.Start(context.Background())
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if outcome != PairAuthFailed {
		t.Fatalf("outcome = %q, want auth_failed", outcome)
	}
	if state := window.State(); state.Open {
		t.Fatal("a failed helper left an open window record behind")
	}
}

func TestACorruptWindowRecordIsReportedAndNeverTreatedAsPermissionToStart(t *testing.T) {
	window, _ := windowAt(t)
	if err := os.WriteFile(filepath.Join(window.StateRoot, windowFile), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, _, err := window.Load(); err == nil {
		t.Fatal("a corrupt window record loaded without complaint")
	}
	if state := window.State(); state.Open {
		t.Fatal("a corrupt record was read as an open window")
	}
}

// -- the name and the steps the screen shows -------------------------------

func TestTheDeviceNameIsTheSdkRuleInOnePlace(t *testing.T) {
	cases := map[string]string{
		"AA:BB:CC:DD:EE:FF": "MuseGadgetDDEEFF",
		"aa:bb:cc:dd:ee:ff": "MuseGadgetDDEEFF",
		"12-34-56-78-9A-BC": "MuseGadget789ABC",
		"":                  "MuseGadget",
		"nonsense":          "MuseGadget",
	}
	for mac, want := range cases {
		if got := DeviceName(mac); got != want {
			t.Errorf("DeviceName(%q) = %q, want %q", mac, got, want)
		}
	}
}

func TestThePhoneStepsNameTheDeviceAndNeverAskForAPassword(t *testing.T) {
	steps := PhoneSteps("MuseGadgetDDEEFF")
	if len(steps) == 0 {
		t.Fatal("no phone steps")
	}
	joined := strings.Join(steps, " ")
	if !strings.Contains(joined, "MuseGadgetDDEEFF") {
		t.Fatalf("the steps do not name the device: %q", joined)
	}
	for _, forbidden := range []string{"password", "sudo", "root", "token"} {
		if strings.Contains(strings.ToLower(joined), forbidden) {
			t.Fatalf("the steps mention %q: %q", forbidden, joined)
		}
	}
}

func TestRunPairingRefusalIsAnErrorAndNotASilentSuccess(t *testing.T) {
	for _, code := range []int{ExitNotAuthorized, ExitNoAgent} {
		recorder := &recordingExec{code: code}
		err := RunPairing(context.Background(), Privilege{Prefix: PkexecPrefix()}, recorder)
		if err == nil {
			t.Fatalf("exit %d was reported as success", code)
		}
		class, ok := Classify(err)
		if !ok || class != PrivilegeDeclined {
			t.Fatalf("exit %d classified %v, %v", code, class, ok)
		}
		if len(recorder.argv) != 1 {
			t.Fatalf("exit %d: %d attempts, want 1", code, len(recorder.argv))
		}
	}
}

func TestRunPairingStartFailureIsItsOwnSentence(t *testing.T) {
	recorder := &recordingExec{err: errors.New("no such file")}
	err := RunPairing(context.Background(), Privilege{Prefix: []string{"pkexec"}}, recorder)
	if err == nil {
		t.Fatal("a helper that could not start was reported as success")
	}
	if class, ok := Classify(err); !ok || class != ServiceWontStart {
		t.Fatalf("classified %v, %v; want the service class", class, ok)
	}
}
