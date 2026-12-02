//go:build wall

package provision

// The provisioning clauses this checkout does not satisfy yet, measured from the
// contract in docs/design/provisioning.md, not from the provisioner's internals
// (there are none: swarm-erj.47 is unimplemented).
//
//	go test -tags wall ./internal/provision -v
//
// Every clause here names the bead that owes it, so a red run is a status
// report. None is skipped for product debt: the one skip in this package is
// TestCleanEnvProvisionReal, which the bead itself requires, and it lives in the
// default suite so every plain run reports it.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// emptyRoots is a first run on a machine that has never run the app: no HOME, no
// artifact, no cache. XDG_DATA_HOME, XDG_STATE_HOME and XDG_CACHE_HOME point at
// empty temporary directories only so the clause cannot write into a real home;
// the property under test is that an empty app root reaches a conversation with
// no user-side install step.
func emptyRoots(t *testing.T) ([]string, string, string) {
	t.Helper()
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	state := filepath.Join(dir, "state")
	cache := filepath.Join(dir, "cache")
	return []string{
		"XDG_DATA_HOME=" + data,
		"XDG_STATE_HOME=" + state,
		"XDG_CACHE_HOME=" + cache,
	}, data, state
}

// runOffline executes the app inside a user and network namespace, so it has no
// network at all: offline by fact, not by a flag the app could ignore. -r maps
// the caller's uid, so no root and no capabilities are involved.
func runOffline(t *testing.T, app string, env []string, args ...string) result {
	t.Helper()
	if err := exec.Command("unshare", "-rn", "true").Run(); err != nil {
		t.Skipf("no user and network namespace on this machine, so this clause cannot be offline in fact: %v", err)
	}
	argv := append([]string{"-rn", app}, args...)
	return run(t, "unshare", env, argv...)
}

// TestWallCleanEnvProvisionMock is section 6's mock clause: on a clean machine
// the app provisions itself and reaches a mock conversation with no user action.
// The install step is swarm-erj.47's P2; until it exists the app says it is not
// installed and points at --core, which is why this is red.
func TestWallCleanEnvProvisionMock(t *testing.T) {
	app, _ := binaries(t)
	env, data, state := emptyRoots(t)

	r := run(t, app, env, turn("hello Muse")...)
	t.Logf("took %s, exit %d; output:\n%s", r.took, r.code, r.out)
	if r.killed {
		t.Fatalf("a first run with an empty app root hung for %s; output:\n%s", wallClock, r.out)
	}
	if strings.Contains(r.out, "isn't installed yet") {
		t.Fatalf("swarm-erj.47 owes this: a clean machine is told to pass --core instead of being provisioned; output:\n%s", r.out)
	}
	requireMockTurn(t, r)
	if _, err := os.Stat(filepath.Join(data, "muse-for-linux", "core", "current")); err != nil {
		t.Errorf("swarm-erj.47 owes this: no artifact under the data root after provisioning: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "muse-for-linux", "provision.json")); err != nil {
		t.Errorf("swarm-erj.47 owes this: no provisioning journal at %s", filepath.Join(state, "muse-for-linux", "provision.json"))
	}
}

// TestWallProvisionJournal is section 4.1's resumable journal: after a first run
// the state root carries provision.json naming the seven steps. The ids are the
// contract's words, because progress text is built from them.
func TestWallProvisionJournal(t *testing.T) {
	app, _ := binaries(t)
	env, _, state := emptyRoots(t)
	_ = run(t, app, env, turn("hi")...)

	journal := filepath.Join(state, "muse-for-linux", "provision.json")
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatalf("swarm-erj.47 owes this: no provisioning journal at %s (%v)", journal, err)
	}
	text := string(raw)
	for _, want := range []string{
		"P1", "P2", "P3", "P4", "P5", "P6", "P7",
		"preflight", "core artifact", "sdk service", "sdk token",
		"pairing window", "verify", "finalize",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("swarm-erj.47 owes this: the journal does not name %q:\n%s", want, text)
		}
	}
}

// TestWallOfflineMock is section 5 row 1: offline with nothing installed. The
// clause asserts that row's sentence and its action - retry the same step - and
// nothing more.
//
// Row 2 ("the app works, but live Muse needs the SDK") is a different state: it
// needs a core installed AND a live-mode service install pending, which mock
// mode never reaches, so an outside wall cannot exercise it. It lives in the
// provisioner's own state tests. Claiming it here by looking for the word "mock"
// in a row-1 sentence was a defect of this clause and nothing else: the app was
// right to print only the row-1 sentence, and the assertion was wrong.
func TestWallOfflineMock(t *testing.T) {
	app, _ := binaries(t)
	env, data, _ := emptyRoots(t)

	// Inside a user namespace the mapped uid is root, so getpwuid answers /root
	// and the app cannot even create its config root there. That would report an
	// environment artefact as "offline not detected", so HOME and the XDG roots
	// are explicit here: a real directory this process can write, wherever the
	// namespace puts our uid.
	home := filepath.Join(filepath.Dir(data), "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatalf("creating a HOME for the namespace: %v", err)
	}
	env = append(env, "HOME="+home)

	r := runOffline(t, app, env, turn("hi")...)
	t.Logf("took %s, exit %d; output:\n%s", r.took, r.code, r.out)
	if r.killed {
		t.Fatalf("an offline first run hung for %s", wallClock)
	}
	if !strings.Contains(r.out, "Can't reach the internet to finish setup.") {
		t.Fatalf("swarm-erj.47 owes this: offline is neither detected nor named; output:\n%s", r.out)
	}
	if !strings.Contains(r.out, "[retry]") {
		t.Errorf("the offline report offers no retry action, so the person has no way back to the step that failed:\n%s", r.out)
	}
}

// TestWallCorruptCache is the corrupt-cache companion: a truncated cached
// artifact is re-fetched, not trusted, and not a crash.
func TestWallCorruptCache(t *testing.T) {
	app, _ := binaries(t)
	env, _, state := emptyRoots(t)

	cache := filepath.Join(state, "..", "cache", "muse-for-linux", "downloads")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatalf("creating the cache: %v", err)
	}
	entry := filepath.Join(cache, "muse-core-0.1.0-abc12345.tar.zst")
	if err := os.WriteFile(entry, []byte("not a real archive, truncated"), 0o600); err != nil {
		t.Fatalf("writing the cache entry: %v", err)
	}

	r := run(t, app, env, turn("hi")...)
	t.Logf("output:\n%s", r.out)
	if r.killed {
		t.Fatalf("a truncated cache entry hung the app for %s", wallClock)
	}
	if strings.Contains(r.out, "panic:") || strings.Contains(r.out, "goroutine ") {
		t.Fatalf("a truncated cache entry crashed the app instead of being re-fetched; output:\n%s", r.out)
	}
	if !strings.Contains(r.out, "stopReason: end_turn") && !strings.Contains(r.out, "The downloaded copy of muse-core is damaged.") {
		t.Fatalf("swarm-erj.47 owes this: a truncated cache entry produced neither a repair nor the damage sentence; output:\n%s", r.out)
	}
}

// TestWallRollback is section 5's half-extracted row: with current broken and a
// previous version intact, the app repairs itself by promoting previous, and the
// conversation state is untouched. coreinstall.Rollback exists, but nothing on
// the launch path calls it, so the repair is manual today.
func TestWallRollback(t *testing.T) {
	app, core := binaries(t)
	home := t.TempDir()
	art := installArtifact(t, home, core)

	previous := filepath.Join(art.root, "core", "0.0.9-1b7e44d0")
	if err := os.MkdirAll(filepath.Join(previous, "bin"), 0o700); err != nil {
		t.Fatalf("creating the previous version: %v", err)
	}
	data, err := os.ReadFile(core)
	if err != nil {
		t.Fatalf("reading the core: %v", err)
	}
	if err := os.WriteFile(filepath.Join(previous, "bin", "muse-core"), data, 0o755); err != nil {
		t.Fatalf("writing the previous entry point: %v", err)
	}
	manifest := "{\"version\":\"0.0.9\",\"core_protocol\":1,\"artifact_sha256\":\"cafebabe\",\"source_commit\":\"1b7e44d0\"}"
	if err := os.WriteFile(filepath.Join(previous, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("writing the previous manifest: %v", err)
	}
	if err := os.Symlink("0.0.9-1b7e44d0", filepath.Join(art.root, "core", "previous")); err != nil {
		t.Fatalf("linking previous: %v", err)
	}
	// Break current the way an interrupted install leaves it: dangling.
	if err := os.Remove(filepath.Join(art.root, "core", "current")); err != nil {
		t.Fatalf("removing current: %v", err)
	}
	if err := os.Symlink("0.1.0-gone", filepath.Join(art.root, "core", "current")); err != nil {
		t.Fatalf("dangling current: %v", err)
	}

	stateRoot := filepath.Join(home, ".local", "state", "muse-for-linux")
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("creating the state root: %v", err)
	}
	const kept = "the conversation that must survive a repair"
	if err := os.WriteFile(filepath.Join(stateRoot, "last-session"), []byte(kept), 0o600); err != nil {
		t.Fatalf("writing the transcript marker: %v", err)
	}

	r := run(t, app, homeEnv(home), turn("hi")...)
	t.Logf("output:\n%s", r.out)
	if !strings.Contains(r.out, "stopReason: end_turn") {
		t.Fatalf("swarm-erj.47 owes this: a dangling current with an intact previous was not repaired at launch; output:\n%s", r.out)
	}
	raw, err := os.ReadFile(filepath.Join(stateRoot, "last-session"))
	if err != nil || string(raw) != kept {
		t.Errorf("the repair disturbed the conversation state: %q %v", string(raw), err)
	}
}

// TestWallFailureSentences is section 4.3 as a gate on the shipped bytes: a
// sentence the app never contains cannot be shown by any surface, however the
// provisioner is wired. The control runs first, so a list of missing sentences
// means they are absent rather than that the detector is broken.
func TestWallFailureSentences(t *testing.T) {
	app, _ := binaries(t)
	image, err := os.ReadFile(app)
	if err != nil {
		t.Fatalf("reading the built app: %v", err)
	}
	// Control: the detector must find a sentence known to exist today.
	if !strings.Contains(string(image), "muse-core isn't installed yet") {
		t.Fatalf("the detector found none of the known sentences either, so it cannot be trusted to report absence")
	}
	absent := []string{
		"Can't reach the internet to finish setup.",
		"Setup needs administrator permission to install the Muse SDK.",
		"Not enough free disk space:",
		"The downloaded copy of muse-core is damaged.",
		"The app's copy of muse-core is incomplete.",
		"The Muse service didn't start:",
		"This machine has no Bluetooth adapter, so it can't connect to a Muse.",
		"That token isn't a Muse SDK token (it should start with",
	}
	var missing []string
	for _, sentence := range absent {
		if !strings.Contains(string(image), sentence) {
			missing = append(missing, sentence)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("swarm-erj.47 owes these %d sentences from provisioning.md 4.3, none of which is in the shipped app:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
}
