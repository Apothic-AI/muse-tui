// Package release builds the layout the resolver looks for FIRST: a TUI binary
// with a runnable core beside it at <exedir>/core/current.
//
// The reading half has existed since swarm-erj.35 and is tested; the writing half
// did not exist, so every first run in a built tree was a developer flag
// (--core ../muse-core/run.sh) or a fixture that hand-placed a fake core at the
// bundled path. This package closes that gap (swarm-m9aa).
//
// The tree it produces:
//
//	<root>/muse-tui                 the binary
//	<root>/core/<version>-<sha8>/   the artifact: wheel, manifest.json,
//	                                bin/muse-core, lib/ (the installed wheel)
//	<root>/core/current -> <version>-<sha8>
//
// Two decisions are recorded here rather than left to whoever reads the code:
//
//   - The interpreter the build installs for is the one the RUNTIME pins (python3
//     on lifecycle.FixedPATH), never the one on the builder's PATH. A tree built
//     with the builder's python is a tree this machine can refuse to run: measured,
//     a default build on a mise host shipped a core whose launcher exited 78 under
//     the runtime PATH (swarm-gmh0).
//
//   - The interpreter is the SYSTEM python3, not a shipped venv. A venv carries
//     bin/python as a symlink to the machine that built it, which is a path outside
//     the tree and exactly what the self-containment guard forbids. The wheel's
//     dependencies are installed into lib/ at BUILD time, so the first run needs no
//     network; the cost, stated rather than bundled quietly, is that the host must
//     have python3 >= 3.10. No 40 MB venv travels with the app.
//
//   - The version directory name ends in the first eight hex digits of the artifact
//     sha256. That is a real identity for the bytes inside, and the resolver never
//     parses it: it reads current/manifest.json.
package release

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
	"strings"
)

// Launcher is bin/muse-core. It is embedded from launcher.sh so the script is a
// file a shell can be tested against, not a string literal nobody can lint.
//
//go:embed launcher.sh
var Launcher string

// Layout constants. EntryPoint and CurrentLink are the resolver's, not this
// package's invention: a test asserts they equal lifecycle's, because a release
// tree that disagrees with its reader is a tree nobody can spawn.
// newlineByte is the line separator this file uses in string handling. It is a
// named byte rather than a literal so the tooling that wrote this file cannot
// silently turn an escape into a real newline inside a Go string.
var newlineByte = byte(10)

const (
	BinaryName   = "muse-tui"
	CoreDir      = "core"
	CurrentLink  = "current"
	EntryPoint   = "bin/muse-core"
	LibDir       = "lib"
	ManifestName = "manifest.json"
)

// Options is one build.
type Options struct {
	// ModuleDir is the muse-tui module (contains main.go).
	ModuleDir string
	// CoreDir is the muse-core checkout (contains scripts/build_artifact.py).
	CoreDir string
	// OutDir is where the release tree is written.
	OutDir string
	// Python is the interpreter used to BUILD. Empty means the one the runtime
	// pins: python3 on lifecycle.FixedPATH, which is what the child will look up.
	Python string
	// AllowForeignPython permits a build whose interpreter differs from the runtime
	// one. It exists for building a target series you are not running; such a tree
	// refuses to run here, by design, so the caller has to say so out loud.
	AllowForeignPython bool
	// Ldflags is passed to the go build that produces the TUI binary, so the tree
	// carries the version and commit the release was built from (-X main.Version,
	// -X main.Commit). Empty means the binary keeps the defaults in main.go, which
	// is what a developer build wants.
	Ldflags string
}

// builderFacts are the keys THIS PACKAGE needs to read, decoded from the builder's
// manifest. They are never re-encoded: the manifest written into the tree is the
// builder's own bytes, because managed-core-seam.md says neither side may invent a
// second manifest shape.
//
// swarm-gy5x: this package used to declare its own Manifest and WRITE it, which
// dropped name and source_commit. coreinstall.LoadManifest then rejected the tree
// this build had just made ("name is \"\", want \"muse-core\""), so adoption failed
// on a first run and no managed copy ever existed. A reader refusing a second shape
// is the reader doing its job; the writer was wrong.
type builderFacts struct {
	Name           string   `json:"name"`
	Version        string   `json:"version"`
	Artifact       string   `json:"artifact"`
	ArtifactSHA256 string   `json:"artifact_sha256"`
	SourceCommit   string   `json:"source_commit"`
	CoreProtocol   int      `json:"core_protocol"`
	RequiresPython string   `json:"requires_python"`
	Dependencies   []string `json:"dependencies"`
}

// Tree describes what was built, including the sizes a report must state.
type Tree struct {
	Root           string
	Binary         string
	VersionDir     string
	Version        string
	Artifact       string
	ArtifactSHA256 string
	CoreProtocol   int
	RequiresPython string
	Dependencies   []string
	// BuildPython is the python major.minor the dependencies were installed for;
	// the launcher refuses to run under a different one.
	BuildPython string
	// SourceCommit and ManifestSHA256 are what the copied manifest said: the commit
	// the artifact was built from (the seam doc's basis for the directory name) and
	// the hash of the exact bytes written, so a test can prove the file was copied
	// rather than composed.
	SourceCommit   string
	ManifestSHA256 string
	// RuntimePython is the interpreter the child will look up, resolved through
	// lifecycle.FixedPATH. "It built" and "it runs" name the same interpreter.
	RuntimePython string
	// VerificationSkipped is non-empty only for a deliberate foreign build, and says
	// why the gate could not run. An empty value means the tree verified.
	VerificationSkipped string
	// History is the --history-check answer the tree gave under the runtime
	// environment: the module path it imported, the reader it constructed and
	// one dry read's counts (swarm-q9vd). Empty only when the gate was skipped.
	History  string
	LibBytes int64
	TotalBytes          int64
}

// Build produces the tree. Every failure is one sentence naming the step.
func Build(ctx context.Context, o Options) (Tree, error) {
	if o.ModuleDir == "" || o.CoreDir == "" || o.OutDir == "" {
		return Tree{}, fmt.Errorf("release: ModuleDir, CoreDir and OutDir are all required")
	}
	runtimePython, rerr := RuntimePython()
	if rerr != nil && o.Python == "" {
		return Tree{}, rerr
	}
	if o.Python == "" {
		o.Python = runtimePython
	}
	module, err := filepath.Abs(o.ModuleDir)
	if err != nil {
		return Tree{}, fmt.Errorf("release: module directory %q: %v", o.ModuleDir, err)
	}
	core, err := filepath.Abs(o.CoreDir)
	if err != nil {
		return Tree{}, fmt.Errorf("release: core directory %q: %v", o.CoreDir, err)
	}
	root, err := filepath.Abs(o.OutDir)
	if err != nil {
		return Tree{}, fmt.Errorf("release: output directory %q: %v", o.OutDir, err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Tree{}, fmt.Errorf("release: cannot create %s: %v", root, err)
	}

	binary := filepath.Join(root, BinaryName)
	buildArgs := []string{"build", "-trimpath"}
	if o.Ldflags != "" {
		buildArgs = append(buildArgs, "-ldflags", o.Ldflags)
	}
	buildArgs = append(buildArgs, "-o", binary, ".")
	if out, err := run(ctx, module, "go", buildArgs...); err != nil {
		return Tree{}, fmt.Errorf("release: go build failed: %v: %s", err, firstLine(out))
	}

	dist := filepath.Join(root, ".dist")
	facts, manifestBytes, err := buildArtifact(ctx, root, o.Python, core, dist)
	if err != nil {
		return Tree{}, err
	}
	// The seam doc names the directory after the CODE (first 8 of source_commit) and
	// falls back to the build's artifact_sha256 only when the build ran outside a git
	// tree. Naming it after the artifact when source_commit exists gives one commit
	// several directories, which is what rollback and GC are then asked to reason about.
	sha8 := facts.SourceCommit
	if len(sha8) > 8 {
		sha8 = sha8[:8]
	}
	if sha8 == "" {
		sha8 = facts.ArtifactSHA256
		if len(sha8) > 8 {
			sha8 = sha8[:8]
		}
	}
	if sha8 == "" {
		return Tree{}, fmt.Errorf("release: the artifact manifest carried neither source_commit nor artifact_sha256, so the version directory cannot be named")
	}
	if facts.Version == "" {
		return Tree{}, fmt.Errorf("release: the artifact manifest carried no version")
	}
	versionDir := filepath.Join(root, CoreDir, facts.Version+"-"+sha8)
	if err := os.MkdirAll(filepath.Join(versionDir, filepath.Dir(EntryPoint)), 0o755); err != nil {
		return Tree{}, fmt.Errorf("release: cannot create %s: %v", versionDir, err)
	}

	// The wheel travels with the tree: it is what a later verification and a
	// rollback compare against, and manifest.json is what the resolver reads.
	wheel := filepath.Join(dist, facts.Artifact)
	if err := copyFile(wheel, filepath.Join(versionDir, facts.Artifact), 0o644); err != nil {
		return Tree{}, err
	}
	// Verbatim. Not re-encoded, not filtered, not prettified: the bytes the builder
	// wrote are the bytes the tree carries, so the two readers see one shape.
	if err := os.WriteFile(filepath.Join(versionDir, ManifestName), manifestBytes, 0o644); err != nil {
		return Tree{}, fmt.Errorf("release: cannot write %s: %v", versionDir, err)
	}

	// The python minor the dependencies were installed FOR. It is recorded beside
	// the launcher and checked by it, because a mismatched interpreter otherwise
	// fails as an ImportError inside a shared object, which tells a user nothing.
	buildPython, err := pythonMinor(ctx, o.Python, root)
	if err != nil {
		return Tree{}, err
	}
	// Refuse BEFORE installing dependencies: a tree built for a python the runtime does
	// not use is a tree this machine refuses to run, and finding that out after a full
	// pip install wastes the one thing the message needs - attention.
	runtimeMinor := ""
	if runtimePython != "" {
		var werr error
		if runtimeMinor, werr = pythonMinor(ctx, runtimePython, root); werr != nil {
			return Tree{}, werr
		}
	}
	if runtimePython != "" && !o.AllowForeignPython && runtimeMinor != buildPython {
		return Tree{}, fmt.Errorf(
			"release: this build installs for python %s (%s), but the runtime runs the core with %s, which is python %s. "+
				"Build with -python %s, or pass -allow-foreign-python to build for another series deliberately",
			buildPython, o.Python, runtimePython, runtimeMinor, runtimePython)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "python-version"), []byte(buildPython+string(newlineByte)), 0o644); err != nil {
		return Tree{}, fmt.Errorf("release: cannot record the build interpreter in %s: %v", versionDir, err)
	}

	lib := filepath.Join(versionDir, LibDir)
	if out, err := run(ctx, root, o.Python, "-m", "pip", "install",
		"--quiet", "--disable-pip-version-check", "--no-warn-script-location",
		"--target", lib, wheel); err != nil {
		return Tree{}, stepFailure(root, "dependency install", o.Python, "dependency-install.log", out, err)
	}
	// pip installs console scripts under lib/bin, and each carries the BUILD
	// interpreter's absolute path in its shebang. The entry point is the launcher
	// below, so those scripts are removed rather than shipped: a path to the machine
	// that built the artifact is exactly what the self-containment guard forbids, and
	// it would break the moment the tree is copied to another host.
	if err := os.RemoveAll(filepath.Join(lib, "bin")); err != nil {
		return Tree{}, fmt.Errorf("release: cannot remove the console scripts pip wrote into %s: %v", lib, err)
	}
	launcher := filepath.Join(versionDir, EntryPoint)
	if err := os.WriteFile(launcher, []byte(Launcher), 0o755); err != nil {
		return Tree{}, fmt.Errorf("release: cannot write the launcher %s: %v", launcher, err)
	}

	// THE GATE (swarm-9q32): the tree must verify under the environment the runtime
	// uses, not the builder's. VerifyDirAt with a throwaway home, never VerifyDir:
	// a build must not put a developer's real home in front of a process it only asks
	// to print its version, and that is exactly what VerifyDirAt exists for.
	//
	// This runs BEFORE current is written, so a tree that fails verification is never
	// left looking runnable. A foreign build cannot verify here by definition, so it
	// says so on the Tree instead of pretending.
	verificationSkipped := ""
	historyLine := ""
	if o.AllowForeignPython {
		verificationSkipped = fmt.Sprintf("built for python %s while this machine runs python %s: -allow-foreign-python skips verification because it cannot pass here", buildPython, runtimeMinor)
	} else {
		home, herr := os.MkdirTemp("", "muse-verify-home-")
		if herr != nil {
			return Tree{}, fmt.Errorf("release: cannot make a throwaway home for the verification probe: %v", herr)
		}
		info, verr := verifyTree(versionDir, home)
		var historyErr error
		if verr == nil {
			// THE HISTORY GATE (swarm-q9vd). --version proves the tree starts;
			// this proves it can read history. A core that cannot is one where
			// every resume falls back to the live buffer - which a user reports
			// as "no earlier messages", not as a build failure.
			historyLine, historyErr = historyCheck(versionDir, home)
		}
		_ = os.RemoveAll(home)
		if verr != nil {
			return Tree{}, fmt.Errorf(
				"release: the tree was built but does not verify under the environment the runtime uses, so it would not be adopted: %w", verr)
		}
		if info.Version != facts.Version {
			return Tree{}, fmt.Errorf("release: the tree verified as version %q but its manifest says %q", info.Version, facts.Version)
		}
		if historyErr != nil {
			return Tree{}, fmt.Errorf(
				"release: the tree starts but cannot read chat history, so every resume would fall back to the live buffer and show no earlier messages: %w", historyErr)
		}
	}

	// current is RELATIVE: an absolute link would make the tree non-relocatable and
	// would point outside itself as soon as the tree moved.
	current := filepath.Join(root, CoreDir, CurrentLink)
	_ = os.Remove(current)
	if err := os.Symlink(filepath.Base(versionDir), current); err != nil {
		return Tree{}, fmt.Errorf("release: cannot point %s at %s: %v", current, filepath.Base(versionDir), err)
	}
	if err := os.RemoveAll(dist); err != nil {
		return Tree{}, fmt.Errorf("release: cannot remove the staging directory %s: %v", dist, err)
	}

	t := Tree{
		Root: root, Binary: binary, VersionDir: versionDir, Version: facts.Version,
		Artifact: facts.Artifact, ArtifactSHA256: facts.ArtifactSHA256, CoreProtocol: facts.CoreProtocol,
		RequiresPython: facts.RequiresPython, Dependencies: facts.Dependencies, BuildPython: buildPython,
		SourceCommit: facts.SourceCommit, ManifestSHA256: manifestSum(manifestBytes),
		RuntimePython: runtimePython, VerificationSkipped: verificationSkipped,
		History: historyLine,
	}

	if t.LibBytes, err = dirBytes(lib); err != nil {
		return Tree{}, err
	}
	if t.TotalBytes, err = dirBytes(root); err != nil {
		return Tree{}, err
	}
	return t, nil
}

// StepFailure is a build step that failed, carrying the three things a person can act
// on: which step, which interpreter, and where the full log is.
//
// It replaces an exit status dressed as prose. Before swarm-tp3r the whole report was
// "release: building the core artifact failed: exit status 1: build failed." - no step
// name a reader could map to a command, no interpreter, and no way to see the pip error
// that had already been captured and then thrown away.
type StepFailure struct {
	// Step is the build step, in the words the report prints: "core artifact build".
	Step string
	// Interpreter is the python the step ran with, absolute.
	Interpreter string
	// Log is where the step's complete output was written.
	Log string
	// Err is the underlying error, kept for errors.Is and errors.As.
	Err error

	detail string
}

func (e *StepFailure) Error() string {
	msg := fmt.Sprintf("release: the %s step failed using %s; the full log is %s", e.Step, e.Interpreter, e.Log)
	if e.detail != "" {
		msg += ": " + e.detail
	}
	return msg
}

func (e *StepFailure) Unwrap() error { return e.Err }

// stepFailure records the step's complete output beside the build and returns a
// refusal that points at it. The log is written on the failure path only: a successful
// build leaves no log to explain, and the tree's size is a number this package reports.
func stepFailure(root, step, interpreter, logName, output string, err error) error {
	logDir := filepath.Join(root, ".build-log")
	logPath := filepath.Join(logDir, logName)
	if mkErr := os.MkdirAll(logDir, 0o755); mkErr == nil {
		if writeErr := os.WriteFile(logPath, []byte(output), 0o644); writeErr != nil {
			logPath = "(the log could not be written: " + writeErr.Error() + ")"
		}
	} else {
		logPath = "(the log directory could not be created: " + mkErr.Error() + ")"
	}
	return &StepFailure{Step: step, Interpreter: interpreter, Log: logPath, Err: err, detail: lastLine(output)}
}

// buildArtifact runs muse-core's own builder and parses the manifest it prints.
func buildArtifact(ctx context.Context, root, python, core, dist string) (builderFacts, []byte, error) {
	script := filepath.Join(core, "scripts", "build_artifact.py")
	if _, err := os.Stat(script); err != nil {
		return builderFacts{}, nil, fmt.Errorf("release: no artifact builder at %s: %v", script, err)
	}
	out, err := run(ctx, core, python, script, "--dist", dist)
	if err != nil {
		return builderFacts{}, nil, stepFailure(root, "core artifact build", python, "artifact-build.log", out, err)
	}
	// The file the builder wrote, not the JSON it printed: one source of truth, and
	// the bytes travel unchanged.
	path := filepath.Join(dist, ManifestName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return builderFacts{}, nil, fmt.Errorf("release: the builder left no manifest at %s (%v); composing one here would be a second shape, so the build stops", path, err)
	}
	var facts builderFacts
	if err := json.Unmarshal(raw, &facts); err != nil {
		return builderFacts{}, nil, fmt.Errorf("release: the builder's manifest at %s is not JSON: %v", path, err)
	}
	if facts.Artifact == "" || facts.ArtifactSHA256 == "" {
		return builderFacts{}, nil, fmt.Errorf("release: the builder's manifest is missing artifact or artifact_sha256")
	}
	return facts, raw, nil
}

// verifyTree asks coreinstall to run the tree's own entry point under the runtime
// environment. It is a variable so a test can prove the gate fails closed.
var verifyTree = coreinstall.VerifyDirAt

// historyCheck asks the same entry point whether it can read chat history. A
// variable for the same reason as verifyTree: the gate must be provably able to
// fail, not merely to have been written down.
var historyCheck = coreinstall.HistoryCheck

// manifestSum identifies the exact manifest bytes the tree carries, so a test can
// prove the file was copied rather than composed.
func manifestSum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// pythonMinor asks the build interpreter what it is, so the tree can state the ABI
// its compiled dependencies require instead of discovering it at import time.
// RuntimePython is the python3 the child will actually find: resolved through
// lifecycle.FixedPATH, never through this process's PATH. The release build and the
// runtime must agree on one interpreter, or a tree ships that this machine refuses.
func RuntimePython() (string, error) {
	for _, dir := range filepath.SplitList(lifecycle.FixedPATH) {
		candidate := filepath.Join(dir, "python3")
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			continue
		}
		return candidate, nil
	}
	return "", fmt.Errorf(
		"release: no executable python3 on the runtime PATH %s, so a tree built here would refuse to run; install python3 there, or pass -python explicitly with -allow-foreign-python",
		lifecycle.FixedPATH)
}

func pythonMinor(ctx context.Context, python, dir string) (string, error) {
	out, err := run(ctx, dir, python, "-c", "import sys;print('%d.%d' % sys.version_info[:2])")
	if err != nil {
		return "", fmt.Errorf("release: cannot ask %s for its version: %v: %s", python, err, firstLine(out))
	}
	v := strings.TrimSpace(out)
	if v == "" {
		return "", fmt.Errorf("release: %s reported no version", python)
	}
	return v, nil
}

func run(ctx context.Context, dir string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func copyFile(from, to string, mode os.FileMode) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return fmt.Errorf("release: cannot read %s: %v", from, err)
	}
	if err := os.WriteFile(to, data, mode); err != nil {
		return fmt.Errorf("release: cannot write %s: %v", to, err)
	}
	return nil
}

func dirBytes(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, ierr := d.Info()
			if ierr != nil {
				return ierr
			}
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("release: measuring %s: %v", root, err)
	}
	return total, nil
}

// lastLine is the most specific thing a step said. pip puts its reason on the last
// non-empty line ("error: [Errno 17] File exists: ..."), and that is the line a person
// needs in the sentence; the log holds everything before it.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), string(newlineByte))
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if len(line) > 240 {
				line = line[:240] + "..."
			}
			return line
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, newlineByte); i >= 0 {
		return s[:i]
	}
	return s
}
