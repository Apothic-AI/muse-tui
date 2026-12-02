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
//   - the token rides in the child's environment and never in argv;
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
	"path/filepath"
	"strings"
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

// OSExec is the real Exec.
type OSExec struct{}

// Run implements Exec with os/exec.
func (OSExec) Run(ctx context.Context, argv []string, env map[string]string) (int, error) {
	if len(argv) == 0 {
		return 0, errors.New("provision: nothing to run")
	}
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// The child gets this process's environment plus the additions. The token
	// is an addition, so it is never in argv and never in a file.
	command.Env = append(os.Environ(), sortedEnv(env)...)
	var stderr strings.Builder
	command.Stderr = &stderr
	command.Stdout = &stderr
	err := command.Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 0, err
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
	// Token is handed to the child's environment, never to argv.
	Token Secret
}

// RunInstaller verifies the installer and runs it privileged, with the token in
// the environment and nothing secret in argv.
//
// The returned error is already classified: ErrChecksum for an unverified
// script, ErrPrivilege for a declined dialog, ErrTrustStore for exit 78,
// ErrService otherwise. The caller shows FailureFor(Classify(err)).
func (i SDKInstaller) RunInstaller(ctx context.Context, privilege Privilege) error {
	if err := i.Verify(); err != nil {
		return err
	}
	argv := append([]string{}, privilege.Prefix...)
	argv = append(argv, i.Path)

	env := map[string]string{}
	if !privilege.Token.IsZero() {
		env["MUSEGADGET_SDK_TOKEN"] = privilege.Token.Raw()
	}

	code, err := i.exec().Run(ctx, argv, env)
	if err != nil {
		// The process never started. That is not a declined dialog and must not
		// be dressed as one: it is a missing or broken escalation tool.
		return fmt.Errorf("%w: the installer could not be started", ErrService)
	}
	switch code {
	case 0:
		return nil
	case ExitNotAuthorized, ExitNoAgent:
		// Dismissed, not permitted, or no agent on the machine. The sentence and
		// the text fallback are the caller's, and no retry loop belongs here.
		return fmt.Errorf("%w: the privilege dialog did not grant permission", ErrPrivilege)
	case ExitTrustStore:
		return fmt.Errorf("%w: the installer refused on CA certificates", ErrTrustStore)
	}
	return fmt.Errorf("%w: the installer exited %d", ErrService, code)
}

// CommandLine is the text a person can copy when there is no polkit agent: the
// installer, the escalation, and the token NOT in it.
//
// This is the fallback's whole purpose - a machine with no agent must still be
// provisionable - and the token deliberately does not appear: the copyable line
// tells the person to let the installer prompt for the token itself, or to put
// it in the environment by hand. A fallback that carried the credential would be
// a credential in a shell history.
func CommandLine(installerPath string) string {
	return fmt.Sprintf(
		"sudo %s\n\nIf it asks for the SDK token, paste it at its own prompt. "+
			"Don't put it after the command: anything on that line is visible to "+
			"every user on this machine through /proc.", installerPath)
}

// PkexecPrefix is the escalation command this app uses when polkit is present.
//
// --disable-internal-agent is not passed: pkexec's internal text agent is what
// lets a terminal-only machine still work, and forcing it off would turn
// "no GUI agent" into "cannot provision".
func PkexecPrefix() []string { return []string{"pkexec"} }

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
