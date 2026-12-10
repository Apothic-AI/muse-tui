package provision

// The launch path (swarm-erj.47, second half).
//
// The package below this file knows the state machine and the words; this file
// is the part that actually runs at launch, on a real machine, and decides what
// to say. It is deliberately thin: observe the machine, repair what can be
// repaired without asking, journal the run, and turn a failure into one
// sentence. Everything it touches is a path, a stat or a bounded probe, so it
// is testable against a temp root and never needs root, a gadget or a network
// peer to exist.
//
// Two rules shape it and neither is a style choice:
//
//   - The network is probed lazily, only when the core cannot be resolved. A
//     machine with a good artifact must never be slowed down, or told it is
//     offline, by a probe it does not need (provisioning.md 4.1: P2 needs the
//     network "only if not already resolved").
//   - Nothing destructive happens without being said. A rollback repoints a
//     symlink the app owns; a damaged cache entry is deleted and named. The one
//     thing that belongs to the operator - ~/.musegadget-state - is only ever
//     offered, never touched.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
)

// MinFreeBytes is the free space P1 requires (provisioning.md 4.1: "free disk
// (>= 200 MB)"). The no-space sentence quotes it, so it is one constant.
const MinFreeBytes = 200 * 1024 * 1024

// Environment is where everything lives, so this file never re-derives a root
// from its own environment and disagree with the app about it.
type Environment struct {
	DataRoot  string // <data root>: core/current, core/<version>
	StateRoot string // <state root>: provision.json
	CacheRoot string // <cache root>: downloads/
	Home      string
	ExeDir    string
	// Mock is true for --mock. Mock needs P2 only (provisioning.md 4.1), so
	// P3-P7 are skipped rather than faked.
	Mock bool
	// ExplicitCore is true when --core (or config.toml) named a checkout. That
	// is authoritative, so P2 adopts nothing.
	ExplicitCore bool
	// Token is the SDK token for the privileged steps. It is a Secret, so it
	// cannot be printed, and RunInstaller puts it in the child's environment.
	Token Secret
	// InstallerExec runs the privileged child. Nil means the real one; a test
	// supplies a recorder so no polkit dialog and no root are involved.
	InstallerExec Exec
	// EscalationPrefix is the escalation command the privileged step runs
	// through. Nil means the real one, which PkexecPrefix refuses to hand to a
	// test process; a test injects a stand-in instead (swarm-l47d.11). There is
	// deliberately no other default, because the incident was a default: the
	// test that spawned /usr/bin/pkexec was not trying to, it just did not say
	// otherwise.
	EscalationPrefix []string
	// PkexecProbe overrides the "is there a privilege dialog here" question, so
	// a test can describe a machine with no agent.
	PkexecProbe func() bool
	// PairingPath overrides the pairing file this launch checks and repairs.
	// Empty means PairingFile. It exists so a test can put the SDK's state
	// somewhere it owns - never so a shipped build can point the repair at
	// another path.
	PairingPath string
	// Account overrides the account the repair gives the pairing to. Empty
	// means Operator(), which is the account the app already runs as.
	Account string
	// ServiceProbe reports (active, enabled) for the SDK service, from the
	// system's own state. Nil means "no evidence", so the step runs.
	// DropinProbe answers what the installed drop-in agent tools need here
	// without writing (swarm-e4cl). Nil means the real one, which asks the
	// core's own entry point through the escalation prefix.
	DropinProbe func() (DropinReport, error)
	// DropinInstall places them. Nil means the real one.
	DropinInstall func(ctx context.Context) (DropinReport, error)
	ServiceProbe  func() (active, enabled bool)
	// Now stamps the journal. Nil means the real clock; a test that wants to
	// prove "this step ran later than that record" supplies one.
	Now func() time.Time
	// OnProgress is where the run's visible changes go: the step rows and the
	// heartbeat sentence that keeps a silent installer from looking hung. Nil is
	// allowed and means nobody is watching.
	//
	// It is called on the Run goroutine only - one at a time, never
	// concurrently - so a subscriber that wants to hand each event to another
	// goroutine (a TUI message loop, say) does that itself. Provision does not
	// own the caller's threading, and a callback that blocked would stall the
	// heartbeat it exists to deliver.
	OnProgress func(Progress)
	// HeartbeatInterval overrides the runner's 300ms tick, so a test does not
	// have to wait a third of a second to see the heartbeat fire.
	HeartbeatInterval time.Duration
	// OfflineProbe overrides the bounded network probe, so a test can be
	// offline in fact without a network namespace.
	OfflineProbe func() bool
}

// downloadsDir is where partial and finished artifacts live.
func (e Environment) downloadsDir() string { return filepath.Join(e.CacheRoot, "downloads") }

// coreDir is the managed tier: <data root>/core, the layout coreinstall owns.
func (e Environment) coreDir() string { return filepath.Join(e.DataRoot, "core") }

// Repairer is the piece of the core installer this file needs. It is an
// interface so a launch test can supply one without a real artifact, and so
// this package does not import the installer's whole surface.
type Repairer interface {
	// CurrentBroken reports a current link that resolves to nothing, or a
	// version directory whose manifest will not verify.
	CurrentBroken() (broken bool, why string)
	// Repair promotes previous over a broken current. An error means it could
	// not, which is a sentence, not a crash.
	Repair() (from, to string, err error)
}

// Launch is what happened at the start of a run.
type Launch struct {
	// Result is the provisioning run, journalled in StateRoot.
	Result Result
	// Repaired is a non-empty human line when a broken artifact was repaired.
	Repaired string
	// Findings are the offline/partial conditions that held.
	Findings []Finding
	// Sentence is the one line to show when the launch cannot continue, and ""
	// when it can. It is always a catalogue sentence, never err.Error().
	Sentence string
	// Message is the whole block to show: the sentence, any repair line, the
	// actions and the offer that still works offline.
	Message string
	// Note is a statement of fact about which copy is running, e.g. that the
	// bundled core is in use because the managed copy could not be created.
	Note string
	// Blocked is true when provisioning stopped at a step that needs the person
	// (today: P3 needs the SDK token from S3). A blocked launch is not fatal.
	Blocked     bool
	BlockedWhat string
	// PairingAccess is the sentence about the pairing file's readability, when
	// this launch repaired it or left history replay degraded (swarm-okq9). It
	// is empty on a machine where the pairing is already readable and nothing
	// had to change - a no-op is not news.
	PairingAccess string
	// Fatal is true when the launch must stop.
	Fatal bool
}

// Provision runs at launch: observe, repair, journal, and decide what to say.
//
// resolve is P2: it returns nil when the app has a usable core. Its error is
// classified, so a DNS failure becomes the offline sentence rather than a Go
// error on the screen.
func Provision(ctx context.Context, env Environment, repair Repairer, resolve func() error,
	out io.Writer) Launch {
	launch := Launch{}

	// 1. A broken artifact with an intact previous is repaired before anything
	//    reads it, because the alternative is a first run that cannot start.
	if repair != nil {
		if broken, why := repair.CurrentBroken(); broken {
			from, to, err := repair.Repair()
			var unusable UnusablePrevious
			switch {
			case err == nil:
				launch.Repaired = fmt.Sprintf(
					"Repaired the app's copy of muse-core: went back to %s (was %s, %s).",
					to, from, why)
			case errors.As(err, &unusable):
				// The backup is present but is not a working core. Say so, and
				// do not claim a repair: a rollback that reports success and
				// leaves the app unable to start is worse than none, because it
				// replaces the evidence with a claim.
				launch.Sentence = "The backup copy of muse-core can't be used either: " + unusable.Why + "."
				launch.Findings = append(launch.Findings, Finding{
					State:    HalfExtractedArtifact,
					Name:     StateName(HalfExtractedArtifact),
					Sentence: launch.Sentence,
					Remedies: []Remedy{{"reinstall", Reinstall}},
					Why:      why,
				})
			case errors.Is(err, ErrNoPrevious):
				launch.Sentence = FailureFor(HalfExtracted, "").Sentence
				launch.Findings = append(launch.Findings, Finding{
					State:    HalfExtractedArtifact,
					Name:     StateName(HalfExtractedArtifact),
					Sentence: launch.Sentence,
					Remedies: []Remedy{{"reinstall", Reinstall}},
					Why:      "current is broken and there is no previous to go back to",
				})
			default:
				launch.Sentence = FailureFor(HalfExtracted, "").Sentence
				launch.Findings = append(launch.Findings, Finding{
					State:    HalfExtractedArtifact,
					Name:     StateName(HalfExtractedArtifact),
					Sentence: launch.Sentence,
					Remedies: FailureFor(HalfExtracted, "").Remedies,
					Why:      why,
				})
			}
		}
	}

	// 2. Observe the partial and offline conditions that are pure filesystem
	//    facts, and record them. This is what makes a launch able to say what is
	//    wrong instead of printing a syscall.
	launch.Findings = append(launch.Findings, Diagnose(env.observe())...)

	// 2b. P5b's condition can stop holding without the journal changing: an SDK
	//     reinstall recreates /var/lib/musegadget root-owned, which is exactly
	//     what makes a relaunch show no earlier messages (swarm-okq9). So every
	//     launch asks the cheap question - an open(), no privileges, no child -
	//     and returns the record to pending when the answer says the work is
	//     needed again. A mock run touches nothing and never reopens.
	//
	//     The error is deliberately not reported here: the runner reads the same
	//     journal a few lines below and turns a corrupt one into its own typed
	//     failure, and two stories about one file is exactly the defect this
	//     package spends its comments on.
	if !env.Mock && env.pairingAccessNeeded() {
		if _, err := Reopen(env.StateRoot, PairingAccess); err == nil && env.OnProgress == nil && out != nil {
			// No screen is drawing yet (the launch runs before the TUI), so the
			// wait has to be said in words: a privilege dialog with no line
			// above it reads as a hung start. The wizard path sets OnProgress,
			// where the step row is the animation instead - and writing to
			// stderr behind the alt screen would garble it.
			fmt.Fprintf(out, "muse-tui: making the Muse pairing readable by %s; your system will ask for permission\n",
				env.pairingAccount())
		}
	}

	// 3. Journal the run. The journal is written whether or not the steps
	//    succeed, which is what lets the next launch resume instead of guessing.
	//
	//    The resolution error is kept because it is a sentence already: the
	//    lifecycle resolver names what it tried and what to do about it, and
	//    replacing that with a generic line would lose the one piece of advice a
	//    person needs when nothing is installed.
	var resolveErr error
	var note string
	var access AccessOutcome
	steps := env.steps(func() error {
		resolveErr = resolve()
		return resolveErr
	}, &note, &access)
	journalResult, err := Runner{
		StateRoot: env.StateRoot,
		Steps:     steps,
		Now:       env.Now,
		// The heartbeat is the reason this exists: without it a silent installer
		// leaves the screen with a stale detail line, and "nothing is happening"
		// is indistinguishable from "it is hung".
		OnProgress:        env.OnProgress,
		HeartbeatInterval: env.HeartbeatInterval,
	}.Run(ctx)
	launch.Result = journalResult
	launch.Note = note
	// Only a repair or a degradation is news; "already readable, nothing had to
	// change" is deliberately not printed on every healthy launch.
	if access.Degraded() || access.Status == AccessRepaired {
		launch.PairingAccess = access.Sentence
	}
	if journalResult.Blocked {
		launch.Blocked = true
		launch.BlockedWhat = journalResult.BlockedWhat
	}
	launch.Message = env.finish(&launch, err, resolveErr)
	if out != nil && launch.Message != "" {
		fmt.Fprintln(out, launch.Message)
	}
	return launch
}

// finish decides what the launch says, and is the only place that builds the
// block. It is separate so every path - including the fatal ones - prints once
// and prints words.
func (e Environment) finish(launch *Launch, runErr, resolveErr error) string {
	if runErr != nil {
		// A journal that cannot be read or written is not a class from the
		// catalogue, so it gets the honest generic sentence - never the offline
		// one, which would send a person to check their wifi over a disk error.
		launch.Fatal = true
		launch.Sentence = failureForError(runErr).Sentence
		return e.render(*launch)
	}

	if launch.Result.Failure != nil {
		failure := launch.Result.Failure
		launch.Fatal = true
		launch.Sentence = failure.Sentence
		// An unclassified stop from the resolution step keeps the resolver's
		// own sentence: it names the paths it tried and the flag to pass.
		if _, classified := Classify(launch.Result.Err); !classified && resolveErr != nil {
			launch.Sentence = resolveErr.Error()
			failure.Remedies = nil // the resolver's sentence carries its own advice
		}
		launch.Findings = append(launch.Findings, Finding{
			State:    StateForClass(failure.Class),
			Name:     StepName(launch.Result.Step),
			Sentence: launch.Sentence,
			Remedies: failure.Remedies,
			Why:      "step " + string(launch.Result.Step) + " did not finish",
		})
	}

	return e.render(*launch)
}

// StateForClass is the offline/partial condition that best describes a failed
// class, for the finding list. Classes with no state of their own (a refused
// token, a declined password) are not conditions the state table describes, so
// they keep a name and no state entry.
func StateForClass(class Class) State {
	switch class {
	case NoNetwork:
		return OfflineNothingInstalled
	case ChecksumMismatch:
		return CorruptCache
	case HalfExtracted:
		return HalfExtractedArtifact
	}
	return OfflineNothingInstalled
}

// observe turns the filesystem into Facts. Only affirmative facts are set.
func (e Environment) observe() Facts {
	facts := Facts{}

	current := filepath.Join(e.coreDir(), "current")
	if info, err := os.Lstat(current); err == nil && info.Mode()&os.ModeSymlink != 0 {
		facts.CoreCurrentPresent = true
		if _, err := os.Stat(current); err != nil {
			facts.CoreCurrentDangling = true
		}
	}

	if e.cacheDamaged() != "" {
		facts.ArtifactHashMismatch = true
	}

	if home := e.Home; home != "" {
		if _, err := os.Stat(filepath.Join(home, ".musegadget-state")); err == nil {
			facts.LegacyPairingDir = true
		}
	}
	return facts
}

// cacheDamaged names the first cache entry that is not an archive.
//
// A truncated or half-written download is detectable without a manifest to
// compare against: every artifact this app caches is a zstd-compressed tar, and
// a file that does not start with that magic is not one. That is a real check
// and not a size guess.
func (e Environment) cacheDamaged() string {
	entries, err := os.ReadDir(e.downloadsDir())
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(e.downloadsDir(), entry.Name())
		info, err := entry.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		head := make([]byte, 4)
		handle, err := os.Open(path)
		if err != nil {
			continue
		}
		n, _ := handle.Read(head)
		handle.Close()
		if n == 4 && head[0] == 0x28 && head[1] == 0xB5 && head[2] == 0x2F && head[3] == 0xFD {
			continue // zstd magic: a plausible artifact
		}
		return entry.Name()
	}
	return ""
}

// steps is the provisioning run, with the work this half can actually do.
//
// P1 checks the machine, P2 resolves the core (and probes the network only if
// that fails), and in mock the remaining steps are skipped by name rather than
// pretended: mock needs P2 alone (provisioning.md 4.1).
func (e Environment) steps(resolve func() error, note *string, access *AccessOutcome) map[Step]StepFunc {
	return map[Step]StepFunc{
		Preflight: func(ctx context.Context, report Report) error {
			if !strings.Contains(strings.ToLower(runtimeOS()), "linux") {
				return fmt.Errorf("%w: this build targets Linux", ErrService)
			}
			free, err := e.freeBytes()
			if err != nil {
				// An unreadable figure must not become a false no-space
				// sentence; it is simply not a finding.
				return nil
			}
			if free < MinFreeBytes {
				return fmt.Errorf("%w: %s|%s", ErrNoSpace,
					humanBytes(MinFreeBytes), humanBytes(free))
			}
			return nil
		},
		CoreArtifact: func(ctx context.Context, report Report) error {
			if damaged := e.cacheDamaged(); damaged != "" {
				// Delete the one broken entry, then say so: a re-fetch is the
				// next launch's job, and leaving the damage in place would make
				// every launch repeat the same failure.
				_ = os.Remove(filepath.Join(e.downloadsDir(), damaged))
				return fmt.Errorf("%w: %s", ErrChecksum, damaged)
			}

			// A working MANAGED tier means nothing to install. The question is
			// asked of the managed layout, not of resolve(): resolution also
			// succeeds through the bundled tier and through --core, and treating
			// either of those as "already installed" is how a clean machine ends
			// up running the bundled copy for ever with no managed tier.
			layout := coreinstall.NewLayout(e.DataRoot)
			if managed, err := layout.CurrentResolution(); err == nil {
				if _, verr := coreinstall.VerifyDir(managed.Dir); verr == nil {
					return nil
				}
			}

			// A developer checkout is authoritative: adopting the bundled core
			// beside it would install something nobody asked for.
			if e.ExplicitCore {
				return resolve()
			}

			// A release ships the core beside the binary. That tier is a
			// runnable source, and P2's job is to ADOPT it into the managed
			// tier - staged, verified, flipped, with the displaced version kept
			// as `previous` - so rollback and GC have something to work with.
			// The writer is coreinstall's, not a second installer here.
			if bundled, ok := e.bundledCore(); ok {
				report(0, 0, "Installing muse-core")
				if _, err := coreinstall.Install(layout, bundled); err != nil {
					// Adoption must never brick a working app: if the bundled
					// copy runs, run it and say which copy is running. Never
					// claim managed when it is not, and never refuse to start
					// because a bookkeeping step failed.
					if resolve() == nil {
						if note != nil {
							*note = "Running the bundled copy of muse-core; the managed copy " +
								"could not be created: " + upgradeFailureWords(err) + "."
						}
						return nil
					}
					return err
				}
				if err := resolve(); err != nil {
					return err
				}
				return nil
			}

			// Nothing bundled: this is the upgrade/dev case, and the honest
			// answer is the offline sentence or the resolver's own.
			if e.offline() {
				return fmt.Errorf("%w: no core resolved and no network", ErrNoNetwork)
			}
			return resolve()
		},
		SDKService:  func(ctx context.Context, report Report) error { return e.installService(ctx, report) },
		DropinTools: func(ctx context.Context, report Report) error { return e.installDropins(ctx, report) },
		SDKToken:    func(ctx context.Context, report Report) error { return e.skipUnlessLive() },
		Pairing:     func(ctx context.Context, report Report) error { return e.skipUnlessLive() },
		PairingAccess: func(ctx context.Context, report Report) error {
			return e.ensurePairing(ctx, report, access)
		},
		Verify: func(ctx context.Context, report Report) error { return e.skipUnlessLive() },
		Finalize: func(ctx context.Context, report Report) error {
			// Finalize has real work even in mock: mark the journal complete is
			// the runner's job, so all this half owes is to not lie about it.
			return nil
		},
	}
}

// installService is P3: the SDK service, through the privilege dialog.
//
// Mock performs nothing real and records that as a skip, because a mock run that
// installed a system service would be the most expensive kind of lie. A live run
// verifies the installer's pinned digest BEFORE the privileged child exists, and
// hands the token to the child's own terminal prompt only.
func (e Environment) installService(ctx context.Context, report Report) error {
	if e.Mock {
		// Mock needs P2 alone (provisioning.md 4.1), and it must not touch the
		// system: this is the clause that keeps a mock run free of side effects.
		return ErrSkipped
	}
	// The token gate comes first, because the token only exists after S3 and S3
	// is inside the TUI - so at launch there is usually nothing to hand over
	// yet. Reporting the step as skipped here is how a machine ends up looking
	// provisioned with no SDK service; blocked is the honest state (swarm-8jdb).
	if e.Token.IsZero() {
		return ErrNeedsToken
	}
	// The sink refuses a token it cannot hand over, rather than passing anything
	// through and reporting the install as done: a privileged step fed a
	// malformed credential fails later, in a place nobody is watching.
	if err := ValidToken(e.Token.Raw()); err != nil {
		return fmt.Errorf("%w: the pasted value is not a Muse SDK token", ErrToken)
	}
	// Idempotence by EVIDENCE, not by a flag this app remembers: if the unit is
	// active and enabled there is nothing to install, and the record says which
	// evidence decided it.
	if probe := e.ServiceProbe; probe != nil {
		if active, enabled := probe(); active && enabled {
			return fmt.Errorf("%w: the Muse service is already active and enabled", ErrSkipped)
		}
	}
	installer, err := e.installer()
	if err != nil {
		return err
	}
	// The escalation seam decides before anything is spawned (swarm-l47d.11):
	// outside a test process this resolves the real pkexec, and inside one it is
	// either the test's own stand-in or a refusal that names the real binary.
	prefix, err := e.escalationPrefix()
	if err != nil {
		return err
	}
	if !e.pkexecAvailable() {
		// No agent on this machine. A sentence and a copyable fallback, not a
		// spawn of a command that is not there.
		return fmt.Errorf("%w: there is no privilege dialog on this machine", ErrPrivilege)
	}
	report(0, 0, "Installing the Muse SDK (this can take a few minutes)")
	// The error is already classified by RunInstaller, so nothing here can turn
	// a refusal into a retry: one attempt, then the sentence.
	return installer.RunInstaller(ctx, Privilege{
		Prefix: prefix,
		Token:  e.Token,
	})
}

// installer finds the pinned installer a release ships beside the binary.
//
// The pin travels with it as a sibling .sha256 file rather than a constant in
// this source: a release re-pins the installer by replacing two files, and no
// rebuild is needed to change a digest that no Go code can verify.
func (e Environment) installer() (SDKInstaller, error) {
	if e.ExeDir == "" {
		return SDKInstaller{}, fmt.Errorf("%w: no installer ships with this build", ErrService)
	}
	path := filepath.Join(e.ExeDir, "install.sh")
	pinPath := path + ".sha256"
	pin, err := os.ReadFile(pinPath)
	if err != nil {
		return SDKInstaller{}, fmt.Errorf("%w: the installer has no pinned digest", ErrChecksum)
	}
	digest := strings.TrimSpace(string(pin))
	if field := strings.Fields(digest); len(field) > 0 {
		digest = field[0] // `sha256sum` files carry the file name too
	}
	return SDKInstaller{Path: path, SHA256: digest, Exec: e.InstallerExec}, nil
}

// escalationPrefix is the injection point for the escalation command. An
// injected prefix is used as-is (the sign of a test that said what it wanted);
// nil resolves the real one, which refuses inside a test process rather than
// falling back to anything.
func (e Environment) escalationPrefix() ([]string, error) {
	if len(e.EscalationPrefix) > 0 {
		return append([]string{}, e.EscalationPrefix...), nil
	}
	return PkexecPrefix()
}

// pkexecAvailable is a field so a test can say what a machine with no agent
// looks like without pretending the machine has one.
func (e Environment) pkexecAvailable() bool {
	if e.PkexecProbe != nil {
		return e.PkexecProbe()
	}
	return PkexecAvailable()
}

// bundledCore is the core shipped beside this binary, when there is one.
//
// <exedir>/core/current is the tier lifecycle.Resolve already understands; this
// returns the version directory it points at, which is what an adoption needs -
// the same shape coreinstall.Install produces and expects.
func (e Environment) bundledCore() (string, bool) {
	if e.ExeDir == "" {
		return "", false
	}
	current := filepath.Join(e.ExeDir, "core", "current")
	if _, err := os.Stat(current); err != nil {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(current)
	if err != nil {
		return "", false
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", false
	}
	return resolved, true
}

// upgradeFailureWords turns an adoption error into a clause a person can read.
//
// It is the one place an installer error becomes words, and it stays a clause:
// no path, no errno, no Go type name.
func upgradeFailureWords(err error) string {
	switch {
	case errors.Is(err, coreinstall.ErrHashMismatch):
		return "its files do not match their recorded digest"
	case errors.Is(err, coreinstall.ErrBadManifest):
		return "its manifest is not usable"
	case errors.Is(err, coreinstall.ErrBrokenVersion):
		return "its own version check failed"
	case errors.Is(err, coreinstall.ErrNotInstalled):
		return "there was no version to install"
	}
	return "the copy could not be written to disk"
}

// skipUnlessLive reports ErrSkipped in mock, where P3-P6 do not apply.
func (e Environment) skipUnlessLive() error {
	if e.Mock {
		return ErrSkipped
	}
	// The live steps are swarm-erj.48's (privileged install, token, pairing
	// window) and are not part of this half. A live run must not silently
	// pretend they ran, so it is a skip with a reason, not a silent pass.
	return ErrSkipped
}

// offline is a bounded probe: DNS plus a TCP connect, no HTTP, no payload.
//
// Two seconds total. It runs only when the core could not be resolved, so a
// machine that is already provisioned never pays for it.
func (e Environment) offline() bool {
	if e.OfflineProbe != nil {
		return e.OfflineProbe()
	}
	deadline := time.Now().Add(2 * time.Second)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", "1.1.1.1:443")
	if err != nil {
		return true
	}
	conn.Close()

	resolver := net.Resolver{}
	if _, err := resolver.LookupHost(ctx, "pypi.org"); err != nil {
		return true
	}
	return false
}

// freeBytes is the free space under the data root.
func (e Environment) freeBytes() (uint64, error) {
	root := e.DataRoot
	if root == "" {
		return 0, errors.New("no data root")
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

// humanBytes is the form the no-space sentence quotes.
func humanBytes(n uint64) string {
	const mb = 1024 * 1024
	if n >= mb {
		return strconv.FormatUint(n/mb, 10) + " MB"
	}
	return strconv.FormatUint(n, 10) + " B"
}

// render builds the block a person sees: the repair line, each finding's
// sentence with its actions, and - when the launch is stopping - what still
// works. It never includes an error value, a path or an exit code.
func (e Environment) render(launch Launch) string {
	var lines []string
	if launch.Repaired != "" {
		lines = append(lines, launch.Repaired)
	}
	if launch.Note != "" {
		lines = append(lines, "muse-tui: "+launch.Note)
	}
	if launch.PairingAccess != "" {
		lines = append(lines, "muse-tui: "+launch.PairingAccess)
	}
	if launch.Blocked {
		// The named state, in words a person can act on, and where the action is.
		lines = append(lines, "muse-tui: Setup is waiting for your Muse SDK token. "+
			"The Muse SDK is not installed yet; paste the token in the wizard to finish this step.")
	}
	// Two findings can describe the same condition - the launch's own repair
	// attempt and the filesystem diagnosis - so the same sentence is said once.
	said := map[string]bool{}
	for _, finding := range RepairOrder(launch.Findings) {
		if finding.Sentence == "" || said[finding.Sentence] {
			continue
		}
		said[finding.Sentence] = true
		line := "muse-tui: " + finding.Sentence
		if labels := actionLabels(finding.Remedies); labels != "" {
			line += " [" + labels + "]"
		}
		lines = append(lines, line)
		if finding.State == StalePairingCopy {
			lines = append(lines, "muse-tui: Run with --clean-legacy-state to delete it, or leave it alone; nothing reads it.")
		}
	}
	if launch.Fatal && len(lines) == 0 && launch.Sentence != "" {
		lines = append(lines, "muse-tui: "+launch.Sentence)
	}
	// Offline with nothing installed is the one place a dead end would be
	// wrong: mock needs no network, so say so by name.
	if launch.Fatal && !e.Mock {
		offline := false
		for _, finding := range launch.Findings {
			if finding.State == OfflineNothingInstalled || finding.State == OfflineServicePending {
				offline = true
			}
		}
		if offline {
			lines = append(lines, "muse-tui: Mock mode needs no internet: run again with --mock.")
		}
	}
	return strings.Join(lines, "\n")
}

// actionLabels joins the offered actions for one line.
func actionLabels(remedies []Remedy) string {
	labels := make([]string, 0, len(remedies))
	for _, remedy := range remedies {
		labels = append(labels, remedy.Label)
	}
	return strings.Join(labels, "] [")
}

// runtimeOS is separated so a test can substitute it without a build constraint.
var runtimeOS = func() string { return osName }

const osName = "linux"

// RemoveLegacyState deletes the retired pairing directory, and is only ever
// called for an explicit operator request: it holds credentials and deleting
// someone's file without asking is not a repair (provisioning.md section 5).
func RemoveLegacyState(home string) error {
	if home == "" {
		return errors.New("no home directory, so there is nothing to delete")
	}
	target := filepath.Join(home, ".musegadget-state")
	if _, err := os.Lstat(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return os.RemoveAll(target)
}
