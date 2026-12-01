package ui

// The conversation surface: the pinned agent header with a live status line, the
// streamed transcript with tool-call chips and cards, and the composer's state
// while a turn runs.
//
// Waiting-state rule (swarm-erj.28): every state that can outlast a moment names
// itself and changes at least once a second. The elapsed clock and the approval
// countdown are real text on screen, the spinner is never alone, and the tick
// that drives them is scheduled only while something is actually waiting.

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

const (
	// defaultPermissionTimeout is how long the approval card waits for an
	// answer before it cancels the request itself. It is deliberately shorter
	// than the client's backstop: the card is where the user can see the
	// countdown, so the card answers.
	defaultPermissionTimeout = 60 * time.Second

	// workingHint is the composer placeholder while a turn runs.
	workingHint = "Message Muse…  ( queued while it works )"
)

// nowFunc is the model's clock. Tests pin it; the app uses time.Now.
func (m Model) nowFunc() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// busy reports whether something is waiting on the agent.
func (m Model) busy() bool { return m.working || m.permission != nil }

// tickCmd asks the motion engine for the next tick, and gets nothing at all
// when nothing is waiting. It is the only scheduling call the conversation
// makes: the engine owns the cadence, including the one-second clock this used
// to start itself.
func (m Model) tickCmd() tea.Cmd { return m.motionFor().Next() }

// humanDuration renders an elapsed time as seconds, or minutes and seconds once
// it is long enough to need them.
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

// statusText is the one-line live status: connected, thinking (with elapsed
// time and the current step), or waiting for you (with the approval and its
// countdown).
func (m Model) statusText() string {
	switch {
	case m.permission != nil:
		secs := int(m.permission.deadline.Sub(m.nowFunc()).Seconds() + 0.999)
		return fmt.Sprintf("◔ waiting for you · approval: %s · %ds left",
			permTitle(m.permission.req), max(secs, 0))
	case m.working:
		// The spinner frame supplies the marker; the elapsed time supplies the
		// change that keeps the line honest.
		s := "thinking… " + humanDuration(m.nowFunc().Sub(m.turnStart))
		if m.step != "" {
			s += " · " + m.step
		}
		if m.stepTotal > 0 {
			s += fmt.Sprintf(" · step %d/%d", m.stepIndex, m.stepTotal)
		}
		if n := len(m.queued); n > 0 {
			s += fmt.Sprintf(" · %d queued", n)
		}
		return s
	case m.err != "":
		return "error: " + m.err
	case m.turnStopReason == "cancelled":
		return "● connected · last turn stopped (stopReason: cancelled)"
	case m.turnStopReason != "":
		return "● connected · last turn ended (" + m.turnStopReason + ")"
	default:
		return "● connected · ready"
	}
}

// statusStyled paints the status line by state. The words carry the state; the
// colour only reinforces it.
func (m Model) statusStyled() string {
	switch {
	case m.permission != nil:
		return warnStyle.Render(m.statusText())
	case m.working:
		return m.motion.Pulse(m.glyphsFor()) + " " + muted.Render(m.statusText())
	case m.err != "":
		return errStyle.Render(m.statusText())
	case m.turnStopReason == "cancelled":
		return warnStyle.Render(m.statusText())
	default:
		return muted.Render(m.statusText())
	}
}

// styledRow places right at the end of a w-column row, left at the start, using
// visible widths so ANSI styling cannot distort the padding.
func styledRow(left, right string, w int) string {
	lw, rw := ansi.StringWidth(left), ansi.StringWidth(right)
	gap := w - lw - rw
	if gap < 1 {
		return ansi.Truncate(left, w, "…")
	}
	return left + strings.Repeat(" ", gap) + right
}

// agentHeaderLines is the pinned header: the agent's name and the chat beside
// it, then the live status with the Stop control while a turn runs.
func (m Model) agentHeaderLines(w int) []string {
	title := "New chat"
	if e, ok := m.chats.Find(m.sessionID); ok {
		title = e.DisplayTitle()
	}
	left := assistantStyle.Render("Muse") + "  " + title
	right := ""
	if m.busy() {
		right = warnStyle.Render("■ stop (esc)")
	}
	return []string{styledRow(left, right, w), m.statusStyled()}
}

// controlLine is the line under the composer: what the send control is now, and
// what happened to the last typed message.
func (m Model) controlLine(w int) string {
	left := muted.Render("enter send · esc cancel · ctrl+n new · ctrl+t tool chip · ctrl+b column")
	if m.working {
		left = warnStyle.Render("■ stop (esc)") + muted.Render(" · enter queues while Muse works")
	} else if m.permission != nil {
		left = warnStyle.Render("■ stop (esc)") + muted.Render(" · answer the approval card")
	}
	right := muted.Render("● send")
	if m.busy() {
		right = warnStyle.Render("■ stop")
	}
	return styledRow(left, right, w)
}

// permTitle is what an approval is about: the tool call's title, or the method
// when the agent sent no call.
func permTitle(req acp.Request) string {
	if req.ToolCall.Title != "" {
		return req.ToolCall.Title
	}
	return req.Method
}

// -- Tool call chips --------------------------------------------------------

// toolCard is one tool call in the transcript. at is the first message line the
// chip occupies, so expanding it replaces its lines in place instead of
// appending a second copy.
type toolCard struct {
	call  acp.ToolCall
	at    int
	lines int
}

// mergeToolCall folds a tool_call_update into the call it updates.
func mergeToolCall(dst *acp.ToolCall, upd *acp.ToolCall) {
	if upd.Title != "" {
		dst.Title = upd.Title
	}
	if upd.Kind != "" {
		dst.Kind = upd.Kind
	}
	if upd.Status != "" {
		dst.Status = upd.Status
	}
	if upd.RawInput != "" {
		dst.RawInput = upd.RawInput
	}
	if upd.RawOutput != "" {
		dst.RawOutput = upd.RawOutput
	}
	if len(upd.Content) > 0 {
		dst.Content = upd.Content
	}
	if len(upd.Locations) > 0 {
		dst.Locations = upd.Locations
	}
	if dst.ID == "" {
		dst.ID = upd.ID
	}
}

// chipLines renders a tool call as a chip: one line collapsed, and the
// arguments and output when opened.
func chipLines(call acp.ToolCall, expanded bool) []string {
	marker := "▸ "
	if expanded {
		marker = "▾ "
	}
	title := call.Title
	if title == "" {
		title = "tool call"
	}
	status := call.Status
	if status == "" {
		status = "pending"
	}
	head := marker + title
	if call.Kind != "" {
		head += " · " + call.Kind
	}
	head += " · " + status
	if len(call.Locations) > 0 && call.Locations[0] != "" {
		head += " · " + call.Locations[0]
	}
	lines := []string{toolStyle.Render(head)}
	if !expanded {
		return lines
	}
	if call.RawInput != "" {
		lines = append(lines, muted.Render("   args: "+call.RawInput))
	}
	for _, c := range call.Content {
		switch c.Type {
		case "diff":
			lines = append(lines, muted.Render(fmt.Sprintf("   diff %s (+%d −%d lines)",
				c.Path, countLines(c.NewText), countLines(c.OldText))))
		case "content":
			for _, l := range strings.Split(strings.TrimRight(c.Text, "\n"), "\n") {
				if strings.TrimSpace(l) == "" {
					continue
				}
				lines = append(lines, "   "+l)
			}
		}
	}
	if call.RawOutput != "" {
		lines = append(lines, muted.Render("   out: "+call.RawOutput))
	}
	return lines
}

// countLines is the line count of a block of text, 0 for an empty string.
func countLines(s string) int {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// replaceRange swaps lines [at, at+oldLines) in the transcript for repl, and
// shifts the indices of the chips that follow.
func (m *Model) replaceRange(at, oldLines int, repl []string) {
	if at < 0 || at > len(m.messages) {
		return
	}
	end := at + oldLines
	if end > len(m.messages) {
		end = len(m.messages)
	}
	head := append([]string(nil), m.messages[:at]...)
	tail := append([]string(nil), m.messages[end:]...)
	m.messages = append(head, append(repl, tail...)...)
	delta := len(repl) - oldLines
	for _, card := range m.toolCalls {
		if card.at >= end {
			card.at += delta
		}
	}
}

// applyToolUpdate records a tool call and, when it is an update to one already
// on screen, refreshes that chip in place.
func (m *Model) applyToolUpdate(tc *acp.ToolCall) {
	if tc == nil || tc.ID == "" {
		return
	}
	for _, card := range m.toolCalls {
		if card.call.ID == tc.ID {
			mergeToolCall(&card.call, tc)
			m.setChip(card, chipLines(card.call, m.expanded[card.call.ID]))
			m.addArtifacts(card)
			return
		}
	}
	card := &toolCard{call: *tc, at: len(m.messages), lines: 1}
	m.messages = append(m.messages, chipLines(*tc, false)[0])
	m.toolCalls = append(m.toolCalls, card)
	if m.step == "" {
		m.step = chipStep(*tc)
	}
	m.addArtifacts(card)
}

// setChip replaces one chip's lines, keeping the following chips' indices true.
func (m *Model) setChip(card *toolCard, lines []string) {
	m.replaceRange(card.at, card.lines, lines)
	card.lines = len(lines)
}

// chipStep is the human step name a tool call contributes to the status line.
func chipStep(tc acp.ToolCall) string {
	if tc.Title != "" {
		return tc.Title
	}
	if tc.Kind != "" {
		return tc.Kind
	}
	return ""
}

// addArtifacts turns a tool call's file diffs into artifact cards, once per
// path: an update that repeats the same diff must not repeat the card.
func (m *Model) addArtifacts(card *toolCard) {
	for _, c := range card.call.Content {
		if c.Type != "diff" || c.Path == "" {
			continue
		}
		key := card.call.ID + "|" + c.Path
		if m.artifactSeen[key] {
			continue
		}
		if m.artifactSeen == nil {
			m.artifactSeen = map[string]bool{}
		}
		m.artifactSeen[key] = true
		m.messages = append(m.messages, artifactLines(card.call, c)...)
	}
}

// artifactLines is the artifact card for one written file.
func artifactLines(call acp.ToolCall, diff acp.ToolContent) []string {
	by := call.Title
	if by == "" {
		by = "a tool call"
	}
	return []string{
		"",
		toolStyle.Render("▤ artifact") + "  " + diff.Path,
		muted.Render(fmt.Sprintf("  written by %s · +%d −%d lines", by,
			countLines(diff.NewText), countLines(diff.OldText))),
	}
}

// applyPlan records a plan update: the status line shows which step is running
// and how many there are.
func (m *Model) applyPlan(entries []acp.PlanEntry) {
	m.stepTotal = len(entries)
	m.stepIndex = 0
	for i, e := range entries {
		if e.Status == "in_progress" {
			m.stepIndex = i + 1
			m.step = e.Content
			return
		}
	}
	if len(entries) > 0 {
		m.stepIndex = 1
		m.step = entries[0].Content
	}
}

// -- Approval card ----------------------------------------------------------

// permissionCard is an agent request waiting for the user's decision.
type permissionCard struct {
	req      acp.Request
	cursor   int
	at       int
	lines    int
	deadline time.Time
}

// permissionCardLines renders the approval card with its options and the
// countdown that keeps the state visibly live.
func (m Model) permissionCardLines() []string {
	card := m.permission
	req := card.req
	lines := []string{
		"",
		warnStyle.Render("! approval needed") + "  " + permTitle(req),
	}
	if req.ToolCall.Kind != "" {
		lines = append(lines, muted.Render("  "+req.ToolCall.Kind+" · "+permDetail(req)))
	}
	for i, o := range req.Options {
		marker := "  "
		line := fmt.Sprintf("%s%d) %s", marker, i+1, o.Name)
		if i == card.cursor {
			line = fmt.Sprintf("> %d) %s", i+1, o.Name)
		}
		lines = append(lines, line+"  "+muted.Render("("+o.Kind+")"))
	}
	secs := int(card.deadline.Sub(m.nowFunc()).Seconds() + 0.999)
	lines = append(lines, muted.Render(fmt.Sprintf(
		"  %ds left · ↑/↓ select · enter answers · esc stops · no answer means cancelled", max(secs, 0))))
	return lines
}

// permDetail is the short hint under an approval title: where the call points,
// or what it would run.
func permDetail(req acp.Request) string {
	if len(req.ToolCall.Locations) > 0 {
		return req.ToolCall.Locations[0]
	}
	if req.ToolCall.RawInput != "" {
		return req.ToolCall.RawInput
	}
	return req.Method
}

// showPermission puts the approval card at the end of the transcript and starts
// the countdown.
func (m *Model) showPermission(req acp.Request) {
	m.permission = &permissionCard{
		req:      req,
		at:       len(m.messages),
		deadline: m.nowFunc().Add(m.permissionTimeout),
	}
	m.permission.lines = len(m.permissionCardLines())
	m.messages = append(m.messages, m.permissionCardLines()...)
	m.input.Placeholder = "answer the approval card · ↑/↓ select · enter answers · esc stops"
	m.render()
}

// movePermissionCursor moves the highlighted option without wrapping off the
// ends.
func (m *Model) movePermissionCursor(delta int) {
	if m.permission == nil || len(m.permission.req.Options) == 0 {
		return
	}
	m.permission.cursor = clamp(m.permission.cursor+delta, 0, len(m.permission.req.Options)-1)
	// Re-render the card in place, including its countdown.
	m.replaceRange(m.permission.at, m.permission.lines, m.permissionCardLines())
	m.permission.lines = len(m.permissionCardLines())
	m.render()
}

// answerPermission answers the open approval card. An empty optionID means
// cancelled. The decision is written back exactly once; the card is replaced by
// a line that says what was sent.
func (m *Model) answerPermission(optionID, note string) tea.Cmd {
	card := m.permission
	if card == nil {
		return nil
	}
	m.permission = nil
	label := "cancelled"
	if optionID != "" {
		label = "answered: " + optionLabel(card.req.Options, optionID)
	}
	repl := []string{warnStyle.Render("■ "+label) + "  " + permTitle(card.req)}
	if note != "" {
		repl = append(repl, muted.Render("  "+note))
	}
	m.replaceRange(card.at, card.lines, repl)
	m.input.Placeholder = inputHint
	if m.working {
		m.input.Placeholder = workingHint
	}
	m.render()

	id := card.req.ID
	return func() tea.Msg {
		if m.answerRequest == nil {
			return statusMsg{text: "no agent connection — the permission answer was not sent"}
		}
		if err := m.answerRequest(id, optionID); err != nil {
			return errMsg{err}
		}
		return nil
	}
}

// optionLabel names the selected option, falling back to its id.
func optionLabel(options []acp.PermissionOption, optionID string) string {
	for _, o := range options {
		if o.OptionID == optionID {
			if o.Name != "" {
				return o.Name
			}
			return o.OptionID
		}
	}
	return optionID
}

// moveQuestionCursor moves the highlighted question option, redrawing the card
// in place.
func (m *Model) moveQuestionCursor(delta int) {
	card := m.question
	if card == nil || len(card.options) == 0 {
		return
	}
	card.cursor = clamp(card.cursor+delta, 0, len(card.options)-1)
	m.replaceRange(card.at, card.lines, m.questionCardLines())
	card.lines = len(m.questionCardLines())
	m.render()
}

// toggleLastChip opens the newest tool-call chip, or closes it when it is
// already open. The chip is replaced in place, not duplicated.
func (m *Model) toggleLastChip() {
	if len(m.toolCalls) == 0 {
		return
	}
	card := m.toolCalls[len(m.toolCalls)-1]
	if m.expanded == nil {
		m.expanded = map[string]bool{}
	}
	m.expanded[card.call.ID] = !m.expanded[card.call.ID]
	m.setChip(card, chipLines(card.call, m.expanded[card.call.ID]))
	m.render()
}

// answerSelected answers with the highlighted option.
func (m *Model) answerSelected() tea.Cmd {
	card := m.permission
	if card == nil {
		return nil
	}
	if len(card.req.Options) == 0 {
		return m.answerPermission("", "the agent offered no options — nothing to choose")
	}
	o := card.req.Options[clamp(card.cursor, 0, len(card.req.Options)-1)]
	return m.answerPermission(o.OptionID, "")
}

// expirePermission cancels a request nobody answered, and says so in the
// transcript. It is the card's own timeout, not the client's silent backstop.
// The answer command returns a turnTickMsg so the waiting clock keeps running
// after the card is gone.
func (m *Model) expirePermission() tea.Cmd {
	if m.permission == nil {
		return nil
	}
	secs := int(m.permissionTimeout.Seconds())
	answer := m.answerPermission("", fmt.Sprintf(
		"no answer in %ds — the agent was told cancelled", max(secs, 0)))
	if answer == nil {
		return nil
	}
	return func() tea.Msg {
		if msg := answer(); msg != nil {
			return msg
		}
		return turnTickMsg{}
	}
}

// -- Question card ----------------------------------------------------------

// questionCard is the agent asking for information. ACP has no question
// primitive, so this card is reachable only through questionMsg; the live path
// does not invent one from a chat message.
type questionCard struct {
	prompt  string
	options []string
	cursor  int
	at      int
	lines   int
}

func (m Model) questionCardLines() []string {
	card := m.question
	lines := []string{"", warnStyle.Render("? Muse needs an answer") + "  " + card.prompt}
	for i, o := range card.options {
		if i == card.cursor {
			lines = append(lines, fmt.Sprintf("> %d) %s", i+1, o))
		} else {
			lines = append(lines, fmt.Sprintf("  %d) %s", i+1, o))
		}
	}
	lines = append(lines, muted.Render("  ↑/↓ select · enter answers · esc dismisses"))
	return lines
}

func (m *Model) showQuestion(q questionMsg) {
	card := &questionCard{prompt: q.prompt, options: q.options, at: len(m.messages)}
	m.question = card
	card.lines = len(m.questionCardLines())
	m.messages = append(m.messages, m.questionCardLines()...)
	m.input.Placeholder = "answer the question card · ↑/↓ select · enter answers · esc dismisses"
	m.render()
}

// answerQuestion records the answer in the transcript. Nothing is sent: the ACP
// channel has no question method yet, so the card says exactly that instead of
// pretending an answer reached the agent.
func (m *Model) answerQuestion() tea.Cmd {
	card := m.question
	if card == nil {
		return nil
	}
	m.question = nil
	choice := "(dismissed)"
	if len(card.options) > 0 {
		choice = card.options[clamp(card.cursor, 0, len(card.options)-1)]
	}
	m.replaceRange(card.at, card.lines, []string{
		muted.Render("? answer recorded: " + choice +
			" — the ACP channel has no question method yet, so nothing was sent to the agent"),
	})
	m.input.Placeholder = inputHint
	if m.working {
		m.input.Placeholder = workingHint
	}
	m.render()
	return nil
}

// dismissQuestion clears the card without choosing, for the same reason: there
// is nowhere to send an answer yet.
func (m *Model) dismissQuestion() tea.Cmd {
	card := m.question
	if card == nil {
		return nil
	}
	m.question = nil
	m.replaceRange(card.at, card.lines, []string{
		muted.Render("? question dismissed — nothing was sent (no ACP question method yet)"),
	})
	m.input.Placeholder = inputHint
	m.render()
	return nil
}

// -- Composer queue ---------------------------------------------------------

// queueMessage holds a message typed while the agent is working. It is queued,
// never dropped, and the queue is visible in the status line.
func (m *Model) queueMessage(text string) {
	m.queued = append(m.queued, text)
	m.input.SetValue("")
	m.messages = append(m.messages, muted.Render(fmt.Sprintf(
		"queued (%d): %s — sent when this turn ends", len(m.queued), text)))
	m.render()
}

// queuedCount is how many messages are waiting for the running turn to finish.
func (m Model) queuedCount() int { return len(m.queued) }

// applyCommands records the agent's available commands. They are shown in the
// status area's command hint, not invented as slash commands that do not exist.
func (m *Model) applyCommands(cmds []acp.Command) {
	m.commands = cmds
}
