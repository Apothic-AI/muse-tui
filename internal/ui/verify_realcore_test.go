package ui

// S6's verification reply, over a REAL muse-core in mock Link (swarm-v869).
//
// The gap this closes: every verification golden so far drives CheckVerify with
// text a test constructed, and the wiring reuses the chat's prompt path. A real
// process is where the assumptions break - framing across chunks, stopReason
// ordering, what a core actually says in the mock envelope - so this clause sends
// wizard.HelloMessage through the model's own prompt path to a real core and reads
// the real stream back.
//
// What this is: mock Link against a real process. It is NOT a live-Link result,
// no gadget is involved, and nothing here may be reported as one.
//
// What it deliberately does NOT claim:
//   - The expected outcome is a FAILURE. With a real transport field and nothing
//     paired, a real reply must classify as facts-lost: S6's promise cannot be
//     satisfied over mock Link, and this test exists to prove that it cannot.
//   - The TUI's transport field is set to real only because startVerify refuses to
//     send the hello in mock by design ("a rehearsal has no Muse to answer"). That
//     refusal is asserted below rather than worked around in silence.
//   - The 60 s reply bound is swarm-utk1's; this clause bounds itself generously so
//     a slow machine cannot turn it into a flake.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// realCoreBound bounds the whole clause: a hang fails with what arrived.
const realCoreBound = 90 * time.Second

// realCorePath is the sibling muse-core checkout. The clause skips, loudly, when
// the repository is not laid out that way.
func realCorePath(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "..", "muse-core", "run.sh")
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatalf("resolving %s: %v", path, err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Skipf("no muse-core checkout beside this module (%v), so the real core cannot be spawned", err)
	}
	return abs
}

// verifyOverRealCore sends the hello through the model's own command and folds
// the real stream through the model's own handlers.
func verifyOverRealCore(t *testing.T, transport string) (Model, string) {
	t.Helper()
	core := realCorePath(t)
	// The core's launcher finds its interpreter under the real HOME (~/.venvs);
	// state is isolated by --state-dir instead, so nothing it writes lands there.
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory, so the core's interpreter cannot be found: %v", err)
	}
	if _, err := os.Stat(filepath.Join(realHome, ".venvs", "muse-core", "bin", "python")); err != nil {
		t.Skipf("no muse-core venv at ~/.venvs/muse-core, so the real core cannot start: %v", err)
	}
	home := t.TempDir()
	client, err := acp.Spawn(
		[]string{core, "--transport", "mock", "--state-dir", filepath.Join(home, "mock")},
		[]string{"HOME=" + realHome, "PATH=/usr/bin:/bin"},
	)
	if err != nil {
		t.Fatalf("spawning the real muse-core in mock Link: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Initialize(); err != nil {
		t.Fatalf("initialize against the real core: %v", err)
	}
	session, err := client.NewSession("")
	if err != nil {
		t.Fatalf("session/new against the real core: %v", err)
	}

	m := convModel(t, false)
	m.client = client
	m.sessionID = session
	m.transport = transport
	m.stateDir = home
	m.openWizard(wizard.Verify)

	cmd := m.startVerify()
	if cmd == nil {
		t.Fatalf("startVerify sent nothing although a client is attached; screen:\n%s", screen(m))
	}

	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()

	var reply, thought strings.Builder
	deadline := time.After(realCoreBound)
	var finished tea.Msg
	for finished == nil {
		select {
		case u := <-client.Updates():
			// The model's own fold, not a reimplementation of it.
			next, _ := m.Update(updateMsg{u: u})
			m = next.(Model)
			switch u.Kind {
			case "agent_message_chunk":
				reply.WriteString(u.Text)
			case "agent_thought_chunk":
				thought.WriteString(u.Text)
			}
		case msg := <-done:
			finished = msg
		case <-deadline:
			t.Fatalf("the real core did not finish within %s; reply so far %q, thought %q", realCoreBound, reply.String(), thought.String())
		}
	}

	next, _ := m.Update(finished)
	m = next.(Model)
	return m, reply.String()
}

// verifyOverRealCoreRehearsal runs the same entry with the TUI's transport left at
// mock, where startVerify must refuse to send anything. It returns the model only
// when a command was produced, so the caller can report the violation.
func verifyOverRealCoreRehearsal(t *testing.T) (*Model, bool) {
	t.Helper()
	m := convModel(t, false)
	m.transport = "mock"
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Verify)
	// A client is deliberately absent: the mock refusal must happen before the
	// client check, or a rehearsal would report "no reply" instead of "not asked".
	if cmd := m.startVerify(); cmd != nil {
		return &m, true
	}
	return nil, false
}

// TestVerifyHelloOverARealCoreCannotVerifyInMockLink is the clause: the hello goes
// out through the chat's prompt path, the real core answers, and the classification
// refuses to call it verification.
func TestVerifyHelloOverARealCoreCannotVerifyInMockLink(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: this clause spawns the real muse-core")
	}

	// First the guard, asserted: in mock the same function sends nothing at all,
	// so a rehearsal cannot answer a question it has no Muse for.
	rehearsal, _ := verifyOverRealCoreRehearsal(t)
	if rehearsal != nil {
		t.Fatalf("a mock rehearsal started a verification send; screen:\n%s", screen(*rehearsal))
	}

	m, streamed := verifyOverRealCore(t, "real")
	t.Logf("the real core's reply was %q, stop %q", streamed, m.turnStopReason)

	if got := m.turnStopReason; got != "end_turn" {
		t.Fatalf("the real core's stop reason is %q, want end_turn; stream: %q", got, streamed)
	}
	if m.verifyOutcome != wizard.VerifyFactsLost {
		t.Fatalf("the outcome over mock Link is %q, want facts-lost: a real reply that cannot hold the four facts must never be recorded as verification; stream: %q", m.verifyOutcome, streamed)
	}
	if m.verifyOutcome == wizard.VerifyOk {
		t.Fatalf("verification succeeded over mock Link, which is the exact false claim this clause exists to prevent")
	}
	if !strings.Contains(strings.ToLower(streamed), "mock") {
		t.Fatalf("the real core's reply does not label itself as the mock transport: %q", streamed)
	}
	// The core echoes the message it was asked, so this is what proves the wiring
	// sent the FIXED hello rather than a message the caller chose: verification of a
	// message the person picked would be verification of the person.
	if !strings.Contains(streamed, wizard.HelloMessage) {
		t.Fatalf("the reply does not echo the fixed hello %q, so the wiring sent something else: %q", wizard.HelloMessage, streamed)
	}
	// The count must be what the model actually accumulated from the real stream,
	// not a number the test chose. Over a real core that stream includes the agent's
	// thought chunk, which the model dims inline and counts; whether S6 should count
	// only reply text is a product question for .61, reported rather than asserted.
	if !strings.Contains(streamed, "mock") {
		t.Fatalf("the reply text the test read from the stream is not the core's own: %q", streamed)
	}
	if want := len([]rune(streamed)); m.verifyChars < want {
		t.Fatalf("the count is %d but the real reply alone is %d runes: the number did not come from the stream", m.verifyChars, want)
	}
	if m.verifyChars == 0 {
		t.Fatalf("the reply arrived but the character count is zero")
	}
	if ev, ok := m.wizardDocument().Evidence[wizard.Verify]; ok && !ev.At.IsZero() {
		t.Fatalf("verification evidence was recorded for a reply that did not verify: %+v", ev)
	}
}

// __NEXT__

// buildDouble compiles a scripted core with one fault baked in at link time.
func buildDouble(t *testing.T, fault string) string {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "core")
	cmd := exec.Command("go", "build", "-o", out, "-ldflags", "-X main.fault="+fault, "./testdata/fakecore")
	cmd.Dir = filepath.Join("..", "..")
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the %s double: %v: %s", fault, err, raw)
	}
	return out
}

// verifyAgainst runs the same entry point against any core argv.
func verifyAgainst(t *testing.T, argv, env []string) Model {
	t.Helper()
	client, err := acp.Spawn(argv, env)
	if err != nil {
		t.Fatalf("spawning %s: %v", argv[0], err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Initialize(); err != nil {
		t.Fatalf("initialize against %s: %v", argv[0], err)
	}
	session, err := client.NewSession("")
	if err != nil {
		t.Fatalf("session/new against %s: %v", argv[0], err)
	}
	m := convModel(t, false)
	m.client = client
	m.sessionID = session
	m.transport = "real"
	m.stateDir = t.TempDir()
	m.openWizard(wizard.Verify)
	cmd := m.startVerify()
	if cmd == nil {
		t.Fatalf("startVerify sent nothing with a client attached")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	deadline := time.After(realCoreBound)
	var finished tea.Msg
	for finished == nil {
		select {
		case u := <-client.Updates():
			next, _ := m.Update(updateMsg{u: u})
			m = next.(Model)
		case msg := <-done:
			finished = msg
		case <-deadline:
			t.Fatalf("%s did not answer within %s", argv[0], realCoreBound)
		}
	}
	next, _ := m.Update(finished)
	return next.(Model)
}

// TestVerifyNotPairedReplyIsAFailureEvenWithEndTurn is acceptance 2's first half:
// the reply itself says the link is not paired, and the turn still ends cleanly.
// A clean stop reason must not upgrade that into verification.
func TestVerifyNotPairedReplyIsAFailureEvenWithEndTurn(t *testing.T) {
	core := buildDouble(t, "says_not_paired")
	dir := t.TempDir()
	m := verifyAgainst(t, []string{core, "--transport", "mock", "--state-dir", dir}, []string{"HOME=" + dir, "PATH=/usr/bin:/bin"})

	if got := m.turnStopReason; got != "end_turn" {
		t.Fatalf("the double's stop reason is %q, want end_turn: the clause is about a clean turn that must still fail", got)
	}
	if got := m.verifyOutcome; got != wizard.VerifySaysNotPaired {
		t.Fatalf("outcome = %q, want says-not-paired: a reply that says the link is not paired answered a different question; transcript:\n%s", got, join(m))
	}
	if m.verifyOutcome == wizard.VerifyOk {
		t.Fatalf("a not-paired reply was recorded as verification")
	}
}
