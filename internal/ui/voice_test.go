package ui

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testWAV is a minimal RIFF/WAVE header with no samples: enough for the voice
// path, which posts WAV bytes and never decodes audio.
func testWAV() []byte {
	return []byte{
		'R', 'I', 'F', 'F', 36, 0, 0, 0, 'W', 'A', 'V', 'E',
		'f', 'm', 't', ' ', 16, 0, 0, 0, 1, 0, 1, 0,
		0x40, 0x1f, 0, 0, 0x80, 0x3e, 0, 0, 2, 0, 16, 0,
		'd', 'a', 't', 'a', 0, 0, 0, 0,
	}
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// An over-cap WAV is refused by the client without ever reaching the extension.
func TestVoiceCmdRejectsOversizeWithoutCalling(t *testing.T) {
	path := writeTemp(t, "big.wav", bytes.Repeat([]byte{'x'}, maxVoiceBytes+1))

	calls := 0
	send := func(method string, params map[string]any) (map[string]any, error) {
		calls++
		return map[string]any{"ok": true, "reply": "should not happen"}, nil
	}

	msg := voiceCmd(send, "session-1", []string{path, "hello"})()
	err, ok := msg.(errMsg)
	if !ok {
		t.Fatalf("want errMsg for an oversize WAV, got %T: %#v", msg, msg)
	}
	if calls != 0 {
		t.Fatalf("oversize WAV must not reach the extension, got %d call(s)", calls)
	}
	text := err.err.Error()
	if !strings.Contains(text, "2.0 MiB") || !strings.Contains(text, "cap") {
		t.Fatalf("error must name the size and the cap, got %q", text)
	}
	if !strings.Contains(text, "nothing was sent") {
		t.Fatalf("error should say nothing was sent, got %q", text)
	}
}

// A readable WAV produces the exact link/voice params, and the reply is rendered
// as text rather than JSON.
func TestVoiceCmdSendsWAVParams(t *testing.T) {
	wav := testWAV()
	path := writeTemp(t, "note.wav", wav)

	var gotMethod string
	var gotParams map[string]any
	send := func(method string, params map[string]any) (map[string]any, error) {
		gotMethod, gotParams = method, params
		return map[string]any{
			"ok":         true,
			"session_id": "sess-42",
			"reply":      "heard you loud and clear",
			"transport":  "mock",
		}, nil
	}

	msg := voiceCmd(send, "sess-42", []string{path, "hello", "there"})()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	if gotMethod != voiceMethod {
		t.Fatalf("method = %q, want %q", gotMethod, voiceMethod)
	}
	if gotParams["session_id"] != "sess-42" {
		t.Fatalf("session_id = %v, want sess-42", gotParams["session_id"])
	}
	if gotParams["message"] != "hello there" {
		t.Fatalf("message = %q, want %q", gotParams["message"], "hello there")
	}
	encoded, ok := gotParams["wav_b64"].(string)
	if !ok {
		t.Fatalf("wav_b64 missing or not a string: %#v", gotParams["wav_b64"])
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("wav_b64 is not valid base64: %v", err)
	}
	if !bytes.Equal(decoded, wav) {
		t.Fatalf("wav_b64 does not round-trip: got %d bytes, want %d", len(decoded), len(wav))
	}
	if !strings.Contains(res.body, "heard you loud and clear") {
		t.Fatalf("reply text must be visible, got %q", res.body)
	}
	if strings.Contains(res.body, "\"reply\"") {
		t.Fatalf("reply must not be rendered as raw JSON, got %q", res.body)
	}
}

// A missing or unreadable file is a clear error, not a call with empty audio.
func TestVoiceCmdRejectsMissingFile(t *testing.T) {
	calls := 0
	send := func(method string, params map[string]any) (map[string]any, error) {
		calls++
		return map[string]any{"ok": true}, nil
	}
	missing := filepath.Join(t.TempDir(), "nope.wav")

	msg := voiceCmd(send, "session-1", []string{missing})()
	if _, ok := msg.(errMsg); !ok {
		t.Fatalf("want errMsg for a missing file, got %T: %#v", msg, msg)
	}
	if calls != 0 {
		t.Fatalf("missing file must not reach the extension, got %d call(s)", calls)
	}
}
