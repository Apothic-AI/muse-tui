package ui

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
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

// startPiRooms wires a stream into the session and returns the cancel that ends it.
//
// A FACTORY is taken rather than a command line, so the resolver stays in ONE place:
// the Python bridge already resolves the pi-rooms CLI (MUSE_PI_ROOMS_CLI,
// PI_ROOMS_CLI, then the yellowstone checkout). A second resolver in Go would be a
// second answer to the same question, and the two would drift.
//
// This is also the answer to open decision 3 in docs/design/pi-rooms-bridge.md: the
// SESSION owns the stream. The cost is named rather than hidden — a stream owned by
// the session ends with the session, so it is a wake path, not a liveness claim about
// the lane. A supervisor outside the session is the later option, not a free one.
func (m *Model) startPiRooms(start func() (streamSource, func(), error)) error {
	source, cancel, err := start()
	if err != nil {
		m.messages = append(m.messages, muted.Render("pi-rooms: no stream - "+err.Error()))
		return err
	}
	m.piRoomsCancel = cancel
	go m.pumpPiRooms(source)
	return nil
}

// maybeStartPiRooms starts the session's stream when one was configured.
//
// Nothing is invented when piRoomsStart is nil. That is a real state and not a
// failure: a session with no rooms wiring simply has no wake path, and reporting
// it would say the stream was tried when it never was.
func (m *Model) maybeStartPiRooms() {
	if m.piRoomsStart == nil {
		return
	}
	if m.piRoomsCancel != nil {
		// Already open. Starting again would deliver the same message twice.
		return
	}
	_ = m.startPiRooms(m.piRoomsStart)
}

// SetPiRoomsSend binds the delivery seam to the running program (swarm-lf4g.1).
// main.go calls it after tea.NewProgram, so delivered prompts and problem lines
// enter the event loop instead of a copy of the model nobody renders.
func (m *Model) SetPiRoomsSend(send func(tea.Msg)) {
	m.piRoomsSend = send
}

// stopPiRooms ends the session's stream. Calling it twice is not an error: a session
// that stops and a session torn down should both end the stream once.
func (m *Model) stopPiRooms() {
	if m.piRoomsCancel == nil {
		return
	}
	cancel := m.piRoomsCancel
	m.piRoomsCancel = nil
	cancel()
}

// pumpPiRooms drains a watch stream, delivering each prompt through the existing
// queue as it arrives. It stops when the source closes, so a stream that ends is
// not read as a stream that stalled.
//
// Delivery goes through the PROGRAM, not the model (swarm-lf4g.1): this runs on a
// goroutine over the model captured at session start, and Update has a value
// receiver, so mutating the captured copy queues into a model nobody renders —
// the live observation on 2026-12-11 proved exactly that (probe queued in the
// store, pane never showed an arrival).
func (m *Model) pumpPiRooms(source streamSource) {
	for {
		line, ok := source()
		if !ok {
			return
		}
		prompts, problems := streamPrompts(line)
		for _, problem := range problems {
			m.sendPiRoomsMsg(piRoomsProblemMsg{Text: problem})
		}
		for _, prompt := range prompts {
			m.sendPiRoomsMsg(deliveredPromptMsg{From: prompt.From, Text: prompt.Text})
		}
	}
}

// sendPiRoomsMsg hands one stream message to the running program's event loop.
//
// The production path is bound to tea.Program.Send in main.go. The direct
// fallback exists for test harnesses that drive a bare Model with no program:
// there the model the harness holds IS the rendered model, so mutating it is
// observable. It must queue exactly once — never into the copy AND the program.
func (m *Model) sendPiRoomsMsg(msg tea.Msg) {
	if m.piRoomsSend != nil {
		// Send returns nothing, and that is the library's own contract rather
		// than a missing error channel: after the program has exited Send is a
		// documented no-op, so a send into a session that is already gone is
		// dropped silently. There is no rendered model left to report it to.
		m.piRoomsSend(msg)
		return
	}
	switch typed := msg.(type) {
	case deliveredPromptMsg:
		m.deliverFromPiRooms(typed.From, typed.Text)
	case piRoomsProblemMsg:
		m.messages = append(m.messages, muted.Render("pi-rooms: "+typed.Text))
	}
}
