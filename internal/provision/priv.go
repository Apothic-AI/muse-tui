package provision

// Privileged steps: the SDK installer, and the pairing window (swarm-erj.48).
//
// The installer needs root: it installs distro packages, /opt/musegadget, the
// systemd unit and a BlueZ drop-in. The app runs it through polkit (pkexec)
// rather than telling the person to paste a command, and this file is where
// everything that decision implies actually lives:
//
//   - the installer is verified against its pinned digest BEFORE it is executed,
//     because a privilege dialog in front of an unverified script is an
//     unverified script with better manners;
//   - the token is typed into the child's own terminal and never appears in
//     argv or the environment;
//   - every way the dialog can end - declined, no polkit agent at all - is a
//     sentence with a next action, never a failed spawn loop;
//   - the installer's own exit status is mapped to a class, so 78 arrives as a
//     CA-certificate explanation with the installer's line quoted.
//
// All of it runs through the Exec interface below, so a test can assert what
// the child was given without polkit, root, or a real installer.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// ExitTrustStore is the installer's own refusal when the trust store cannot
// verify its downloads. It is mapped to TrustStoreRefused, never shown as a
// number.
const ExitTrustStore = 78

// ExitNotAuthorized is what pkexec returns when the dialog is dismissed or the
// person is not permitted.
const ExitNotAuthorized = 126

// ExitNoAgent is what pkexec returns when there is no polkit agent at all (a
// headless or minimal machine).
const ExitNoAgent = 127

// Exec runs a child and reports its exit code. It is an interface so the
// privileged path can be tested without polkit: the test's fake records exactly
// what the child would have seen.
type Exec interface {
	// Run executes argv with the given environment additions and returns the
	// exit code. A non-nil error means the process could not be started at all;
	// a started process that exits non-zero is (code, nil).
	Run(ctx context.Context, argv []string, env map[string]string) (int, error)
}

// RunResult is what a run left behind: its exit status, and the installer's own
// last words when the Exec could report them.
type RunResult struct {
	// Code is the child's exit status, 0 on success.
	Code int
	// Output is the last line the child printed, with terminal escapes removed
	// and clipped, or empty when it printed nothing readable. It is a fact the
	// failure sentence quotes - never a number on its own (swarm-l47d.7).
	Output string
}

// CapturingExec is an Exec that can also report the last of what the child said.
//
// It is a second interface rather than a wider Exec because the output is a
// diagnostic, not a contract: every recording Exec in the tests returns an exit
// code and has no output to report, and the sentence then falls back to the exit
// status alone - the pre-fix behaviour, and the negative control that shows the
// quote is an addition rather than a replacement.
type CapturingExec interface {
	RunCapturing(ctx context.Context, argv []string, env map[string]string) (RunResult, error)
}

// OSExec is the real Exec.
type OSExec struct {
	// onOutput, when set, receives every chunk the installer's terminal
	// produced. Tests use it to look at the child while it is still waiting at
	// a prompt; the app never sets it, and nothing here stores what it sees.
	onOutput func(string)
}

// Run implements Exec with os/exec.
func (e OSExec) Run(ctx context.Context, argv []string, env map[string]string) (int, error) {
	result, err := e.RunCapturing(ctx, argv, env)
	return result.Code, err
}

// RunCapturing implements CapturingExec: the same run, and the bounded tail of
// what the child printed.
//
// Until swarm-l47d.7 both streams went into a strings.Builder nothing ever read,
// so every refusal sentence upstream prints was merged into a buffer and
// discarded. The capture below is that builder's replacement, and it is capped
// (installer_output.go) because the child is a script this app did not write.
func (e OSExec) RunCapturing(ctx context.Context, argv []string, env map[string]string) (RunResult, error) {
	if len(argv) == 0 {
		return RunResult{}, errors.New("provision: nothing to run")
	}
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// The child gets this process's environment plus the additions. No caller
	// passes a secret through here: the SDK token reaches install.sh only on the
	// terminal pty_linux.go gives it, because install.sh never reads the
	// environment (swarm-l47d.6).
	command.Env = append(os.Environ(), sortedEnv(env)...)
	tail := newInstallerTail()
	// stdout and stderr are one stream, deliberately: the installer's refusal can
	// arrive on either, and os/exec serialises writes when both fields are the
	// same comparable Writer, so no lock is needed here.
	command.Stdout = tail
	command.Stderr = tail
	err := command.Run()
	result := RunResult{Output: tail.Last()}
	if err == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.Code = exitErr.ExitCode()
		return result, nil
	}
	return RunResult{}, err
}

// sortedEnv renders environment additions deterministically.
func sortedEnv(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	// Sorted so a test's recorded argv/env is stable, and so a log line about
	// the environment (never about its values) is stable too.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+env[key])
	}
	return out
}

// SDKInstaller is one pinned SDK installer, verified before it may run.
type SDKInstaller struct {
	// Path is the installer script, from the vendored copy.
	Path string
	// SHA256 is the digest the script must have. An empty digest is a
	// programming error, not a licence to skip the check: Verify refuses.
	SHA256 string
	// Exec runs it. Nil means OSExec.
	Exec Exec
}

func (i SDKInstaller) exec() Exec {
	if i.Exec != nil {
		return i.Exec
	}
	return OSExec{}
}

// Verify checks the installer's bytes against the pin. A mismatch is
// ErrChecksum, which the catalogue turns into the damaged-download sentence -
// the same class a corrupt artifact gets, because it is the same failure.
func (i SDKInstaller) Verify() error {
	if strings.TrimSpace(i.Path) == "" {
		return fmt.Errorf("%w: no installer path", ErrChecksum)
	}
	if strings.TrimSpace(i.SHA256) == "" {
		return fmt.Errorf("%w: the installer has no pinned digest, so it cannot be trusted", ErrChecksum)
	}
	data, err := os.ReadFile(i.Path)
	if err != nil {
		return fmt.Errorf("%w: the installer cannot be read", ErrChecksum)
	}
	actual := sha256.Sum256(data)
	if got := hex.EncodeToString(actual[:]); !strings.EqualFold(got, i.SHA256) {
		return fmt.Errorf("%w: the installer does not match its pinned digest", ErrChecksum)
	}
	return nil
}

// Privilege is how a privileged step is launched: a command prefix and whether
// it needs a dialog at all.
type Privilege struct {
	// Prefix is the escalation command, e.g. ["pkexec"]. Empty means the
	// installer runs unprivileged, which is only correct in a test fixture.
	Prefix []string
	// Token is typed into the child's own terminal prompt, never onto its
	// command line and never into its environment. install.sh reads the token
	// from --sdk-token (argv, world-readable) or from /dev/tty, and nothing
	// else, so the terminal is the only channel that is both working and
	// private.
	Token Secret
}

// Answer is one reply to one prompt a child prints on its own terminal.
type Answer struct {
	// Prompt is a substring of the child's output that identifies the prompt.
	Prompt string
	// Reply is what is typed at it, followed by a newline. It is a Secret so a
	// formatting verb cannot print it.
	Reply Secret
}

// InteractiveResult is what a run that talked to a terminal learned.
type InteractiveResult struct {
	// Code is the child's exit status, 0 on success.
	Code int
	// Answered names the prompts the child actually printed, in the order it
	// printed them. It is evidence, not decoration: a run that was never asked
	// for the token cannot have saved one.
	Answered []string
	// Output is the last line the child printed on its terminal, sanitised and
	// clipped the same way OSExec.RunCapturing reports it, so the failure
	// sentence quotes the installer on both paths (swarm-l47d.7).
	Output string
}

// Interactive is an Exec that can run a child on its own controlling terminal,
// so an installer that reads /dev/tty can be answered without a person sitting
// in front of it.
type Interactive interface {
	RunInteractive(ctx context.Context, argv []string, answers []Answer) (InteractiveResult, error)
}

// The two prompts the pinned installer prints on its own terminal.
const (
	// tokenPrompt is install.sh's prompt_sdk_token(): the only working channel
	// for the token that is not world-readable argv.
	tokenPrompt = "Muse SDK token"
	// confirmPrompt is install.sh's ask "Continue?" in choose_account(). The
	// answer is yes: the account was already chosen by --run-as, and a no here
	// would be a cancel we did not ask for.
	confirmPrompt = "Continue?"
)

// RunInstaller verifies the installer and runs it privileged, with the account
// its commands run as named on the command line and nothing secret in argv.
//
// The account is the fix for swarm-l47d.5. install.sh's choose_account() takes
// RUN_AS from SUDO_USER when euid is 0, and pkexec sets PKEXEC_UID instead, so
// an argv without --run-as dies before the installer does anything. Operator()
// resolves the same account the installer would have taken from SUDO_USER.
//
// --yes is deliberately NOT passed, although the installer supports it. Its
// prompt_sdk_token() returns early when ASSUME_YES is set, and the token prompt
// is the only channel through which the token reaches
// /var/lib/musegadget/sdk_token (install.sh has no MUSEGADGET_SDK_TOKEN of its
// own, and pkexec strips the environment). Passing --yes would make P3 look
// finished while silently skipping the token; swarm-l47d.6 owns that channel.
//
// With a token the child runs on a pty (pty_linux.go) and the token is typed at
// install.sh's own prompt. A run that finishes without ever printing that prompt
// is reported as a failure even when its exit status is 0: the installer has no
// other way to receive the token, so "success" there would be a service that
// stops pairing later, in a place nobody is watching.
//
// The returned error is already classified: ErrChecksum for an unverified
// script, ErrPrivilege for a declined dialog, ErrTrustStore for exit 78,
// ErrService otherwise. The caller shows FailureFor(Classify(err)).
func (i SDKInstaller) RunInstaller(ctx context.Context, privilege Privilege) error {
	if err := i.Verify(); err != nil {
		return err
	}
	// The pin is checked first so a damaged download still reads as a damaged
	// download; the escalation guard comes before the argv is built and long
	// before exec, so a test process cannot reach the real binary by any route.
	if err := guardEscalation(privilege.Prefix); err != nil {
		return err
	}
	argv := installerArgv(privilege.Prefix, i.Path, Operator())

	// No token: nothing needs a terminal, so the child gets the plain pipe run
	// it always had. With a token, the terminal is not an optimisation - it is
	// the delivery mechanism, because install.sh never reads the environment.
	if privilege.Token.IsZero() {
		result, err := runCapturing(ctx, i.exec(), argv, nil)
		return installerExit(result, err)
	}
	interactive, ok := i.exec().(Interactive)
	if !ok {
		return fmt.Errorf("provision: this build cannot give the installer a terminal, so the SDK token has nowhere to go")
	}
	result, err := interactive.RunInteractive(ctx, argv, []Answer{
		{Prompt: tokenPrompt, Reply: privilege.Token},
		{Prompt: confirmPrompt, Reply: NewSecret("y")},
	})
	if err != nil {
		// The process never started. That is not a declined dialog and must not
		// be dressed as one: it is a missing or broken escalation tool.
		return fmt.Errorf("%w: the installer could not be started", ErrService)
	}
	if err := installerExit(RunResult{Code: result.Code, Output: result.Output}, nil); err != nil {
		return err
	}
	for _, prompt := range result.Answered {
		if prompt == tokenPrompt {
			return nil
		}
	}
	return fmt.Errorf("provision: the installer finished without asking for the SDK token, so it cannot have saved one")
}

// installerExit maps the installer's exit status to the catalogue's classes, so
// a refusal arrives as a sentence and not as a number.
func installerExit(result RunResult, startErr error) error {
	if startErr != nil {
		return fmt.Errorf("%w: the installer could not be started", ErrService)
	}
	switch result.Code {
	case 0:
		return nil
	case ExitNotAuthorized, ExitNoAgent:
		// Dismissed, not permitted, or no agent on the machine. The sentence and
		// the text fallback are the caller's, and no retry loop belongs here.
		return fmt.Errorf("%w: the privilege dialog did not grant permission", ErrPrivilege)
	case ExitTrustStore:
		return fmt.Errorf("%w: the installer refused on CA certificates", ErrTrustStore)
	}
	return fmt.Errorf("%w: %s", ErrService, installerDetail(result))
}

// runCapturing is Exec.Run, plus the child's last words when the Exec can report
// them. Both the plain and the terminal path go through here so there is one call
// site to keep honest; a fake that cannot capture still runs, and its failure
// sentence is the exit status alone.
func runCapturing(ctx context.Context, execer Exec, argv []string, env map[string]string) (RunResult, error) {
	if capturing, ok := execer.(CapturingExec); ok {
		return capturing.RunCapturing(ctx, argv, env)
	}
	code, err := execer.Run(ctx, argv, env)
	return RunResult{Code: code}, err
}

// installerDetail is the fact the ServiceWontStart sentence quotes: the exit
// status, and the installer's own last line when it printed one.
//
// The exit status stays in the sentence - it is what a person reports to a
// maintainer - but it is no longer the ONLY thing said, which was the defect:
// upstream's refusals are written for a person and were being dropped one line
// before the screen (swarm-l47d.7: "the installer exited N").
func installerDetail(result RunResult) string {
	if line := strings.TrimSpace(result.Output); line != "" {
		detail := fmt.Sprintf("the installer exited %d and said: %s", result.Code, line)
		// The quote is the installer's, so it may end in a path or a word rather
		// than a full stop; the sentence still has to end as one.
		if !strings.HasSuffix(detail, ".") && !strings.HasSuffix(detail, "!") && !strings.HasSuffix(detail, "?") {
			detail += "."
		}
		return detail
	}
	return fmt.Sprintf("the installer exited %d.", result.Code)
}

// CommandLine is the text a person can copy when there is no polkit agent: the
// installer, the escalation, and the token NOT in it.
//
// This is the fallback's whole purpose - a machine with no agent must still be
// provisionable - and the token deliberately does not appear: the copyable line
// tells the person to let the installer prompt for the token itself. A fallback
// that carried the credential would be a credential in a shell history - and so
// would an environment variable on that line, which is why the fallback does not
// suggest one either (install.sh does not read it; swarm-l47d.6).
func CommandLine(installerPath string) string {
	return fmt.Sprintf(
		"sudo %s\n\nIf it asks for the SDK token, paste it at its own prompt. "+
			"Don't put it after the command: anything on that line is visible to "+
			"every user on this machine through /proc.", installerPath)
}

// installerArgv is the command line for the installer: the escalation, the
// pinned script, and the account Muse's commands run as.
//
// A name is added only when one resolves. Upstream refuses root as the account,
// so an app that runs as root with no SUDO_USER or PKEXEC_UID still gets the
// installer's own "choose the account" sentence rather than a flag naming an
// account the person did not choose. That shape is the app being started the
// wrong way, not the bug this bead is about: a normal desktop launch resolves
// the account the process already runs as.
func installerArgv(prefix []string, path, account string) []string {
	argv := append([]string{}, prefix...)
	argv = append(argv, path)
	if account != "" && account != "root" {
		argv = append(argv, "--run-as", account)
	}
	return argv
}

// Operator is the account the Muse's commands run with, resolved the way
// install.sh's choose_account() would resolve it if its inputs were intact.
//
// pkexec does not set SUDO_USER - it sets PKEXEC_UID - so an installer started
// through it has no account of its own to take, and this app is the only party
// that knows one. The order is deliberate: an explicit sudo launch names the
// account in SUDO_USER; a pkexec launch names its uid in PKEXEC_UID; an ordinary
// desktop launch is already running as the right account. An empty answer means
// the account could not be read, and installerArgv then adds no flag rather
// than invent one.
func Operator() string {
	if name := strings.TrimSpace(os.Getenv("SUDO_USER")); name != "" {
		return name
	}
	if uid := strings.TrimSpace(os.Getenv("PKEXEC_UID")); uid != "" {
		if account, err := user.LookupId(uid); err == nil && account.Username != "" {
			return account.Username
		}
	}
	if account, err := user.Current(); err == nil {
		return account.Username
	}
	return ""
}

// The real escalation, named in exactly one place.
const (
	// realEscalationBinary is the binary this app escalates through on a normal
	// desktop. It is spelled out, not left to PATH, because the refusal below
	// has to name the thing it refused.
	realEscalationBinary = "/usr/bin/pkexec"
	// realEscalationName is how that binary appears in an argv.
	realEscalationName = "pkexec"

	// AllowRealEscalationEnv is the ONLY way a test process may obtain the real
	// prefix, and it has to be set deliberately. No CI job sets it, no Makefile
	// target sets it, and nothing in this repo sets it: that is the point. It is
	// an explicit override for a human reproducing the production argv by hand,
	// not a capability switch - the program already knows it is a test process
	// (testing.Testing), so the ordinary path needs no variable at all.
	AllowRealEscalationEnv = "MUSE_ALLOW_REAL_ESCALATION"
)

// escalationRefusal is the sentence a test process gets instead of the real
// escalation prefix. It names the binary and says why, because the next reader
// is a lane that wrote the same default this guard exists to stop.
const escalationRefusal = "provision: refusing the real escalation prefix: " + realEscalationBinary +
	" obtains root through polkit with nobody at the keyboard (measured 2026-12-08T20:11:25Z, swarm-l47d.11)," +
	" so a test process may not name it. Inject a stand-in prefix (Environment.EscalationPrefix or" +
	" Privilege.Prefix), or set " + AllowRealEscalationEnv + "=1 deliberately."

// PkexecPrefix is the escalation command this app uses when polkit is present.
//
// It is a constructor with a guard, not a constant, and the reason is a measured
// incident (swarm-l47d.11): a test that defaulted to this value spawned
// /usr/bin/pkexec, polkitd granted one-shot authorization with nobody at the
// keyboard, and the installer ran as root. A comment saying "no polkit
// interaction" did not prevent it, because the hazard was the DEFAULT. So the
// real value is refused inside a test process, before any child exists, and the
// refusal is an error rather than an empty slice: empty means "run the
// installer unprivileged", which would be the same defect wearing a quieter
// coat.
//
// --disable-internal-agent is not passed: pkexec's internal text agent is what
// lets a terminal-only machine still work, and forcing it off would turn
// "no GUI agent" into "cannot provision".
func PkexecPrefix() ([]string, error) {
	prefix := []string{realEscalationName}
	if err := guardEscalation(prefix); err != nil {
		return nil, err
	}
	return prefix, nil
}

// guardEscalation refuses a real escalation prefix in a test process, before any
// child is created. It is the second half of the seam: PkexecPrefix withholds
// the value, and this refuses it if a caller wrote the literal instead. The
// literal is not hypothetical - this repo's own tests used to write
// Privilege{Prefix: []string{"pkexec"}} in a dozen places, which is why one
// guard on the constructor would not have been enough.
//
// The scope is deliberately the binary this app escalates through. "sudo" is a
// different escalation with its own password path and is not silently refused
// here; a fixture that wants to exec its own argv must use a stand-in name (see
// fakeEscalationPrefix in the tests), not the system binary's name.
func guardEscalation(prefix []string) error {
	if !testing.Testing() || realEscalationAllowed() {
		return nil
	}
	if !namesRealEscalation(prefix) {
		return nil
	}
	return errors.New(escalationRefusal)
}

// namesRealEscalation reports whether any element of prefix would execute the
// system pkexec. A bare name resolves through PATH and an absolute path names
// the file directly, so both are caught; a path ending in the name is caught by
// its base.
func namesRealEscalation(prefix []string) bool {
	for _, elem := range prefix {
		if elem == "" {
			continue
		}
		if filepath.Clean(elem) == realEscalationBinary || filepath.Base(elem) == realEscalationName {
			return true
		}
	}
	return false
}

// realEscalationAllowed reports whether the explicit override is set.
func realEscalationAllowed() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(AllowRealEscalationEnv))) {
	case "1", "true":
		return true
	}
	return false
}

// PkexecAvailable reports whether pkexec exists on this machine, so the caller
// can choose between the dialog and the copyable fallback instead of spawning a
// command that is not there.
func PkexecAvailable() bool {
	_, err := exec.LookPath("pkexec")
	return err == nil
}

// PairingCommand opens the pair window through the same privilege path. It is
// deliberately its own argv: the SDK's pairing window is re-openable and must
// not be folded into the install run, or a failed pairing would look like a
// failed install.
func PairingCommand() []string { return []string{"musegadget", "pair"} }

// RunPairing opens the pairing window privileged. The window stays open for the
// SDK's own 10-minute period and is re-openable by calling this again.
func RunPairing(ctx context.Context, privilege Privilege, execer Exec) error {
	if execer == nil {
		execer = OSExec{}
	}
	if err := guardEscalation(privilege.Prefix); err != nil {
		return err
	}
	argv := append([]string{}, privilege.Prefix...)
	argv = append(argv, PairingCommand()...)
	code, err := execer.Run(ctx, argv, map[string]string{})
	if err != nil {
		return fmt.Errorf("%w: the pairing window could not be opened", ErrService)
	}
	switch code {
	case 0:
		return nil
	case ExitNotAuthorized, ExitNoAgent:
		return fmt.Errorf("%w: the privilege dialog did not grant permission", ErrPrivilege)
	}
	return fmt.Errorf("%w: opening the pairing window exited %d", ErrService, code)
}

// ArtifactPath is where a verified installer lives, beside the vendored copy,
// so this file does not invent a location of its own.
func ArtifactPath(dir, name string) string { return filepath.Join(dir, name) }
