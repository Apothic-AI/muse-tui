package provision

// Drop-in agent tools (swarm-e4cl).
//
// The commands directory is read once, when the SDK service starts, so this
// step's honest outcome is not "installed" but "installed, and the service has
// to be restarted to pick them up". Everything here reads the installer's own
// JSON rather than an exit code: the installer exits 0 even when the commands
// directory is not root-owned, because that is a fact about the machine rather
// than a failure of the install.
//
// The probe and the install are two flags rather than one call with a flag, so
// a drift check cannot repair what it is measuring.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Apothic-AI/muse-tui/internal/coreinstall"
)

const (
	DefaultCommandsDir = "/etc/musegadget/commands.d"
	CommandsDirEnv     = "MUSEGADGET_COMMANDS_DIR"
)

// CommandsDir is where the SDK reads drop-in definitions. It mirrors
// musegadget.config.commands_dir and its environment override, so the app and
// the installer agree about where "installed" means.
func CommandsDir() string {
	if env := os.Getenv(CommandsDirEnv); env != "" {
		return env
	}
	return DefaultCommandsDir
}

// DropinFile is one row of the installer's report.
type DropinFile struct {
	File   string `json:"file"`
	Action string `json:"action"`
	Mode   string `json:"mode,omitempty"`
	Why    string `json:"why,omitempty"`
}

// DropinOwnership is the SDK's own rule, reported rather than enforced here:
// commands.load() skips a directory that is not root-owned and not
// group/other-writable, and only when the service runs as root. RootOK is a
// pointer because "not measured as root" is a different answer from "wrong".
type DropinOwnership struct {
	Exists   bool   `json:"exists"`
	RootOK   *bool  `json:"root_ok"`
	Enforced bool   `json:"enforced"`
	Why      string `json:"why"`
}

// DropinReport is the installer's JSON, decoded.
type DropinReport struct {
	CommandsDir   string          `json:"commands_dir"`
	Ownership     DropinOwnership `json:"ownership"`
	Files         []DropinFile    `json:"files"`
	Drift         []string        `json:"drift"`
	Placed        []DropinFile    `json:"placed"`
	RestartNeeded bool            `json:"restart_needed"`
	RestartNote   string          `json:"restart_note"`
}

// NeedsRepair reports whether the installed drop-ins differ from the shipped
// ones. It observes; it changes nothing.
func NeedsRepair(report DropinReport) bool { return len(report.Drift) > 0 }

func placedFiles(report DropinReport) []string {
	names := make([]string, 0, len(report.Placed))
	for _, placed := range report.Placed {
		if placed.Action != "unchanged" {
			names = append(names, placed.File)
		}
	}
	return names
}

// Sentence words an install result. It is pure - no probe, no child, no clock -
// so the wording can be held without a machine, and so the restart statement
// travels with the result instead of being left for the reader to infer.
func Sentence(report DropinReport) string {
	placed := placedFiles(report)
	sentence := fmt.Sprintf("drop-in agent tools placed (%s)", strings.Join(placed, ", "))
	if report.RestartNote != "" {
		sentence += ". " + report.RestartNote
	}
	if report.Ownership.RootOK != nil && !*report.Ownership.RootOK {
		sentence += ". The commands directory is not root-owned, so the SDK will " +
			"skip it: " + report.Ownership.Why
	}
	return sentence
}

// dropinEntry is the core's own entry point, so the interpreter that runs the
// installer is the one this build runs with - not whichever python happens to
// be first on PATH.
func (e Environment) dropinEntry() (string, error) {
	entry := filepath.Join(coreinstall.NewLayout(e.DataRoot).Current(), "bin", "muse-core")
	if _, err := os.Stat(entry); err != nil {
		return "", fmt.Errorf("%w: no core entry point at %s", ErrNoted, entry)
	}
	return entry, nil
}

// runDropins asks the core one question, through the escalation prefix, because
// the commands directory belongs to root.
func (e Environment) runDropins(ctx context.Context, flag string) (DropinReport, error) {
	entry, err := e.dropinEntry()
	if err != nil {
		return DropinReport{}, err
	}
	prefix, err := e.escalationPrefix()
	if err != nil {
		// The guard refused before any child existed, and its refusal already
		// names the binary and the way out (swarm-l47d.11).
		return DropinReport{}, err
	}
	argv := append(append([]string{}, prefix...), entry, flag)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = os.Environ()
	out, err := cmd.Output()
	if err != nil {
		return DropinReport{}, fmt.Errorf("%w: the drop-in %s could not run: %v", ErrNoted, flag, err)
	}
	var report DropinReport
	if err := json.Unmarshal(out, &report); err != nil {
		return DropinReport{}, fmt.Errorf("%w: the drop-in %s did not answer in JSON: %v", ErrNoted, flag, err)
	}
	return report, nil
}

// dropinProbe is what the machine needs, read without writing.
func (e Environment) dropinProbe() (DropinReport, error) {
	if e.DropinProbe != nil {
		return e.DropinProbe()
	}
	return e.runDropins(context.Background(), "--dropin-status")
}

// dropinInstall places the tools.
func (e Environment) dropinInstall(ctx context.Context) (DropinReport, error) {
	if e.DropinInstall != nil {
		return e.DropinInstall(ctx)
	}
	return e.runDropins(ctx, "--install-dropins")
}

// installDropins is P6b: the agent's file tools, installed into the SDK's
// commands directory.
//
// It is never a failure, in the shape ensurePairing already set: a mock run
// touches nothing, an already-correct machine is skipped, and a repaired machine
// is NOTED with what changed and what the service still owes. The step is not
// one that waits for the operator - the privilege dialog belongs to the OS and
// the step finishes either way.
func (e Environment) installDropins(ctx context.Context, report Report) error {
	if e.Mock {
		return fmt.Errorf("%w: a mock run does not touch the commands directory", ErrSkipped)
	}
	before, err := e.dropinProbe()
	if err != nil {
		// An unreadable answer is neither "nothing to do" nor "broken"; the
		// step says which instrument failed.
		return err
	}
	if !NeedsRepair(before) {
		return fmt.Errorf("%w: the drop-in agent tools are installed and unchanged", ErrSkipped)
	}
	report(0, 0, "Installing the drop-in agent tools")
	after, err := e.dropinInstall(ctx)
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", ErrNoted, Sentence(after))
}
