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
	// No ellipsis in either hint: it is prose, not truncation, and mono may not
	// draw U+2026. A constant cannot ask the tier, so the mark goes.
	workingHint = "Message Muse  ( queued while it works )"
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

// statusText is the one-line live status, in plain words: no styling, mono
// glyphs, so a test, a log line or a --plain render reads the same sentence the
// screen shows.
func (m Model) statusText() string {
	return m.waitNow().Line(NewTokens(TierMono, m.palette), m.glyphsFor(), m.motion, 0)
}

// statusStyled paints the status line. The words carry the state; the colour
// only reinforces it, and the grammar decides both (status.go).
func (m Model) statusStyled() string {
	return m.statusStyledAt(0)
}

// statusStyledAt renders the status line fitted to width. The shell passes its
// frame width so a long failure sentence cannot push the frame out of shape.
func (m Model) statusStyledAt(width int) string {
	return m.waitNow().Line(m.tokens(), m.glyphsFor(), m.motion, ContentWidth(width))
}

// tokens resolves the palette for the terminal this app is drawing on.
func (m Model) tokens() Tokens { return NewTokens(m.motion.Tier(), m.palette) }

// waitNow builds the current wait from model state. This is the only place the
// shell decides which state it is in: the status line, the rail dot and the
// composer hint all read the same Wait, so one moment is never described twice.
func (m Model) waitNow() Wait {
	now := m.nowFunc()
	w := Wait{Mock: m.transport == "mock"}
	var elapsed time.Duration
	if !m.turnStart.IsZero() {
		elapsed = now.Sub(m.turnStart)
	}
	switch {
	case m.permission != nil:
		w.Kind = WaitNeedsYou
		w.Detail = "approval: " + permTitle(m.permission.req)
		w.HaveRemaining = true
		w.Remaining = m.permission.deadline.Sub(now)
		w.ActionOverride = "y or n"
	case m.question != nil:
		w.Kind = WaitNeedsYou
		w.Detail = "question: " + m.question.prompt
		w.ActionOverride = "answer in the composer"
	case m.restarting():
		// The restart is a state with an action, not an amount of work: the
		// attempt count is how many failures were used up, and a bar toward
		// "almost done" would be optimism drawn at the worst moment.
		w.Kind = WaitReconnecting
		w.Attempt = m.restart.attempt
		w.Total = m.restart.max
		if rem := m.restart.deadline.Sub(now); rem > 0 {
			w.HaveRemaining = true
			w.Remaining = rem
		}
	case m.down && !m.gaveUp:
		// The core is gone and the next event has not said which attempt is
		// running yet. Saying "ready" here would be a dead app drawing itself
		// as idle.
		w.Kind = WaitReconnecting
	case m.resuming:
		// session/load is reading the stored history over a private direct Link
		// (measured 1.9 s on vici). Name the actor and the chat; the elapsed
		// clock and pulse come from the one motion engine. The read is bounded,
		// so there is no fake percentage and no invented total.
		w.Kind = WaitRestoring
		w.HeadOverride = "muse-core is reading earlier messages from chat " + shortID(m.sessionID) + m.ell()
		w.ActionOverride = "nothing to do: it finishes on its own"
		w.SlowOverride = "large chat: reading at most 200 messages"
		w.Elapsed = now.Sub(m.resumeStart)
	case m.callActive():
		c := m.callState()
		w.Kind = WaitCall
		w.Detail = c.shortLabel()
		w.Elapsed = time.Duration(c.elapsedMs) * time.Millisecond
		if c.mock {
			w.Mock = true
		}
	case m.working && m.pending != "":
		w.Kind = WaitStreaming
		w.Count = len(m.pending)
		w.Unit = "chars"
		w.Elapsed = elapsed
	case m.working:
		w.Elapsed = elapsed
		if card := m.activeTool(); card != nil {
			w.Kind = WaitTool
			w.Detail = chipStep(card.call)
			if !card.started.IsZero() {
				w.Elapsed = now.Sub(card.started)
			}
		} else {
			w.Kind = WaitThinking
			w.Detail = m.thinkingDetail()
		}
	case m.err != "":
		w.Kind = WaitFailed
		w.Detail = m.err
	case m.turnStopReason == "cancelled":
		w.Kind = WaitCancelled
		w.Detail = "stopReason: cancelled"
	case m.turnStopReason != "":
		w.Kind = WaitIdle
		w.Detail = "last turn ended (" + m.turnStopReason + ")"
	default:
		w.Kind = WaitIdle
	}
	return w
}

// activeTool is the tool call currently running, if any. The newest card wins:
// a turn can start a second call before the first update lands.
func (m Model) activeTool() *toolCard {
	for i := len(m.toolCalls) - 1; i >= 0; i-- {
		switch m.toolCalls[i].call.Status {
		case "pending", "in_progress", "running":
			return m.toolCalls[i]
		}
	}
	return nil
}

// thinkingDetail is the inside-the-turn detail on a thinking wait: the step the
// agent named and how far through its plan it is. Separators come from the glyph
// table so mono reads the same sentence with "-".
func (m Model) thinkingDetail() string {
	sep := " " + m.glyphsFor().Text(GlyphSep) + " "
	parts := make([]string, 0, 3)
	if m.step != "" {
		parts = append(parts, m.step)
	}
	if m.stepTotal > 0 {
		parts = append(parts, fmt.Sprintf("step %d/%d", m.stepIndex, m.stepTotal))
	}
	if n := len(m.queued); n > 0 {
		parts = append(parts, fmt.Sprintf("%d queued", n))
	}
	return strings.Join(parts, sep)
}

// styledRow places right at the end of a w-column row, left at the start, using
// visible widths so ANSI styling cannot distort the padding.
func styledRow(left, right string, w int) string {
	return styledRowWithEllipsis(left, right, w, "…")
}

// styledRowWithEllipsis is the form a model uses: the truncation mark is a
// glyph, and mono draws "..." because a monochrome terminal must not receive
// U+2026. Structure follows the tier at the draw site rather than at the helper.
func styledRowWithEllipsis(left, right string, w int, ell string) string {
	lw, rw := ansi.StringWidth(left), ansi.StringWidth(right)
	gap := w - lw - rw
	if gap < 1 {
		return ansi.Truncate(left, w, ell)
	}
	return left + strings.Repeat(" ", gap) + right
}

// row is styledRow at this model's tier.
func (m Model) row(left, right string, w int) string {
	return styledRowWithEllipsis(left, right, w, m.ell())
}

// agentHeaderLines is the pinned header: the agent's name and the chat beside
// it, then the live status with the Stop control while a turn runs.
func (m Model) agentHeaderLines(w int) []string {
	title := "New chat"
	if e, ok := m.chats.Find(m.sessionID); ok {
		title = e.DisplayTitle()
	}
	right := ""
	if m.busy() {
		right = m.styles.warn.Render(m.glyphsFor().Text(GlyphStop) + " stop (esc)")
	}
	// The chat title is a label, so it clips through the width contract: in the
	// middle, keeping both ends, because the end is usually what distinguishes
	// two chats that start the same way.
	room := w - ansi.StringWidth("Muse  ") - ansi.StringWidth(right) - 1
	// The mark is the tier's - m.ell() is m.glyphsFor().Text(GlyphEllipsis) - and
	// truncateLabel measures it, so "..." at mono costs three cells of room and
	// still cannot push the row past w.
	title = truncateLabel(title, max(room, 4), m.ell())
	left := assistantStyle.Render("Muse") + "  " + title
	return []string{m.row(left, right, w), m.statusStyledAt(w)}
}

// controlLine is the line under the composer: what the send control is now, and
// what happened to the last typed message.
func (m Model) controlLine(w int) string {
	// Separators come from the tier's glyph table: mono draws "-", so the same
	// sentence reads the same at every tier without a Unicode byte.
	sep := " " + m.glyphsFor().Text(GlyphSep) + " "
	left := m.styles.muted.Render("enter send" + sep + "esc cancel" + sep + "ctrl+n new" + sep + "ctrl+t tool chip" + sep + "ctrl+b column")
	if m.working {
		left = m.styles.warn.Render(m.glyphsFor().Text(GlyphStop)+" stop (esc)") + m.styles.muted.Render(sep+"enter queues while Muse works")
	} else if m.permission != nil {
		left = m.styles.warn.Render(m.glyphsFor().Text(GlyphStop)+" stop (esc)") + m.styles.muted.Render(sep+"answer the approval card")
	}
	right := m.styles.muted.Render(m.glyphsFor().Text(GlyphWorking) + " send")
	if m.busy() {
		right = m.styles.warn.Render(m.glyphsFor().Text(GlyphStop) + " stop")
	}
	return m.row(left, right, w)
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
	// started is when the call opened, so the status line's elapsed time is the
	// tool's own rather than the whole turn's. The zero value means the card was
	// built before the clock was set (tests), and the turn's elapsed is used.
	started time.Time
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

// chipLines renders a tool call through the chip component: one row collapsed,
// and a bounded card when opened. The card's rows are built here because only
// the ACP call knows what its content means; the component owns the shape, the
// cap and the words.
func (m Model) chipLines(call acp.ToolCall, expanded bool) []string {
	c := Chip{
		Verb:     call.Title,
		Kind:     call.Kind,
		Status:   call.Status,
		Args:     call.RawInput,
		Expanded: expanded,
	}
	if c.Verb == "" {
		c.Verb = "tool call"
	}
	if c.Status == "" {
		c.Status = "pending"
	}
	if len(call.Locations) > 0 {
		c.Where = call.Locations[0]
	}
	for _, content := range call.Content {
		switch content.Type {
		case "diff":
			c.Rows = append(c.Rows, fmt.Sprintf("diff %s (+%d -%d lines)",
				content.Path, countLines(content.NewText), countLines(content.OldText)))
		case "content":
			for _, l := range strings.Split(strings.TrimRight(content.Text, "\n"), "\n") {
				if strings.TrimSpace(l) != "" {
					c.Rows = append(c.Rows, l)
				}
			}
		}
	}
	if call.RawOutput != "" {
		for _, l := range strings.Split(strings.TrimRight(call.RawOutput, "\n"), "\n") {
			c.Rows = append(c.Rows, "out: "+l)
		}
	}
	return c.Lines(m.tokens(), m.glyphsFor(), m.contentWidthOr(0))
}

// contentWidthOr is the width the transcript draws at: the caller's when it has
// one, otherwise the viewport's. A component rendered before the first resize
// still gets a sane width instead of clipping to zero.
func (m Model) contentWidthOr(width int) int {
	if width > 0 {
		return ContentWidth(width)
	}
	if m.viewport.Width > 0 {
		return ContentWidth(m.viewport.Width)
	}
	return 80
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
			m.setChip(card, m.chipLines(card.call, m.expanded[card.call.ID]))
			m.addArtifacts(card)
			return
		}
	}
	card := &toolCard{call: *tc, at: len(m.messages), lines: 1, started: m.nowFunc()}
	m.messages = append(m.messages, m.chipLines(*tc, false)[0])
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
		m.messages = append(m.messages, m.artifactLines(card.call, c)...)
	}
}

// artifactLines is the artifact card for one file a tool call touched. The
// component owns the shape; this supplies the facts the ACP call carries.
func (m Model) artifactLines(call acp.ToolCall, diff acp.ToolContent) []string {
	by := call.Title
	if by == "" {
		by = "a tool call"
	}
	card := Artifact{
		Verb:   verbForCall(call),
		Path:   diff.Path,
		Bytes:  len(diff.NewText),
		Detail: fmt.Sprintf("written by %s - +%d -%d lines", by, countLines(diff.NewText), countLines(diff.OldText)),
	}
	if call.Status == "failed" {
		card.Failed = true
		card.Why = "the write did not complete"
		if call.RawOutput != "" {
			card.Why = oneLine(call.RawOutput)
		}
		card.Kept = "the file was left as it was"
	}
	return card.Lines(m.tokens(), m.glyphsFor(), m.contentWidthOr(0))
}

// verbForCall is the card's verb, from the call's kind, then its title, then a
// neutral word. A write and a read look different at a glance because this is
// what decides the card's first word.
func verbForCall(call acp.ToolCall) string {
	switch strings.ToLower(call.Kind) {
	case "read", "fetch", "search":
		return "read"
	case "write", "edit", "delete", "move":
		return "write"
	}
	if strings.Contains(strings.ToLower(call.Title), "write") {
		return "write"
	}
	return "read"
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
	options := make([]ApprovalOption, 0, len(req.Options))
	for _, o := range req.Options {
		options = append(options, ApprovalOption{Text: o.Name, Kind: o.Kind})
	}
	secs := int(card.deadline.Sub(m.nowFunc()).Seconds() + 0.999)
	cardView := Approval{
		Subject: permTitle(req),
		Options: options,
		Cursor:  card.cursor,
		// The consequence line is the last thing a person reads before answering,
		// so it says what the answer does and what the silence does.
		Consequence: "no answer means cancelled",
		Footer: fmt.Sprintf("%ds left - up/down select - enter answers - esc stops",
			max(secs, 0)),
	}
	if req.ToolCall.Kind != "" {
		cardView.Detail = req.ToolCall.Kind + " - " + permDetail(req)
	}
	return cardView.Lines(m.tokens(), m.glyphsFor(), m.motionFor(), m.contentWidthOr(0))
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
	m.setChip(card, m.chipLines(card.call, m.expanded[card.call.ID]))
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
	view := Question{
		Subject: "question",
		Prompt:  card.prompt,
		Hint:    "up/down select - enter answers - esc dismisses",
	}
	return view.Lines(m.tokens(), m.glyphsFor(), m.motionFor(), m.contentWidthOr(0))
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
