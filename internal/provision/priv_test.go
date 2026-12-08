package provision

// swarm-erj.48's acceptance, one test per clause.
//
// The subject is a credential and a privilege dialog, so the tests are written
// to fail loudly in the two ways that matter: a token that reaches argv, and a
// dialog outcome that becomes a crash or a retry loop instead of a sentence.
//
// Clause 1 is measured for real - a child is spawned and its own
// /proc/<pid>/cmdline is read - because the claim "not in argv" is exactly the
// kind of claim that a mock can make true. The rest use a recording Exec, so no
// polkit, no root and no installer is needed.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// token is a syntactically valid Muse SDK token, used only inside a test.
func token() string {
	// Exactly TokenLength characters: the sink validates the shape before it
	// hands a credential to a privileged child, so a fixture that is 89
	// characters long is a fixture the app rightly refuses.
	return TokenPrefix + strings.Repeat("a1b2c3d4", 5) + "abc"
}

// testEscalation is the stand-in escalation every test path in this package
// uses. The real prefix is not merely unused here: PkexecPrefix refuses to hand
// it out in a test process, and RunInstaller, RunPairing and PairWindow.Start
// refuse it before any child exists (swarm-l47d.11). A fixture that needs to
// exec its own argv writes a stand-in script instead (fakeEscalationPrefix in
// priv_account_test.go); nothing in a test names the system binary.
var testEscalation = []string{"test-escalation"}

// recordingExec records what the child would have seen.
//
// It implements Interactive as well as Exec, because a run that carries the
// token is now answered on a terminal (swarm-l47d.6): the recorder keeps the
// Answers the app would have typed, which is where the token is allowed to be.
type recordingExec struct {
	mu   sync.Mutex
	argv [][]string
	envs []map[string]string
	// answers is one entry per interactive run: the prompts the app would have
	// answered, with the replies it would have typed.
	answers [][]Answer
	// silentPrompts makes an interactive run report that the child printed no
	// prompt at all. That is the arm for "the installer finished without asking
	// for the token", which must be a failure, never a silent success.
	silentPrompts bool
	code          int
	err           error
}

func (r *recordingExec) Run(ctx context.Context, argv []string, env map[string]string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.argv = append(r.argv, append([]string(nil), argv...))
	copied := map[string]string{}
	for key, value := range env {
		copied[key] = value
	}
	r.envs = append(r.envs, copied)
	return r.code, r.err
}

func (r *recordingExec) RunInteractive(_ context.Context, argv []string, answers []Answer) (InteractiveResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.argv = append(r.argv, append([]string(nil), argv...))
	r.envs = append(r.envs, map[string]string{})
	r.answers = append(r.answers, append([]Answer(nil), answers...))
	result := InteractiveResult{Code: r.code}
	if !r.silentPrompts {
		for _, answer := range answers {
			result.Answered = append(result.Answered, answer.Prompt)
		}
	}
	return result, r.err
}

// lastAnswers is the Answers of the last interactive run, if any.
func (r *recordingExec) lastAnswers() []Answer {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.answers) == 0 {
		return nil
	}
	return r.answers[len(r.answers)-1]
}

func (r *recordingExec) last() ([]string, map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.argv) == 0 {
		return nil, nil
	}
	return r.argv[len(r.argv)-1], r.envs[len(r.envs)-1]
}

// answersIncludeToken reports whether the token was prepared as the reply to the
// installer's own prompt, which is the only place it is allowed to be.
func answersIncludeToken(answers []Answer, want string) bool {
	for _, answer := range answers {
		if answer.Prompt == tokenPrompt && answer.Reply.Raw() == want {
			return true
		}
	}
	return false
}

// pinned writes an installer with a known digest and returns it pinned.
func pinned(t *testing.T, body string) SDKInstaller {
	t.Helper()
	path := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("write installer: %v", err)
	}
	digest := sha256.Sum256([]byte(body))
	return SDKInstaller{Path: path, SHA256: hex.EncodeToString(digest[:])}
}

// -- clause 1: the token never appears in a child's /proc/<pid>/cmdline -----

func TestTokenNeverReachesTheChildArgv(t *testing.T) {
	// Not a mock: a real child, and its real cmdline, read from /proc while it
	// is alive. A sleep is the child because the claim is about what the kernel
	// records, not about what our own struct holds.
	secret := NewSecret(token())
	marker := token()

	// The child's argv deliberately carries no token; the token goes in its
	// environment. If any code path ever appended it to argv, this test would
	// find it in cmdline below.
	argv := []string{"/bin/sh", "-c", "sleep 0.4"}
	env := map[string]string{"MUSEGADGET_SDK_TOKEN": secret.Raw()}

	type probe struct {
		code int
		err  error
		pid  int
	}
	done := make(chan probe, 1)

	// The same Exec the app uses, driven directly so the pid is observable.
	go func() {
		code, err := OSExec{}.Run(context.Background(), argv, env)
		done <- probe{code: code, err: err}
	}()

	// Find the child by an explicit field (its argv0 is /bin/sh, its command is
	// a sleep) rather than by a command-line pattern that could match this test
	// process or a sibling lane.
	pid := findSleepingShell(t)
	if pid == 0 {
		<-done
		t.Fatalf("the child never appeared; a cmdline claim that cannot be observed is not a proof")
	}

	cmdline, err := os.ReadFile("/proc/" + itoa(pid) + "/cmdline")
	if err != nil {
		t.Fatalf("reading the child's cmdline: %v", err)
	}
	if strings.Contains(string(cmdline), marker) {
		t.Fatalf("the token is in the child's /proc/%d/cmdline: %q", pid, string(cmdline))
	}
	// The environment is where it belongs, and it is there: a test that only
	// proved absence would pass if the token were dropped entirely.
	environ, err := os.ReadFile("/proc/" + itoa(pid) + "/environ")
	if err != nil {
		t.Fatalf("reading the child's environ: %v", err)
	}
	if !strings.Contains(string(environ), marker) {
		t.Fatal("the token was in neither argv nor the environment: the child never got it")
	}

	result := <-done
	if result.err != nil {
		t.Fatalf("child: %v", result.err)
	}
	if result.code != 0 {
		t.Fatalf("child exited %d", result.code)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// findSleepingShell looks for this test's own child by explicit fields: the
// executable must be /bin/sh and its argv must contain the exact sleep command
// this test started. It excludes this process and its ancestors, and it never
// matches on a bare pattern that a sibling could also satisfy.
func findSleepingShell(t *testing.T) int {
	t.Helper()
	self := os.Getpid()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return 0
		}
		for _, entry := range entries {
			pid := 0
			for _, r := range entry.Name() {
				if r < '0' || r > '9' {
					pid = -1
					break
				}
				pid = pid*10 + int(r-'0')
			}
			if pid <= 0 || pid == self {
				continue
			}
			cmdline, err := os.ReadFile("/proc/" + entry.Name() + "/cmdline")
			if err != nil {
				continue
			}
			fields := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
			if len(fields) >= 3 && fields[0] == "/bin/sh" &&
				fields[1] == "-c" && fields[2] == "sleep 0.4" {
				return pid
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	return 0
}

// -- clause 2: never on disk, never in a log or transcript ------------------

func TestTheTokenIsNeverWrittenToDiskOrLogged(t *testing.T) {
	secret := NewSecret(token())
	marker := token()

	// Formatting is the usual leak: %v, %s, %q, %x and GoString all go through
	// the type's own verbs.
	rendered := []string{
		secret.String(),
		secret.DisplayForm(),
		itoa(1) + secret.String(),
	}
	for _, form := range []string{"%v", "%s", "%q", "%x", "%+v", "%#v"} {
		rendered = append(rendered, sprintf(form, secret))
	}
	for _, text := range rendered {
		if strings.Contains(text, marker) {
			t.Fatalf("a formatted Secret contains the token: %q", text)
		}
	}

	// The display form must still be useful: it names the length and a digest
	// prefix, which is how a person tells two tokens apart.
	display := secret.DisplayForm()
	if !strings.Contains(display, itoa(len(marker))) {
		t.Fatalf("the display form does not carry the length: %q", display)
	}
	if strings.Contains(display, marker) {
		t.Fatalf("the display form contains the token: %q", display)
	}

	// Serialisation is refused outright rather than redacted: a redacted field
	// on disk is still a token-shaped field the next reader trusts.
	if _, err := json.Marshal(struct{ Token Secret }{secret}); err == nil {
		t.Fatal("a Secret was serialised to JSON")
	}

	// And the journal, the only file this package writes, never holds it: a
	// full run with the token in hand must leave nothing behind.
	env := launchEnv(t, true)
	var out strings.Builder
	Provision(context.Background(), env, NoInstaller{}, func() error { return nil }, &out)

	stateRoot := env.StateRoot
	err := filepath.Walk(stateRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(data), marker) {
			t.Fatalf("%s contains the token", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the state root: %v", err)
	}
	if strings.Contains(out.String(), marker) {
		t.Fatal("the token reached the transcript")
	}
}

// -- clauses 3-5: the dialog, the pin, and exit 78 --------------------------

func TestDecliningThePrivilegeDialogIsASentenceAndNotASpawnLoop(t *testing.T) {
	// Every way the dialog can end without permission stops the run with one
	// sentence and a copyable fallback. What must NOT happen is a second spawn:
	// a loop against a dismissed dialog is how a person ends up force-quitting.
	for _, tc := range []struct {
		name string
		code int
	}{
		{"dismissed", ExitNotAuthorized},
		{"no polkit agent", ExitNoAgent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installer := pinned(t, "#!/bin/sh\nexit 0\n")
			recorder := &recordingExec{code: tc.code}
			installer.Exec = recorder

			err := installer.RunInstaller(context.Background(), Privilege{
				Prefix: testEscalation, Token: NewSecret(token()),
			})
			if err == nil {
				t.Fatal("a refused privilege dialog was reported as success")
			}
			if len(recorder.argv) != 1 {
				t.Fatalf("the installer was attempted %d times, want exactly 1", len(recorder.argv))
			}
			class, ok := Classify(err)
			if !ok || class != PrivilegeDeclined {
				t.Fatalf("refusal classified as %v, %v; want privilege-declined", class, ok)
			}
			sentence := FailureFor(class, DetailOf(err)).Sentence

			// The sentence, and the fallback a machine with no agent needs.
			if !strings.Contains(sentence, "administrator permission") {
				t.Fatalf("the refusal sentence does not name what it needs: %q", sentence)
			}
			fallback := CommandLine(installer.Path)
			if !strings.Contains(fallback, installer.Path) {
				t.Fatalf("the fallback does not name the installer: %q", fallback)
			}
			if strings.Contains(fallback, token()) {
				t.Fatalf("the fallback carries the token, which would put it in a shell history: %q", fallback)
			}
			if !strings.Contains(strings.ToLower(fallback), "don't put it after the command") {
				t.Fatalf("the fallback does not warn about argv: %q", fallback)
			}
		})
	}
}

func TestExit78BecomesTheCertificateSentenceWithNoBareNumber(t *testing.T) {
	installer := pinned(t, "#!/bin/sh\nexit 78\n")
	recorder := &recordingExec{code: ExitTrustStore}
	installer.Exec = recorder

	err := installer.RunInstaller(context.Background(), Privilege{Prefix: testEscalation})
	if err == nil {
		t.Fatal("exit 78 was reported as success")
	}
	class, ok := Classify(err)
	if !ok || class != TrustStoreRefused {
		t.Fatalf("exit 78 classified as %v, %v; want the trust-store class", class, ok)
	}
	sentence := FailureFor(class, DetailOf(err)).Sentence
	if !strings.Contains(sentence, "CA certificates") {
		t.Fatalf("the sentence does not explain the cause: %q", sentence)
	}
	if strings.Contains(sentence, "78") {
		t.Fatalf("the sentence carries the bare exit code: %q", sentence)
	}
	// The installer's own line is reachable through [show the installer line].
	var hasLog bool
	for _, remedy := range FailureFor(class, "").Remedies {
		if remedy.Kind == ShowLog {
			hasLog = true
		}
	}
	if !hasLog {
		t.Fatal("the trust-store failure offers no way to see the installer's line")
	}
}

func TestTheInstallerGetsTheTokenOnItsTerminalAndNotInArgv(t *testing.T) {
	installer := pinned(t, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	installer.Exec = recorder
	secret := NewSecret(token())

	if err := installer.RunInstaller(context.Background(), Privilege{
		Prefix: testEscalation, Token: secret,
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	argv, env := recorder.last()
	for _, arg := range argv {
		if strings.Contains(arg, token()) {
			t.Fatalf("the token is in argv: %v", argv)
		}
	}
	for key, value := range env {
		if strings.Contains(value, token()) {
			t.Fatalf("the token is in the child's environment under %s", key)
		}
	}
	// The escalation prefix is preserved and comes first, so the script is
	// actually run privileged rather than accidentally not.
	if len(argv) < 2 || argv[0] != testEscalation[0] || argv[1] != installer.Path {
		t.Fatalf("argv = %v, want [%s %s]", argv, testEscalation[0], installer.Path)
	}

	// The token is the reply to the installer's own prompt, and only there.
	answers := recorder.lastAnswers()
	delivered := false
	for _, answer := range answers {
		switch {
		case answer.Prompt == tokenPrompt:
			if answer.Reply.Raw() != token() {
				t.Fatal("the token prompt's reply is not the token")
			}
			delivered = true
		case answer.Reply.Raw() == token():
			t.Fatalf("the token is a reply to the wrong prompt: %q", answer.Prompt)
		}
	}
	if !delivered {
		t.Fatalf("no reply was prepared for the token prompt: %+v", answers)
	}
}

// A run that finishes without ever printing the token prompt cannot have saved
// a token, so it is a failure even when the installer exits 0.
func TestAnInstallerThatNeverAsksForTheTokenIsNotASuccess(t *testing.T) {
	installer := pinned(t, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{silentPrompts: true}
	installer.Exec = recorder

	err := installer.RunInstaller(context.Background(), Privilege{
		Prefix: testEscalation, Token: NewSecret(token()),
	})
	if err == nil {
		t.Fatal("an installer that never asked for the token was reported as a success")
	}
	if !strings.Contains(err.Error(), "without asking for the SDK token") {
		t.Fatalf("the failure does not say what happened: %v", err)
	}
}

func TestTheInstallerIsPinnedAndAWrongDigestAborts(t *testing.T) {
	// A correct pin runs. A wrong one must not run at all: the point of the pin
	// is that the bytes are checked before a privileged child exists.
	good := pinned(t, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	good.Exec = recorder
	if err := good.RunInstaller(context.Background(), Privilege{Prefix: testEscalation}); err != nil {
		t.Fatalf("a correctly pinned installer failed: %v", err)
	}
	if len(recorder.argv) != 1 {
		t.Fatalf("the pinned installer ran %d times, want 1", len(recorder.argv))
	}

	// One byte different, in the digest only.
	wrong := good
	wrong.SHA256 = strings.Repeat("0", 64)
	before := &recordingExec{}
	wrong.Exec = before
	err := wrong.RunInstaller(context.Background(), Privilege{Prefix: testEscalation})
	if err == nil {
		t.Fatal("an installer with a wrong digest ran")
	}
	if class, ok := Classify(err); !ok || class != ChecksumMismatch {
		t.Fatalf("wrong digest classified as %v, %v; want the damaged-download class", class, ok)
	}
	if len(before.argv) != 0 {
		t.Fatal("the installer was executed before the digest was checked")
	}
	// The sentence a person sees is the catalogue's, and it names damage.
	if sentence := FailureFor(ChecksumMismatch, "").Sentence; !strings.Contains(sentence, "damaged") {
		t.Fatalf("the corrupt-download sentence does not say damaged: %q", sentence)
	}
}

func TestAnUnpinnedInstallerWillNotRunAtAll(t *testing.T) {
	// A missing digest is not a licence to skip the check.
	installer := pinned(t, "#!/bin/sh\nexit 0\n")
	installer.SHA256 = ""
	recorder := &recordingExec{}
	installer.Exec = recorder
	if err := installer.RunInstaller(context.Background(), Privilege{Prefix: testEscalation}); err == nil {
		t.Fatal("an unpinned installer ran")
	}
	if len(recorder.argv) != 0 {
		t.Fatal("an unpinned installer was executed")
	}
}

func sprintf(format string, value any) string {
	return fmt.Sprintf(format, value)
}
