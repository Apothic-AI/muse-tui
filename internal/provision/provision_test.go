package provision

// The provisioning acceptance wall, from docs/design/provisioning.md sections 4,
// 5 and 6 (bead swarm-erj.49).
//
// This package implements nothing. It exists to measure the app from outside:
// every clause builds the real binary, gives it an environment, and reads the
// tree it leaves behind. The rule that put this file in a lane which does not
// own the provisioner is the same one that shaped the lifecycle wall: an
// acceptance test written by the implementer measures the implementation it got,
// not the contract it was given.
//
// This file is the whole provisioning wall. Every clause is green and gated by a
// plain go test ./...; -tags wall selects nothing here, because the tag means only
// the unmet assertions and this package has none left. A clause that goes red on a
// new base moves back behind the tag naming its bead - and then it is MOVED, never
// copied, because two copies of one assertion drift.
//
// -short is the iteration escape hatch: it skips the clauses that build and run
// the real binaries. Go's own switch, no second tag.
//
// The one skip that is not about speed is TestCleanEnvProvisionReal, which
// cannot run at all: it needs a paired gadget, so it is skipped with BLOCKED and
// the operator step it needs - loudly, by name, rather than by quietly not
// existing.
//
// Mock only. No clause here pairs a gadget, sets MUSE_LINK_TRANSPORT=real, or
// reads a token. A mock result is written as mock in every message.

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/testscratch"
)

// wallClock bounds every run: a clause that hangs is a red, not a wait.
const wallClock = 25 * time.Second

// xdgDefaults are the only paths the app may create under an otherwise empty
// HOME. Anything else under HOME is a place the app invented.
var xdgDefaults = []string{".local", ".cache", ".config"}

var (
	readyOnce sync.Once
	readyErr  error
	appPath   string
	corePath  string
)

// TestMain removes the scratch tree the wall's binaries were built into.
//
// The build happens ONCE per test process (readyOnce) and the binaries are shared by
// every clause, so the tree cannot be a t.TempDir(): that is removed when the test
// that created it ends, and the next clause would find the binaries gone. The tree
// has to live as long as the PROCESS, and the process is what TestMain owns.
//
// Before this, the tree was os.MkdirTemp("", "muse-provision-") and nothing removed
// it: measured 2026-12-30 on vici, 777 such directories held 12,344,422,400 B
// (11.50 GiB) under the harness TMPDIR, the oldest from 2026-12-02.
func TestMain(m *testing.M) {
	code := m.Run()
	testscratch.Cleanup()
	os.Exit(code)
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("no go.mod at %s: %v", root, err)
	}
	return root
}

func goBuild(root, out, pkg string, extra ...string) error {
	args := append([]string{"build", "-o", out}, extra...)
	args = append(args, pkg)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build %s: %v: %s", pkg, err, buf.String())
	}
	return nil
}

// binaries builds the app and the scripted core once per test process.
func binaries(t *testing.T) (string, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("-short: this clause builds the app and a scripted core and runs them")
	}
	readyOnce.Do(func() {
		root, err := filepath.Abs(filepath.Join(".", "..", ".."))
		if err != nil {
			readyErr = err
			return
		}
		dir, err := testscratch.Dir("muse-provision-")
		if err != nil {
			readyErr = err
			return
		}
		app := filepath.Join(dir, "muse-tui")
		if readyErr = goBuild(root, app, "."); readyErr != nil {
			return
		}
		// Not "core": the app probes <exedir>/core/current as its bundled tier,
		// and a file with that name would make the probe fail for our own test.
		core := filepath.Join(dir, "fakecore")
		if readyErr = goBuild(root, core, "./testdata/fakecore", "-ldflags", "-X main.fault=mock_ok"); readyErr != nil {
			return
		}
		appPath, corePath = app, core
	})
	if readyErr != nil {
		t.Fatalf("building the provisioning wall: %v", readyErr)
	}
	return appPath, corePath
}

// artifact is an installed versioned core in the data root: the shape
// coreinstall.Install produces.
type artifact struct {
	version string
	dir     string
	root    string
}

// coreManifest is the manifest shape coreinstall validates. All six fields
// matter: LoadManifest rejects a manifest missing name, version, artifact or
// artifact_sha256, and the directory id must be <version>-<source_commit[0:8]>.
type coreManifest struct {
	Name           string `json:"name"`
	Version        string `json:"version"`
	CoreProtocol   int    `json:"core_protocol"`
	Artifact       string `json:"artifact"`
	ArtifactSHA256 string `json:"artifact_sha256"`
	SourceCommit   string `json:"source_commit"`
}

// writeCoreTree writes a complete, self-consistent versioned core at dir: the
// entry point reports version on --version, and the manifest agrees with it in
// every field coreinstall checks. A fixture that only half-matches is not a core
// the provisioner can adopt, repair or roll back to, and a clause built on one
// measures its own inconsistency.
func writeCoreTree(t *testing.T, dir, core, version, commit string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatalf("creating %s/bin: %v", dir, err)
	}
	data, err := os.ReadFile(core)
	if err != nil {
		t.Fatalf("reading the core: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "muse-core"), data, 0o755); err != nil {
		t.Fatalf("writing the entry point: %v", err)
	}
	sum := sha256.Sum256(data)
	manifest := coreManifest{
		Name:           "muse-core",
		Version:        version,
		CoreProtocol:   1,
		Artifact:       "muse-core-" + version + ".tar.zst",
		ArtifactSHA256: fmt.Sprintf("%x", sum),
		SourceCommit:   commit,
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshalling the manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatalf("writing the manifest: %v", err)
	}
}

// installArtifact puts a complete versioned core into the managed tier under
// HOME, with a current symlink, so the app resolves it without --core.
// olderCore builds a second double that reports an older version, so a fixture
// can hold a genuine previous release: binary, manifest and directory id agreeing
// on 0.0.9. Copying the current binary would leave it claiming 0.1.0 and make any
// promotion look like a manifest mismatch instead of a repair.
func olderCore(t *testing.T) string {
	t.Helper()
	binaries(t) // ensures the module built and the temp dir exists
	root := moduleRoot(t)
	out := filepath.Join(filepath.Dir(corePath), "core-0.0.9")
	if _, err := os.Stat(out); err == nil {
		return out
	}
	if err := goBuild(root, out, "./testdata/fakecore", "-ldflags",
		"-X main.fault=mock_ok -X main.versionOverride=0.0.9"); err != nil {
		t.Fatalf("building the older core: %v", err)
	}
	return out
}

func installArtifact(t *testing.T, home, core string) artifact {
	t.Helper()
	root := filepath.Join(home, ".local", "share", "muse-for-linux")
	version, commit := "0.1.0", "abc12345"
	dir := filepath.Join(root, "core", version+"-"+commit)
	writeCoreTree(t, dir, core, version, commit)
	for _, d := range []string{root, filepath.Join(root, "core")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("creating %s: %v", d, err)
		}
		if err := os.Chmod(d, 0o700); err != nil {
			t.Fatalf("chmod %s: %v", d, err)
		}
	}
	if err := os.Symlink(version+"-"+commit, filepath.Join(root, "core", "current")); err != nil {
		t.Fatalf("linking current: %v", err)
	}
	return artifact{version: version + "-" + commit, dir: dir, root: root}
}

// bundledTier copies the app into a directory of its own and ships a core beside
// it, which is the shape a release has: <exedir>/core/<version>-<sha8>/ with a
// current symlink. A clean machine's only source of a core is this tier, so a
// clause that requires provisioning without it is asking for the impossible.
func bundledTier(t *testing.T, app, core string) string {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(app)
	if err != nil {
		t.Fatalf("reading the app: %v", err)
	}
	beside := filepath.Join(dir, "muse-tui")
	if err := os.WriteFile(beside, data, 0o755); err != nil {
		t.Fatalf("copying the app: %v", err)
	}
	version, commit := "0.1.0", "abc12345"
	tree := filepath.Join(dir, "core", version+"-"+commit)
	writeCoreTree(t, tree, core, version, commit)
	if err := os.Symlink(version+"-"+commit, filepath.Join(dir, "core", "current")); err != nil {
		t.Fatalf("linking the bundled current: %v", err)
	}
	return beside
}

// fingerprint is the bytes and mtimes of every file in the artifact: the
// contract says nothing is written inside core/<version>/ after install.
func fingerprint(t *testing.T, dir string) string {
	t.Helper()
	var entries []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		line := rel + " " + info.Mode().String() + " " + fmt.Sprint(info.ModTime().UnixNano())
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			line += fmt.Sprintf(" %x", sha256.Sum256(data))
		}
		entries = append(entries, line)
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", dir, err)
	}
	sort.Strings(entries)
	return strings.Join(entries, "\n")
}

// result is one bounded run of the app.
type result struct {
	out    string
	code   int
	killed bool
	took   time.Duration
}

// run executes the app with exactly env. A nil environment is made empty on
// purpose: exec would otherwise inherit this process's environment and quietly
// undo every clean-environment claim here.
func run(t *testing.T, app string, env []string, args ...string) result {
	t.Helper()
	cmd := exec.Command(app, args...)
	if env == nil {
		env = []string{}
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting %s: %v", app, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	r := result{}
	select {
	case err := <-done:
		r.took = time.Since(start)
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			r.code = ee.ExitCode()
		} else if err != nil {
			t.Fatalf("waiting for %s: %v", app, err)
		}
	case <-time.After(wallClock):
		r.killed = true
		r.took = time.Since(start)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Logf("process group %d outlived the kill", cmd.Process.Pid)
		}
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	r.out = buf.String()
	return r
}

// homeEnv is the empty-HOME environment: no PATH, no XDG_*, no MUSE_*, and a
// HOME that contains nothing but the two directories the test just made. HOME
// is set because the alternative - no HOME at all - resolves the passwd home,
// which on a developer machine is not empty, and a test that writes there is not
// hermetic. TestProvisionRootsWithoutHome covers the absent-HOME fallback with
// XDG roots instead.
func homeEnv(home string) []string { return []string{"HOME=" + home} }

// turn is the argv the clean-environment clauses run: no --core, because the
// whole point is what the app finds for itself.
func turn(prompt string) []string {
	return []string{"--headless", "--mock", "--prompt", prompt}
}

// requireMockTurn asserts the observable shape of one completed mock turn.
func requireMockTurn(t *testing.T, r result) {
	t.Helper()
	if r.killed {
		t.Fatalf("did not finish within %s; output:\n%s", wallClock, r.out)
	}
	if r.code != 0 {
		t.Fatalf("exit %d, want 0; output:\n%s", r.code, r.out)
	}
	for _, want := range []string{"session: ", "stopReason: end_turn", "device.health hostname: "} {
		if !strings.Contains(r.out, want) {
			t.Errorf("the mock turn is missing %q:\n%s", want, r.out)
		}
	}
}

// TestProvisionMockTurnLeavesTheArtifactAlone is the half of section 6's mock
// clause that holds today: with an artifact installed the app resolves it by
// itself, completes a mock turn, and writes nothing into core/<version>/. The
// clean-machine half - no artifact, no --core - is behind -tags wall, because it
// needs the installer that swarm-erj.47 owes.
func TestProvisionMockTurnLeavesTheArtifactAlone(t *testing.T) {
	app, core := binaries(t)
	home := t.TempDir()
	art := installArtifact(t, home, core)
	before := fingerprint(t, art.dir)

	r := run(t, app, homeEnv(home), turn("hello Muse")...)
	t.Logf("took %s, exit %d", r.took, r.code)
	requireMockTurn(t, r)

	if after := fingerprint(t, art.dir); after != before {
		t.Errorf("the run wrote inside the immutable artifact %s:\nbefore:\n%s\nafter:\n%s", art.dir, before, after)
	}
	stateRoot := filepath.Join(home, ".local", "state", "muse-for-linux")
	info, err := os.Stat(stateRoot)
	if err != nil {
		t.Fatalf("no state root at %s: %v", stateRoot, err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("the state root is %o, want 700", got)
	}
	for _, name := range xdgDefaults {
		if _, err := os.Stat(filepath.Join(home, name)); err != nil {
			t.Errorf("the app did not create %s under HOME: %v", name, err)
		}
	}
	// Nothing outside the XDG defaults: a file invented directly under HOME is a
	// place the design did not choose.
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("reading HOME: %v", err)
	}
	for _, e := range entries {
		known := false
		for _, name := range xdgDefaults {
			if e.Name() == name {
				known = true
			}
		}
		if !known {
			t.Errorf("the app created %q directly under HOME, outside the XDG defaults", e.Name())
		}
	}
}

// TestProvisionRootPermissions is section 1.2's 0700 rule, measured on the tree
// a clean-environment mock run leaves: every directory the app creates is 0700
// and no file it creates is group- or world-readable.
func TestProvisionRootPermissions(t *testing.T) {
	app, core := binaries(t)
	home := t.TempDir()
	installArtifact(t, home, core)

	// The fixture's own files are not the app's: the artifact entry point is 0755
	// because an executable has to be executable, and the symlink is whatever
	// symlinks are. Only the paths that did not exist before the run are asserted.
	before := map[string]bool{}
	for _, base := range []string{".local", ".cache", ".config"} {
		_ = filepath.Walk(filepath.Join(home, base), func(path string, _ os.FileInfo, err error) error {
			if err == nil {
				before[path] = true
			}
			return nil
		})
	}

	requireMockTurn(t, run(t, app, homeEnv(home), turn("hi")...))

	checked := 0
	for _, base := range []string{".local", ".cache", ".config"} {
		root := filepath.Join(home, base)
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if before[path] {
				return nil
			}
			checked++
			if info.IsDir() {
				if got := info.Mode().Perm(); got != 0o700 {
					t.Errorf("directory %s is %o, want 700", strings.TrimPrefix(path, home), got)
				}
				return nil
			}
			if got := info.Mode().Perm(); got&0o077 != 0 {
				t.Errorf("file %s is %o, want no group or world bits", strings.TrimPrefix(path, home), got)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", root, err)
		}
	}
	if checked == 0 {
		t.Fatalf("the run created nothing to check: the permissions clause would pass for an app that never ran")
	}
	t.Logf("checked %d paths the app created", checked)
}

// TestProvisionHeadlessLeavesLastSessionAlone records a divergence between the
// spec and the product, in the direction that keeps the product honest.
//
// provisioning.md section 6 steps 4 and 5 expect a headless run to write
// last-session and a second run to resume the same chat. The product does not,
// deliberately: main.go states that a headless run never reads or writes the
// stored id so a diagnostic run cannot hijack what the interactive TUI resumes.
// The falsifiable claim is therefore the invariant, and resume belongs to the
// interactive path. Asserting a resume here would either be a fake green or a
// demand to break that design.
func TestProvisionHeadlessLeavesLastSessionAlone(t *testing.T) {
	app, core := binaries(t)
	home := t.TempDir()
	installArtifact(t, home, core)

	stateRoot := filepath.Join(home, ".local", "state", "muse-for-linux")
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatalf("creating the state root: %v", err)
	}
	const canary = "sentinel-chat-id-the-tui-would-resume"
	record := filepath.Join(stateRoot, "last-session")
	if err := os.WriteFile(record, []byte(canary), 0o600); err != nil {
		t.Fatalf("writing the sentinel: %v", err)
	}

	requireMockTurn(t, run(t, app, homeEnv(home), turn("hi")...))

	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("the headless run removed last-session: %v", err)
	}
	if string(raw) != canary {
		t.Errorf("the headless run rewrote last-session to %q, want the sentinel: a diagnostic run must not hijack the chat the TUI resumes", strings.TrimSpace(string(raw)))
	}
}

// TestProvisionNoSecretInArgv is section 7: a secret never travels in argv. The
// canaries are planted in the app's own environment, which is where a careless
// implementation would read them from before putting them on a command line.
// The double records the kernel's copy of its argv and its whole environment, so
// this reads what the child actually received.
func TestProvisionNoSecretInArgv(t *testing.T) {
	app, core := binaries(t)
	home := t.TempDir()
	installArtifact(t, home, core)

	canaries := []string{
		"mgst_canary000000000000000000000000000000000000000000",
		"sk-live-canary-must-not-be-anywhere",
	}
	env := []string{
		"HOME=" + home,
		"MUSEGADGET_SDK_TOKEN=" + canaries[0],
		"MUSE_SDK_TOKEN=" + canaries[1],
	}
	requireMockTurn(t, run(t, app, env, turn("hi")...))

	stateRoot := filepath.Join(home, ".local", "state", "muse-for-linux")
	cmdline, err := os.ReadFile(filepath.Join(stateRoot, "mock", "fake-core-cmdline"))
	if err != nil {
		t.Fatalf("the double did not record its argv: %v", err)
	}
	environ, err := os.ReadFile(filepath.Join(stateRoot, "mock", "fake-core-environ"))
	if err != nil {
		t.Fatalf("the double did not record its environment: %v", err)
	}
	joined := strings.ReplaceAll(string(cmdline), string(rune(0)), " ")
	for _, secret := range canaries {
		if strings.Contains(joined, secret) {
			t.Errorf("a secret reached the core's argv: %q", joined)
		}
		if strings.Contains(string(environ), secret) {
			t.Errorf("a secret reached the core's environment")
		}
	}
	if !strings.Contains(joined, "--state-dir") {
		t.Errorf("the argv did not carry the flags the core needs: %q", joined)
	}
}

// TestCleanEnvProvisionReal is the real variant: P1-P7 against a paired gadget,
// passing only on one live round trip.
//
// It is skipped, and the bead asks for exactly that skip, because it cannot run:
// pairing is musegadget pair plus the phone side, which is the operator's alone
// and which no lane may perform. It lives in the default suite on purpose, so
// that every plain run of this package reports it: a blocked clause hidden
// behind a build tag is a clause nobody remembers is missing. Nothing here, and
// nothing in any report, may describe it as passing.
func TestCleanEnvProvisionReal(t *testing.T) {
	t.Skip("BLOCKED: needs a paired gadget - the operator runs musegadget pair and completes pairing on the phone; no lane may pair one, so this clause has no live result and must not be reported as passing. The mock half is TestLifecycleCleanEnvMockTurn plus the green clauses of internal/provision.")
}

// TestProvisionRootsWithoutHome is the absent-HOME half of the environment
// contract: with no HOME and no XDG_RUNTIME_DIR, the app still resolves a home
// from passwd, composes its roots, and completes a mock turn. XDG_DATA_HOME and
// XDG_STATE_HOME are set here only so the run cannot touch the real home; the
// property under test is that HOME itself is not required.
func TestProvisionRootsWithoutHome(t *testing.T) {
	app, core := binaries(t)
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	state := filepath.Join(dir, "state")

	home := filepath.Join(dir, "home")
	installArtifact(t, home, core)
	// Move the artifact into the XDG data root the run will actually use.
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatalf("creating the XDG data root: %v", err)
	}
	if err := os.Rename(filepath.Join(home, ".local", "share", "muse-for-linux"), filepath.Join(data, "muse-for-linux")); err != nil {
		t.Fatalf("relocating the artifact: %v", err)
	}
	env := []string{"XDG_DATA_HOME=" + data, "XDG_STATE_HOME=" + state}
	requireMockTurn(t, run(t, app, env, turn("hi")...))

	if _, err := os.Stat(filepath.Join(state, "muse-for-linux")); err != nil {
		t.Errorf("the state root was not created under XDG_STATE_HOME: %v", err)
	}
}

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
		t.Fatalf("no provisioning journal at %s (%v)", journal, err)
	}
	text := string(raw)
	for _, want := range []string{
		"P1", "P2", "P3", "P4", "P5", "P6", "P7",
		"preflight", "core artifact", "sdk service", "sdk token",
		"pairing window", "verify", "finalize",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the journal does not name %q:\n%s", want, text)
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
		t.Fatalf("offline is neither detected nor named; output:\n%s", r.out)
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
		t.Fatalf("a truncated cache entry produced neither a repair nor the damage sentence; output:\n%s", r.out)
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
		t.Fatalf("these %d sentences from provisioning.md 4.3 are not in the shipped app, so no surface can show them:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
}

// TestProvisionRollbackPromotesAConsistentBackup is section 5's half-extracted
// row: current is dangling, previous is a complete and consistent core, so the
// repair is to promote previous and converse. The fixture matters as much as the
// assertion: a backup whose binary and manifest disagree cannot be promoted by
// any correct implementation, and measuring the resolver's version check instead
// of the repair is what the earlier version of this clause did.
func TestProvisionRollbackPromotesAConsistentBackup(t *testing.T) {
	app, core := binaries(t)
	home := t.TempDir()
	art := installArtifact(t, home, core)

	// A complete previous version, consistent in every field coreinstall checks:
	// a 0.0.9 binary, a 0.0.9 manifest, and a directory id that says both.
	previous := filepath.Join(art.root, "core", "0.0.9-1b7e44d0")
	writeCoreTree(t, previous, olderCore(t), "0.0.9", "1b7e44d0")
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
	t.Logf("took %s, exit %d; output:\n%s", r.took, r.code, r.out)
	if r.killed {
		t.Fatalf("the repair hung for %s", wallClock)
	}
	requireMockTurn(t, r)
	raw, err := os.ReadFile(filepath.Join(stateRoot, "last-session"))
	if err != nil || string(raw) != kept {
		t.Errorf("the repair disturbed the conversation state: %q %v", string(raw), err)
	}
}

// TestProvisionRefusesAnInconsistentBackup is the negative half, and it is the
// one that matters when the repair itself is wrong: a backup whose binary and
// manifest disagree must NOT be promoted, must say why in words rather than in a
// version mismatch, and must leave current alone.
func TestProvisionRefusesAnInconsistentBackup(t *testing.T) {
	app, core := binaries(t)
	home := t.TempDir()
	art := installArtifact(t, home, core)

	// The inconsistent backup: a 0.1.0 binary under a 0.0.9 manifest that also
	// omits name and artifact. Two independent checks reject it, and both are
	// right to.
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
	if err := os.WriteFile(filepath.Join(previous, "manifest.json"), []byte("{\"version\":\"0.0.9\",\"core_protocol\":1}"), 0o600); err != nil {
		t.Fatalf("writing the broken manifest: %v", err)
	}
	if err := os.Symlink("0.0.9-1b7e44d0", filepath.Join(art.root, "core", "previous")); err != nil {
		t.Fatalf("linking previous: %v", err)
	}
	if err := os.Remove(filepath.Join(art.root, "core", "current")); err != nil {
		t.Fatalf("removing current: %v", err)
	}
	if err := os.Symlink("0.1.0-gone", filepath.Join(art.root, "core", "current")); err != nil {
		t.Fatalf("dangling current: %v", err)
	}

	r := run(t, app, homeEnv(home), turn("hi")...)
	t.Logf("took %s, exit %d; output:\n%s", r.took, r.code, r.out)
	if !strings.Contains(r.out, "The backup copy of muse-core can't be used either:") {
		t.Fatalf("an unusable backup was not named in words; output:\n%s", r.out)
	}
	if !strings.Contains(r.out, "[reinstall]") {
		t.Errorf("the refusal offers no reinstall action; output:\n%s", r.out)
	}
	if strings.Contains(r.out, "stopReason: end_turn") {
		t.Errorf("the app ran a turn on a backup it cannot use; output:\n%s", r.out)
	}
	target, err := os.Readlink(filepath.Join(art.root, "core", "current"))
	if err != nil || target != "0.1.0-gone" {
		t.Errorf("the refusal moved current to %q (%v): a refused backup must not be promoted", target, err)
	}
}

// TestCleanEnvProvisionMock is section 6's mock clause, and it is now about the
// shape a release actually has: a core ships BESIDE the binary, P2 adopts it into
// the managed tier, and the person does nothing.
//
// The earlier version of this clause deleted the app's only source - it built the
// double somewhere else and then required resolution with an empty data root - so
// no correct implementation could pass it, and the "pass --core" sentence it caught
// was correct behaviour for a developer build with nothing bundled. A clause that
// removes the source and demands the core is the same defect class as a product
// that lies, pointing the other way.
func TestCleanEnvProvisionMock(t *testing.T) {
	app, core := binaries(t)
	beside := bundledTier(t, app, core)
	env, data, state := emptyRoots(t)

	r := run(t, beside, env, turn("hello Muse")...)
	t.Logf("took %s, exit %d; output:\n%s", r.took, r.code, r.out)
	if r.killed {
		t.Fatalf("a clean machine with a bundled core hung for %s; output:\n%s", wallClock, r.out)
	}
	requireMockTurn(t, r)

	// Adoption, not a message: the managed tier exists afterwards, and the app
	// never asked the person to point it at a checkout.
	managed := filepath.Join(data, "muse-for-linux", "core", "current")
	if _, err := os.Stat(managed); err != nil {
		t.Errorf("the bundled core was not adopted into the managed tier at %s: %v", managed, err)
	}
	journal := filepath.Join(state, "muse-for-linux", "provision.json")
	if _, err := os.Stat(journal); err != nil {
		t.Errorf("no provisioning journal at %s after a clean-machine run: %v", journal, err)
	}
	if strings.Contains(r.out, "Pass --core") {
		t.Errorf("a clean machine was told to pass --core even though a core shipped beside the binary:\n%s", r.out)
	}
}

// Every state a real root can be in, and what Load is allowed to answer (swarm-9e5v).
//
// The empty-journal screen was deleted because no root produces a journal with zero
// records; this is the test that keeps that true. Each case writes REAL BYTES to a real
// temp root - no constructed Journal - and the assertion is the invariant rather than a
// message: either the load fails with one of the journal's typed errors, or it returns a
// journal with at least one record. A future rule that lets a root produce zero records
// and no error fails here, so the screen's absence is a fact rather than a gap.
func TestLoadNeverReturnsAJournalWithNoRecords(t *testing.T) {
	cases := []struct {
		name  string
		write func(t *testing.T, root string)
		class error // nil means "must load cleanly"
	}{
		{
			name:  "no file at all",
			write: func(t *testing.T, root string) {},
		},
		{
			name: "a record this build wrote",
			write: func(t *testing.T, root string) {
				j := NewJournal()
				j.Begin(Preflight, time.Unix(1000, 0).UTC(), "")
				if err := Save(root, j); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "a record with an empty phase list",
			write: func(t *testing.T, root string) {
				writeRawRecord(t, root, `{"version":1,"records":[]}`)
			},
			class: ErrJournalDamaged,
		},
		{
			name: "a record that names no records key",
			write: func(t *testing.T, root string) {
				writeRawRecord(t, root, `{"version":1}`)
			},
			class: ErrJournalDamaged,
		},
		{
			name: "bytes that are not json",
			write: func(t *testing.T, root string) {
				writeRawRecord(t, root, "{not json")
			},
			class: ErrJournalDamaged,
		},
		{
			name: "a version this build does not read",
			write: func(t *testing.T, root string) {
				writeRawRecord(t, root, `{"version":99,"records":[]}`)
			},
			class: ErrJournalVersion,
		},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			c.write(t, root)
			journal, err := Load(root)
			// The invariant first, so a rule that lets a root produce zero records is
			// reported as that and not as a mismatch about which class it should be.
			if len(journal.Records) == 0 && err == nil {
				t.Fatalf("Load returned a journal with no records and no error: no screen can " +
					"decide honestly what to say about that state")
			}
			if c.class == nil {
				if err != nil {
					t.Fatalf("a root that should load cleanly returned %v", err)
				}
			} else if !errors.Is(err, c.class) {
				t.Fatalf("this root should fail as %v and returned %v", c.class, err)
			}
			if err != nil && !errors.Is(err, ErrCorrupt) {
				t.Fatalf("the failure is not one of the journal classes: %v", err)
			}
		})
	}
}

// writeRawRecord puts bytes at the record's path in a root.
func writeRawRecord(t *testing.T, root, body string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(root), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
