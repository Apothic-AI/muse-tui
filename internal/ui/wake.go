package ui

import (
	"fmt"
	"strings"
)

// deliveredPromptMsg is a prompt that arrived from pi-rooms while the session was
// running: a watcher firing, or a new DM or post.
//
// It enters through the SAME queue a message typed while working uses, so a
// delivered prompt is never dropped and never runs ahead of a turn already in
// flight. That is the queue-and-tell decision, and the queue already implements
// it — so this is a second door onto the existing queue, not a second queue.
type deliveredPromptMsg struct {
	From string
	Text string
}

// piRoomsProblemMsg is a stream line that could not become a prompt — a blank
// line, a line that is not JSON. It is a MESSAGE so the pump's goroutine never
// mutates the rendered model directly (swarm-lf4g.1): Update names it.
type piRoomsProblemMsg struct {
	Text string
}

// deliveredPrompts maps a rooms.watch result onto prompts.
//
// The event shape is the store's own, not a restatement of it: kind, room, seq,
// id, from, body, at (pi-rooms src/cli.ts inboxEvent).
//
// An event with no body is skipped and COUNTED, because an empty prompt would be
// sent as a turn that says nothing. A non-object entry is reported by name rather
// than dropped, since a dropped entry and an entry that was never there would
// otherwise look identical from outside.
func deliveredPrompts(events []any) (prompts []deliveredPromptMsg, skipped []string) {
	for i, item := range events {
		event, ok := item.(map[string]any)
		if !ok {
			skipped = append(skipped, fmt.Sprintf("event %d is not an object: %T", i, item))
			continue
		}
		body, _ := event["body"].(string)
		if strings.TrimSpace(body) == "" {
			skipped = append(skipped, fmt.Sprintf("event %d has no body", i))
			continue
		}
		from, _ := event["from"].(string)
		prompts = append(prompts, deliveredPromptMsg{From: from, Text: body})
	}
	return prompts, skipped
}

// deliverFromPiRooms queues one arrived prompt and names where it came from.
func (m *Model) deliverFromPiRooms(from, text string) {
	label := from
	if label == "" {
		label = "pi-rooms"
	}
	m.messages = append(m.messages, muted.Render("arrived from "+label+" - pi-rooms"))
	m.queueMessage(text)
}
