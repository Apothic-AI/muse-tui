package ui

// Restored history is not fresh output. These tests pin the properties the
// transcript has to keep: the marker appears exactly once and names the chat,
// replayed events land in arrival order, and a fallback launch states why it
// fell back instead of looking like a clean start.
//
// The source of a replay is the core's measured report, not this build's
// memory: a live Muse side chat IS readable now (the daemon /chat/history
// route, keyed by the ACP session id), a live-buffer fallback says so, and an
// unreported source never becomes an empty-chat claim (swarm-okq9).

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
		HistoryState: HistoryState{Known: true, Source: "chat-history",
			Authoritative: true, Pages: 1, Messages: 3},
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
	// The source is named from the core's report, not from this build's guess.
	if !strings.Contains(text, "read from Muse's stored chat history") {
		t.Fatalf("marker does not name the measured history source:\n%s", text)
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
	m := New(nil, Start{SessionID: "chat-empty-1", Transport: "mock", Resumed: true,
		HistoryState: HistoryState{Known: true, Source: "mock", Authoritative: true}})
	text := join(m)
	if !strings.Contains(text, "resumed session chat-emp") {
		t.Fatalf("empty resume does not name the session:\n%s", text)
	}
	if !strings.Contains(text, "no earlier events were replayed") {
		t.Fatalf("empty resume does not say the chat had nothing to replay:\n%s", text)
	}
	if !strings.Contains(text, "nothing was said in it yet") {
		t.Fatalf("an authoritative empty mock chat must say it was empty:\n%s", text)
	}
	if strings.Contains(text, "restored history") {
		t.Fatalf("an empty resume must not claim restored history:\n%s", text)
	}
}

// A chat with replayed history must NEVER render the empty claim. This is the
// red proof for the wording defect: break the condition in restoredMarker and
// this arm fails on the string "nothing was said".
func TestResumedChatWithHistoryNeverClaimsEmpty(t *testing.T) {
	m := New(nil, Start{
		SessionID: "chat-with-history", Transport: "service", Resumed: true,
		History: []acp.Update{
			{SessionID: "chat-with-history", Kind: "user_message_chunk", Text: "hello Muse"},
			{SessionID: "chat-with-history", Kind: "agent_message_chunk", Text: "hello back"},
		},
		HistoryState: HistoryState{Known: true, Source: "chat-history",
			Authoritative: true, Pages: 1, Messages: 2},
	})
	text := join(m)
	if strings.Contains(text, "nothing was said") {
		t.Fatalf("a chat with history rendered the empty claim:\n%s", text)
	}
	if !strings.Contains(text, "restored history") {
		t.Fatalf("a replayed chat does not say it restored history:\n%s", text)
	}
	if !strings.Contains(text, "read from Muse's stored chat history") {
		t.Fatalf("a replayed chat does not name its measured source:\n%s", text)
	}
}

// A read that failed must degrade to the truth, not to an empty transcript.
func TestResumedChatWithUnreadableHistoryNeverClaimsEmpty(t *testing.T) {
	m := New(nil, Start{
		SessionID: "chat-unreadable", Transport: "service", Resumed: true,
		HistoryState: HistoryState{Known: true, Source: "buffer",
			Authoritative: false,
			Note:          "the pairing file in /var/lib/musegadget is not readable by this process"},
	})
	text := join(m)
	if strings.Contains(text, "nothing was said") {
		t.Fatalf("an unavailable history read rendered the empty claim:\n%s", text)
	}
	if !strings.Contains(text, "earlier messages could not be read") {
		t.Fatalf("an unavailable history read does not say so:\n%s", text)
	}
	if !strings.Contains(text, "pairing file") {
		t.Fatalf("an unavailable history read does not carry its reason:\n%s", text)
	}
}

// No report at all is unknown, not empty.
func TestResumedChatWithUnreportedHistoryStateNeverClaimsEmpty(t *testing.T) {
	m := New(nil, Start{SessionID: "chat-unknown", Transport: "service", Resumed: true})
	text := join(m)
	if strings.Contains(text, "nothing was said") {
		t.Fatalf("an unreported history state rendered the empty claim:\n%s", text)
	}
	if !strings.Contains(text, "did not report") {
		t.Fatalf("an unreported history state does not say it is unknown:\n%s", text)
	}
}

// The core measured earlier messages but the client received none: that is a
// filtered replay, not an empty chat. This is the arm the red proof breaks.
func TestResumedChatWithMeasuredHistoryButNoReplayedEventsNeverClaimsEmpty(t *testing.T) {
	m := New(nil, Start{
		SessionID: "chat-measured", Transport: "service", Resumed: true,
		HistoryState: HistoryState{Known: true, Source: "chat-history",
			Authoritative: true, Pages: 2, Messages: 5},
	})
	text := join(m)
	if strings.Contains(text, "nothing was said") {
		t.Fatalf("a chat whose history the core measured rendered the empty claim:\n%s", text)
	}
	if strings.Contains(text, "Muse has no earlier messages") {
		t.Fatalf("a chat with five measured messages was called empty:\n%s", text)
	}
	if !strings.Contains(text, "none reached this client") {
		t.Fatalf("a filtered replay does not say the messages did not reach the client:\n%s", text)
	}
}

// The deferred load is a real wait: the first frame names the actor and the
// chat, and claims nothing about the chat being empty (swarm-okq9).
func TestPendingResumeDrawsAReadingWaitAndNoEmptyClaim(t *testing.T) {
	m := New(nil, Start{
		SessionID: "chat-pending", Transport: "service",
		PendingResume: &ResumePlan{SessionID: "chat-pending",
			Resume: func() (ResumeOutcome, error) { return ResumeOutcome{}, nil }},
	})
	text := join(m)
	if strings.Contains(text, "nothing was said") {
		t.Fatalf("a pending read rendered the empty claim:\n%s", text)
	}
	if strings.Contains(text, "restored history") {
		t.Fatalf("a pending read claimed restored history before reading:\n%s", text)
	}
	if !strings.Contains(text, "reading this chat's earlier messages") {
		t.Fatalf("the first frame does not say what is happening:\n%s", text)
	}
	if !strings.Contains(text, "up to 200 stored messages") {
		t.Fatalf("the first frame does not state the read's bound:\n%s", text)
	}
	if !m.waiting() {
		t.Fatal("a pending read must animate: waiting() is false")
	}
	status := m.statusText()
	if !strings.Contains(status, "muse-core is reading earlier messages") {
		t.Fatalf("the status line does not name the actor and the read:\n%s", status)
	}
	if !strings.Contains(status, "finishes on its own") {
		t.Fatalf("the status line does not say what the person can do meanwhile:\n%s", status)
	}
}

// When the read finishes, the wait block is REPLACED by the restored banner;
// output after the opening block is kept.
func TestResumeDoneReplacesTheWaitWithTheRestoredBanner(t *testing.T) {
	m := New(nil, Start{
		SessionID: "chat-pending", Transport: "service",
		PendingResume: &ResumePlan{SessionID: "chat-pending",
			Resume: func() (ResumeOutcome, error) { return ResumeOutcome{}, nil }},
	})
	m.messages = append(m.messages, "later line")
	history := []acp.Update{
		{SessionID: "chat-pending", Kind: "user_message_chunk", Text: "hello Muse"},
		{SessionID: "chat-pending", Kind: "agent_message_chunk", Text: "hello back"},
	}
	next, _ := m.Update(resumeDoneMsg{outcome: ResumeOutcome{
		SessionID: "chat-pending", Resumed: true, History: history,
		State: HistoryState{Known: true, Source: "chat-history",
			Authoritative: true, Pages: 1, Messages: 2},
	}})
	updated := next.(Model)
	text := join(updated)
	if updated.resuming {
		t.Fatal("a finished read is still reported as resuming")
	}
	if strings.Contains(text, "reading this chat's earlier messages") {
		t.Fatalf("the finished read still shows its wait line:\n%s", text)
	}
	if strings.Contains(text, "nothing was said") {
		t.Fatalf("a chat with history rendered the empty claim:\n%s", text)
	}
	if !strings.Contains(text, "restored history") {
		t.Fatalf("the finished read does not render the restored banner:\n%s", text)
	}
	if !strings.Contains(text, "read from Muse's stored chat history") {
		t.Fatalf("the finished read does not name its measured source:\n%s", text)
	}
	if !strings.Contains(text, "later line") {
		t.Fatalf("rebuilding the opening block dropped later output:\n%s", text)
	}
}

// A refused resume mints a fresh chat through the same path and keeps the note.
func TestResumeDoneFallbackKeepsTheNoteAndRecordsTheNewChat(t *testing.T) {
	m := New(nil, Start{
		SessionID: "chat-gone", Transport: "service",
		PendingResume: &ResumePlan{SessionID: "chat-gone",
			Resume: func() (ResumeOutcome, error) { return ResumeOutcome{}, nil }},
	})
	question := "Session chat-gone... no longer exists in Muse - starting a new chat instead"
	next, _ := m.Update(resumeDoneMsg{outcome: ResumeOutcome{
		SessionID: "fresh-9", Resumed: false,
		Notes: []string{question},
		State: HistoryState{Known: true, Source: "chat-history",
			Authoritative: true, Messages: 0},
	}})
	updated := next.(Model)
	text := join(updated)
	if updated.sessionID != "fresh-9" {
		t.Fatalf("session id = %q, want the minted fresh-9", updated.sessionID)
	}
	if !strings.Contains(text, question) {
		t.Fatalf("the fallback note is missing from the transcript:\n%s", text)
	}
	if !strings.Contains(text, "a fresh Muse side chat") {
		t.Fatalf("the fallback does not say it is a fresh chat:\n%s", text)
	}
	if !updated.sessionRecorded {
		// A minted chat must NOT be recorded as the next resume target until a
		// turn in it is answered (swarm-c8b4).
	} else {
		t.Fatal("a fallback mint was recorded as the resume target before it was answered")
	}
	found := false
	for _, entry := range updated.chats.Visible() {
		if entry.ID == "fresh-9" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the minted fallback chat is not in the chat list: %+v", updated.chats.Visible())
	}
}

// An authoritative read that really found zero events may say the chat is empty.
func TestResumedChatWithAnAuthoritativeEmptyReadSaysSo(t *testing.T) {
	m := New(nil, Start{SessionID: "chat-empty-real", Transport: "service", Resumed: true,
		HistoryState: HistoryState{Known: true, Source: "chat-history", Authoritative: true}})
	text := join(m)
	if !strings.Contains(text, "Muse has no earlier messages in this chat") {
		t.Fatalf("an authoritative empty read does not say the chat has no earlier messages:\n%s", text)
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
	// swarm-wwad: resuming is assumed behaviour, so the record says nothing. The
	// proof that it happened is the id in saved above, not a line in the
	// transcript - and the transcript must stay conversation only.
	if strings.Contains(join(updated), "relaunching resumes this chat") {
		t.Fatalf("a recorded session announced itself:\n%s", join(updated))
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
