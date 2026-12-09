package ui

// Restored history is not fresh output. These tests pin the properties the
// transcript has to keep: the marker appears exactly once and names the chat,
// replayed events land in arrival order, and a fallback launch states why it
// fell back instead of looking like a clean start.
//
// This is the mock-Link half of the contract: the mock transport keeps a chat's
// backlog on disk, a live Muse side chat has none.

import (
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

func join(m Model) string { return strings.Join(m.messages, "\n") }

func TestStartRendersRestoredHistoryUnderOneMarker(t *testing.T) {
	history := []acp.Update{
		{SessionID: "chat-1", Kind: "user_message_chunk", Text: "hello Muse"},
		{SessionID: "chat-1", Kind: "agent_message_chunk", Text: "Muse heard: hello Muse"},
		{SessionID: "chat-1", Kind: "user_message_chunk", Text: "and again"},
	}
	m := New(nil, Start{
		SessionID: "chat-1234-abcd", Transport: "mock",
		Resumed: true, History: history,
	})
	text := join(m)

	// The marker is once, and it names the session it belongs to.
	if n := strings.Count(text, "restored history"); n != 1 {
		t.Fatalf("marker appears %d times in the opening transcript, want exactly 1:\n%s", n, text)
	}
	if !strings.Contains(text, "chat-123") {
		t.Fatalf("marker does not name the resumed session:\n%s", text)
	}
	// It is restored, not received now — and that distinction is stated.
	if !strings.Contains(text, "not received now") {
		t.Fatalf("marker does not say the history was replayed rather than received:\n%s", text)
	}
	// A live Muse chat has no backlog, so the capability is scoped to mock.
	if !strings.Contains(text, "mock Link only") {
		t.Fatalf("marker does not scope resume to mock Link:\n%s", text)
	}

	// Arrival order survives rendering, and nothing was streamed into pending.
	first := strings.Index(text, "hello Muse")
	second := strings.Index(text, "Muse heard: hello Muse")
	third := strings.Index(text, "and again")
	if first < 0 || second < 0 || third < 0 || !(first < second && second < third) {
		t.Fatalf("restored history is out of arrival order (indices %d,%d,%d):\n%s", first, second, third, text)
	}
	if m.pending != "" {
		t.Fatalf("restored history went through the streaming buffer, pending = %q", m.pending)
	}
}

// A resumed chat that never had a prompt still says it resumed, and says why it
// is empty — rather than claiming events it does not have.
func TestStartResumedWithNoHistorySaysSo(t *testing.T) {
	m := New(nil, Start{SessionID: "chat-empty-1", Transport: "mock", Resumed: true})
	text := join(m)
	if !strings.Contains(text, "resumed session chat-emp") {
		t.Fatalf("empty resume does not name the session:\n%s", text)
	}
	if !strings.Contains(text, "no earlier events were replayed") {
		t.Fatalf("empty resume does not say the chat had nothing to replay:\n%s", text)
	}
	if strings.Contains(text, "restored history") {
		t.Fatalf("an empty resume must not claim restored history:\n%s", text)
	}
}

// A fallback is a fresh chat that says why: never a silent clean start.
func TestStartFallbackShowsTheReason(t *testing.T) {
	m := New(nil, Start{
		SessionID: "fresh-9", Transport: "mock",
		Notes: []string{"session chat-gon… could not be resumed (boom) — starting a new chat instead"},
	})
	text := join(m)
	if !strings.Contains(text, "a fresh Muse side chat") {
		t.Fatalf("fallback does not say it is a fresh chat:\n%s", text)
	}
	if !strings.Contains(text, "could not be resumed") {
		t.Fatalf("fallback does not report why resume failed:\n%s", text)
	}
	if !strings.Contains(text, "chat-gon") {
		t.Fatalf("fallback does not name the session it could not resume:\n%s", text)
	}
}

// A minted chat is NOT recorded at mint time: session/new returns an id a live
// Muse does not have until the first send, so storing it would make the next
// launch resume a chat that was never created (swarm-c8b4). The first answered
// turn is what records it.
func TestFirstAnsweredTurnRecordsTheID(t *testing.T) {
	var saved []string
	m := New(nil, Start{SessionID: "old-1", Transport: "mock", Save: func(id string) error {
		saved = append(saved, id)
		return nil
	}})
	next, _ := m.Update(newSessionMsg{sessionID: "new-2"})
	updated := next.(Model)
	if updated.sessionID != "new-2" {
		t.Fatalf("session id after /new = %q, want new-2", updated.sessionID)
	}
	if len(saved) != 0 {
		t.Fatalf("a mint was recorded before it was usable: %v", saved)
	}
	// Muse answers in it: now the id names a chat a resume can find.
	next, _ = updated.Update(promptDoneMsg{stopReason: "end_turn"})
	updated = next.(Model)
	if len(saved) != 1 || saved[0] != "new-2" {
		t.Fatalf("recorded ids = %v, want exactly [new-2] after the first answer", saved)
	}
	if !strings.Contains(join(updated), "relaunching resumes this chat") {
		t.Fatalf("a recorded session does not say it will be resumed:\n%s", join(updated))
	}
}

// A cancelled turn did not create anything on the Link side, so it must not
// record the id either.
func TestCancelledTurnDoesNotRecordTheID(t *testing.T) {
	var saved []string
	m := New(nil, Start{SessionID: "old-1", Transport: "mock", Save: func(id string) error {
		saved = append(saved, id)
		return nil
	}})
	next, _ := m.Update(promptDoneMsg{stopReason: "cancelled"})
	if len(saved) != 0 {
		t.Fatalf("a cancelled turn recorded %v", saved)
	}
	_ = next
}

// A session whose id cannot be recorded must not promise a resume it cannot keep.
func TestUnrecordableSessionSaysSoWhenItIsAnswered(t *testing.T) {
	m := New(nil, Start{SessionID: "new-3", Transport: "mock", Save: func(string) error {
		return errStateReadOnly
	}})
	next, _ := m.Update(promptDoneMsg{stopReason: "end_turn"})
	text := join(next.(Model))
	if !strings.Contains(text, "could not be recorded") {
		t.Fatalf("an unrecorded session is not reported:\n%s", text)
	}
	if strings.Contains(text, "relaunching resumes this chat") {
		t.Fatalf("an unrecorded session promised a resume:\n%s", text)
	}
}

type stateErr string

func (e stateErr) Error() string { return string(e) }

const errStateReadOnly = stateErr("read-only file system")
