package provision

// The pairing-access step and the launch-time repair (swarm-okq9).
//
// Five arms, as the bead asks: a correct file is a no-op that spawns nothing; a
// repair runs exactly the commands it says and the post-check opens the file; a
// declined dialog leaves history degraded and says why; a state that looks like
// an SDK reinstall is detected and repaired; and the detection reddens when it
// is broken (proven by hand, recorded in the bead comment).
//
// Nothing here names the real escalation and nothing here touches
// /var/lib/musegadget: the stand-in records the argv it was given and then
// EXECUTES it, so the post-check runs against a real filesystem the test owns.
// That is the whole trick - the repair's commands are chmod and chown, which a
// test process can perform on its own files, so "the post-check opened it" is a
// measurement rather than a mock agreeing with itself.

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testAccount is the account this test process runs as: the same resolution the
// app performs, and the owner a temp file already has.
func mustBin(t *testing.T, name string) string {
	t.Helper()
	path, err := systemBin(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return path
}

func testAccount(t *testing.T) string {
	t.Helper()
	current, err := user.Current()
	if err != nil || current.Username == "" {
		t.Skipf("no account for this process: %v", err)
	}
	return current.Username
}

// repairStandIn writes a stand-in escalation that records its argv and then
// runs it. The recorded path comes from the environment because the app passes
// no env additions to the repair (it must not: nothing here has a secret).
func repairStandIn(t *testing.T, code int) string {
	t.Helper()
	record := filepath.Join(t.TempDir(), "argv.txt")
	t.Setenv("MUSE_TEST_REPAIR_RECORD", record)
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$MUSE_TEST_REPAIR_RECORD\"\nexit " +
		itoa(code) + "\n"
	if code == 0 {
		// Apply the argv, so the post-check has something real to open. `exec
		// "$@"` is what a pre-authorised grant would do.
		script = "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$MUSE_TEST_REPAIR_RECORD\"\nexec \"$@\"\n"
	}
	path := filepath.Join(t.TempDir(), "stand-in-escalation")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("writing the stand-in escalation: %v", err)
	}
	return path
}

// recordedArgv reads what the stand-in was given, split on newlines. The script
// body is one line, so the split is unambiguous.
func recordedArgv(t *testing.T) []string {
	t.Helper()
	record := os.Getenv("MUSE_TEST_REPAIR_RECORD")
	raw, err := os.ReadFile(record)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the recorded argv: %v", err)
	}
	trimmed := strings.TrimSuffix(string(raw), "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

// pairingFixture is a temp SDK state directory: a file the test owns, with the
// modes the arm is about.
type pairingFixture struct {
	dir  string
	file string
}

func newPairingFixture(t *testing.T, fileMode os.FileMode, dirMode os.FileMode, withFile bool) pairingFixture {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "musegadget")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("creating the state directory: %v", err)
	}
	fixture := pairingFixture{dir: dir, file: filepath.Join(dir, "pairing.json")}
	if withFile {
		if err := os.WriteFile(fixture.file, []byte("{\"device\":\"fixture\"}\n"), 0o600); err != nil {
			t.Fatalf("writing the pairing fixture: %v", err)
		}
	}
	// The directory last: a file inside it needs the mode that the arm is about.
	if err := os.Chmod(fixture.file, 0o600); err != nil && withFile {
		t.Fatalf("chmod fixture file: %v", err)
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		t.Fatalf("chmod fixture dir: %v", err)
	}
	if withFile {
		if err := os.Chmod(fixture.file, fileMode); err != nil {
			t.Fatalf("chmod fixture file: %v", err)
		}
	}
	return fixture
}

func (f pairingFixture) options(t *testing.T, prefix string) AccessOptions {
	t.Helper()
	return AccessOptions{
		Path:      f.file,
		Account:   testAccount(t),
		Prefix:    []string{prefix},
		Available: func() bool { return true },
	}
}

// -- arm 1: a correct pairing is a no-op that spawns nothing -----------------

func TestPairingAccessNoOpWhenAlreadyReadable(t *testing.T) {
	fixture := newPairingFixture(t, 0o600, 0o701, true)
	recorder := &recordingExec{}
	opts := fixture.options(t, repairStandIn(t, 0))
	opts.Exec = recorder

	outcome := EnsurePairingReadable(context.Background(), opts)

	if outcome.Status != AccessHealthy {
		t.Fatalf("status = %d, want AccessHealthy (sentence: %s)", outcome.Status, outcome.Sentence)
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("a readable pairing spawned %d child(ren): %v - a healthy launch must never prompt",
			len(recorder.argv), recorder.argv)
	}
	if got := recordedArgv(t); got != nil {
		t.Fatalf("the stand-in escalation was executed for a readable pairing: %v", got)
	}
	if len(outcome.Ran) != 0 {
		t.Fatalf("Ran = %v, want no commands", outcome.Ran)
	}
	if !strings.Contains(outcome.Sentence, "nothing had to change") {
		t.Fatalf("the no-op must say so, got %q", outcome.Sentence)
	}
}

// -- arm 2: the repair runs exactly what it says, and proves it --------------

func TestPairingAccessRepairRunsExactlyChownAndChmod(t *testing.T) {
	// The state a fresh SDK install leaves on a machine like vici: the file is
	// not readable by us and the directory does not let us traverse it. A mode
	// of 0000 is the part of "root-owned" a test can own; the ownership half is
	// covered by the facts-level arm below.
	fixture := newPairingFixture(t, 0o000, 0o700, true)
	account := testAccount(t)
	_, group, err := identify(account)
	if err != nil {
		t.Skipf("cannot identify this account: %v", err)
	}
	prefix := repairStandIn(t, 0)
	// No recordingExec here on purpose: the stand-in executes the argv, so the
	// post-check opens a file that the repair really changed. A recorder that
	// only records would make "it worked" a claim about the recorder.
	opts := fixture.options(t, prefix)

	outcome := EnsurePairingReadable(context.Background(), opts)

	if outcome.Status != AccessRepaired {
		t.Fatalf("status = %d, want AccessRepaired (sentence: %s / why: %s)",
			outcome.Status, outcome.Sentence, outcome.Why)
	}

	// (a) the child the app spawned: the stand-in, then one shell that runs the
	//     commands - never the system binary, never a bare "chmod -R".
	recorded := recordedArgv(t)
	if len(recorded) != 3 {
		t.Fatalf("the elevated child was given %d argument(s), want 3: %v", len(recorded), recorded)
	}
	if !strings.HasSuffix(recorded[0], "/sh") || recorded[1] != "-c" {
		t.Fatalf("argv = %v, want [<sh> -c <script>]", recorded)
	}
	if len(outcome.Ran) == 0 {
		t.Fatal("the app reported no commands for a repair")
	}

	// (b) the commands inside it, exactly: the directory's traversal, then the
	//     file's ownership and mode. Absolute utility paths, every word quoted.
	chmod, err := systemBin("chmod")
	if err != nil {
		t.Fatalf("chmod: %v", err)
	}
	chown, err := systemBin("chown")
	if err != nil {
		t.Fatalf("chown: %v", err)
	}
	want := [][]string{
		{chmod, "701", fixture.dir},
		{chown, account + ":" + group, fixture.file},
		{chmod, "600", fixture.file},
	}
	got := outcome.Ran
	if len(got) != len(want) {
		t.Fatalf("Ran = %v, want %v", got, want)
	}
	for i := range want {
		if strings.Join(got[i], " ") != strings.Join(want[i], " ") {
			t.Fatalf("Ran[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	script := recorded[2]
	position := -1
	for _, cmd := range want {
		at := strings.Index(script, quoteCommand(cmd))
		if at < 0 {
			t.Fatalf("the script does not contain %q: %s", quoteCommand(cmd), script)
		}
		if at < position {
			t.Fatalf("the script runs %q out of order: %s", quoteCommand(cmd), script)
		}
		position = at
	}
	if !strings.HasPrefix(script, "set -e; ") {
		t.Fatalf("the script must fail on the first refused command: %s", script)
	}
	if strings.Contains(script, "chmod -R") || strings.Contains(script, "chown -R") {
		t.Fatalf("the repair is recursive: %s", script)
	}
	if strings.Contains(script, fixture.dir+"'") && strings.Contains(script, quoteCommand([]string{chmod, "701", fixture.dir})) {
		// no-op: keeps the assertion above and the one below from overlapping
	}

	// (c) the post-check: the file opens for THIS user, and the metadata is the
	//     owner-only shape that was asked for.
	handle, openErr := os.Open(fixture.file)
	if openErr != nil {
		t.Fatalf("the pairing still does not open after the repair: %v", openErr)
	}
	handle.Close()
	info, statErr := os.Stat(fixture.file)
	if statErr != nil {
		t.Fatalf("stat after the repair: %v", statErr)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file mode = %#o, want 0600", perm)
	}
	dirInfo, statErr := os.Stat(fixture.dir)
	if statErr != nil {
		t.Fatalf("stat the directory after the repair: %v", statErr)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o701 {
		t.Fatalf("directory mode = %#o, want 0701 (traverse, no listing)", perm)
	}

	// (d) the sentence names every command, so the journal records what ran.
	for _, want := range []string{"chmod 701 " + fixture.dir, "chown " + account + ":" + group + " " + fixture.file, "chmod 600 " + fixture.file} {
		if !strings.Contains(outcome.Sentence, want) {
			t.Fatalf("the sentence does not name %q: %s", want, outcome.Sentence)
		}
	}
}

// -- arm 3: a declined dialog leaves history degraded, and says why ---------

func TestPairingAccessDeclineDegradesHistoryVisibly(t *testing.T) {
	fixture := newPairingFixture(t, 0o000, 0o701, true)
	recorder := &recordingExec{code: ExitNotAuthorized}
	prefix := repairStandIn(t, ExitNotAuthorized)
	opts := fixture.options(t, prefix)
	opts.Exec = recorder

	outcome := EnsurePairingReadable(context.Background(), opts)

	if outcome.Status != AccessDeclined {
		t.Fatalf("status = %d, want AccessDeclined (sentence: %s)", outcome.Status, outcome.Sentence)
	}
	if !outcome.Degraded() {
		t.Fatal("a declined repair must report history replay as degraded")
	}
	if !strings.Contains(outcome.Sentence, "will not be replayed") {
		t.Fatalf("the decline sentence must say what is missing, got %q", outcome.Sentence)
	}
	if !strings.Contains(outcome.Sentence, "Relaunch Muse and approve") {
		t.Fatalf("the decline sentence must name the repair that is still available, got %q", outcome.Sentence)
	}
	// Nothing was changed: the repair never ran, so the file is still unreadable
	// and the app will fall back to the live buffer with muse-core's own reason.
	info, err := os.Stat(fixture.file)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o000 {
		t.Fatalf("a declined repair changed the file to %#o", perm)
	}
	if handle, err := os.Open(fixture.file); err == nil {
		handle.Close()
		t.Fatal("the fixture is readable, so this arm cannot prove a decline was respected")
	}
}

// -- arm 4: the SDK-reinstall regression is detected ------------------------

func TestPairingAccessFactsDetectAnReinstallRegression(t *testing.T) {
	// The exact shape an SDK reinstall leaves: root owns both, the directory is
	// 0700, the file is 0600. A test process cannot create root-owned files, so
	// this arm supplies the facts - and the very next arm proves the same
	// decision against a real filesystem.
	facts := PairingAccessFacts{
		Path:                  "/var/lib/musegadget/pairing.json",
		Dir:                   "/var/lib/musegadget",
		DirExists:             true,
		DirMode:               0o700,
		DirTraversableForUser: false,
		Found:                 true,
		FileMode:              0o600,
		OwnerUID:              0, // root
	}
	fix := facts.NeedsRepair(1000)
	if !fix.Dir {
		t.Fatal("a 0700 root-owned directory must need the traversal change")
	}
	if !fix.File {
		t.Fatal("a root-owned file must need the ownership change")
	}
	if fix.Guarded {
		t.Fatal("a file we can see needs no existence guard")
	}

	// The same regression on a real filesystem, with the ownership half already
	// correct: an unreadable file and an untraversable directory are repaired on
	// launch, and the launch decides to repeat the step.
	fixture := newPairingFixture(t, 0o000, 0o700, true)
	opts := fixture.options(t, repairStandIn(t, 0))

	env := Environment{PairingPath: fixture.file, Account: testAccount(t)}
	if !env.pairingAccessNeeded() {
		t.Fatal("a regressed pairing was not detected as needing the step again")
	}

	outcome := EnsurePairingReadable(context.Background(), opts)
	if outcome.Status != AccessRepaired {
		t.Fatalf("status = %d, want AccessRepaired (%s / %s)", outcome.Status, outcome.Sentence, outcome.Why)
	}
	if env.pairingAccessNeeded() {
		t.Fatal("the launch would repeat the step on a machine it just repaired")
	}
}

// A directory that hides the file is a THIRD state: not "no pairing", not
// "readable". The repair must fix the directory and let the elevated child
// decide about a file it may not be able to see yet - guarded, so an unpaired
// machine is never asked to chown something that is not there.
func TestPairingAccessHiddenFileIsGuardedNotGuessed(t *testing.T) {
	facts := PairingAccessFacts{
		Path:      "/var/lib/musegadget/pairing.json",
		Dir:       "/var/lib/musegadget",
		DirExists: true,
		DirMode:   0o700,
		Unknown:   true,
		Err:       os.ErrPermission,
	}
	fix := facts.NeedsRepair(1000)
	if !fix.Dir || !fix.File || !fix.Guarded {
		t.Fatalf("fix = %+v, want the directory change plus a guarded file change", fix)
	}

	plan, err := newPairingRepair("/var/lib/musegadget/pairing.json", "alice", "alice", fix)
	if err != nil {
		t.Fatalf("newPairingRepair: %v", err)
	}
	script := plan.script()
	if !strings.Contains(script, "if [ -e '/var/lib/musegadget/pairing.json' ]") {
		t.Fatalf("the file change is not guarded by existence: %s", script)
	}
	if !strings.Contains(script, quoteCommand([]string{mustBin(t, "chmod"), "701", "/var/lib/musegadget"})) {
		t.Fatalf("the directory change is missing: %s", script)
	}
	// The guarded form is what an unpaired machine gets, so the human command
	// must be guarded too: a three-command && chain that dies on the first one
	// would look like a failure of the repair.
	line := RepairCommandLine("/var/lib/musegadget/pairing.json", "alice", "alice", fix)
	if !strings.Contains(line, "[ -e /var/lib/musegadget/pairing.json ] &&") {
		t.Fatalf("the copyable command is not guarded: %s", line)
	}
}

// -- the refusal: a test may not name the real escalation -------------------

func TestPairingAccessRefusesTheRealEscalation(t *testing.T) {
	fixture := newPairingFixture(t, 0o000, 0o701, true)
	recorder := &recordingExec{}
	opts := fixture.options(t, "pkexec")
	opts.Exec = recorder

	outcome := EnsurePairingReadable(context.Background(), opts)

	if outcome.Status != AccessFailed {
		t.Fatalf("status = %d, want AccessFailed", outcome.Status)
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("the real escalation was spawned: %v", recorder.argv)
	}
	if !strings.Contains(outcome.Why, "refusing the real escalation prefix") {
		t.Fatalf("the refusal is not named in the log: %s", outcome.Why)
	}
}

// -- a child's exit 0 is a claim; the open is the evidence -----------------

func TestPairingAccessProvesTheResultByOpeningNotByExitCode(t *testing.T) {
	fixture := newPairingFixture(t, 0o000, 0o701, true)
	// A stand-in that exits 0 and does nothing: exactly the shape a "chmod
	// succeeded" claim would take if the app trusted the exit status.
	t.Setenv("MUSE_TEST_REPAIR_RECORD", filepath.Join(t.TempDir(), "argv.txt"))
	noop := filepath.Join(t.TempDir(), "noop-escalation")
	if err := os.WriteFile(noop, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	recorder := &recordingExec{}
	opts := fixture.options(t, noop)
	opts.Exec = recorder

	outcome := EnsurePairingReadable(context.Background(), opts)

	if outcome.Status != AccessFailed {
		t.Fatalf("status = %d, want AccessFailed: a no-op child must not be accepted (%s)", outcome.Status, outcome.Sentence)
	}
	if !strings.Contains(outcome.Sentence, "still cannot read") {
		t.Fatalf("the sentence must say the file is still unreadable, got %q", outcome.Sentence)
	}
}

// -- the journaled step ----------------------------------------------------

func TestPairingAccessStepJournalsWhatItDid(t *testing.T) {
	account := testAccount(t)

	cases := []struct {
		name       string
		fileMode   os.FileMode
		dirMode    os.FileMode
		withFile   bool
		standIn    int
		wantStatus Status
		wantDetail string
		wantPrompt bool
	}{
		{"already readable", 0o600, 0o701, true, 0, Skipped, "nothing had to change", false},
		{"no pairing yet", 0o600, 0o701, false, 0, Skipped, "nothing to make readable", false},
		{"repaired", 0o000, 0o700, true, 0, Done, "Made the Muse pairing readable by", true},
		{"declined", 0o000, 0o701, true, ExitNotAuthorized, Done, "was declined", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newPairingFixture(t, tc.fileMode, tc.dirMode, tc.withFile)
			prefix := repairStandIn(t, tc.standIn)
			root := t.TempDir()
			journal := NewJournal()
			if err := Save(root, journal); err != nil {
				t.Fatalf("saving the journal: %v", err)
			}
			env := Environment{
				StateRoot:        root,
				PairingPath:      fixture.file,
				Account:          account,
				EscalationPrefix: []string{prefix},
				PkexecProbe:      func() bool { return true },
			}
			steps := map[Step]StepFunc{}
			for _, step := range Steps {
				steps[step] = func(ctx context.Context, report Report) error { return ErrSkipped }
			}
			steps[PairingAccess] = func(ctx context.Context, report Report) error {
				return env.ensurePairing(ctx, report, nil)
			}
			if _, err := (Runner{StateRoot: root, Steps: steps}).Run(context.Background()); err != nil {
				t.Fatalf("run: %v", err)
			}
			saved, err := Load(root)
			if err != nil {
				t.Fatalf("reloading the journal: %v", err)
			}
			record, ok, err := saved.record(PairingAccess)
			if err != nil || !ok {
				t.Fatalf("no record for the step: ok=%v err=%v", ok, err)
			}
			if record.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (detail: %s)", record.Status, tc.wantStatus, record.Detail)
			}
			if !strings.Contains(record.Detail, tc.wantDetail) {
				t.Fatalf("detail = %q, want it to contain %q", record.Detail, tc.wantDetail)
			}
			if prompted := recordedArgv(t) != nil; prompted != tc.wantPrompt {
				t.Fatalf("prompted = %v, want %v (%v)", prompted, tc.wantPrompt, recordedArgv(t))
			}
		})
	}
}

// TestPairingAccessReopenedAfterRegression is the launch path: a journal that
// says the step is done, on a machine where it is no longer true.
func TestPairingAccessReopenedAfterRegression(t *testing.T) {
	fixture := newPairingFixture(t, 0o600, 0o701, true)
	root := t.TempDir()
	journal := NewJournal()
	for _, step := range Steps {
		journal.Finish(step, time.Now(), StepName(step))
	}
	journal.Complete = true
	if err := Save(root, journal); err != nil {
		t.Fatalf("saving the journal: %v", err)
	}

	env := Environment{PairingPath: fixture.file, Account: testAccount(t)}
	if env.pairingAccessNeeded() {
		t.Fatal("a healthy pairing must not reopen the step")
	}

	// The reinstall: the file stops being readable.
	if err := os.Chmod(fixture.file, 0o000); err != nil {
		t.Fatal(err)
	}
	if !env.pairingAccessNeeded() {
		t.Fatal("a regressed pairing must reopen the step")
	}
	reopened, err := Reopen(root, PairingAccess)
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if !reopened {
		t.Fatal("Reopen reported that nothing changed")
	}
	saved, err := Load(root)
	if err != nil {
		t.Fatalf("reloading: %v", err)
	}
	if got := saved.Status(PairingAccess); got != Pending {
		t.Fatalf("status after Reopen = %q, want %q", got, Pending)
	}
	if step, more := saved.Next(); !more || step != PairingAccess {
		t.Fatalf("Next = %q/%v, want the reopened step", step, more)
	}
	// Reopening is idempotent in the other direction: a step that is already
	// pending is not touched, and a journal with nothing to reopen is not
	// rewritten.
	again, err := Reopen(root, PairingAccess)
	if err != nil {
		t.Fatalf("Reopen twice: %v", err)
	}
	if again {
		t.Fatal("Reopen rewrote a step that was already pending")
	}
}
