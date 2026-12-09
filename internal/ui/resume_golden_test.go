package ui

// A resumed chat with replayed history is a first-class screen: it is what a
// person sees when they relaunch. Recorded at every tier so the restored block
// and the source line cannot drift by tier unnoticed (swarm-okq9).

import (
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
)

// The deferred read is a screen of its own: a first frame with the reading
// wait, before any history exists to render.
func TestResumingFrameAtEveryTier(t *testing.T) {
	for _, tier := range allTiers {
		m := New(nil, Start{
			SessionID: "chat-1234-abcd", Transport: "service", Tier: tier.String(),
			PendingResume: &ResumePlan{SessionID: "chat-1234-abcd",
				Resume: func() (ResumeOutcome, error) { return ResumeOutcome{}, nil }},
			Chats: chats.Index{Entries: goldenEntries()},
		})
		m = sized(t, m, 120, 40)
		frame(t, tier, 120, "resume-reading-120x40", func(Tokens, Glyphs, Motion) []string {
			return splitView(m.View())
		})
	}
}

func TestResumeHistoryFrameAtEveryTier(t *testing.T) {
	history := []acp.Update{
		{SessionID: "chat-1234-abcd", Kind: "user_message_chunk", Text: "hello Muse"},
		{SessionID: "chat-1234-abcd", Kind: "agent_message_chunk", Text: "hello back"},
		{SessionID: "chat-1234-abcd", Kind: "user_message_chunk", Text: "and again"},
	}
	for _, tier := range allTiers {
		m := New(nil, Start{
			SessionID: "chat-1234-abcd", Transport: "service", Tier: tier.String(),
			Resumed: true, History: history,
			HistoryState: HistoryState{Known: true, Source: "chat-history",
				Authoritative: true, Pages: 1, Messages: 3},
			Chats: chats.Index{Entries: goldenEntries()},
		})
		m = sized(t, m, 120, 40)
		frame(t, tier, 120, "resume-history-120x40", func(Tokens, Glyphs, Motion) []string {
			return splitView(m.View())
		})
	}
}
