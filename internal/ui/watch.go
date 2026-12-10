package ui

import (
	"encoding/json"
	"strings"
)

// streamSource answers with one stdout line and whether any remain. It takes a
// function rather than a reader so a test can drive the loop with lines it owns.
//
// The pi-rooms watch verb prints one JSON object PER LINE, so a stream is read
// line by line and never decoded as a single payload (docs/design/pi-rooms-bridge.md):
// one decoder cannot serve a stream and a batch that have different output shapes.
type streamSource func() (string, bool)

// streamPrompts decodes ONE line of a watch stream.
//
// The mapping is the same one the batch path uses — deliveredPrompts over a
// one-element slice — so a line and a batch cannot drift into two readings of the
// same event. Every outcome is reported: a blank line and a line that is not JSON
// are both named rather than silently skipped, because a dropped line and a line
// that never arrived would otherwise look identical from outside.
func streamPrompts(line string) (prompts []deliveredPromptMsg, problems []string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil, []string{"blank line"}
	}
	var payload any
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return nil, []string{"line is not JSON: " + err.Error()}
	}
	return deliveredPrompts([]any{payload})
}

// pumpPiRooms drains a watch stream, delivering each prompt through the existing
// queue as it arrives. It stops when the source closes, so a stream that ends is
// not read as a stream that stalled.
func (m *Model) pumpPiRooms(source streamSource) {
	for {
		line, ok := source()
		if !ok {
			return
		}
		prompts, problems := streamPrompts(line)
		for _, problem := range problems {
			m.messages = append(m.messages, muted.Render("pi-rooms: "+problem))
		}
		for _, prompt := range prompts {
			m.deliverFromPiRooms(prompt.From, prompt.Text)
		}
	}
}
