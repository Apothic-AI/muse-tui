package acp

import (
	"encoding/json"
	"testing"
)

// swarm-rcmc.2: the _meta.voice promotion in dispatchUpdate.
//
// A known voice kind becomes a typed VoiceEvent and Kind; anything else
// stays an ordinary chunk, so call words can never be mistaken for chat
// words and a future core kind is never half-rendered as a call.

func voiceDispatchClient() *Client {
	done := make(chan struct{})
	return &Client{updates: newUpdateQueue(4, done)}
}

func dispatchOne(t *testing.T, c *Client, params string) Update {
	t.Helper()
	c.dispatchUpdate(json.RawMessage(params))
	select {
	case u := <-c.updates.ch:
		return u
	default:
		t.Fatal("dispatchUpdate queued nothing")
		return Update{}
	}
}

func TestVoiceDispatchPromotesKnownKinds(t *testing.T) {
	cases := []struct {
		name  string
		voice string
		kind  string
		check func(t *testing.T, u Update)
	}{
		{
			name:  "state keeps pointer bools",
			voice: `{"kind":"voice_state","state":"muted","call_id":"call-1","session_id":"chat-main-1","transport":"mock","mock":true,"elapsed_ms":65000,"muted_user":false,"provider_held":true}`,
			kind:  "voice_state",
			check: func(t *testing.T, u Update) {
				if u.Voice == nil {
					t.Fatal("Voice nil")
				}
				v := u.Voice
				if v.State != "muted" || v.CallID != "call-1" || v.ElapsedMs != 65000 || !v.Mock {
					t.Fatalf("event = %+v", v)
				}
				if v.MutedUser == nil || *v.MutedUser {
					t.Fatalf("muted_user must be present false, got %v", v.MutedUser)
				}
				if v.ProviderHeld == nil || !*v.ProviderHeld {
					t.Fatalf("provider_held = %v", v.ProviderHeld)
				}
				if v.Speaking != nil {
					t.Fatalf("absent speaking must stay nil, got %v", *v.Speaking)
				}
			},
		},
		{
			name:  "transcript delta",
			voice: `{"kind":"voice_transcript_delta","session_id":"chat-main-1","response_id":"r1","text":"Hello "}`,
			kind:  "voice_transcript_delta",
			check: func(t *testing.T, u Update) {
				if u.Voice == nil || u.Voice.Text != "Hello " || u.Voice.ResponseID != "r1" {
					t.Fatalf("event = %+v text=%q", u.Voice, u.Text)
				}
				// Ordinary content text wins when present; the voice text is
				// only the fallback for an empty content field.
				if u.Text != "chat words" {
					t.Fatalf("fallback text = %q, want ordinary content %q", u.Text, "chat words")
				}
			},
		},
		{
			name:  "caller activity false is present",
			voice: `{"kind":"voice_caller_activity","session_id":"chat-main-1","speaking":false,"elapsed_ms":5000}`,
			kind:  "voice_caller_activity",
			check: func(t *testing.T, u Update) {
				if u.Voice == nil || u.Voice.Speaking == nil || *u.Voice.Speaking {
					t.Fatalf("speaking = %v", u.Voice)
				}
			},
		},
		{
			name:  "error sentence",
			voice: `{"kind":"voice_error","session_id":"chat-main-1","sentence":"no microphone","cleanup_error":"boom"}`,
			kind:  "voice_error",
			check: func(t *testing.T, u Update) {
				if u.Voice == nil || u.Voice.Sentence != "no microphone" || u.Voice.CleanupError != "boom" {
					t.Fatalf("event = %+v", u.Voice)
				}
			},
		},
	}
	for _, tc := range cases {
		c := voiceDispatchClient()
		params := `{"sessionId":"chat-main-1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"chat words"},"_meta":{"voice":` + tc.voice + `}}}`
		u := dispatchOne(t, c, params)
		if u.Kind != tc.kind {
			t.Fatalf("%s: Kind=%q want %q", tc.name, u.Kind, tc.kind)
		}
		if u.SessionID != "chat-main-1" {
			t.Fatalf("%s: SessionID=%q", tc.name, u.SessionID)
		}
		tc.check(t, u)
	}
}

func TestVoiceDispatchUnknownAndAbsentStayOrdinary(t *testing.T) {
	unknown := `{"sessionId":"chat-main-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ordinary words"},"_meta":{"voice":{"kind":"voice_future_thing","text":"future"}}}}`
	u := dispatchOne(t, voiceDispatchClient(), unknown)
	if u.Voice != nil || u.Kind != "agent_message_chunk" || u.Text != "ordinary words" {
		t.Fatalf("unknown kind: kind=%q voice=%+v text=%q", u.Kind, u.Voice, u.Text)
	}

	plainParams := `{"sessionId":"chat-main-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"plain words"}}}`
	u = dispatchOne(t, voiceDispatchClient(), plainParams)
	if u.Voice != nil || u.Kind != "agent_message_chunk" || u.Text != "plain words" {
		t.Fatalf("no _meta: kind=%q voice=%+v text=%q", u.Kind, u.Voice, u.Text)
	}
}
