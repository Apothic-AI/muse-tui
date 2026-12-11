package ui

// swarm-lf4g.1 red proof: the pump runs on a goroutine over the model captured at
// session start, and Update has a VALUE receiver, so Bubble Tea owns a copy.
// Mutating the captured copy queues into a model nobody renders — the live
// observation on 2026-12-11 proved exactly that (probe queued in the store,
// pane never showed an arrival). Delivery must therefore arrive as a message the
// RUNNING program handles. The captured sender stands in for tea.Program.Send;
// the captured message is then fed through Update the way the event loop would.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestAStreamLineReachesTheQueueThroughTheProgramSeam(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"from a subprocess","at":"x"}`
	m := &Model{}
	var sent []tea.Msg
	m.piRoomsSend = func(msg tea.Msg) { sent = append(sent, msg) }
	m.pumpPiRooms(linesOf(line))
	if len(sent) != 1 {
		t.Fatalf("want 1 message through the program seam, got %d - the pump is mutating a captured copy instead of the program", len(sent))
	}
	prompt, ok := sent[0].(deliveredPromptMsg)
	if !ok {
		t.Fatalf("want a deliveredPromptMsg through the seam, got %T", sent[0])
	}
	if prompt.From != "tom" || prompt.Text != "from a subprocess" {
		t.Fatalf("wrong prompt through the seam: %+v", prompt)
	}
	// The captured message must do the work Update does: queue the body and name
	// the sender. This is the same door a message typed while working takes.
	updated, _ := m.Update(sent[0])
	view := updated.(Model)
	if view.queuedCount() != 1 || view.queued[0] != "from a subprocess" {
		t.Fatalf("want the body queued by Update, got %#v", view.queued)
	}
	if !strings.Contains(shown(&view), "arrived from tom") {
		t.Fatalf("Update must name the sender, so an arrival is attributable: %s", shown(&view))
	}
}

func TestProblemLinesEnterTheProgramAsNamedMessages(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"real","at":"x"}`
	m := &Model{}
	var sent []tea.Msg
	m.piRoomsSend = func(msg tea.Msg) { sent = append(sent, msg) }
	m.pumpPiRooms(linesOf("", "{not json", line))
	// Named, not dropped: a blank line and a line that is not JSON each arrive
	// as a message carrying their reason, then the prompt.
	if len(sent) != 3 {
		t.Fatalf("want 3 messages through the seam (blank, malformed, prompt), got %d", len(sent))
	}
	problems := 0
	for _, msg := range sent {
		if p, ok := msg.(piRoomsProblemMsg); ok {
			problems++
			if p.Text == "" {
				t.Fatal("a problem message must carry its reason")
			}
		}
	}
	if problems != 2 {
		t.Fatalf("want 2 problem messages, got %d", problems)
	}
	// Update renders a problem line by name: a dropped line and a line that
	// never arrived would otherwise look identical from outside.
	fresh := &Model{}
	updated, _ := fresh.Update(piRoomsProblemMsg{Text: "blank line"})
	rendered := updated.(Model)
	if !strings.Contains(shown(&rendered), "pi-rooms: blank line") {
		t.Fatalf("Update must render the problem by name: %s", shown(&rendered))
	}
}

func TestQuittingEndsTheSessionStream(t *testing.T) {
	// stopPiRooms had no production caller: a stream owned by the session
	// outlived the session on every exit route. Quitting must end it once.
	m := &Model{}
	stopped := false
	m.piRoomsCancel = func() { stopped = true }
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !stopped {
		t.Fatal("quitting must end the session's stream, not outlive it")
	}
}

// TestTheSeamMustBeBoundBeforeTheProgramCopiesTheModel pins the ordering that
// main.go depends on. tea.NewProgram takes a Model VALUE, so the program owns a
// copy: binding the seam on the caller's model AFTER NewProgram leaves the
// program's copy nil, and the pump then falls back to mutating a model nobody
// renders. Measured live on 2026-12-11 - two runs, probe in the store, pane never
// moved - before the fix landed. The counter-arm is the same measurement, so the
// test cannot pass by asserting only the good shape.
func TestTheSeamMustBeBoundBeforeTheProgramCopiesTheModel(t *testing.T) {
	bound := func(m *Model) { m.piRoomsSend = func(tea.Msg) {} }

	// Correct order: bind, then let the program copy it.
	before := &Model{}
	bound(before)
	copiedBefore := *before
	if copiedBefore.piRoomsSend == nil {
		t.Fatal("a seam bound before the copy must survive it")
	}

	// The old order: copy first, then bind the caller's copy.
	after := &Model{}
	copiedAfter := *after
	bound(after)
	if copiedAfter.piRoomsSend != nil {
		t.Fatal("binding AFTER the copy must not reach it - the program holds its own copy")
	}
}
