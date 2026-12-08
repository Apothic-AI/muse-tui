package provision

// swarm-l47d.11: the escalation seam.
//
// Measured incident: a provisioning test defaulted to the real PkexecPrefix()
// and spawned /usr/bin/pkexec. polkitd granted one-shot authorization with
// nobody at the keyboard, and pkexec executed the fixture installer as root
// before it died at a /dev/tty write. The hazard was a DEFAULT, not a mistake,
// so a sentence saying "no polkit interaction" was never the guard.
//
// Every assertion here is on the CONSTRUCTOR or on the argv a recorder would
// have received. Nothing in this file executes pkexec: a red proof that spawns
// the binary would repeat the incident it exists to prevent, and it would ask
// polkit for authorization on the lane's machine to prove that it must not.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// -- the constructor --------------------------------------------------------

func TestTheRealEscalationPrefixIsUnreachableFromATestProcess(t *testing.T) {
	// The red shape this pins: before the seam, this call returned
	// []string{"pkexec"} from a test process, and the next thing that happened
	// to the value was a real spawn (2026-12-08T20:11:25Z).
	prefix, err := PkexecPrefix()
	if err == nil {
		t.Fatalf("PkexecPrefix() returned %q inside a test process; that is the incident shape", prefix)
	}
	if prefix != nil {
		t.Fatalf("a refused prefix still carried a value: %q", prefix)
	}
	// The sentence has to name the binary: the next reader is a lane that wrote
	// the same default.
	if !strings.Contains(err.Error(), realEscalationBinary) {
		t.Fatalf("the refusal does not name %s: %v", realEscalationBinary, err)
	}
	// ... and why, in terms of what the binary can do without anyone present.
	if !strings.Contains(err.Error(), "root") {
		t.Fatalf("the refusal does not say what the binary can do: %v", err)
	}
}

func TestTheRefusalIsConditionalAndTheOverrideIsExplicit(t *testing.T) {
	// A guard that always refuses is a deletion, not a guard, and it would
	// break the shipped app. This is the positive control: with the explicit
	// override set, the constructor produces the real command - asserted here
	// and never run. The override exists for a human reproducing the production
	// argv by hand; nothing in this repo, and no test entry point, sets it.
	t.Setenv(AllowRealEscalationEnv, "1")

	prefix, err := PkexecPrefix()
	if err != nil {
		t.Fatalf("the explicit override did not override: %v", err)
	}
	if len(prefix) != 1 || prefix[0] != realEscalationName {
		t.Fatalf("prefix = %q, want [%s]", prefix, realEscalationName)
	}
}

// -- the runners ------------------------------------------------------------

func TestAPrivilegedRunRefusesTheRealPrefixBeforeAnyChildExists(t *testing.T) {
	// The constructor is one half. This is the other: a test may write the
	// literal instead (this repo's own tests used to, in a dozen places), and
	// the refusal still has to happen before exec. The recorder is the
	// instrument: a refused prefix must leave its argv empty.
	installer := pinned(t, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	installer.Exec = recorder

	for _, prefix := range [][]string{{realEscalationName}, {realEscalationBinary}} {
		err := installer.RunInstaller(context.Background(), Privilege{
			Prefix: prefix, Token: NewSecret(token()),
		})
		if err == nil {
			t.Fatalf("RunInstaller accepted %q in a test process", prefix)
		}
		if !strings.Contains(err.Error(), realEscalationBinary) {
			t.Fatalf("the refusal for %q does not name %s: %v", prefix, realEscalationBinary, err)
		}
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("a refused installer prefix still reached the exec seam: %v", recorder.argv)
	}

	pair := &recordingExec{}
	err := RunPairing(context.Background(), Privilege{Prefix: []string{realEscalationBinary}}, pair)
	if err == nil {
		t.Fatal("RunPairing accepted the real prefix in a test process")
	}
	if len(pair.argv) != 0 {
		t.Fatalf("the pairing helper was started with a refused prefix: %v", pair.argv)
	}
}

func TestThePairWindowRefusesTheRealPrefixBeforeItsRecordExists(t *testing.T) {
	// The window is a third spawn site, and it writes a record before it starts
	// anything. Both must be unreachable: a refusal that left an open record
	// behind would make the next run think a window was already open.
	recorder := &recordingExec{}
	window := PairWindow{
		StateRoot: t.TempDir(),
		Prefix:    []string{realEscalationName},
		Exec:      recorder,
	}
	if _, _, err := window.Start(context.Background()); err == nil {
		t.Fatal("the pair window started the real escalation in a test process")
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("the pair window spawned with a refused prefix: %v", recorder.argv)
	}
	if state := window.State(); state.Open {
		t.Fatal("the pair window wrote an open record before refusing")
	}
}

// -- the launch path: the incident's own shape ------------------------------

func TestTheLaunchPathCannotFallBackToTheRealEscalation(t *testing.T) {
	// This is what actually happened: a launch environment in a test process
	// that never said what its escalation was. Before the seam it resolved the
	// real prefix and spawned it; now it stops before the exec seam, and the
	// error names the binary so the log says which default was refused.
	env := launchEnv(t, false)
	env.EscalationPrefix = nil // the default, deliberately not injected
	env.ExeDir = filepath.Join(t.TempDir(), "app")
	pinnedInstaller(t, env.ExeDir, "#!/bin/sh\nexit 0\n")
	recorder := &recordingExec{}
	env.InstallerExec = recorder
	env.PkexecProbe = func() bool { return true }
	env.Token = NewSecret(token())

	var out strings.Builder
	launch := Provision(context.Background(), env, NoInstaller{},
		func() error { return nil }, &out)

	if !launch.Fatal {
		t.Fatalf("a launch with no injected escalation did not stop:\n%s", out.String())
	}
	if len(recorder.argv) != 0 {
		t.Fatalf("the launch reached the exec seam with a refused prefix: %v", recorder.argv)
	}
	if launch.Result.Err == nil || !strings.Contains(launch.Result.Err.Error(), realEscalationBinary) {
		t.Fatalf("the run did not record a refusal naming %s: %v", realEscalationBinary, launch.Result.Err)
	}
}
