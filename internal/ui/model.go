// Package ui is the Bubble Tea front end for muse-tui.
package ui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// Model is the TUI state.
type Model struct {
	client    *acp.Client
	sessionID string
	transport string
	paired    bool
	museName  string

	messages []string // rendered chat lines
	pending  string   // assistant text still streaming in
	working  bool

	// droppedSeen is how many abandoned update chunks have already been
	// reported in the transcript, so each loss is shown once.
	droppedSeen uint64

	viewport viewport.Model
	input    textinput.Model
	spinner  spinner.Model
	width    int
	height   int
	err      string
	quitting bool
}

type errMsg struct{ err error }
type statusMsg struct{ text string }
type updateMsg struct{ u acp.Update }
type promptDoneMsg struct{ stopReason string }
type newSessionMsg struct{ sessionID string }
type extResultMsg struct {
	title  string
	body   string
	failed bool // the reply carried ok:false; render it as a failure
}

// New builds a model around a connected ACP client.
func New(client *acp.Client, sessionID, transport string, paired bool, museName string) Model {
	ti := textinput.New()
	ti.Placeholder = "Message Muse…  ( /help for commands )"
	ti.Focus()
	ti.CharLimit = 4000
	ti.Width = 80

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	vp := viewport.New(80, 20)
	return Model{
		client: client, sessionID: sessionID, transport: transport,
		paired: paired, museName: museName,
		input: ti, spinner: sp, viewport: vp,
		messages: []string{
			muted.Render("Connected to muse-core over ACP. Session " + sessionID[:8] + "… — a fresh Muse side chat."),
			muted.Render("Type a message, or /help for Muse commands."),
		},
	}
}

// Init starts the spinner and the ACP update pump.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.waitUpdate)
}

func (m Model) waitUpdate() tea.Msg {
	u, ok := <-m.client.Updates()
	if !ok {
		return nil
	}
	return updateMsg{u: u}
}

// Update handles keys, ACP updates, and command results.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.viewport.Width = msg.Width - 4
		m.viewport.Height = max(msg.Height-8, 5)
		m.input.Width = msg.Width - 8
		m.render()
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC:
			m.quitting = true
			return m, tea.Quit
		case tea.KeyEsc:
			if escAction(m.working) == actionCancel {
				return m, m.cancelCmd()
			}
			return m, nil
		case tea.KeyCtrlN:
			return m, m.newSessionCmd
		case tea.KeyEnter:
			text := strings.TrimSpace(m.input.Value())
			if text == "" {
				return m, nil
			}
			m.input.SetValue("")
			if strings.HasPrefix(text, "/") {
				return m, m.runSlash(text)
			}
			m.messages = append(m.messages, userStyle.Render("you")+"  "+text)
			m.working = true
			m.render()
			return m, m.sendPromptCmd(text)
		}
	case updateMsg:
		u := msg.u
		if u.SessionID != "" && u.SessionID != m.sessionID {
			return m, m.waitUpdate
		}
		switch u.Kind {
		case "agent_message_chunk":
			m.pending += u.Text
		case "agent_thought_chunk":
			// Show thoughts dimmed, inline.
			if u.Text != "" {
				m.pending += muted.Render(u.Text)
			}
		default:
			if u.Text != "" {
				m.pending += u.Text
			}
		}
		m.render()
		return m, m.waitUpdate
	case promptDoneMsg:
		if m.pending != "" {
			m.messages = append(m.messages, assistantStyle.Render("Muse")+"  "+m.pending)
			m.pending = ""
		}
		m.working = false
		if msg.stopReason == "cancelled" {
			m.messages = append(m.messages, muted.Render("reply cancelled (stopReason: cancelled)"))
		}
		m.noteDropped()
		m.render()
		return m, nil
	case newSessionMsg:
		m.sessionID = msg.sessionID
		m.messages = append(m.messages, muted.Render("New session "+shortID(msg.sessionID)+"… — a fresh Muse side chat."))
		m.render()
		return m, nil
	case extResultMsg:
		label := toolStyle.Render(msg.title)
		if msg.failed {
			label = failureStyle.Render("✗ " + msg.title)
		}
		m.messages = append(m.messages, label+"  "+msg.body)
		m.render()
		return m, nil
	case statusMsg:
		m.messages = append(m.messages, muted.Render(msg.text))
		m.render()
		return m, nil
	case errMsg:
		m.err = msg.err.Error()
		m.working = false
		m.render()
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		cmds = append(cmds, cmd)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	cmds = append(cmds, cmd)
	m.viewport, cmd = m.viewport.Update(msg)
	cmds = append(cmds, cmd)
	return m, tea.Batch(cmds...)
}

// View renders the whole screen.
func (m Model) View() string {
	if m.quitting {
		return "Goodbye.\n"
	}
	header := headerStyle.Render(" ✦ muse ") +
		"  " + muted.Render("session "+shortID(m.sessionID)) +
		"  " + muted.Render("link: "+m.transport) +
		"  " + muted.Render("paired: "+boolStr(m.paired))
	if m.museName != "" {
		header += "  " + muted.Render("muse: "+m.museName)
	}
	status := ""
	if m.working {
		status = m.spinner.View() + " Muse is thinking…"
	} else if m.err != "" {
		status = errStyle.Render("error: " + m.err)
	} else {
		status = muted.Render("enter to send · esc cancel · ctrl+n new session · ctrl+c quit")
	}
	body := m.viewport.View()
	input := inputStyle.Render(m.input.View())
	return lipgloss.JoinVertical(lipgloss.Left,
		header, "", body, "", input, status)
}

func (m *Model) render() {
	lines := append(append([]string{}, m.messages...), "")
	if m.pending != "" {
		lines = append(lines, assistantStyle.Render("Muse")+"  "+m.pending)
	}
	m.viewport.SetContent(strings.Join(lines, "\n"))
	m.viewport.GotoBottom()
}

func (m Model) sendPromptCmd(text string) tea.Cmd {
	return func() tea.Msg {
		stop, err := m.client.Prompt(m.sessionID, text)
		if err != nil {
			return errMsg{err}
		}
		return promptDoneMsg{stopReason: stop}
	}
}

func (m Model) newSessionCmd() tea.Msg {
	sid, err := m.client.NewSession("")
	if err != nil {
		return errMsg{err}
	}
	return newSessionMsg{sessionID: sid}
}

// runSlash dispatches a "/" command typed in the input box.
func (m Model) runSlash(text string) tea.Cmd {
	fields := strings.Fields(text)
	cmd := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	args := fields[1:]
	switch cmd {
	case "help":
		return func() tea.Msg {
			return extResultMsg{title: "commands", body: `
/new              new session (fresh Muse side chat)
/health           device.health — uptime, load, memory, disk
/status           Link transport / pairing / registration
/history          newest events for this chat (≤ 50)
/run <cmd>        system.run — run a shell command here
/read <p> [off] [lim] file.read — page a file in ≤64 KiB chunks, decoded
/write <p> <txt>  file.write — one final chunk
/voice <p.wav> [m] voice note: post a WAV (≤ 2 MiB) with an optional message
/quit             exit`}
		}
	case "quit":
		m.quitting = true
		return tea.Quit
	case "new":
		return m.newSessionCmd
	case "health":
		return m.ext("_ai.apothic/muse/device/health", nil, "health")
	case "status":
		return m.ext("_ai.apothic/muse/link/status", nil, "link status")
	case "history":
		return m.ext("_ai.apothic/muse/link/history",
			map[string]any{"session_id": m.sessionID}, "history")
	case "voice":
		return m.runVoiceCmd(args)
	case "run":
		if len(args) == 0 {
			return func() tea.Msg { return errMsg{fmt.Errorf("usage: /run <shell command>")} }
		}
		return m.ext("_ai.apothic/muse/device/system_run",
			map[string]any{"command": strings.Join(args, " ")}, "system.run")
	case "read":
		return m.runReadCmd(args)
	case "write":
		if len(args) < 2 {
			return func() tea.Msg { return errMsg{fmt.Errorf("usage: /write <path> <text>")} }
		}
		b64 := base64.StdEncoding.EncodeToString([]byte(strings.Join(args[1:], " ")))
		return m.ext("_ai.apothic/muse/device/file_write",
			map[string]any{"path": args[0], "data_b64": b64, "final": true}, "file.write")
	default:
		return func() tea.Msg { return errMsg{fmt.Errorf("unknown command: /%s (try /help)", cmd)} }
	}
}

// sendFunc sends one Muse extension request. It is a seam so command
// builders can be exercised without a live ACP client.
type sendFunc func(method string, params map[string]any) (map[string]any, error)

const (
	voiceMethod = "_ai.apothic/muse/link/voice"
	// maxVoiceBytes is muse-core's cap: 2 MiB of WAV audio per note.
	maxVoiceBytes = 2 * 1024 * 1024
)

// runVoiceCmd is the /voice entry point.
func (m Model) runVoiceCmd(args []string) tea.Cmd {
	return voiceCmd(m.client.Extension, m.sessionID, args)
}

// voiceCmd posts the WAV named by args[0] to Muse as a voice note, with any
// remaining words as the accompanying message. It refuses a missing, unreadable
// or oversize file before any request is made, so an over-cap note never leaves
// the client.
func voiceCmd(send sendFunc, sessionID string, args []string) tea.Cmd {
	return func() tea.Msg {
		if len(args) == 0 {
			return errMsg{fmt.Errorf("usage: /voice <path.wav> [message]")}
		}
		path := args[0]
		message := strings.Join(args[1:], " ")

		info, err := os.Stat(path)
		if err != nil {
			return errMsg{fmt.Errorf("voice: cannot read %s: %v", path, err)}
		}
		if info.IsDir() {
			return errMsg{fmt.Errorf("voice: %s is a directory, not a WAV file", path)}
		}
		if info.Size() > maxVoiceBytes {
			return errMsg{fmt.Errorf("voice: %s is %s, over the %s cap — nothing was sent",
				path, humanBytes(int(info.Size())), humanBytes(maxVoiceBytes))}
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return errMsg{fmt.Errorf("voice: cannot read %s: %v", path, err)}
		}
		if len(raw) > maxVoiceBytes {
			return errMsg{fmt.Errorf("voice: %s grew to %s while reading, over the %s cap — nothing was sent",
				path, humanBytes(len(raw)), humanBytes(maxVoiceBytes))}
		}

		out, err := send(voiceMethod, map[string]any{
			"wav_b64":    base64.StdEncoding.EncodeToString(raw),
			"session_id": sessionID,
			"message":    message,
		})
		if err != nil {
			return errMsg{err}
		}
		return extResultMsg{title: "voice", body: voiceBody(out, len(raw))}
	}
}

// voiceBody renders a link/voice reply as readable text — what was posted, over
// which transport, and Muse's own reply — rather than raw JSON.
func voiceBody(out map[string]any, size int) string {
	reply, _ := out["reply"].(string)
	if reply == "" {
		pretty, _ := json.MarshalIndent(out, "", "  ")
		return string(pretty)
	}
	line := "posted " + humanBytes(size) + " WAV"
	if transport, _ := out["transport"].(string); transport != "" {
		line += " (" + transport + ")"
	}
	return line + " → " + reply
}

const fileReadMethod = "_ai.apothic/muse/device/file_read"

// runReadCmd is the /read entry point.
func (m Model) runReadCmd(args []string) tea.Cmd {
	params, err := readParams(args)
	if err != nil {
		return func() tea.Msg { return errMsg{err} }
	}
	return m.extRender(fileReadMethod, params, "file.read", readRender)
}

// readParams builds device/file.read params from "/read <path> [offset] [limit]".
// muse-core caps each chunk at 64 KiB and answers offset/next_offset/eof so the
// next chunk can be requested by offset.
func readParams(args []string) (map[string]any, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("usage: /read <path> [offset] [limit]")
	}
	params := map[string]any{"path": args[0]}
	if len(args) > 1 {
		offset, err := strconv.Atoi(args[1])
		if err != nil || offset < 0 {
			return nil, fmt.Errorf("read: offset must be a non-negative byte count, got %q", args[1])
		}
		params["offset"] = offset
	}
	if len(args) > 2 {
		limit, err := strconv.Atoi(args[2])
		if err != nil || limit <= 0 {
			return nil, fmt.Errorf("read: limit must be a positive byte count, got %q", args[2])
		}
		params["limit"] = limit
	}
	return params, nil
}

// readRender renders a device/file.read reply as a one-line metadata header and
// the decoded chunk — text when the bytes are UTF-8, otherwise a binary notice
// with the paging hint.
func readRender(out map[string]any) (string, error) {
	header := make([]string, 0, 7)
	if path, ok := out["path"].(string); ok && path != "" {
		header = append(header, path)
	}
	if size, ok := number(out["size"]); ok {
		header = append(header, "size "+humanBytes(size))
	}
	if offset, ok := number(out["offset"]); ok {
		header = append(header, fmt.Sprintf("offset %d", offset))
	}
	if next, ok := number(out["next_offset"]); ok {
		header = append(header, fmt.Sprintf("next %d", next))
	}
	if eof, ok := out["eof"].(bool); ok {
		header = append(header, fmt.Sprintf("eof %t", eof))
	}
	if more, ok := out["has_more"].(bool); ok {
		header = append(header, fmt.Sprintf("has_more %t", more))
	}
	if sha, ok := out["sha256"].(string); ok && sha != "" {
		header = append(header, "sha256 "+sha)
	}

	encoded, ok := out["data_b64"].(string)
	if !ok {
		return "", fmt.Errorf("read: reply carried no data_b64")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("read: data_b64 is not valid base64: %w", err)
	}
	body := string(data)
	if !isText(data) {
		body = fmt.Sprintf("[binary payload: %s — pass an offset and limit to page through it]", humanBytes(len(data)))
	}
	return strings.Join(header, " · ") + "\n" + body, nil
}

// isText reports whether a chunk is safe to print as UTF-8 text.
func isText(b []byte) bool {
	return utf8.Valid(b) && !bytes.ContainsRune(b, 0)
}

// number reads a JSON number — float64 from encoding/json — as an int.
func number(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	}
	return 0, false
}

// humanBytes formats a byte count for a one-line transcript entry.
func humanBytes(n int) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	kib := float64(n) / unit
	if kib < unit {
		return fmt.Sprintf("%.1f KiB", kib)
	}
	return fmt.Sprintf("%.1f MiB", kib/unit)
}

// renderFunc turns an extension reply into transcript text.
type renderFunc func(map[string]any) (string, error)

// ext calls a Muse extension and renders the JSON result.
func (m Model) ext(method string, params map[string]any, title string) tea.Cmd {
	return m.extRender(method, params, title, jsonBody)
}

// extRender calls a Muse extension and renders its reply with render.
func (m Model) extRender(method string, params map[string]any, title string, render renderFunc) tea.Cmd {
	return extCmd(m.client.Extension, method, params, title, render)
}

// extCmd sends one extension request and renders its result. The send seam keeps
// command builders testable without a live ACP client.
func extCmd(send sendFunc, method string, params map[string]any, title string, render renderFunc) tea.Cmd {
	return func() tea.Msg {
		out, err := send(method, params)
		if err != nil {
			return errMsg{err}
		}
		if failed, reason := failureOf(out); failed {
			return extResultMsg{title: title, body: reason, failed: true}
		}
		body, err := render(out)
		if err != nil {
			return errMsg{err}
		}
		return extResultMsg{title: title, body: body}
	}
}

// failureOf reports whether an extension reply says ok:false, and returns a
// one-line reason for it. Anything else — including a missing ok — is not
// treated as a failure, so replies that never carry ok keep rendering normally.
func failureOf(out map[string]any) (bool, string) {
	ok, present := out["ok"]
	if !present || ok != false {
		return false, ""
	}
	if reason, ok := out["error"].(string); ok && reason != "" {
		return true, reason
	}
	compact, err := json.Marshal(out)
	if err != nil {
		return true, "reply carried ok:false"
	}
	return true, string(compact)
}

// jsonBody is the default renderer: the reply as pretty-printed JSON.
func jsonBody(out map[string]any) (string, error) {
	pretty, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "", err
	}
	return string(pretty), nil
}

// keyAction is what a key press means for the session.
type keyAction int

const (
	actionNone keyAction = iota
	actionQuit
	actionCancel
)

// escAction decides what Esc does. While a prompt is in flight it interrupts
// that prompt (session/cancel) rather than quitting the app; idle it is a no-op,
// so a stray Esc cannot end the chat. Ctrl+C is still quit.
func escAction(working bool) keyAction {
	if working {
		return actionCancel
	}
	return actionNone
}

// cancelCmd asks muse-core to stop the prompt that is currently in flight.
func (m Model) cancelCmd() tea.Cmd {
	return func() tea.Msg {
		if err := m.client.Cancel(m.sessionID); err != nil {
			return errMsg{err}
		}
		return statusMsg{text: "interrupting — session/cancel sent for this chat"}
	}
}

// noteDropped surfaces any update chunks the client had to abandon, so a partial
// transcript never looks like a complete reply.
func (m *Model) noteDropped() {
	if m.client == nil {
		return
	}
	if n := m.client.Dropped(); n > m.droppedSeen {
		m.messages = append(m.messages, errStyle.Render(fmt.Sprintf(
			"⚠ %d update chunk(s) were dropped — this transcript is incomplete", n-m.droppedSeen)))
		m.droppedSeen = n
	}
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func boolStr(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
