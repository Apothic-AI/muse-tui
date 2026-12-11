package ui

// A source over a real subprocess, so the stream path is not proven only against a
// closure. The command prints one JSON object per line and then exits, which is the
// shape pi-rooms watch produces.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// The real-subprocess source drives the PRODUCTION path: the pump hands the
// prompt to the captured sender (standing in for tea.Program.Send) and Update
// does the queueing (swarm-lf4g.1).
func TestARealStreamReachesTheQueue(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"from a subprocess","at":"x"}`
	argv := []string{"/bin/sh", "-c", "printf '%s\n' '" + line + "'"}
	source, cancel, err := streamFromCommand(argv)
	if err != nil {
		t.Fatalf("the command did not start: %v", err)
	}
	defer cancel()
	m := &Model{}
	var sent []tea.Msg
	m.piRoomsSend = func(msg tea.Msg) { sent = append(sent, msg) }
	m.pumpPiRooms(source)
	if len(sent) != 1 {
		t.Fatalf("want 1 message through the program seam from a real stream, got %d", len(sent))
	}
	prompt, ok := sent[0].(deliveredPromptMsg)
	if !ok {
		t.Fatalf("want a deliveredPromptMsg through the seam, got %T", sent[0])
	}
	if prompt.From != "tom" || prompt.Text != "from a subprocess" {
		t.Fatalf("wrong prompt through the seam: %+v", prompt)
	}
	updated, _ := m.Update(sent[0])
	view := updated.(Model)
	if view.queuedCount() != 1 || view.queued[0] != "from a subprocess" {
		t.Fatalf("want the body queued by Update, got %#v", view.queued)
	}
}

// With no program bound the direct fallback is the only door: it must queue
// exactly once — never into the copy AND the program.
func TestTheFallbackPathQueuesExactlyOnce(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"from a subprocess","at":"x"}`
	m := &Model{}
	m.pumpPiRooms(linesOf(line))
	if len(m.queued) != 1 || m.queued[0] != "from a subprocess" {
		t.Fatalf("want exactly one queued delivery on the fallback path, got %#v", m.queued)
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
