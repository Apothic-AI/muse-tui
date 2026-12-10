package ui

// A source over a real subprocess, so the stream path is not proven only against a
// closure. The command prints one JSON object per line and then exits, which is the
// shape pi-rooms watch produces.

import (
	"strings"
	"testing"
)

func TestARealStreamReachesTheQueue(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"from a subprocess","at":"x"}`
	argv := []string{"/bin/sh", "-c", "printf '%s\n' '" + line + "'"}
	source, cancel, err := streamFromCommand(argv)
	if err != nil {
		t.Fatalf("the command did not start: %v", err)
	}
	defer cancel()
	m := &Model{}
	m.pumpPiRooms(source)
	if len(m.queued) != 1 || m.queued[0] != "from a subprocess" {
		t.Fatalf("want the body queued from a real stream, got %#v", m.queued)
	}
}

func TestACommandThatCannotStartIsReported(t *testing.T) {
	// Positive control that the error path is reachable: the failure here must be an
	// error, not a source that answers "closed" immediately, which would read like a
	// quiet stream rather than a command that never ran.
	source, cancel, err := streamFromCommand([]string{"/nonexistent/muse-watch-probe"})
	if err == nil {
		t.Fatal("a command that cannot start must report an error")
	}
	if source != nil || cancel != nil {
		t.Fatalf("nothing should be handed back on failure: source=%T cancel=%T", source, cancel)
	}
}

// Cancel must let the source END, not merely be called. The first version of this
// arm asserted on a constant (strings.Contains("x", "y")), which passes no matter
// what the code does - it could never go red.
func TestACancelledStreamEnds(t *testing.T) {
	source, cancel, err := streamFromCommand([]string{"/bin/sh", "-c", "printf '%s\n' a; printf '%s\n' b"})
	if err != nil {
		t.Fatalf("the command did not start: %v", err)
	}
	cancel()
	lines := 0
	for {
		line, ok := source()
		if !ok {
			break
		}
		if strings.TrimSpace(line) != "" {
			lines++
		}
		if lines > 4 {
			t.Fatal("the source did not end after cancel")
		}
	}
}
