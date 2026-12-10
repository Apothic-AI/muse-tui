package provision

// The drop-in step's decision arms (swarm-e4cl).
//
// Each one counts how many times the seams were reached, because "the step said
// it was fine" is not evidence that nothing was installed. The first arm is a
// positive control on the directory question: a test that could not see an
// override would pass on the default and prove nothing.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func report(_ int, _ int, _ string) {}

func TestCommandsDirFollowsItsOverride(t *testing.T) {
	t.Setenv(CommandsDirEnv, "/tmp/somewhere.d")
	if got := CommandsDir(); got != "/tmp/somewhere.d" {
		t.Fatalf("override ignored: got %q", got)
	}
	t.Setenv(CommandsDirEnv, "")
	if got := CommandsDir(); got != DefaultCommandsDir {
		t.Fatalf("default wrong: got %q", got)
	}
}

func TestMockSkipsBeforeProbing(t *testing.T) {
	probed := 0
	e := Environment{Mock: true,
		DropinProbe: func() (DropinReport, error) { probed++; return DropinReport{}, nil }}
	err := e.installDropins(context.Background(), report)
	if !errors.Is(err, ErrSkipped) {
		t.Fatalf("want skipped, got %v", err)
	}
	if probed != 0 {
		t.Fatalf("a mock run probed %d time(s); it must touch nothing", probed)
	}
}

func TestUnchangedIsSkippedAndNotInstalled(t *testing.T) {
	probed, installed := 0, 0
	e := Environment{
		DropinProbe:   func() (DropinReport, error) { probed++; return DropinReport{}, nil },
		DropinInstall: func(context.Context) (DropinReport, error) { installed++; return DropinReport{}, nil },
	}
	err := e.installDropins(context.Background(), report)
	if !errors.Is(err, ErrSkipped) {
		t.Fatalf("want skipped, got %v", err)
	}
	if probed != 1 || installed != 0 {
		t.Fatalf("probed %d, installed %d; want 1 and 0", probed, installed)
	}
}

func TestDriftIsRepairedAndTheRestartIsStated(t *testing.T) {
	probed, installed := 0, 0
	ok := true
	e := Environment{
		DropinProbe: func() (DropinReport, error) {
			probed++
			return DropinReport{Drift: []string{"fs.edit.json"}}, nil
		},
		DropinInstall: func(context.Context) (DropinReport, error) {
			installed++
			return DropinReport{
				Placed:        []DropinFile{{File: "fs.edit.json", Action: "updated"}},
				RestartNeeded: true,
				RestartNote:   "restart the service to pick them up",
				Ownership:     DropinOwnership{RootOK: &ok},
			}, nil
		},
	}
	err := e.installDropins(context.Background(), report)
	if !errors.Is(err, ErrNoted) {
		t.Fatalf("want noted, got %v", err)
	}
	if probed != 1 || installed != 1 {
		t.Fatalf("probed %d, installed %d; want 1 and 1", probed, installed)
	}
	sentence := err.Error()
	for _, want := range []string{"fs.edit.json", "restart"} {
		if !strings.Contains(sentence, want) {
			t.Fatalf("sentence %q does not mention %q", sentence, want)
		}
	}
}

func TestUnownedCommandsDirIsNamed(t *testing.T) {
	notOK := false
	sentence := Sentence(DropinReport{
		Placed:      []DropinFile{{File: "fs.edit.json", Action: "installed"}},
		RestartNote: "restart the service",
		Ownership:   DropinOwnership{RootOK: &notOK, Why: "group-writable"},
	})
	if !strings.Contains(sentence, "root-owned") {
		t.Fatalf("sentence does not name the ownership problem: %q", sentence)
	}
	if !strings.Contains(sentence, "group-writable") {
		t.Fatalf("sentence drops the reason: %q", sentence)
	}
}

func TestNeedsRepairIsReachableBothWays(t *testing.T) {
	// An arm that can only be true proves nothing, so both directions here.
	if !NeedsRepair(DropinReport{Drift: []string{"fs.edit.json"}}) {
		t.Fatal("drift reported as no repair needed")
	}
	if NeedsRepair(DropinReport{}) {
		t.Fatal("empty report reported as needing repair")
	}
}
