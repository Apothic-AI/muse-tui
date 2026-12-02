package ui

// The wizard drives the provisioner (swarm-h8tp). The clause the leader named first
// is here in full: one test runs the REAL provision.Provision against a temp root,
// because a wizard driving a recording runner proves the recording.

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// realProvision is lifecycle's Provision, wired the way main wires it: mock mode,
// a temp root, and a resolver that has nothing to do.
func realProvision(root string) ProvisionRun {
	return func(ctx context.Context, token provision.Secret, onProgress func(provision.Progress)) (provision.Result, error) {
		launched := provision.Provision(ctx, provision.Environment{
			DataRoot:     filepath.Join(root, "data"),
			StateRoot:    filepath.Join(root, "state"),
			CacheRoot:    filepath.Join(root, "cache"),
			Home:         root,
			ExeDir:       root,
			Mock:         true,
			ExplicitCore: true,
			Token:        token,
			OnProgress:   onProgress,
		}, nil, func() error { return nil }, io.Discard)
		return launched.Result, nil
	}
}

// runnerModel is a model at S2 with a runner wired.
func runnerModel(t *testing.T, run ProvisionRun) Model {
	t.Helper()
	m := launchModel(t, "real", false)
	m.stateDir = filepath.Join(t.TempDir(), "state")
	m.SetProvisionRun(run)
	m.openWizard(wizard.Provision)
	m.enterProvision()
	return m
}

// runToCompletion drains one runner command and applies its message.
func runToCompletion(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		t.Fatal("no runner command")
	}
	msg := cmd()
	next, _ := press(t, m, msg)
	return next
}

// THE REAL ONE: the wizard runs provision.Provision against a temp root, and the
// journal it wrote is what the screen then shows.
func TestTheWizardDrivesTheRealProvisionerAgainstATempRoot(t *testing.T) {
	root := t.TempDir()
	m := runnerModel(t, realProvision(root))
	cmd := m.startProvisionRun(provision.Secret{})
	if cmd == nil {
		t.Fatal("the wizard produced no runner command")
	}
	m = runToCompletion(t, m, cmd)

	// The journal exists on disk, written by lifecycle's runner, not by this test.
	onDisk, err := provision.Load(filepath.Join(root, "state"))
	if err != nil {
		t.Fatalf("the real runner wrote no readable journal: %v", err)
	}
	if len(onDisk.Records) != len(provision.Steps) {
		t.Fatalf("the journal has %d records, want %d", len(onDisk.Records), len(provision.Steps))
	}
	if !onDisk.Complete {
		t.Fatalf("the real runner did not finish a mock install: %+v", onDisk.Records)
	}
	// And the model is showing what the runner wrote, not a guess.
	if done, total := m.provJournal.Progress(); done != total {
		t.Fatalf("the screen shows %d/%d after a complete run", done, total)
	}
	if m.provRunning {
		t.Fatal("the model still thinks a run is in progress")
	}
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if !strings.Contains(body, "7/7") {
		t.Fatalf("the screen does not show the finished count:\n%s", body)
	}
}

// Cancel reaches the RUN, not just the screen: the runner's context is cancelled
// and the model does not claim the install stopped before it did.
func TestCancelStopsTheRunnerAndDoesNotClaimAStopItHasNotSeen(t *testing.T) {
	root := t.TempDir()
	started := make(chan struct{})
	cancelled := make(chan struct{})
	var once sync.Once
	run := func(ctx context.Context, _ provision.Secret, _ func(provision.Progress)) (provision.Result, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		close(cancelled)
		return provision.Result{Journal: provision.NewJournal()}, ctx.Err()
	}
	m := runnerModel(t, run)
	cmd := m.startProvisionRun(provision.Secret{})
	if cmd == nil {
		t.Fatal("no runner command")
	}
	go func() { _ = cmd() }()
	<-started

	// The person presses esc while the step is running.
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if !m.provStopped {
		t.Fatal("esc did not mark the screen stopped")
	}
	if !m.provRunning {
		t.Fatal("the model claimed the run had stopped before it returned")
	}
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if !strings.Contains(body, "still running") {
		t.Fatalf("the screen claims a stop it has not seen:\n%s", body)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the runner's context was never cancelled")
	}
	_ = root
}

// A resume starts where the journal says, not at the beginning: the steps already
// done are not run again.
func TestResumeStartsWhereTheJournalSays(t *testing.T) {
	dir := t.TempDir()
	m := launchModel(t, "real", false)
	m.stateDir = dir
	journal := provision.NewJournal()
	now := fixedNow()
	journal.Finish(provision.Preflight, now, "")
	journal.Finish(provision.CoreArtifact, now, "")
	journal.Block(provision.SDKService, now, "waiting for the SDK token")
	if err := provision.Save(dir, journal); err != nil {
		t.Fatal(err)
	}
	ran := 0
	m.SetProvisionRun(func(ctx context.Context, token provision.Secret, _ func(provision.Progress)) (provision.Result, error) {
		ran++
		// The runner reads the journal from disk: this asserts what it would see.
		loaded, err := provision.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		next, ok := loaded.Next()
		if !ok || next != provision.SDKService {
			t.Fatalf("resume would start at %v, want %v", next, provision.SDKService)
		}
		loaded.Finish(provision.SDKService, now, "")
		if err := provision.Save(dir, loaded); err != nil {
			t.Fatal(err)
		}
		return provision.Result{Journal: loaded}, nil
	})
	m.openWizard(wizard.Provision)
	m.enterProvision()
	m = runToCompletion(t, m, m.startProvisionRun(provision.Secret{}))
	if ran != 1 {
		t.Fatalf("the runner ran %d times, want 1", ran)
	}
	if status := m.provJournal.Status(provision.Preflight); status != provision.Done {
		t.Fatalf("preflight is %s after a resume", status)
	}
	if status := m.provJournal.Status(provision.SDKService); status != provision.Done {
		t.Fatalf("the blocked step is %s after a resume", status)
	}
}

// The token reaches the runner once and is not kept: S3's sink starts the install
// and the model holds no copy afterwards.
func TestTheTokenReachesTheRunnerOnceAndIsNotKept(t *testing.T) {
	dir := t.TempDir()
	m := launchModel(t, "real", false)
	m.stateDir = dir
	var seen int
	var carried string
	m.SetProvisionRun(func(ctx context.Context, token provision.Secret, _ func(provision.Progress)) (provision.Result, error) {
		seen++
		carried = token.Raw()
		return provision.Result{Journal: provision.NewJournal()}, nil
	})
	m.SetTokenSink(m.TokenSinkCheck)
	m.openWizard(wizard.Token)
	m = pasteToken(t, m, fakeToken())
	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		// The install command the sink started has to be stepped, or nothing runs.
		m, _ = press(t, m, cmd())
	}
	if seen != 1 {
		t.Fatalf("the runner was called %d times", seen)
	}
	if carried != fakeToken() {
		t.Fatal("the runner did not receive the pasted token")
	}
	if !m.tokenDraft.IsZero() {
		t.Fatal("the model kept the token after handing it to the runner")
	}
	if strings.Contains(strings.Join([]string{carried}, ""), " ") {
		t.Fatal("the token was mangled on the way")
	}
}

// Without a runner the screen says it is showing the record, and the sink refuses.
func TestNoRunnerIsSaidOutLoud(t *testing.T) {
	m := launchModel(t, "real", false)
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Provision)
	m.enterProvision()
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if !strings.Contains(body, "shows the install record only") {
		t.Fatalf("a build with no runner does not say so:\n%s", body)
	}
	if err := m.TokenSinkCheck(provision.NewSecret(fakeToken())); err == nil {
		t.Fatal("the token sink accepted a token it could not place")
	}
}

// A progress event may refine the running row and nothing else: counts and statuses
// are the journal's, so an event cannot report the install finished while the record
// says two steps are done (swarm-111v's second acceptance clause, in the screen).
func TestAProgressEventCannotContradictTheJournal(t *testing.T) {
	m := provModel(t, journalAt(2, provision.Running, fixedNow()), false, false)
	m.provEvents = make(chan provision.Progress, 4)
	m.provRunning = true
	// A lying event: it claims every step is done.
	m, _ = press(t, m, provProgressMsg{progress: provision.Progress{
		Step: provision.SDKService, Done: 7, Total: 7, Detail: "installing the muse sdk",
	}})
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if !strings.Contains(body, "2/7") {
		t.Fatalf("the event moved the count away from the journal:\n%s", body)
	}
	if strings.Contains(body, "7/7") {
		t.Fatalf("the screen shows a completion the journal does not have:\n%s", body)
	}
	// The rows after the running one are still hollow: no step was marked done.
	if status := m.provJournal.Status(provision.Finalize); status == provision.Done {
		t.Fatal("the event marked a step done")
	}
	// The detail it carried IS shown: an event may say more.
	if !strings.Contains(body, "installing the muse sdk") {
		t.Fatalf("the event's detail was dropped:\n%s", body)
	}
}

// Done < 0 is the heartbeat: no denominator exists, so no bar is drawn for it.
func TestTheHeartbeatDrawsNoBar(t *testing.T) {
	m := provModel(t, journalAt(2, provision.Running, fixedNow()), false, false)
	m.provEvents = make(chan provision.Progress, 4)
	m.provRunning = true
	m, _ = press(t, m, provProgressMsg{progress: provision.Progress{
		Step: provision.SDKService, Done: -1, Total: 0,
		Detail: "Working - the installer doesn't report progress.",
	}})
	body := plain(strings.Join(m.provisionFrame(), "\n"))
	if !strings.Contains(squash(body), "the installer doesn't report progress") {
		t.Fatalf("the heartbeat sentence is not drawn:\n%s", body)
	}
	// The overall phase bar is the journal's and stays; what must not appear is a
	// determinate bar for the RUNNING step, which has no denominator.
	for _, row := range strings.Split(body, "\n") {
		if strings.Contains(row, "installer doesn't report progress") && strings.Contains(row, "#") {
			t.Fatalf("the heartbeat row draws a bar it has no number for: %q", row)
		}
		if strings.Contains(row, "0/0") {
			t.Fatalf("the heartbeat drew a zero denominator: %q", row)
		}
	}
}

// A step that reports its own denominator may show it, and the overall count still
// comes from the journal.
func TestAStepDenominatorDoesNotMoveThePhaseCount(t *testing.T) {
	m := provModel(t, journalAt(2, provision.Running, fixedNow()), false, false)
	m.provEvents = make(chan provision.Progress, 4)
	m.provRunning = true
	m, _ = press(t, m, provProgressMsg{progress: provision.Progress{
		Step: provision.SDKService, Done: 410, Total: 900, Detail: "downloading musegadget",
	}})
	body := squash(plain(strings.Join(m.provisionFrame(), "\n")))
	if !strings.Contains(body, "2/7") {
		t.Fatalf("the phase count is not the journal's:\n%s", body)
	}
	if !strings.Contains(body, "410/900") {
		t.Fatalf("the step's own denominator is not shown:\n%s", body)
	}
}
