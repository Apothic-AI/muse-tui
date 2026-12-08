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
	"sync"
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
	if err := RunPairing(context.Background(), Privilege{Prefix: testEscalation, Token: NewSecret(token())}, recorder); err != nil {
		t.Fatalf("run pairing: %v", err)
	}
	argv, env := recorder.last()
	want := append(append([]string{}, testEscalation...), "musegadget", "pair")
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
	// The cancelled window says the one thing a person needs to hear - and the
	// one case where it must NOT say that has its own outcome.
	if got := PairSentence(PairWindowClosed); !strings.Contains(got, "nothing was paired") {
		t.Fatalf("the closed-window sentence does not say nothing happened: %q", got)
	}
	if got := PairSentence(PairWindowStillOpen); strings.Contains(got, "nothing was paired") {
		t.Fatalf("the still-open sentence claims nothing was paired: %q", got)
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
	result := window.Cancel()
	if result.Outcome != PairWindowClosed {
		t.Fatalf("cancel outcome = %q", result.Outcome)
	}
	if !strings.Contains(PairSentence(result.Outcome), "nothing was paired") {
		t.Fatalf("cancel sentence = %q", PairSentence(result.Outcome))
	}
	if state := window.State(); state.Open {
		t.Fatal("the window is still open after cancel")
	}
	if _, err := os.Stat(filepath.Join(window.StateRoot, windowFile)); !os.IsNotExist(err) {
		t.Fatal("the window record survived a cancel")
	}
	// Cancelling twice is not an error.
	if again := window.Cancel(); again.Outcome != PairWindowClosed {
		t.Fatalf("second cancel = %q", again.Outcome)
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

func TestTheDeviceNameIsTheSdkRuleOrNoNameAtAll(t *testing.T) {
	// Two kinds of case, and the second is the one that matters: an address that
	// cannot yield six hex digits gets NO name, never a name-shaped guess.
	named := map[string]string{
		"AA:BB:CC:DD:EE:FF": "MuseGadgetDDEEFF",
		"aa:bb:cc:dd:ee:ff": "MuseGadgetDDEEFF",
		"12-34-56-78-9A-BC": "MuseGadget789ABC",
	}
	for mac, want := range named {
		if got := DeviceName(mac); got != want {
			t.Fatalf("DeviceName(%q) = %q, want %q", mac, got, want)
		}
	}
	for _, mac := range []string{"", "nonsense", "abc", "12:34", "zz:zz:zz"} {
		if got := DeviceName(mac); got != "" {
			t.Fatalf("DeviceName(%q) returned %q; an unreadable identity has no name", mac, got)
		}
	}
}

func TestTheNamePropertyHoldsForEveryInput(t *testing.T) {
	// The guard asserts the PROPERTY of the name, not a list of cases, so a
	// future edit that reintroduces a name-shaped guess fails here even for an
	// input nobody thought of. swarm-tugt is exactly that edit.
	inputs := []string{
		"", " ", ":", "--", "nonsense", "MuseGadget", "mgst_aaaa",
		"AA:BB:CC:DD:EE:FF", "aa:bb:cc:dd:ee", "00:11:22:33:44:5", "000000",
		"abcdef", "ABCDEF", "01:23:45:67:89:ab", "zz:aa:bb:cc:dd:ee:ff",
		"MuseGadgetDDEEFF", "MuseGadget", strings.Repeat("f", 40),
	}
	for _, mac := range inputs {
		name := DeviceName(mac)
		if strings.HasPrefix(name, "MuseGadget") {
			tail := strings.TrimPrefix(name, "MuseGadget")
			if len(tail) != 6 {
				t.Fatalf("DeviceName(%q) = %q: the suffix is %d characters, want 6", mac, name, len(tail))
			}
			if len(name) != 16 {
				t.Fatalf("DeviceName(%q) = %q: length %d, want 16", mac, name, len(name))
			}
			for _, r := range tail {
				if !(r >= '0' && r <= '9') && !(r >= 'A' && r <= 'F') {
					t.Fatalf("DeviceName(%q) = %q: suffix is not six UPPERCASE hex digits", mac, name)
				}
			}
			continue
		}
		if name != "" {
			t.Fatalf("DeviceName(%q) = %q: neither a full SDK name nor nothing at all", mac, name)
		}
	}
}

func TestThePhoneStepsUseAPronounWhenThereIsNoName(t *testing.T) {
	withName := strings.Join(PhoneSteps("MuseGadgetDDEEFF"), " ")
	if !strings.Contains(withName, "MuseGadgetDDEEFF") {
		t.Fatalf("the steps do not name the device: %q", withName)
	}
	if strings.Contains(withName, "your gadget") {
		t.Fatalf("the steps used the pronoun although a name exists: %q", withName)
	}

	// The sentence a person actually reads, which is where the defect hurt: with
	// no name it must be followable, and it must not contain a name-shaped token
	// that no phone could ever show.
	for _, name := range []string{"", "MuseGadget"} {
		joined := strings.Join(PhoneSteps(name), " ")
		if name == "" {
			if !strings.Contains(joined, "your gadget") {
				t.Fatalf("the steps do not fall back to a pronoun: %q", joined)
			}
		}
		if name == "" && strings.Contains(joined, "MuseGadget") {
			t.Fatalf("the steps tell the person to look for a name they do not have: %q", joined)
		}
	}
}

func TestRunPairingRefusalIsAnErrorAndNotASilentSuccess(t *testing.T) {
	for _, code := range []int{ExitNotAuthorized, ExitNoAgent} {
		recorder := &recordingExec{code: code}
		err := RunPairing(context.Background(), Privilege{Prefix: testEscalation}, recorder)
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
	err := RunPairing(context.Background(), Privilege{Prefix: testEscalation}, recorder)
	if err == nil {
		t.Fatal("a helper that could not start was reported as success")
	}
	if class, ok := Classify(err); !ok || class != ServiceWontStart {
		t.Fatalf("classified %v, %v; want the service class", class, ok)
	}
}

// -- the pid-aware window: cancel really stops the helper ------------------

// fakeStarter records what was launched and hands back a chosen identity.
type fakeStarter struct {
	mu    sync.Mutex
	argv  [][]string
	pid   int
	ticks string
	err   error
}

func (f *fakeStarter) Start(ctx context.Context, argv []string, env map[string]string) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.argv = append(f.argv, append([]string(nil), argv...))
	if f.err != nil {
		return 0, "", f.err
	}
	return f.pid, f.ticks, nil
}

func TestALaunchedHelperIsRecordedWithItsIdentity(t *testing.T) {
	window, now := windowAt(t)
	starter := &fakeStarter{pid: 4242, ticks: "123456"}
	window.Launch = starter
	window.Exec = nil

	state, outcome, err := window.Start(context.Background())
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if outcome != "" || !state.Open {
		t.Fatalf("outcome %q state %+v", outcome, state)
	}
	if len(starter.argv) != 1 {
		t.Fatalf("helper started %d times, want 1", len(starter.argv))
	}
	record, ok, err := window.Load()
	if err != nil || !ok {
		t.Fatalf("load: %v %v", err, ok)
	}
	if record.PID != 4242 || record.StartTicks != "123456" {
		t.Fatalf("record identity = %d/%q, want 4242/123456", record.PID, record.StartTicks)
	}
	_ = now
}

func TestCancelStopsALiveHelperAndForgetsIt(t *testing.T) {
	// The real thing: a real child, started through the real starter, stopped by
	// Cancel because the identity matches. Not a fake - the claim is that a
	// process actually goes away.
	dir := t.TempDir()
	window := PairWindow{
		StateRoot: dir,
		Now:       time.Now,
		Launch:    stubStarter{Prefix: []string{"/bin/sh", "-c", "sleep 30"}},
	}
	state, _, err := window.Start(context.Background())
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !state.Open {
		t.Fatalf("a launched window is not open: %+v", state)
	}
	record, ok, err := window.Load()
	if err != nil || !ok || record.PID <= 0 {
		t.Fatalf("no pid recorded: %+v %v %v", record, ok, err)
	}
	pid := record.PID
	if !helperAlive(pid, record.StartTicks) {
		t.Fatalf("pid %d is not alive after starting it", pid)
	}

	if result := window.Cancel(); result.Outcome != PairWindowClosed {
		t.Fatalf("cancel = %q", result.Outcome)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !helperAlive(pid, record.StartTicks) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the helper (pid %d) is still running after cancel", pid)
}

// stubStarter starts a real child with a chosen argv, so a test can use a sleep
// whose pid it can observe without depending on pkexec or pairing.
type stubStarter struct{ Prefix []string }

func (s stubStarter) Start(ctx context.Context, argv []string, env map[string]string) (int, string, error) {
	return OSStarter{}.Start(ctx, s.Prefix, env)
}

func TestAHelperThatDiedIsNotALiveWindowAndKeepsNoStaleRecord(t *testing.T) {
	// The failure the pid closes: a helper that exits immediately must not look
	// like an open window for the next ten minutes.
	window := PairWindow{
		StateRoot: t.TempDir(),
		Now:       time.Now,
		Launch:    stubStarter{Prefix: []string{"/bin/sh", "-c", "exit 0"}},
	}
	if _, _, err := window.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(150 * time.Millisecond) // let the child exit and be reaped
	if state := window.State(); state.Open {
		t.Fatalf("a helper that has exited reported an open window: %+v", state)
	}
}

func TestStartTicksReadsField22AfterTheCommandName(t *testing.T) {
	// A process name containing spaces and parentheses must not shift the fields.
	stat := "1234 (a b) (c) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 999999 20 21"
	if got := startTicksFromStat(stat); got != "999999" {
		t.Fatalf("field 22 = %q, want 999999", got)
	}
	if got := startTicksFromStat("garbage"); got != "" {
		t.Fatalf("garbage stat gave %q", got)
	}
}

func TestAPidWithADifferentStartTimeIsNotOurHelper(t *testing.T) {
	// The reason identity is pid AND start time: a pid is reused, and a cancel
	// that signalled a reused pid would stop somebody else's process. This uses
	// a pid that certainly exists - this test's own - and shows that the right
	// start time matches while a wrong one does not.
	pid := os.Getpid()
	real := procStartTicks(pid)
	if real == "" {
		t.Skip("no /proc start time on this machine")
	}
	if !helperAlive(pid, real) {
		t.Fatal("this process is not recognised as itself")
	}
	if helperAlive(pid, "1") {
		t.Fatal("a pid with a different start time was accepted as our helper")
	}
}

// -- cancel: identity, escalation, and the honest failure ------------------

func launchedWindow(t *testing.T, body string) PairWindow {
	t.Helper()
	// A FILE, not `sh -c`: dash optimises a `-c` command list into an exec, which
	// throws the trap away, so a trap written inline silently does not trap. A
	// script file keeps the shell alive as the process we signal, which is what
	// makes the escalation observable instead of assumed.
	path := filepath.Join(t.TempDir(), "helper.sh")
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("write helper: %v", err)
	}
	return PairWindow{
		StateRoot: t.TempDir(),
		Now:       time.Now,
		Launch:    stubStarter{Prefix: []string{"/bin/sh", path}},
	}
}

// waitGone polls for a process to disappear, so a test observes rather than
// assumes.
func waitGone(pid int, ticks string, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if !helperAlive(pid, ticks) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return !helperAlive(pid, ticks)
}

func TestCancelEscalatesToKillForAHelperThatTrapsTerm(t *testing.T) {
	// Escalation observed, not assumed: the helper ignores SIGTERM, so only the
	// KILL half of bound-then-escalate can end it.
	// A LOOP, not a single sleep: when TERM kills the group's sleep, a script
	// whose last command that was simply falls off the end and exits, which is
	// not escalation and not a trap. The loop keeps the shell alive until the
	// KILL half runs.
	window := launchedWindow(t, "#!/bin/sh\ntrap '' TERM\nwhile :; do sleep 300; done\n")
	if _, _, err := window.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	record, ok, err := window.Load()
	if err != nil || !ok || record.PID <= 0 {
		t.Fatalf("no pid recorded: %+v %v %v", record, ok, err)
	}
	pid, ticks := record.PID, record.StartTicks

	// Let the helper reach its advertising state before cancelling. In reality a
	// person cancels a window that is up; cancelling in the microseconds after
	// exec would test a process that has not installed its trap yet, which is
	// not the case the escalation exists for.
	time.Sleep(250 * time.Millisecond)

	cancelStart := time.Now()
	result := window.Cancel()
	t.Logf("cancel took %v, outcome %q", time.Since(cancelStart).Round(time.Millisecond), result.Outcome)
	if result.Outcome != PairWindowClosed {
		t.Fatalf("cancel = %q, want closed (the helper must die inside the bound)", result.Outcome)
	}
	if !waitGone(pid, ticks, 3*time.Second) {
		t.Fatalf("a TERM-trapping helper (pid %d) survived the escalation", pid)
	}
	// And its process GROUP is gone: killing the parent alone would leave the
	// sleep it started running with the advertisement up.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !groupAlive(pid) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the helper's process group %d survived the escalation", pid)
}

func TestCancelDoesNotSignalAReusedPid(t *testing.T) {
	// The .39 rule, applied here: identity is pid AND start time. This starts a
	// REAL child, records its pid with a start time that is not its own, and
	// cancels. If the identity check were dropped the cancel would signal a
	// process it did not start; the assertion is that the child is untouched.
	pid, ticks, err := OSStarter{}.Start(context.Background(),
		[]string{"/bin/sh", "-c", "sleep 300"}, nil)
	if err != nil {
		t.Fatalf("start the bystander: %v", err)
	}
	t.Cleanup(func() { _ = terminateHelper(pid, ticks) })

	window := PairWindow{StateRoot: t.TempDir(), Now: time.Now}
	now := time.Now()
	if err := window.save(windowRecord{
		StartedAt:  now.UTC().Format(time.RFC3339),
		ExpiresAt:  now.Add(PairWindowDuration).UTC().Format(time.RFC3339),
		Helper:     true,
		PID:        pid,
		StartTicks: "1", // not this child's start time
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	result := window.Cancel()
	if result.Outcome != PairWindowClosed {
		t.Fatalf("cancel = %q, want closed (the pid is not ours any more)", result.Outcome)
	}
	if !helperAlive(pid, ticks) {
		t.Fatal("a process we did not start was signalled")
	}
}

func TestCancelWhenTheHelperIsAlreadyGoneIsNotAnError(t *testing.T) {
	window := launchedWindow(t, "#!/bin/sh\nexit 0\n")
	if _, _, err := window.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	record, _, _ := window.Load()
	if record.PID > 0 && !waitGone(record.PID, record.StartTicks, 2*time.Second) {
		t.Skip("the helper did not exit in time on this machine")
	}
	result := window.Cancel()
	if result.Outcome != PairWindowClosed {
		t.Fatalf("cancel = %q, want closed", result.Outcome)
	}
}

func TestACancelThatCannotStopTheHelperSaysSoInsteadOfClaimingItClosed(t *testing.T) {
	// The honest failure beats the clean lie: the helper could not be stopped, so
	// the sentence says the window is still open and names when it closes by
	// itself. The record is KEPT, because it is the truth and a later attempt
	// needs it.
	//
	// The helper here is REAL and alive; only its stopping is injected to fail,
	// because a "still open" window whose process is already gone would be a
	// contradiction rather than the case under test.
	window := launchedWindow(t, "sleep 30")
	if _, _, err := window.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	record, ok, err := window.Load()
	if err != nil || !ok || record.PID <= 0 {
		t.Fatalf("no pid recorded: %+v %v %v", record, ok, err)
	}
	t.Cleanup(func() { _ = terminateHelper(record.PID, record.StartTicks) })

	window.Terminate = func(int, string) error { return errStillRunning }

	state := window.State()
	if !state.Open {
		t.Fatalf("the helper is running, so the window must be open: %+v", state)
	}

	result := window.Cancel()
	if result.Outcome != PairWindowStillOpen {
		t.Fatalf("cancel = %q, want still-open", result.Outcome)
	}
	sentence := PairSentenceAt(result.Outcome, result.State.ExpiresAt)
	if strings.Contains(sentence, "nothing was paired") {
		t.Fatalf("the sentence claims nothing was paired: %q", sentence)
	}
	if !strings.Contains(sentence, "still open") {
		t.Fatalf("the sentence does not admit the window is open: %q", sentence)
	}
	if !strings.Contains(sentence, "UTC") {
		t.Fatalf("the sentence does not name when it closes: %q", sentence)
	}
	if _, ok, err := window.Load(); err != nil || !ok {
		t.Fatalf("the record was discarded despite the window still being open: %v %v", ok, err)
	}
}
