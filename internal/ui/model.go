// Package ui is the Bubble Tea front end for muse-tui.
package ui

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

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
	title string
	body  string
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
		case tea.KeyCtrlC, tea.KeyEsc:
			m.quitting = true
			return m, tea.Quit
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
		m.render()
		return m, nil
	case newSessionMsg:
		m.sessionID = msg.sessionID
		m.messages = append(m.messages, muted.Render("New session "+shortID(msg.sessionID)+"… — a fresh Muse side chat."))
		m.render()
		return m, nil
	case extResultMsg:
		m.messages = append(m.messages, toolStyle.Render(msg.title)+"  "+msg.body)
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
		header += "  " + muted.Render("muse: " + m.museName)
	}
	status := ""
	if m.working {
		status = m.spinner.View() + " Muse is thinking…"
	} else if m.err != "" {
		status = errStyle.Render("error: " + m.err)
	} else {
		status = muted.Render("enter to send · ctrl+n new session · ctrl+c quit")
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
/read <path>      file.read — first 64 KiB chunk
/write <p> <txt>  file.write — one final chunk
/voice            Link voice status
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
		return m.ext("_ai.apothic/muse/link/status", nil, "voice (see link status)")
	case "run":
		if len(args) == 0 {
			return func() tea.Msg { return errMsg{fmt.Errorf("usage: /run <shell command>")} }
		}
		return m.ext("_ai.apothic/muse/device/system_run",
			map[string]any{"command": strings.Join(args, " ")}, "system.run")
	case "read":
		if len(args) == 0 {
			return func() tea.Msg { return errMsg{fmt.Errorf("usage: /read <path>")} }
		}
		return m.ext("_ai.apothic/muse/device/file_read",
			map[string]any{"path": args[0]}, "file.read")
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

// ext calls a Muse extension and renders the JSON result.
func (m Model) ext(method string, params map[string]any, title string) tea.Cmd {
	return func() tea.Msg {
		out, err := m.client.Extension(method, params)
		if err != nil {
			return errMsg{err}
		}
		pretty, _ := json.MarshalIndent(out, "", "  ")
		return extResultMsg{title: title, body: string(pretty)}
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
