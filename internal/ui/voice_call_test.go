package ui

// swarm-rcmc.2: deterministic tests for the live voice-call half of the TUI.
//
// Everything here is fake by construction: a recording sendFunc stands in
// for muse-core, and voice events are fed through the same updateMsg seam
// the ACP client feeds. No test opens an audio device, reads a pairing, or
// sleeps on a wall clock; motion ticks are driven by setting m.now.

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

const voiceGapSentence = "voice calls need a direct Link to Muse: the service socket has no voice-call operation (upstream facebookincubator/muse-gadget-sdk issue 673)"

const liveAudioMissingSentence = "live audio requires musegadget[voice] and PortAudio: sounddevice is not installed for this interpreter; install the voice extra (sounddevice>=0.5,<1) and a PortAudio system library, then relaunch"

// voiceFake is a recording stand-in for muse-core's Extension seam. The
// handler answers per method; the default answer is an idle state payload.
type voiceFake struct {
	calls   []string
	params  []map[string]any
	handler func(method string, params map[string]any) (map[string]any, error)
}

func (f *voiceFake) send(method string, params map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, method)
	f.params = append(f.params, params)
	if f.handler != nil {
		return f.handler(method, params)
	}
	return map[string]any{"ok": true, "state": "idle", "active": false}, nil
}

func (f *voiceFake) called(method string) int {
	n := 0
	for _, c := range f.calls {
		if c == method {
			n++
		}
	}
	return n
}

func voiceModel(t *testing.T, tier Tier, fake *voiceFake) Model {
	t.Helper()
	m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), 100, 28)
	if fake != nil {
		m.send = fake.send
	}
	return m
}

func boolPtr(b bool) *bool { return &b }

func liveEvent(elapsedMs int64) *acp.VoiceEvent {
	return &acp.VoiceEvent{
		Kind: "voice_state", State: "live", CallID: "call-1",
		SessionID: "chat-main-1", Transport: "mock", Mock: true,
		ElapsedMs: elapsedMs,
	}
}

// feedVoice delivers one voice event the way the ACP client would: as an
// updateMsg carrying the typed promotion.
func feedVoice(t *testing.T, m Model, ev *acp.VoiceEvent) Model {
	t.Helper()
	got, _ := press(t, m, updateMsg{u: acp.Update{SessionID: "chat-main-1", Kind: ev.Kind, Voice: ev}})
	return got
}

func voiceLiveModel(t *testing.T, tier Tier, fake *voiceFake) Model {
	t.Helper()
	return feedVoice(t, voiceModel(t, tier, fake), liveEvent(0))
}

// typeSlash types a composer line and presses Enter, the path a person
// takes, then feeds the resulting command's message back.
func typeSlash(t *testing.T, m Model, text string) Model {
	t.Helper()
	m.input.SetValue(text)
	got, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	return deliver(t, got, cmd)
}

func viewText(m Model) string { return plain(m.View()) }

func normSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// stripNorm is the call strip's own text, normalised. Long core sentences
// wrap inside the pane, where the full-frame normalisation interleaves
// the column separators between wrapped pieces; the strip's own text has
// no separators, so a wrapped sentence reconstructs exactly.
func stripNorm(m Model) string {
	text, _, _ := m.callStripFrame(100)
	return normSpace(plain(text))
}

// Idle shows Start call (design section 4): the strip is always drawn,
// with Start and Devices and no active-call controls.
func TestVoiceCallIdleShowsStartCall(t *testing.T) {
	m := voiceModel(t, TierMono, &voiceFake{})
	if m.callState().state != "idle" || !m.callState().visible() {
		t.Fatalf("fresh model state = %q visible=%v, want idle and visible", m.callState().state, m.callState().visible())
	}
	view := normSpace(viewText(m))
	for _, want := range []string{"voice call idle", "[Start call]", "[Devices]"} {
		if !strings.Contains(view, want) {
			t.Fatalf("idle frame missing %q:\n%s", want, viewText(m))
		}
	}
	for _, bad := range []string{"[Mute]", "[Unmute]"} {
		if strings.Contains(view, bad) {
			t.Fatalf("idle frame draws active-call control %q:\n%s", bad, viewText(m))
		}
	}
	if _, ok := findRegion(m, RegionCallStart, "start"); !ok {
		t.Fatalf("idle frame has no Start region; regions: %v", m.regions())
	}
}

func TestVoiceCallDurationText(t *testing.T) {
	cases := []struct {
		ms   int64
		want string
	}{
		{-5, "0:00"}, {0, "0:00"}, {999, "0:00"}, {1000, "0:01"},
		{65000, "1:05"}, {3661000, "61:01"},
	}
	for _, c := range cases {
		if got := callDurationText(c.ms); got != c.want {
			t.Fatalf("callDurationText(%d) = %q, want %q", c.ms, got, c.want)
		}
	}
}

// Every core state has a strip sentence, and the duration always comes
// from the core counter the event carried.
func TestVoiceCallStateFramesAndLabels(t *testing.T) {
	cases := []struct {
		name   string
		events []*acp.VoiceEvent
		label  string
		short  string
		want   []string
	}{
		{
			name:   "ringing",
			events: []*acp.VoiceEvent{{Kind: "voice_state", State: "ringing", CallID: "call-1", SessionID: "chat-main-1", Transport: "mock", Mock: true}},
			label:  "ringing", short: "ringing",
			want: []string{"voice call ringing", "0:00", "[End]", "[Mute]", "mock"},
		},
		{
			name:   "connecting",
			events: []*acp.VoiceEvent{{Kind: "voice_state", State: "connecting", CallID: "call-1", SessionID: "chat-main-1", Transport: "mock", Mock: true, ElapsedMs: 12000}},
			label:  "connecting", short: "connecting",
			want: []string{"voice call connecting", "0:12"},
		},
		{
			name:   "live",
			events: []*acp.VoiceEvent{liveEvent(65000)},
			label:  "live", short: "live",
			want: []string{"voice call live", "1:05", "[End]", "[Mute]"},
		},
		{
			name: "muted by the user",
			events: []*acp.VoiceEvent{liveEvent(30000),
				{Kind: "voice_state", State: "muted", CallID: "call-1", SessionID: "chat-main-1", ElapsedMs: 30000, MutedUser: boolPtr(true)}},
			label: "muted - your microphone is off", short: "muted-user",
			want: []string{"muted - your microphone is off", "[Unmute]"},
		},
		{
			name: "held by the provider",
			events: []*acp.VoiceEvent{liveEvent(30000),
				{Kind: "voice_state", State: "muted", CallID: "call-1", SessionID: "chat-main-1", ElapsedMs: 30000, ProviderHeld: boolPtr(true)}},
			label: "Muse is speaking", short: "muted-provider",
			want: []string{"voice call Muse is speaking", "[Mute]"},
		},
		{
			name: "ended",
			events: []*acp.VoiceEvent{liveEvent(90000),
				{Kind: "voice_state", State: "ended", CallID: "call-1", SessionID: "chat-main-1", ElapsedMs: 90000, Reason: "remote_end"}},
			label: "ended (remote_end)", short: "ended (remote_end)",
			want: []string{"ended (remote_end)", "1:30", "[Start call]"},
		},
		{
			name: "failed",
			events: []*acp.VoiceEvent{liveEvent(4000),
				{Kind: "voice_error", CallID: "call-1", SessionID: "chat-main-1", ElapsedMs: 4000, Sentence: "no microphone is available", CleanupError: "cleanup failed"}},
			label: "failed", short: "failed",
			want: []string{"failed", "the voice call failed", "no microphone is available",
				"connect a microphone or choose the OS default input, then /call devices",
				"the chat was not changed", "cleanup: cleanup failed"},
		},
	}
	for _, c := range cases {
		m := voiceModel(t, TierMono, &voiceFake{})
		for _, ev := range c.events {
			m = feedVoice(t, m, ev)
		}
		st := m.callState()
		if st.label() != c.label {
			t.Fatalf("%s: label = %q, want %q", c.name, st.label(), c.label)
		}
		if st.shortLabel() != c.short {
			t.Fatalf("%s: shortLabel = %q, want %q", c.name, st.shortLabel(), c.short)
		}
		view := normSpace(viewText(m)) + " " + stripNorm(m)
		for _, want := range c.want {
			if !strings.Contains(view, want) {
				t.Fatalf("%s: frame missing %q:\n%s", c.name, want, viewText(m))
			}
		}
	}
}

// Muse words arrive as deltas into one bubble and seal on done, keyed by
// response_id: a late delta for a sealed response changes nothing.
func TestVoiceCallTranscriptDeltaSealing(t *testing.T) {
	m := voiceLiveModel(t, TierMono, &voiceFake{})
	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_transcript_delta", SessionID: "chat-main-1", ResponseID: "r1", Text: "Hello "})
	st := m.callState()
	idx, ok := st.openMuse["r1"]
	if !ok {
		t.Fatalf("delta did not open a bubble for r1: %v", st.openMuse)
	}
	if !strings.Contains(plain(m.messages[idx]), "Hello") {
		t.Fatalf("open bubble does not carry the delta: %q", plain(m.messages[idx]))
	}

	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_transcript_done", SessionID: "chat-main-1", ResponseID: "r1", Text: "Hello there."})
	if !m.callState().sealed["r1"] {
		t.Fatal("done did not seal r1")
	}
	if got := m.callState().museText["r1"]; got != "Hello there." {
		t.Fatalf("sealed text = %q, want the done text", got)
	}

	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_transcript_delta", SessionID: "chat-main-1", ResponseID: "r1", Text: " AGAIN"})
	if m.callState().museText["r1"] != "Hello there." {
		t.Fatalf("late delta reopened a sealed bubble: %q", m.callState().museText["r1"])
	}
	if strings.Contains(viewText(m), "AGAIN") {
		t.Fatalf("late delta reached the frame:\n%s", viewText(m))
	}

	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_transcript_delta", SessionID: "chat-main-1", ResponseID: "r2", Text: "Second reply"})
	if _, ok := m.callState().openMuse["r2"]; !ok {
		t.Fatal("a new response_id did not open its own bubble")
	}
}

// The caller side is activity only (D2): speech opens one placeholder
// bubble, voiced duration comes from core counters, and no words appear.
func TestVoiceCallCallerActivityOnly(t *testing.T) {
	m := voiceLiveModel(t, TierMono, &voiceFake{})
	base := len(m.messages)
	speak := func(on bool, ms int64) {
		m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_caller_activity", SessionID: "chat-main-1", Speaking: boolPtr(on), ElapsedMs: ms})
	}
	speak(true, 1000)
	speak(true, 3500)
	if len(m.messages) != base+1 {
		t.Fatalf("repeated speech events opened %d bubbles, want exactly 1", len(m.messages)-base)
	}
	idx := m.callState().callerIdx
	if idx < 0 || idx >= len(m.messages) {
		t.Fatalf("caller bubble index = %d", idx)
	}
	got := plain(m.messages[idx])
	if !strings.Contains(got, "speaking for 0:02 - no transcript yet") {
		t.Fatalf("speaking bubble = %q", got)
	}
	if !strings.Contains(got, "caller audio") || !strings.Contains(got, "not transcribed in v1") {
		t.Fatalf("caller bubble does not name the gap: %q", got)
	}

	speak(false, 5000)
	got = plain(m.messages[idx])
	if !strings.Contains(got, "spoke for 0:04 - no transcript in v1") {
		t.Fatalf("sealed caller bubble = %q", got)
	}
	if m.callState().callerIdx != -1 {
		t.Fatal("caller bubble stayed open after silence")
	}

	// A still-open caller bubble is sealed by the ended transition with
	// the core reason attached.
	speak(true, 8000)
	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_state", State: "ended", CallID: "call-1", SessionID: "chat-main-1", ElapsedMs: 10000, Reason: "local_stop"})
	idx = len(m.messages) - 1
	got = plain(m.messages[idx])
	if !strings.Contains(got, "call ended (local_stop) - no transcript in v1") {
		t.Fatalf("ended caller bubble = %q", got)
	}
}

// The service transport answers the CALL_GAP sentence: the TUI renders it
// with the full Notice anatomy and draws no call.
func TestVoiceCallServiceGapDrawsNoCall(t *testing.T) {
	fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
		return map[string]any{"ok": false, "unsupported": true, "sentence": voiceGapSentence, "transport": "service"}, nil
	}}
	m := typeSlash(t, voiceModel(t, TierMono, fake), "/call start")
	st := m.callState()
	if st.state != "idle" || st.active || m.callActive() {
		t.Fatalf("gap start left state %q active=%v", st.state, st.active)
	}
	notice := normSpace(plain(m.notice))
	for _, want := range []string{"voice calls are not available on this transport", voiceGapSentence,
		"use the direct Link transport for calls", "no call was started"} {
		if !strings.Contains(notice, want) {
			t.Fatalf("notice missing %q:\n%s", want, plain(m.notice))
		}
	}
	view := normSpace(viewText(m))
	if !strings.Contains(view, "unavailable") || strings.Contains(view, "voice call ringing") || strings.Contains(view, "[Mute]") {
		t.Fatalf("gap frame draws a call:\n%s", viewText(m))
	}
	if fake.called(voiceCallStartMethod) != 1 {
		t.Fatalf("start reached the core %d times, want 1", fake.called(voiceCallStartMethod))
	}
}

// A second start is refused by the core; the TUI mirrors the active call
// the refusal names and says plainly that nothing changed.
func TestVoiceCallSecondStartRefusal(t *testing.T) {
	starts := 0
	fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
		starts++
		if starts == 1 {
			return map[string]any{"ok": true, "state": "ringing", "active": true, "call_id": "call-1",
				"session_id": "chat-main-1", "transport": "mock", "mock": true, "elapsed_ms": float64(0)}, nil
		}
		return map[string]any{"ok": false, "sentence": "a voice call is already active (call-1, live)",
			"state": "live", "active": true, "call_id": "call-1", "session_id": "chat-main-1",
			"elapsed_ms": float64(42000), "transport": "mock", "mock": true}, nil
	}}
	m := typeSlash(t, voiceModel(t, TierMono, fake), "/call start")
	if m.callState().state != "ringing" || !m.callActive() {
		t.Fatalf("first start state = %q active=%v", m.callState().state, m.callActive())
	}
	m = typeSlash(t, m, "/call start")
	st := m.callState()
	if st.state != "live" || st.elapsedMs != 42000 || !m.callActive() {
		t.Fatalf("refusal mirror = state %q elapsed %d active %v", st.state, st.elapsedMs, st.active)
	}
	notice := normSpace(plain(m.notice))
	for _, want := range []string{"a voice call is already active", "hang up first with /call end", "the active call was not changed"} {
		if !strings.Contains(notice, want) {
			t.Fatalf("refusal notice missing %q:\n%s", want, plain(m.notice))
		}
	}
}

func mockDevicesPayload() map[string]any {
	dev := func(idx int, name string) map[string]any {
		return map[string]any{"index": float64(idx), "name": name, "max_input_channels": float64(1), "default_samplerate": float64(24000)}
	}
	return map[string]any{
		"ok": true, "transport": "mock", "mock": true,
		"devices": map[string]any{
			"input":  []any{dev(0, "mock microphone"), dev(1, "USB mic")},
			"output": []any{map[string]any{"index": float64(0), "name": "mock speaker", "max_output_channels": float64(1), "default_samplerate": float64(24000)}},
		},
		"default_input": float64(1), "default_output": float64(0),
		"selection": "OS defaults only in v1 (mock device)",
	}
}

// /call devices renders what the core enumerated, names the defaults, and
// says the v1 selection rule out loud.
func TestVoiceCallDevicesRendering(t *testing.T) {
	fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
		return mockDevicesPayload(), nil
	}}
	m := typeSlash(t, voiceModel(t, TierMono, fake), "/call devices")
	view := normSpace(viewText(m))
	for _, want := range []string{"audio devices", "input: mock microphone", "input: USB mic (default)",
		"output: mock speaker (default)", "OS defaults only in v1 (mock device)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("devices frame missing %q:\n%s", want, viewText(m))
		}
	}
	if fake.called(voiceCallDevicesMethod) != 1 {
		t.Fatalf("devices reached the core %d times", fake.called(voiceCallDevicesMethod))
	}
}

func TestVoiceCallDevicesTruncationAndNone(t *testing.T) {
	many := mockDevicesPayload()
	inputs := []any{}
	for i := 0; i < 6; i++ {
		inputs = append(inputs, map[string]any{"index": float64(i), "name": "mic", "max_input_channels": float64(1), "default_samplerate": float64(24000)})
	}
	many["devices"].(map[string]any)["input"] = inputs
	fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) { return many, nil }}
	m := typeSlash(t, voiceModel(t, TierMono, fake), "/call devices")
	if !strings.Contains(normSpace(viewText(m)), "2 more input devices") {
		t.Fatalf("six inputs did not truncate with a count:\n%s", viewText(m))
	}

	empty := mockDevicesPayload()
	empty["devices"].(map[string]any)["input"] = []any{}
	empty["devices"].(map[string]any)["output"] = []any{}
	fake2 := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) { return empty, nil }}
	m2 := typeSlash(t, voiceModel(t, TierMono, fake2), "/call devices")
	view := normSpace(viewText(m2))
	if !strings.Contains(view, "input: none enumerated") || !strings.Contains(view, "output: none enumerated") {
		t.Fatalf("empty enumeration not said plainly:\n%s", viewText(m2))
	}
}

// A missing sounddevice capability arrives as a core sentence on the
// devices answer too; the remedy names the install, not a device hunt.
func TestVoiceCallDevicesMissingCapabilitySentence(t *testing.T) {
	fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
		return map[string]any{"ok": false, "unsupported": true, "sentence": liveAudioMissingSentence, "transport": "service"}, nil
	}}
	m := typeSlash(t, voiceModel(t, TierMono, fake), "/call devices")
	view := normSpace(viewText(m)) + " " + stripNorm(m)
	for _, want := range []string{liveAudioMissingSentence, "install the voice extra (sounddevice) into muse-core, then relaunch"} {
		if !strings.Contains(view, want) {
			t.Fatalf("devices gap missing %q:\n%s", want, viewText(m))
		}
	}
	if strings.Contains(view, "none enumerated") {
		t.Fatalf("a refusal was drawn as an enumeration:\n%s", viewText(m))
	}
}

// Every slash verb reaches the same extension method the mouse button
// reaches, with the same params.
func TestVoiceCallSlashCommandsReachCore(t *testing.T) {
	cases := []struct {
		line   string
		method string
	}{
		{"/call start", voiceCallStartMethod},
		{"/call end", voiceCallEndMethod},
		{"/call mute", voiceCallMuteMethod},
		{"/call unmute", voiceCallUnmuteMethod},
		{"/call devices", voiceCallDevicesMethod},
	}
	for _, c := range cases {
		fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
			switch method {
			case voiceCallDevicesMethod:
				return mockDevicesPayload(), nil
			case voiceCallStartMethod:
				return map[string]any{"ok": true, "state": "ringing", "active": true, "call_id": "call-1", "session_id": "chat-main-1", "transport": "mock", "mock": true}, nil
			case voiceCallEndMethod:
				return map[string]any{"ok": true, "state": "ended", "active": false, "reason": "local_stop", "elapsed_ms": float64(9000)}, nil
			case voiceCallMuteMethod:
				return map[string]any{"ok": true, "state": "muted", "active": true, "muted_user": true, "elapsed_ms": float64(5000)}, nil
			case voiceCallUnmuteMethod:
				return map[string]any{"ok": true, "state": "live", "active": true, "muted_user": false, "elapsed_ms": float64(6000)}, nil
			}
			return map[string]any{"ok": true, "state": "idle", "active": false}, nil
		}}
		m := typeSlash(t, voiceModel(t, TierMono, fake), c.line)
		if fake.called(c.method) != 1 || len(fake.calls) != 1 {
			t.Fatalf("%s: core calls = %v, want exactly [%s]", c.line, fake.calls, c.method)
		}
		switch c.method {
		case voiceCallStartMethod:
			if got := fake.params[0]["session_id"]; got != "chat-main-1" {
				t.Fatalf("start params session_id = %v", got)
			}
			if !strings.Contains(viewText(m), "ringing") {
				t.Fatalf("start did not draw ringing:\n%s", viewText(m))
			}
		case voiceCallEndMethod:
			if got := fake.params[0]["reason"]; got != "local_stop" {
				t.Fatalf("end params reason = %v", got)
			}
		case voiceCallMuteMethod:
			if !strings.Contains(viewText(m), "your microphone is off") {
				t.Fatalf("mute did not draw user-muted:\n%s", viewText(m))
			}
		}
	}

	for _, line := range []string{"/call", "/call bogus"} {
		fake := &voiceFake{}
		m := typeSlash(t, voiceModel(t, TierMono, fake), line)
		if len(fake.calls) != 0 {
			t.Fatalf("%s reached the core: %v", line, fake.calls)
		}
		if !strings.Contains(m.err, "usage: /call start|end|mute|unmute|devices") {
			t.Fatalf("%s error = %q", line, m.err)
		}
	}
}

func TestVoiceCallHelpNamesCall(t *testing.T) {
	m := voiceModel(t, TierMono, &voiceFake{})
	msg := m.runSlash("/help")()
	er, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("/help returned %T", msg)
	}
	if !strings.Contains(er.body, "/call start|end|mute|unmute|devices") {
		t.Fatalf("help body does not name /call:\n%s", er.body)
	}
}

// A voice_error event renders the core sentence with the four-field
// anatomy and the cleanup error kept visible.
func TestVoiceCallErrorEventAnatomy(t *testing.T) {
	m := voiceLiveModel(t, TierMono, &voiceFake{})
	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_error", CallID: "call-1", SessionID: "chat-main-1",
		Sentence: liveAudioMissingSentence, CleanupError: "device close failed"})
	st := m.callState()
	if st.state != "error" || st.active {
		t.Fatalf("after voice_error state=%q active=%v", st.state, st.active)
	}
	view := normSpace(viewText(m)) + " " + stripNorm(m)
	for _, want := range []string{"the voice call failed", liveAudioMissingSentence,
		"install the voice extra (sounddevice) into muse-core, then relaunch",
		"the chat was not changed", "cleanup: device close failed"} {
		if !strings.Contains(view, want) {
			t.Fatalf("error frame missing %q:\n%s", want, viewText(m))
		}
	}
}

// Panel switches never kill or freeze a call (design section 10): the
// strip stays drawn and live in a surface panel and back in chats.
func TestVoiceCallPanelSwitchSurvives(t *testing.T) {
	m := voiceLiveModel(t, TierMono, &voiceFake{})
	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_transcript_delta", SessionID: "chat-main-1", ResponseID: "r1", Text: "Still here"})

	m, _ = press(t, m, altKey('d'))
	if !m.callActive() || m.callState().state != "live" {
		t.Fatalf("opening Devices changed the call: %q active=%v", m.callState().state, m.callActive())
	}
	if !strings.Contains(normSpace(viewText(m)), "voice call live") {
		t.Fatalf("strip missing inside the panel:\n%s", viewText(m))
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.panel != string(SurfaceChats) {
		t.Fatalf("Esc left panel %q, want chats", m.panel)
	}
	if !m.callActive() || !strings.Contains(viewText(m), "Still here") {
		t.Fatalf("call or its bubble did not survive the panel round trip:\n%s", viewText(m))
	}
}

// Switching chats ends the call view: bubbles seal, the core is asked to
// end its side once, with the switch named as the reason.
func TestVoiceCallSessionSwitchEndsCall(t *testing.T) {
	endReason := func(fake *voiceFake) {
		fake.handler = func(method string, params map[string]any) (map[string]any, error) {
			reason, _ := params["reason"].(string)
			return map[string]any{"ok": true, "state": "ended", "active": false, "reason": reason, "elapsed_ms": float64(10000)}, nil
		}
	}

	fake := &voiceFake{}
	endReason(fake)
	m := voiceLiveModel(t, TierMono, fake)
	m = feedVoice(t, m, &acp.VoiceEvent{Kind: "voice_caller_activity", SessionID: "chat-main-1", Speaking: boolPtr(true), ElapsedMs: 1000})
	got, cmd := press(t, m, chatLoadedMsg{id: "chat-side-2"})
	got = deliver(t, got, cmd)
	if fake.called(voiceCallEndMethod) != 1 {
		t.Fatalf("chat switch ended the core call %d times, want 1 (%v)", fake.called(voiceCallEndMethod), fake.calls)
	}
	if fake.params[len(fake.params)-1]["reason"] != "chat_loaded" {
		t.Fatalf("end reason = %v, want chat_loaded", fake.params[len(fake.params)-1]["reason"])
	}
	if got.callActive() {
		t.Fatal("call still active after the chat switch")
	}
	if got.callState().state != "ended" || got.callState().reason != "chat_loaded" {
		t.Fatalf("mirror after switch = %q (%q)", got.callState().state, got.callState().reason)
	}
	if got.sessionID != "chat-side-2" {
		t.Fatalf("session = %q, want chat-side-2", got.sessionID)
	}

	fake2 := &voiceFake{}
	endReason(fake2)
	m2 := voiceLiveModel(t, TierMono, fake2)
	got2, cmd2 := press(t, m2, newSessionMsg{sessionID: "chat-new-1"})
	got2 = deliver(t, got2, cmd2)
	if fake2.called(voiceCallEndMethod) != 1 || fake2.params[len(fake2.params)-1]["reason"] != "new_session" {
		t.Fatalf("new session end calls = %v params=%v", fake2.calls, fake2.params)
	}
	if got2.callActive() || got2.callState().reason != "new_session" {
		t.Fatalf("after new session: active=%v reason=%q", got2.callActive(), got2.callState().reason)
	}
}

// Events for another session never reach this chat's transcript.
func TestVoiceCallWrongSessionIgnored(t *testing.T) {
	m := voiceLiveModel(t, TierMono, &voiceFake{})
	// The model-level session guard drops it before applyVoiceEvent.
	got, _ := press(t, m, updateMsg{u: acp.Update{SessionID: "chat-other", Kind: "voice_transcript_delta",
		Voice: &acp.VoiceEvent{Kind: "voice_transcript_delta", SessionID: "chat-other", ResponseID: "r9", Text: "SECRETWORDS"}}})
	if strings.Contains(viewText(got), "SECRETWORDS") {
		t.Fatalf("other-session words reached the frame:\n%s", viewText(got))
	}
	// And the event-level guard drops a delta whose own session differs,
	// even when the envelope session matched.
	got = feedVoice(t, got, &acp.VoiceEvent{Kind: "voice_transcript_delta", SessionID: "chat-other", ResponseID: "r9", Text: "SECRETWORDS"})
	if _, ok := got.callState().museText["r9"]; ok {
		t.Fatal("other-session delta opened a bubble")
	}
}

// The status line carries the call as its own wait kind, with the core
// duration; WaitVoice still means a voice-note upload.
func TestVoiceCallWaitLine(t *testing.T) {
	m := feedVoice(t, voiceModel(t, Tier256, &voiceFake{}), liveEvent(65000))
	w := m.waitNow()
	if w.Kind != WaitCall {
		t.Fatalf("wait kind = %v, want WaitCall", w.Kind)
	}
	if w.Detail != "live" || w.Elapsed != 65*time.Second || !w.Mock {
		t.Fatalf("wait = detail %q elapsed %v mock %v", w.Detail, w.Elapsed, w.Mock)
	}
	line := normSpace(plain(w.Line(m.tokens(), m.glyphsFor(), m.motionFor(), 100)))
	for _, want := range []string{"voice call live", "1:05", "/call end to hang up"} {
		if !strings.Contains(line, want) {
			t.Fatalf("status line missing %q: %q", want, line)
		}
	}

	wv := Wait{Kind: WaitVoice, Count: 4096, Unit: "KiB"}
	voiceLine := normSpace(plain(wv.Line(m.tokens(), m.glyphsFor(), m.motionFor(), 100)))
	if !strings.Contains(voiceLine, "posting voice note") {
		t.Fatalf("WaitVoice changed meaning: %q", voiceLine)
	}
}

// While a call is active the tick polls core state once per repaint
// second, and a failed poll is silent: no notice, no state change.
func TestVoiceCallTickPollsStateSilently(t *testing.T) {
	fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
		return nil, errors.New("core down")
	}}
	m := voiceLiveModel(t, Tier256, fake)
	base := time.Unix(1700000000, 0)
	cur := base
	m.now = func() time.Time { return cur }
	m.motion = m.motion.With(SignalPulse, SignalClock)

	got, _ := press(t, m, turnTickMsg{})
	cur = base.Add(1100 * time.Millisecond)
	got, cmd := press(t, got, turnTickMsg{})
	got = deliver(t, got, cmd)
	if fake.called(voiceCallStateMethod) == 0 {
		t.Fatalf("tick never polled state; calls=%v", fake.calls)
	}
	if strings.Contains(plain(got.notice), "core down") {
		t.Fatalf("failed poll spammed the notice row: %q", got.notice)
	}
	if got.callState().state != "live" || !got.callActive() {
		t.Fatalf("failed poll changed the call: %q active=%v", got.callState().state, got.callActive())
	}
}

// Mouse parity: every strip button is a region with a keyboard path, and
// clicking it sends exactly what the slash command sends.
func TestVoiceCallMouseParityAndClicks(t *testing.T) {
	for _, kind := range []RegionKind{RegionCallStart, RegionCallEnd, RegionCallMute, RegionCallDevices} {
		path, ok := clickKeyPaths[kind]
		if !ok || !strings.Contains(path, "/call ") {
			t.Fatalf("region kind %d has no /call keyboard path (%q, %v)", kind, path, ok)
		}
	}
	if p := clickKeyPaths[RegionCallMute]; !strings.Contains(p, "/call mute") || !strings.Contains(p, "/call unmute") {
		t.Fatalf("mute path must name both verbs: %q", p)
	}

	click := func(t *testing.T, m Model, kind RegionKind, id string) Model {
		t.Helper()
		reg := mustRegion(t, m, kind, id)
		x, y := regionCentre(reg)
		got, cmd := press(t, m, clickAt(x, y))
		return deliver(t, got, cmd)
	}

	fake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
		switch method {
		case voiceCallStartMethod:
			return map[string]any{"ok": true, "state": "live", "active": true, "call_id": "call-1", "session_id": "chat-main-1", "transport": "mock", "mock": true, "elapsed_ms": float64(1000)}, nil
		case voiceCallMuteMethod:
			return map[string]any{"ok": true, "state": "muted", "active": true, "muted_user": true, "elapsed_ms": float64(5000)}, nil
		case voiceCallUnmuteMethod:
			return map[string]any{"ok": true, "state": "live", "active": true, "muted_user": false, "elapsed_ms": float64(6000)}, nil
		case voiceCallEndMethod:
			return map[string]any{"ok": true, "state": "ended", "active": false, "reason": "local_stop", "elapsed_ms": float64(9000)}, nil
		case voiceCallDevicesMethod:
			return mockDevicesPayload(), nil
		}
		return map[string]any{"ok": true, "state": "idle", "active": false}, nil
	}}

	m := voiceModel(t, TierMono, fake)
	m = click(t, m, RegionCallStart, "start")
	if fake.called(voiceCallStartMethod) != 1 || !m.callActive() {
		t.Fatalf("start click: calls=%v state=%q", fake.calls, m.callState().state)
	}
	m = click(t, m, RegionCallMute, "mute")
	if fake.called(voiceCallMuteMethod) != 1 {
		t.Fatalf("mute click: calls=%v", fake.calls)
	}
	if !strings.Contains(viewText(m), "your microphone is off") || !strings.Contains(viewText(m), "[Unmute]") {
		t.Fatalf("mute click did not draw user-muted:\n%s", viewText(m))
	}
	m = click(t, m, RegionCallMute, "mute")
	if fake.called(voiceCallUnmuteMethod) != 1 {
		t.Fatalf("unmute click: calls=%v", fake.calls)
	}
	m = click(t, m, RegionCallDevices, "devices")
	if fake.called(voiceCallDevicesMethod) != 1 {
		t.Fatalf("devices click: calls=%v", fake.calls)
	}
	m = click(t, m, RegionCallEnd, "end")
	if fake.called(voiceCallEndMethod) != 1 || m.callActive() {
		t.Fatalf("end click: calls=%v active=%v", fake.calls, m.callActive())
	}
	if !strings.Contains(viewText(m), "ended (local_stop)") {
		t.Fatalf("end click did not draw ended:\n%s", viewText(m))
	}
}

// Reduced motion freezes the pulse marker but never the state words; the
// same ticks move the marker again when motion is allowed.
func TestVoiceCallReducedMotionFreezesMarkerNotText(t *testing.T) {
	stripMarker := func(t *testing.T, m Model) string {
		t.Helper()
		text, _, h := m.callStripFrame(70)
		if h == 0 {
			t.Fatal("no strip drawn")
		}
		fields := strings.Fields(plain(text))
		if len(fields) == 0 {
			t.Fatalf("empty strip %q", plain(text))
		}
		return fields[0]
	}
	tickAt := func(t *testing.T, m Model, base time.Time, at time.Duration) Model {
		t.Helper()
		m.now = func() time.Time { return base.Add(at) }
		got, _ := press(t, m, turnTickMsg{})
		return got
	}
	base := time.Unix(1700000000, 0)

	reduced := voiceLiveModel(t, Tier256, &voiceFake{})
	reduced.motion = NewMotion(Tier256, true)
	reduced = tickAt(t, reduced, base, 0)
	first := stripMarker(t, reduced)
	reduced = tickAt(t, reduced, base, 2*time.Second)
	if got := stripMarker(t, reduced); got != first {
		t.Fatalf("reduced marker moved: %q then %q", first, got)
	}
	if !strings.Contains(normSpace(viewText(reduced)), "voice call live") {
		t.Fatalf("reduced frame lost its state words:\n%s", viewText(reduced))
	}

	free := voiceLiveModel(t, Tier256, &voiceFake{})
	free.motion = NewMotion(Tier256, false)
	free = tickAt(t, free, base, 0)
	firstFree := stripMarker(t, free)
	free = tickAt(t, free, base, 500*time.Millisecond)
	if got := stripMarker(t, free); got == firstFree {
		t.Fatalf("marker did not move under full motion: %q", got)
	}
}

// Golden frames per state, at every tier, beside the existing shell
// goldens. The live frame carries one sealed Muse bubble and one sealed
// caller placeholder, so the transcript feed is in the recording too.
func TestGoldenVoiceCallStatesInTheShell(t *testing.T) {
	for _, tier := range allTiers {
		ringing := feedVoice(t, voiceModel(t, tier, &voiceFake{}),
			&acp.VoiceEvent{Kind: "voice_state", State: "ringing", CallID: "call-1", SessionID: "chat-main-1", Transport: "mock", Mock: true})
		frame(t, tier, 100, "shell-voice-ringing", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(ringing.View())) })

		idle := voiceModel(t, tier, &voiceFake{})
		frame(t, tier, 100, "shell-voice-idle", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(idle.View())) })

		connecting := feedVoice(t, voiceModel(t, tier, &voiceFake{}),
			&acp.VoiceEvent{Kind: "voice_state", State: "connecting", CallID: "call-1", SessionID: "chat-main-1", Transport: "mock", Mock: true, ElapsedMs: 12000})
		frame(t, tier, 100, "shell-voice-connecting", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(connecting.View())) })

		live := voiceLiveModel(t, tier, &voiceFake{})
		live = feedVoice(t, live, &acp.VoiceEvent{Kind: "voice_transcript_delta", SessionID: "chat-main-1", ResponseID: "r1", Text: "Hello from the call."})
		live = feedVoice(t, live, &acp.VoiceEvent{Kind: "voice_transcript_done", SessionID: "chat-main-1", ResponseID: "r1", Text: "Hello from the call."})
		live = feedVoice(t, live, &acp.VoiceEvent{Kind: "voice_caller_activity", SessionID: "chat-main-1", Speaking: boolPtr(true), ElapsedMs: 1000})
		live = feedVoice(t, live, &acp.VoiceEvent{Kind: "voice_caller_activity", SessionID: "chat-main-1", Speaking: boolPtr(false), ElapsedMs: 3000})
		live = feedVoice(t, live, liveEvent(65000))
		frame(t, tier, 100, "shell-voice-live", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(live.View())) })

		muted := feedVoice(t, voiceLiveModel(t, tier, &voiceFake{}),
			&acp.VoiceEvent{Kind: "voice_state", State: "muted", CallID: "call-1", SessionID: "chat-main-1", ElapsedMs: 30000, MutedUser: boolPtr(true)})
		frame(t, tier, 100, "shell-voice-muted", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(muted.View())) })

		ended := feedVoice(t, voiceLiveModel(t, tier, &voiceFake{}),
			&acp.VoiceEvent{Kind: "voice_state", State: "ended", CallID: "call-1", SessionID: "chat-main-1", ElapsedMs: 90000, Reason: "remote_end"})
		frame(t, tier, 100, "shell-voice-ended", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(ended.View())) })

		failed := feedVoice(t, voiceLiveModel(t, tier, &voiceFake{}),
			&acp.VoiceEvent{Kind: "voice_error", CallID: "call-1", SessionID: "chat-main-1", Sentence: "no microphone is available", CleanupError: "cleanup failed"})
		frame(t, tier, 100, "shell-voice-error", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(failed.View())) })

		devFake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
			return mockDevicesPayload(), nil
		}}
		devices := typeSlash(t, voiceModel(t, tier, devFake), "/call devices")
		frame(t, tier, 100, "shell-voice-devices", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(devices.View())) })

		gapFake := &voiceFake{handler: func(method string, params map[string]any) (map[string]any, error) {
			return map[string]any{"ok": false, "unsupported": true, "sentence": voiceGapSentence, "transport": "service"}, nil
		}}
		gap := typeSlash(t, voiceModel(t, tier, gapFake), "/call start")
		frame(t, tier, 100, "shell-voice-gap", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(gap.View())) })
	}
}
