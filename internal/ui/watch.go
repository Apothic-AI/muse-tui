package ui

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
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

// streamFromCommand starts a command that prints one JSON object per line and
// returns a source over its stdout, plus a cancel that stops it.
//
// Cancel is returned rather than left implied: a stream that outlives the session
// is worse than no stream, because it keeps delivering into a session nobody is
// watching. Start returns an error before any goroutine exists, so a command that
// cannot start is reported rather than read as a stream that is merely quiet.
func streamFromCommand(argv []string) (streamSource, func(), error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	cancel := func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}
	return func() (string, bool) {
		if !scanner.Scan() {
			if scanner.Err() != nil && !errors.Is(scanner.Err(), io.EOF) {
				return scanner.Err().Error(), false
			}
			return "", false
		}
		return scanner.Text(), true
	}, cancel, nil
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
