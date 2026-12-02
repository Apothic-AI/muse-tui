package wizard

// The elevation facts (docs/design/wizard.md section 5; swarm-erj.60).
//
// provision.PlanElevation takes three facts and decides which of four paths a
// machine has. The fact-gathering is the screen's half of that split and lives
// here, beside the Bluetooth probe, because it is the same kind of thing: a
// bounded read of the machine, never a renderer, and never a second copy of the
// mechanics' decision.
//
// What this probe can and cannot say is the point of the comments below. It never
// claims Preauthorised: only a policy read can assert that an action needs no
// authentication, and inferring it from "no dialog appeared" is precisely the
// guess that turns a refused command into a confident screen.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ElevationFacts is what this machine offers for elevation, in this package's own
// shape. The mechanics have their own (provision.ElevationFacts) and the ui
// translates between them: this package does not import the privileged half, and
// that half does not import this one, which is the layering both sides refused to
// break.
type ElevationFacts struct {
	PkexecPresent bool
	AgentPresent  bool
	Preauthorised bool
}

// AgentNames are the polkit authentication agents a desktop session normally
// runs. The list is a process-name check, not a policy read: an agent that is
// present can still decline, and one that is absent cannot show a dialog at all,
// which is the fact PlanElevation needs.
var AgentNames = []string{
	"polkit-gnome-authentication-agent-1",
	"polkit-kde-authentication-agent-1",
	"lxpolkit",
	"polkit-1-auth-agent",
	"xfce-polkit",
	"mate-polkit",
	"polkit-dumb-agent",
}

// ReadElevationFacts observes what this machine offers for elevation.
//
// PkexecPresent is a PATH/absolute check. AgentPresent is a bounded scan of the
// process table's names - no spawn, no D-Bus connection - and an unreadable
// /proc is reported as "no agent", which makes the screen print the exact command
// instead of promising a dialog it cannot prove exists.
func ReadElevationFacts() ElevationFacts {
	return readElevationFactsAt("")
}

// readElevationFactsAt takes the /proc root so a test can describe a machine.
func readElevationFactsAt(procRoot string) ElevationFacts {
	return ElevationFacts{
		PkexecPresent: pkexecPresent(),
		AgentPresent:  agentPresentIn(procRoot),
		// Never inferred. A policy read is a different probe and this one does not
		// pretend to be it.
		Preauthorised: false,
	}
}

// pkexecPresent reports whether the escalation tool exists where polkit puts it,
// or anywhere on PATH.
func pkexecPresent() bool {
	for _, path := range []string{"/usr/bin/pkexec", "/bin/pkexec", "/usr/local/bin/pkexec"} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return true
		}
	}
	_, err := exec.LookPath("pkexec")
	return err == nil
}

// agentPresentIn scans process names for a known authentication agent.
func agentPresentIn(procRoot string) bool {
	if procRoot == "" {
		procRoot = "/proc"
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() || !isNumeric(entry.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(raw))
		for _, agent := range AgentNames {
			if name == agent {
				return true
			}
		}
	}
	return false
}

// isNumeric reports whether a /proc entry name is a pid.
func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
