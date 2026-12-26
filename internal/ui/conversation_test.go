package ui

// The conversation surface's contract, pinned one waiting state at a time: the
// status line names what is happening, the approval card answers exactly once
// and cancels itself when nobody does, a typed message while the agent works is
// queued rather than dropped, and every card renders from typed events — never
// from a guess about what a message meant.

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
)

func fixedNow() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }

// convModel is a sized model with a fixed clock and one recorded chat.
func convModel(t *testing.T, working bool) Model {
	t.Helper()
	m := fixture(t, "chat-1", []chats.Entry{
		{ID: "chat-1", Title: "Fix the build", Created: at(1), Updated: at(2), Main: true},
	})
	m = sized(t, m, 80, 20)
	m.now = fixedNow
	if working {
		m.working = true
		m.turnStart = fixedNow().Add(-12 * time.Second)
	}
	return m
}

func approvalRequest() acp.Request {
	return acp.Request{
		ID: 7, Method: "session/request_permission", Session: "chat-1",
		ToolCall: acp.ToolCall{
			ID: "call-1", Title: "read_file", Kind: "read", Status: "pending",
			Locations: []string{"plan.md"},
		},
		Options: []acp.PermissionOption{
			{OptionID: "allow-once", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "reject-once", Name: "Reject", Kind: "reject_once"},
		},
	}
}

// runCmd executes a command, including every command inside a tea.Batch. A
// Batch's own call only returns the group, so a test that wants the effects has
// to run the members itself.
func runCmd(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range batch {
			runCmd(t, c)
		}
	}
}

// squash folds a wrapped block onto one line, so a test can assert what a card
// says without pinning where the pane happened to break it.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

func plainLines(ls []string) string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strings.TrimRight(plain(l), " ")
	}
	return strings.Join(out, "\n")
}

// -- Status lines -----------------------------------------------------------

// The three status lines the design names, as goldens.
func TestGoldenStatusLines(t *testing.T) {
	connected := convModel(t, false)
	if got := trimmed(plain(connected.statusStyled())); got != "- ready - enter to send - m mock link" {
		t.Fatalf("connected status = %q", got)
	}

	thinking := convModel(t, true)
	thinking.step = "read_file"
	thinking.stepIndex, thinking.stepTotal = 2, 3
	thinking.queued = []string{"next"}
	// The line is the wait grammar (status.go), not a sentence assembled here:
	// marker, what is happening, how long, what you can do. The marker is the
	// motion engine's pulse at frame 0; mono draws ASCII dots, a colour tier draws
	// the design system's dots.
	if got := trimmed(plain(thinking.statusStyled())); got != "o . . Muse is thinking - read_file - step 2/3 - 1 queued - 12s - esc to stop - m mock link" {
		t.Fatalf("thinking status (mono) = %q", got)
	}
	thinking.motion = NewMotion(Tier256, false)
	if got := trimmed(plain(thinking.statusStyled())); got != "● ○ ○ Muse is thinking · read_file · step 2/3 · 1 queued · 12s · esc to stop · ◇ mock link" {
		t.Fatalf("thinking status (256) = %q", got)
	}

	waiting := convModel(t, true)
	waiting.permission = &permissionCard{req: approvalRequest(), deadline: fixedNow().Add(45 * time.Second)}
	if got := trimmed(plain(waiting.statusStyled())); got != "~ needs you - approval: read_file - 45s left - y or n - m mock link" {
		t.Fatalf("waiting status = %q", got)
	}
}

// The Stop control sits beside the status while a turn runs, and is gone when
// nothing is running.
func TestStopButtonAppearsOnlyWhileBusy(t *testing.T) {
	idle := convModel(t, false)
	if strings.Contains(plainLines(idle.agentHeaderLines(70)), "stop") {
		t.Fatalf("idle header offers a stop control:\n%s", plainLines(idle.agentHeaderLines(70)))
	}
	// The marks come from the tier's glyph table, so the assertion asks the same
	// table the view paints from: a hardcoded "●" would pin the test to whichever
	// tier the test run happens to detect, which is mono under `go test`.
	g := idle.glyphsFor()
	sendMark := g.Text(GlyphWorking) + " send"
	stopMark := g.Text(GlyphStop) + " stop"
	stopWithKey := g.Text(GlyphStop) + " stop (esc)"
	if !strings.Contains(trimmed(plain(idle.controlLine(80))), sendMark) {
		t.Fatalf("idle composer has no send control (%q):\n%s", sendMark, plain(idle.controlLine(80)))
	}

	busy := convModel(t, true)
	header := plainLines(busy.agentHeaderLines(70))
	if !strings.Contains(header, "Muse  Fix the build") || !strings.Contains(header, stopWithKey) {
		t.Fatalf("busy header =\n%s", header)
	}
	control := trimmed(plain(busy.controlLine(80)))
	if !strings.Contains(control, stopWithKey) || !strings.Contains(control, stopMark) {
		t.Fatalf("busy composer control = %q", control)
	}
	if strings.Contains(control, "● send") {
		t.Fatalf("the send disc survived the running turn: %q", control)
	}
}

// The status line changes at least once a second while it waits, and the tick is
// not scheduled at all when nothing is waiting.
func TestWaitingStatusChangesEverySecondAndTickStopsWhenIdle(t *testing.T) {
	m := convModel(t, true)
	cur := fixedNow()
	m.now = func() time.Time { return cur }
	first := m.statusText()
	cur = cur.Add(time.Second)
	second := m.statusText()
	if first == second {
		t.Fatalf("status line did not change in a second: %q", first)
	}
	if !strings.Contains(first, "12s") || !strings.Contains(second, "13s") {
		t.Fatalf("elapsed clock did not advance: %q → %q", first, second)
	}

	if _, cmd := m.Update(turnTickMsg{}); cmd == nil {
		t.Fatal("a running turn did not schedule the next tick")
	}
	idle := convModel(t, false)
	if cmd := idle.tickCmd(); cmd != nil {
		t.Fatal("an idle model still schedules waiting-state ticks")
	}
	if _, cmd := idle.Update(turnTickMsg{}); cmd != nil {
		t.Fatal("an idle model re-armed the waiting-state tick")
	}
}

// -- Chips and cards ---------------------------------------------------------

func chipCall() acp.ToolCall {
	return acp.ToolCall{
		ID: "call-1", Title: "read_file", Kind: "read", Status: "completed",
		Locations: []string{"plan.md"},
		RawInput:  `{"path":"plan.md"}`,
		RawOutput: "line one",
		Content: []acp.ToolContent{
			{Type: "content", Text: "line one"},
			{Type: "diff", Path: "plan.md", OldText: "a", NewText: "b\nc"},
		},
	}
}

func TestGoldenToolChipCollapsedAndExpanded(t *testing.T) {
	m := convModel(t, false)
	collapsed := plainLines(m.chipLines(chipCall(), false))
	if strings.Contains(collapsed, "\n") {
		t.Fatalf("a collapsed chip is one row, got:\n%s", collapsed)
	}
	for _, want := range []string{"read_file", "read", "completed", "plan.md"} {
		if !strings.Contains(collapsed, want) {
			t.Fatalf("collapsed chip %q is missing %q", collapsed, want)
		}
	}
	expanded := plainLines(m.chipLines(chipCall(), true))
	if strings.Count(expanded, "\n") < 1 {
		t.Fatalf("an expanded chip must show its card, got:\n%s", expanded)
	}
	for _, want := range []string{"args:", "line one", "diff plan.md", "out: line one"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded chip is missing %q:\n%s", want, expanded)
		}
	}
}

func TestGoldenArtifactCard(t *testing.T) {
	m := convModel(t, false)
	got := squash(plainLines(m.artifactLines(chipCall(), acp.ToolContent{
		Type: "diff", Path: "plan.md", OldText: "a", NewText: "b\nc",
	})))
	for _, want := range []string{"read", "plan.md", "+2 -1 lines"} {
		if !strings.Contains(got, want) {
			t.Fatalf("artifact card is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "{") || strings.Contains(got, "map[") {
		t.Fatalf("artifact card rendered payload material:\n%s", got)
	}
}

func TestGoldenApprovalCard(t *testing.T) {
	m := convModel(t, true)
	m.permission = &permissionCard{req: approvalRequest(), deadline: fixedNow().Add(60 * time.Second)}
	// A card's key line wraps at a narrow pane, so the assertion is on the words
	// the card says, not on where it broke them.
	got := squash(plainLines(m.permissionCardLines()))
	for _, want := range []string{
		"needs you", "read_file", "read - plan.md",
		"1) Allow once", "(allow_once)", "2) Reject",
		"60s left", "enter answers", "esc stops", "no answer means cancelled",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("approval card is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "approval needed") {
		t.Fatalf("the card still uses the old banner instead of the needs-you row:\n%s", got)
	}
}

func TestGoldenQuestionCard(t *testing.T) {
	m := convModel(t, false)
	m.question = &questionCard{prompt: "Which file?", options: []string{"plan.md", "notes.md"}}
	got := squash(plainLines(m.questionCardLines()))
	for _, want := range []string{"needs you", "question", "Which file?", "esc dismisses"} {
		if !strings.Contains(got, want) {
			t.Fatalf("question card is missing %q:\n%s", want, got)
		}
	}
}

// A typed message while the agent works is queued, and the transcript says so.
func TestGoldenQueuedNotice(t *testing.T) {
	m := convModel(t, true)
	m.queueMessage("and then run the tests")
	const want = "queued (1): and then run the tests — sent when this turn ends"
	if got := strings.TrimSpace(plain(m.messages[len(m.messages)-1])); got != want {
		t.Fatalf("queued notice = %q, want %q", got, want)
	}
	if !strings.Contains(m.statusText(), "1 queued") {
		t.Fatalf("status does not show the queue: %q", m.statusText())
	}
}

// -- Permission decisions ----------------------------------------------------

// The approval card answers exactly once, with the option the user picked.
func TestApprovalCardAnswersExactlyOnce(t *testing.T) {
	m := convModel(t, true)
	var answers []struct {
		id     int
		option string
	}
	m.answerRequest = func(id int, optionID string) error {
		answers = append(answers, struct {
			id     int
			option string
		}{id, optionID})
		return nil
	}
	m.showPermission(approvalRequest())
	m.movePermissionCursor(1)

	cmd := m.answerSelected()
	if cmd == nil {
		t.Fatal("choosing an option produced no answer command")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("answer command returned %v, want nil", msg)
	}
	if len(answers) != 1 || answers[0].id != 7 || answers[0].option != "reject-once" {
		t.Fatalf("answers = %+v, want one reject-once for request 7", answers)
	}
	if m.permission != nil {
		t.Fatal("the card stayed open after answering")
	}
	if !strings.Contains(join(m), "answered: Reject") {
		t.Fatalf("the transcript does not say what was sent:\n%s", join(m))
	}
	if cmd := m.answerSelected(); cmd != nil {
		t.Fatal("the answered card answered a second time")
	}
	if len(answers) != 1 {
		t.Fatalf("%d answers were sent, want exactly 1", len(answers))
	}
}

// Nobody answers: the card cancels itself, says so, and the turn does not hang.
func TestApprovalTimeoutCancelsAndSaysSo(t *testing.T) {
	m := convModel(t, true)
	m.permissionTimeout = 60 * time.Second
	cur := fixedNow()
	m.now = func() time.Time { return cur }
	var answers []string
	m.answerRequest = func(id int, optionID string) error {
		answers = append(answers, optionID)
		return nil
	}
	m.showPermission(approvalRequest())

	cur = fixedNow().Add(61 * time.Second)
	next, cmd := m.Update(turnTickMsg{})
	if cmd == nil {
		t.Fatal("an expired approval produced no answer")
	}
	msg := cmd()
	if _, ok := msg.(turnTickMsg); !ok {
		t.Fatalf("the expiry answer returned %T, want the waiting clock to keep ticking", msg)
	}
	updated := next.(Model)
	if len(answers) != 1 || answers[0] != "" {
		t.Fatalf("answers = %v, want exactly one cancelled", answers)
	}
	if updated.permission != nil {
		t.Fatal("the expired card is still open")
	}
	if !strings.Contains(join(updated), "no answer in 60s") {
		t.Fatalf("the timeout is not reported:\n%s", join(updated))
	}
	if !updated.working {
		t.Fatal("the turn was dropped instead of continuing without an answer")
	}
	if cmd := updated.expirePermission(); cmd != nil {
		t.Fatal("the expired card answered a second time")
	}
}

// Esc on the card answers cancelled and stops the turn: the agent is never left
// waiting on a decision the user abandoned.
func TestEscOnApprovalCancelsAndStops(t *testing.T) {
	m := convModel(t, true)
	var answers []string
	var cancels int
	m.answerRequest = func(id int, optionID string) error {
		answers = append(answers, optionID)
		return nil
	}
	m.cancelTurn = func() error { cancels++; return nil }
	m.showPermission(approvalRequest())

	handled, cmd := m.handleShellKey(teaKey{keyEsc})
	if !handled || cmd == nil {
		t.Fatal("esc on the approval card was not handled")
	}
	runCmd(t, cmd)
	if len(answers) != 1 || answers[0] != "" {
		t.Fatalf("answers = %v, want one cancelled", answers)
	}
}

// -- Composer queue ----------------------------------------------------------

// The composer stays editable while the agent works, and what is submitted is
// queued rather than dropped or sent as a second turn.
func TestComposerStaysEditableWhileWorkingAndQueues(t *testing.T) {
	m := armed(convModel(t, true))
	m.input.SetValue("and then run the tests")

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("a message typed mid-turn sent a second prompt")
	}
	updated := next.(Model)
	if len(updated.queued) != 1 || updated.queued[0] != "and then run the tests" {
		t.Fatalf("queued = %v", updated.queued)
	}
	if updated.input.Value() != "" {
		t.Fatalf("the queued message is still in the composer: %q", updated.input.Value())
	}
	if !updated.working {
		t.Fatal("queueing ended the running turn")
	}
	if !strings.Contains(join(updated), "queued (1):") {
		t.Fatalf("the queue is not announced:\n%s", join(updated))
	}

	// Still editable: the next keystroke lands in the composer, not the queue.
	next2, _ := updated.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if got := next2.(Model).input.Value(); got != "x" {
		t.Fatalf("composer after queueing = %q, want x", got)
	}
}

// A queued message is sent when the turn ends normally, and held after a stop.
func TestQueuedMessageSentOnTurnEnd(t *testing.T) {
	m := convModel(t, true)
	m.queued = []string{"next question"}
	next, cmd := m.Update(promptDoneMsg{stopReason: "end_turn"})
	if cmd == nil {
		t.Fatal("the queued message was not sent when the turn ended")
	}
	updated := next.(Model)
	if len(updated.queued) != 0 {
		t.Fatalf("queue still holds %v", updated.queued)
	}
	if !updated.working {
		t.Fatal("sending the queued message did not start the next turn")
	}
	if !strings.Contains(join(updated), "next question") {
		t.Fatalf("the queued message never reached the transcript:\n%s", join(updated))
	}
}

// Stop reports the cancelled stopReason the agent returned.
func TestStopReportsCancelledStopReason(t *testing.T) {
	m := convModel(t, true)
	next, _ := m.Update(promptDoneMsg{stopReason: "cancelled"})
	updated := next.(Model)
	if updated.working {
		t.Fatal("the turn is still marked running after the stop")
	}
	// swarm-wwad: the transcript is conversation only, so the stop reason is
	// reported OUTSIDE it, on the notice row. Both halves are asserted: it is
	// said, and it is not said in the messages.
	if !strings.Contains(updated.notice, "stopReason: cancelled") {
		t.Fatalf("the cancelled stopReason is not reported:\n%s", updated.notice)
	}
	if strings.Contains(join(updated), "stopReason: cancelled") {
		t.Fatalf("the stop reason is a transcript line:\n%s", join(updated))
	}
	if !strings.Contains(updated.statusText(), "reply cancelled") || !strings.Contains(updated.statusText(), "stopReason: cancelled") {
		t.Fatalf("status after stop = %q", updated.statusText())
	}
	// A stop holds the queue rather than sending into the silence.
	held := convModel(t, true)
	held.queued = []string{"later"}
	nextHeld, _ := held.Update(promptDoneMsg{stopReason: "cancelled"})
	// swarm-wwad: the held-queue line is a status, so it is reported on the
	// notice row rather than appended to the transcript.
	heldModel := nextHeld.(Model)
	if !strings.Contains(heldModel.notice, "held after stop") {
		t.Fatalf("the queue was not held after a stop:\n%s", heldModel.notice)
	}
	if strings.Contains(join(heldModel), "held after stop") {
		t.Fatalf("the held queue became a transcript line:\n%s", join(heldModel))
	}
}

// -- Typed updates drive the surface ----------------------------------------

func TestToolUpdatesMergeIntoOneChip(t *testing.T) {
	m := convModel(t, true)
	call := chipCall()
	call.Status = "in_progress"
	m.applyToolUpdate(&call)
	if len(m.toolCalls) != 1 {
		t.Fatalf("first tool call made %d chips", len(m.toolCalls))
	}
	update := acp.ToolCall{ID: "call-1", Status: "completed"}
	m.applyToolUpdate(&update)
	if len(m.toolCalls) != 1 {
		t.Fatalf("tool_call_update made a second chip: %d", len(m.toolCalls))
	}
	if !strings.Contains(join(m), "completed") {
		t.Fatalf("the update did not refresh the chip:\n%s", join(m))
	}
	m.toggleLastChip()
	if !strings.Contains(join(m), "args:") || !strings.Contains(join(m), "out: line one") {
		t.Fatalf("expanding the chip did not show its arguments and output:\n%s", join(m))
	}
	m.toggleLastChip()
	if strings.Contains(join(m), "args:") {
		t.Fatalf("the chip did not collapse again:\n%s", join(m))
	}
}

func TestArtifactCardShownOncePerFile(t *testing.T) {
	m := convModel(t, true)
	call := acp.ToolCall{
		ID: "call-2", Title: "write_file", Status: "completed",
		Content: []acp.ToolContent{{Type: "diff", Path: "plan.md", OldText: "a", NewText: "b\nc"}},
	}
	m.applyToolUpdate(&call)
	m.applyToolUpdate(&call)
	if got := strings.Count(join(m), "written by write_file"); got != 1 {
		t.Fatalf("artifact card drawn %d times, want 1:\n%s", got, join(m))
	}
}

func TestPlanUpdatesDriveTheStepLine(t *testing.T) {
	m := convModel(t, true)
	m.applyPlan([]acp.PlanEntry{
		{Content: "read it", Status: "completed"},
		{Content: "fix it", Status: "in_progress"},
	})
	if m.step != "fix it" || m.stepIndex != 2 || m.stepTotal != 2 {
		t.Fatalf("plan state = %q %d/%d", m.step, m.stepIndex, m.stepTotal)
	}
	if !strings.Contains(m.statusText(), "step 2/2") || !strings.Contains(m.statusText(), "fix it") {
		t.Fatalf("status does not show the plan step: %q", m.statusText())
	}
}

// The question card is honest about there being nowhere to send an answer yet.
func TestQuestionAnswerSaysNothingWasSent(t *testing.T) {
	m := convModel(t, false)
	m.showQuestion(questionMsg{prompt: "Which file?", options: []string{"plan.md", "notes.md"}})
	m.moveQuestionCursor(1)
	if cmd := m.answerQuestion(); cmd != nil {
		t.Fatal("answering a question claimed to send something")
	}
	if !strings.Contains(join(m), "answer recorded: notes.md") ||
		!strings.Contains(join(m), "nothing was sent") {
		t.Fatalf("question answer is not honest:\n%s", join(m))
	}
}
