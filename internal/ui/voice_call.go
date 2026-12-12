package ui

// Live voice calls (swarm-rcmc.2): the TUI half of docs/design/voice-calls.md.
//
// The core owns the call: pairing, the private direct Link session, the SDK
// VoiceCall, LiveAudio, the state machine and teardown (muse_core.voice). This
// file owns only the mirror: call state, the /call slash commands, the call
// strip above the composer, devices rendering, and the transcript-to-bubble
// feed. The TUI never opens an audio device and never reads pairing state;
// every fact here arrived as an extension reply or a voice session update.
//
// Honesty rules, enforced here rather than by the core:
//
//   - live is drawn only when the core says live; ringing and connecting pulse
//     on the one motion engine and never claim progress the core has not sent;
//   - durations render from core elapsed_ms counters, never this model clock;
//   - only Muse words become transcript text. Caller side is activity plus
//     voiced duration only (D2/G2): no caller words exist to draw, so none are
//     invented;
//   - user mute and provider hold (Muse speaking) are distinct labels;
//   - every failure renders through the Notice anatomy: what failed, why,
//     what to do, and what was not changed;
//   - panel switches never touch call state (design section 10); switching
//     chats or sessions ends the call view, because transcripts belong to a
//     session.
//
// Controls are slash-first (D5): /call start, end, mute, unmute, devices. No
// new chord is bound, so the wizard screenKeyTable needs no row: the audit is
// that the strip buttons dispatch through the same runCallCmd the slash path
// uses, and callCommandTable below names the typed commands the copy may
// point at. No wake word anywhere (D6).

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// Voice-call extension methods, with the leading underscore the ACP router
// expects (sendFunc sends them verbatim).
const (
	voiceCallStartMethod   = "_ai.apothic/muse/link/voice-call/start"
	voiceCallEndMethod     = "_ai.apothic/muse/link/voice-call/end"
	voiceCallMuteMethod    = "_ai.apothic/muse/link/voice-call/mute"
	voiceCallUnmuteMethod  = "_ai.apothic/muse/link/voice-call/unmute"
	voiceCallDevicesMethod = "_ai.apothic/muse/link/voice-call/devices"
	voiceCallStateMethod   = "_ai.apothic/muse/link/voice-call/state"
)

// callCommandTable is the audited set of typed commands the call copy may
// name. It is data like the wizard table: a future sentence that points at a
// command outside this list is a lie the tests can catch.
var callCommandTable = []string{
	"/call start", "/call end", "/call mute", "/call unmute", "/call devices",
}

// voiceResultMsg carries one finished /call extension round trip. It is the
// typed seam between the command builders and Update, like extResultMsg.
type voiceResultMsg struct {
	action string
	out    map[string]any
	err    error
}

// voiceDevice is one enumerated audio device as the core reported it.
type voiceDevice struct {
	index    int
	name     string
	channels int
	rate     float64
}

// voiceDevices is the last /call devices answer, kept so the strip can keep
// showing device facts (and the enumeration failure sentence) while idle.
type voiceDevices struct {
	ok        bool
	sentence  string
	selection string
	inputs    []voiceDevice
	outputs   []voiceDevice
	defIn     int
	defOut    int
	hasDefIn  bool
	hasDefOut bool
	mock      bool
}

// voiceCallState is the TUI mirror of the core driver. The core is the only
// writer of transitions; this struct only records what it reported.
type voiceCallState struct {
	state        string // effective core state: idle, ringing, connecting, live, muted, ended, error
	phase        string // raw call_phase when the core sends one
	callID       string
	sessionID    string
	transport    string
	elapsedMs    int64
	mutedUser    bool
	providerHeld bool
	reason       string
	sentence     string
	cleanupError string
	mock         bool
	active       bool

	devicesOpen bool
	devices     *voiceDevices

	// Transcript feed bookkeeping. openMuse maps a response id to the
	// transcript message index its in-progress bubble occupies; sealed
	// holds finished response ids so a late delta cannot reopen one.
	openMuse    map[string]int
	museText    map[string]string
	sealed      map[string]bool
	callerIdx   int
	callerStart int64
}

func newVoiceCallState() *voiceCallState {
	return &voiceCallState{
		state: "idle", callerIdx: -1,
		openMuse: map[string]int{}, museText: map[string]string{},
		sealed: map[string]bool{},
	}
}

// callActive reports whether a call is up, by the core state only.
func (m Model) callActive() bool { return m.call != nil && m.call.active }

func (m Model) callState() *voiceCallState {
	if m.call == nil {
		return newVoiceCallState()
	}
	return m.call
}

// label is the strip word for the current state. User mute and provider
// hold stay distinct sentences (design section 6).
func (c *voiceCallState) label() string {
	switch c.state {
	case "ringing":
		return "ringing"
	case "connecting":
		return "connecting"
	case voiceStateLiveWord:
		return voiceStateLiveWord
	case "muted":
		if c.mutedUser {
			return "muted - your microphone is off"
		}
		if c.providerHeld {
			return "Muse is speaking"
		}
		return "muted"
	case "ended":
		if c.reason != "" {
			return "ended (" + c.reason + ")"
		}
		return "ended"
	case "error":
		return "failed"
	default:
		if c.sentence != "" {
			return "unavailable"
		}
		return "idle"
	}
}

// shortLabel is label() for the status line, kept short enough for one row.
func (c *voiceCallState) shortLabel() string {
	switch c.state {
	case "muted":
		if c.mutedUser {
			return "muted-user"
		}
		if c.providerHeld {
			return "muted-provider"
		}
		return "muted"
	default:
		return c.label()
	}
}

// visible reports whether the strip is drawn. It always is: idle shows
// Start call (design section 4), ringing/connecting/live/muted carry the
// controls, and ended/error keep the outcome on screen instead of
// silently dropping it. A nil state is the only hidden case.
func (c *voiceCallState) visible() bool {
	return c != nil
}

func callDurationText(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := int(ms / 1000)
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// -- /call commands --------------------------------------------------------

// runCallCmd is the /call entry point. It works from any panel because it
// lives on Model, not on a surface (design section 5).
func (m Model) runCallCmd(args []string) tea.Cmd {
	if len(args) == 0 {
		return func() tea.Msg {
			return errMsg{fmt.Errorf("usage: /call start|end|mute|unmute|devices")}
		}
	}
	switch strings.ToLower(args[0]) {
	case "start":
		params := map[string]any{}
		if m.sessionID != "" {
			params["session_id"] = m.sessionID
		}
		return voiceCallCmd(m.sender(), "start", voiceCallStartMethod, params)
	case "end":
		return voiceCallCmd(m.sender(), "end", voiceCallEndMethod,
			map[string]any{"reason": "local_stop"})
	case "mute":
		return voiceCallCmd(m.sender(), "mute", voiceCallMuteMethod, nil)
	case "unmute":
		return voiceCallCmd(m.sender(), "unmute", voiceCallUnmuteMethod, nil)
	case "devices":
		return voiceCallCmd(m.sender(), "devices", voiceCallDevicesMethod, nil)
	case "state":
		// Internal refresh: the tick polls this while a call is active so
		// the duration keeps moving on core counters between events. It is
		// deliberately not in the usage line or the help text.
		return voiceCallCmd(m.sender(), "state", voiceCallStateMethod, nil)
	default:
		return func() tea.Msg {
			return errMsg{fmt.Errorf("usage: /call start|end|mute|unmute|devices")}
		}
	}
}

// voiceCallCmd sends one voice-call extension and returns its typed result.
// A nil sender (a hand-built model) is a sentence, not a panic.
func voiceCallCmd(send sendFunc, action, method string, params map[string]any) tea.Cmd {
	return func() tea.Msg {
		if send == nil {
			return voiceResultMsg{action: action,
				err: fmt.Errorf("no muse-core client is connected")}
		}
		out, err := send(method, params)
		return voiceResultMsg{action: action, out: out, err: err}
	}
}

// -- applying core answers ---------------------------------------------------

func strOf(out map[string]any, key string) string {
	if out == nil {
		return ""
	}
	s, _ := out[key].(string)
	return s
}

func boolOf(out map[string]any, key string) (bool, bool) {
	if out == nil {
		return false, false
	}
	b, ok := out[key].(bool)
	return b, ok
}

func int64Of(out map[string]any, key string) int64 {
	if out == nil {
		return 0
	}
	switch n := out[key].(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	}
	return 0
}

// remedyFor maps a core sentence to the one next action the Notice anatomy
// names. It only classifies what the core already said; it invents no fact.
func remedyFor(sentence string) string {
	switch {
	case strings.Contains(sentence, "already active"):
		return "hang up first with /call end"
	case strings.Contains(sentence, "direct Link") || strings.Contains(sentence, "673") ||
		strings.Contains(sentence, "service socket"):
		return "use the direct Link transport for calls"
	case strings.Contains(sentence, "sounddevice") || strings.Contains(sentence, "voice extra") ||
		strings.Contains(sentence, "PortAudio"):
		return "install the voice extra (sounddevice) into muse-core, then relaunch"
	case strings.Contains(sentence, "not paired") || strings.Contains(sentence, "musegadget pair"):
		return "pair the gadget with musegadget pair, then relaunch"
	case strings.Contains(sentence, "microphone"):
		return "connect a microphone or choose the OS default input, then /call devices"
	case strings.Contains(sentence, "speaker"):
		return "connect a speaker or choose the OS default output, then /call devices"
	case strings.Contains(sentence, "device lookup") || strings.Contains(sentence, "Muse device"):
		return "check the paired device is reachable, then try again"
	case strings.Contains(sentence, "did not become ready"):
		return "check the gadget is awake and paired, then try again"
	case strings.Contains(sentence, "permission") || strings.Contains(sentence, "not readable"):
		return "approve the launch repair, then relaunch"
	default:
		return "try again; /call devices names what the core can see"
	}
}

// voiceNotice builds and validates one failure Notice, then renders it as
// the plain one-paragraph anatomy the strip and the notice row draw.
func (m Model) voiceNoticePlain(what, why, do, kept string) string {
	n := Notice{Class: NoticeFailure, What: what, Why: why, Do: do, Kept: kept}
	parts := []string{what}
	for _, p := range []string{why, do, kept} {
		if strings.TrimSpace(p) != "" {
			parts = append(parts, p)
		}
	}
	if err := n.Validate(); err != nil {
		// A half-anatomy must never be drawn; the sentence alone is the
		// honest fallback and the validation failure stays a test failure.
		return what
	}
	return strings.Join(parts, " "+m.glyphsFor().Text(GlyphSep)+" ")
}

// applyPayload folds one core state-shaped reply (state, start, mute, end)
// into the mirror. Seal-on-end/error lives here so every path that learns a
// call finished seals bubbles the same way.
func (m *Model) applyPayload(out map[string]any) {
	c := m.callState()
	m.call = c
	if out == nil {
		return
	}
	wasActive := c.active
	if v := strOf(out, "state"); v != "" {
		c.state = v
	}
	if v := strOf(out, "call_phase"); v != "" {
		c.phase = v
	}
	if v := strOf(out, "call_id"); v != "" {
		c.callID = v
	}
	if v := strOf(out, "session_id"); v != "" {
		c.sessionID = v
	}
	if v := strOf(out, "transport"); v != "" {
		c.transport = v
	}
	if v, ok := out["elapsed_ms"]; ok && v != nil {
		c.elapsedMs = int64Of(out, "elapsed_ms")
	}
	if v, ok := boolOf(out, "muted_user"); ok {
		c.mutedUser = v
	}
	if v, ok := boolOf(out, "provider_held"); ok {
		c.providerHeld = v
	}
	if v := strOf(out, "reason"); v != "" {
		c.reason = v
	}
	if v := strOf(out, "sentence"); v != "" {
		c.sentence = v
	}
	if v := strOf(out, "cleanup_error"); v != "" {
		c.cleanupError = v
	}
	if v, ok := boolOf(out, "mock"); ok && v {
		c.mock = true
	}
	if v, ok := boolOf(out, "active"); ok {
		c.active = v
	} else {
		switch c.state {
		case "ringing", "connecting", voiceStateLiveWord, "muted":
			c.active = true
		default:
			c.active = false
		}
	}
	if c.state == "ringing" && wasActive == false && c.sentence != "" && c.reason == "" {
		// A fresh accepted start clears a stale failure sentence.
		c.sentence = ""
	}
	if wasActive && !c.active && (c.state == "ended" || c.state == "error") {
		m.sealCallBubbles(c.reason)
	}
}

// applyVoiceResult folds one /call round trip into the model.
func (m *Model) applyVoiceResult(msg voiceResultMsg) {
	c := m.callState()
	m.call = c
	if msg.err != nil {
		if msg.action == "state" {
			return // the tick poll must stay silent; the strip keeps its last core state
		}
		c.sentence = msg.err.Error()
		m.setNotice(m.voiceNoticePlain(
			"the call command did not reach muse-core",
			oneLine(msg.err.Error()),
			"restart muse-core, then try the call again",
			"no call was started or changed"))
		return
	}
	out := msg.out
	if ok, present := boolOf(out, "ok"); present && !ok {
		sentence := strOf(out, "sentence")
		if sentence == "" {
			sentence = strOf(out, "error")
		}
		if sentence == "" {
			sentence = "muse-core refused the call command"
		}
		if msg.action == "devices" {
			c.devices = &voiceDevices{ok: false, sentence: sentence}
			c.devicesOpen = true
		}
		if msg.action == "state" {
			return
		}
		if op, _ := boolOf(out, "unsupported"); op ||
			strings.Contains(sentence, "direct Link") || strings.Contains(sentence, "673") {
			// Service transport (or any gap answer): render the sentence,
			// draw no call. State stays idle; the strip shows only the
			// unavailable anatomy until the next command.
			if msg.action == "start" {
				c.state = "idle"
				c.active = false
			}
			c.sentence = sentence
			m.setNotice(m.voiceNoticePlain(
				"voice calls are not available on this transport",
				sentence, remedyFor(sentence), "no call was started"))
			return
		}
		if strings.Contains(sentence, "already active") {
			m.applyPayload(out) // mirror the active call the refusal names
			m.setNotice(m.voiceNoticePlain(
				"a voice call is already active", sentence,
				remedyFor(sentence), "the active call was not changed"))
			return
		}
		if msg.action == "start" {
			c.state = "error"
			c.active = false
			c.sentence = sentence
		}
		m.setNotice(m.voiceNoticePlain(
			"the call command failed", sentence, remedyFor(sentence),
			"the chat was not changed"))
		return
	}
	switch msg.action {
	case "devices":
		c.devices = parseVoiceDevices(out)
		c.devicesOpen = true
		if c.devices != nil && c.devices.sentence != "" && !c.devices.ok && c.state == "idle" {
			c.sentence = c.devices.sentence
		}
	default:
		m.applyPayload(out)
		if msg.action == "start" {
			c.sentence = ""
			m.setNotice("")
		}
	}
}

func parseVoiceDevices(out map[string]any) *voiceDevices {
	d := &voiceDevices{sentence: strOf(out, "sentence"),
		selection: strOf(out, "selection")}
	if ok, present := boolOf(out, "ok"); present {
		d.ok = ok
	}
	if v, present := boolOf(out, "mock"); present && v {
		d.mock = true
	}
	parseList := func(key string) []voiceDevice {
		raw, _ := out["devices"].(map[string]any)
		if raw == nil {
			return nil
		}
		items, _ := raw[key].([]any)
		var got []voiceDevice
		for i, item := range items {
			dev, _ := item.(map[string]any)
			if dev == nil {
				continue
			}
			name, _ := dev["name"].(string)
			if name == "" {
				name = fmt.Sprintf("device %d", i)
			}
			got = append(got, voiceDevice{
				index: int(int64Of(dev, "index")), name: name,
				channels: int(int64Of(dev, "max_input_channels") +
					int64Of(dev, "max_output_channels")),
				rate: float64(int64Of(dev, "default_samplerate")),
			})
		}
		return got
	}
	d.inputs = parseList("input")
	d.outputs = parseList("output")
	if v, ok := out["default_input"]; ok && v != nil {
		d.hasDefIn = true
		d.defIn = int(int64Of(out, "default_input"))
	}
	if v, ok := out["default_output"]; ok && v != nil {
		d.hasDefOut = true
		d.defOut = int(int64Of(out, "default_output"))
	}
	return d
}

// -- voice session updates ---------------------------------------------------

// applyVoiceEvent folds one forwarded core event into the mirror and the
// transcript. It runs inside Update, so index writes reach the rendered
// model (the seambound value-copy rule).
func (m *Model) applyVoiceEvent(ev *acp.VoiceEvent) {
	if ev == nil {
		return
	}
	c := m.callState()
	m.call = c
	if ev.CallID != "" {
		c.callID = ev.CallID
	}
	if ev.SessionID != "" {
		c.sessionID = ev.SessionID
	}
	if ev.Transport != "" {
		c.transport = ev.Transport
	}
	if ev.Mock {
		c.mock = true
	}
	if ev.ElapsedMs != 0 || ev.Kind == "voice_state" || ev.Kind == "voice_error" {
		c.elapsedMs = ev.ElapsedMs
	}
	if ev.MutedUser != nil {
		c.mutedUser = *ev.MutedUser
	}
	if ev.ProviderHeld != nil {
		c.providerHeld = *ev.ProviderHeld
	}
	sameSession := ev.SessionID == "" || m.sessionID == "" || ev.SessionID == m.sessionID
	switch ev.Kind {
	case "voice_state":
		if ev.State != "" {
			c.state = ev.State
		}
		if ev.CallPhase != "" {
			c.phase = ev.CallPhase
		}
		if ev.Reason != "" {
			c.reason = ev.Reason
		}
		if ev.Sentence != "" {
			c.sentence = ev.Sentence
		}
		if ev.CleanupError != "" {
			c.cleanupError = ev.CleanupError
		}
		switch c.state {
		case "ringing", "connecting", voiceStateLiveWord, "muted":
			c.active = true
			if c.state == "ringing" {
				c.sentence = ""
			}
		case "ended":
			c.active = false
			if sameSession {
				m.sealCallBubbles(c.reason)
			}
		case "error":
			c.active = false
			if sameSession {
				m.sealCallBubbles(c.reason)
			}
		}
	case "voice_error":
		c.state = "error"
		c.active = false
		if ev.Reason != "" {
			c.reason = ev.Reason
		}
		if ev.Sentence != "" {
			c.sentence = ev.Sentence
		}
		if ev.CleanupError != "" {
			c.cleanupError = ev.CleanupError
		}
		if sameSession {
			m.sealCallBubbles(c.reason)
		}
	case "voice_transcript_delta":
		if sameSession {
			m.appendCallDelta(ev)
		}
	case "voice_transcript_done":
		if sameSession {
			m.sealCallDelta(ev)
		}
	case "voice_caller_activity":
		if ev.Speaking != nil && sameSession {
			m.applyCallerActivity(*ev.Speaking, ev.ElapsedMs)
		}
	}
}

func (m *Model) callBubble(who, body, meta string, streaming bool) string {
	return strings.Join(Bubble{Who: who, Body: body, Meta: meta,
		Streaming: streaming}.Lines(m.tokens(), m.glyphsFor(),
		m.motionFor(), m.contentWidthOr(0)), "\n")
}

func (m *Model) callMeta() string {
	c := m.callState()
	meta := "voice call"
	if c.mock || c.transport == "mock" {
		meta += " - mock"
	}
	return meta
}

func (m *Model) appendCallDelta(ev *acp.VoiceEvent) {
	c := m.callState()
	key := ev.ResponseID
	if key == "" {
		key = "call-" + c.callID
	}
	if c.sealed[key] {
		return // a late delta never reopens a sealed bubble
	}
	c.museText[key] += ev.Text
	line := m.callBubble("Muse", c.museText[key], m.callMeta(), true)
	if idx, ok := c.openMuse[key]; ok && idx >= 0 && idx < len(m.messages) {
		m.messages[idx] = line
		return
	}
	m.messages = append(m.messages, line)
	c.openMuse[key] = len(m.messages) - 1
}

func (m *Model) sealCallDelta(ev *acp.VoiceEvent) {
	c := m.callState()
	key := ev.ResponseID
	if key == "" {
		key = "call-" + c.callID
	}
	if ev.Text != "" {
		c.museText[key] = ev.Text
	}
	text := c.museText[key]
	if text == "" {
		text = ev.Text
	}
	line := m.callBubble("Muse", text, m.callMeta(), false)
	if idx, ok := c.openMuse[key]; ok && idx >= 0 && idx < len(m.messages) {
		m.messages[idx] = line
	} else if text != "" {
		m.messages = append(m.messages, line)
		c.openMuse[key] = len(m.messages) - 1
	}
	delete(c.openMuse, key)
	c.sealed[key] = true
}

// applyCallerActivity draws the caller side as activity only (D2). Speech
// opens a placeholder bubble; silence finalizes it with the voiced
// duration from core counters. No words are ever shown for the caller.
func (m *Model) applyCallerActivity(speaking bool, elapsedMs int64) {
	c := m.callState()
	if speaking {
		if c.callerIdx < 0 {
			c.callerStart = elapsedMs
			line := m.callBubble("you",
				"speaking - no transcript yet",
				"caller audio - words are not transcribed in v1", false)
			m.messages = append(m.messages, line)
			c.callerIdx = len(m.messages) - 1
			return
		}
		voiced := elapsedMs - c.callerStart
		if voiced < 0 {
			voiced = 0
		}
		if c.callerIdx < len(m.messages) {
			m.messages[c.callerIdx] = m.callBubble("you",
				fmt.Sprintf("speaking for %s - no transcript yet",
					callDurationText(voiced)),
				"caller audio - words are not transcribed in v1", false)
		}
		return
	}
	if c.callerIdx >= 0 && c.callerIdx < len(m.messages) {
		voiced := elapsedMs - c.callerStart
		if voiced < 0 {
			voiced = 0
		}
		m.messages[c.callerIdx] = m.callBubble("you",
			fmt.Sprintf("spoke for %s - no transcript in v1",
				callDurationText(voiced)),
			"caller audio - words are not transcribed in v1", false)
	}
	c.callerIdx = -1
}

// sealCallBubbles finalizes every open call bubble in place. Called on
// ended/error transitions and on session switch (design section 10).
func (m *Model) sealCallBubbles(reason string) {
	c := m.callState()
	for key, idx := range c.openMuse {
		if idx >= 0 && idx < len(m.messages) {
			m.messages[idx] = m.callBubble("Muse", c.museText[key],
				m.callMeta(), false)
		}
		c.sealed[key] = true
	}
	c.openMuse = map[string]int{}
	if c.callerIdx >= 0 && c.callerIdx < len(m.messages) {
		voiced := c.elapsedMs - c.callerStart
		if voiced < 0 {
			voiced = 0
		}
		tail := "call ended - no transcript in v1"
		if reason != "" {
			tail = "call ended (" + reason + ") - no transcript in v1"
		}
		m.messages[c.callerIdx] = m.callBubble("you", tail,
			"caller audio - words are not transcribed in v1", false)
		_ = voiced
	}
	c.callerIdx = -1
}

// endCallViewCmd ends the call view on a session switch: seal bubbles,
// mirror an ended state locally, and ask the core to end its side too
// (idempotent there). Returns nil when no call is active.
func (m *Model) endCallViewCmd(reason string) tea.Cmd {
	if !m.callActive() {
		return nil
	}
	c := m.callState()
	wasSession := c.sessionID
	m.sealCallBubbles(reason)
	c.state = "ended"
	c.reason = reason
	c.active = false
	_ = wasSession
	return voiceCallCmd(m.sender(), "end", voiceCallEndMethod,
		map[string]any{"reason": reason})
}

// -- the call strip ----------------------------------------------------------

type voiceStripHit struct {
	row  int
	x, w int
	kind RegionKind
	id   string
}

// callStripFrame renders the strip for composeFrame: the text block plus the
// button hit tiles relative to the conversation pane. Empty when the strip
// has nothing to say.
func (m Model) callStripFrame(convW int) (string, []voiceStripHit, int) {
	c := m.callState()
	if !c.visible() {
		return "", nil, 0
	}
	lines, hits := m.callStripLines(convW)
	if len(lines) == 0 {
		return "", nil, 0
	}
	return renderBlock(lines, convW, len(lines), m.paneStyle()), hits, len(lines)
}

// callStripForPane is callStripFrame bounded by the pane it must fit in.
// A tiny pane has no rows to spare: the conversation pane needs its seven
// fixed rows (two header lines, the notice row, the composer box and the
// control line) plus at least one viewport row, so an idle strip there
// would push the composer control off the bottom (swarm-rcmc.2 full-suite
// findings). The slash commands still work from any panel; only the drawn
// strip waits for a pane tall enough to hold it honestly. A surface pane
// needs just one body row above the strip.
func (m Model) callStripForPane(convW, paneH int, surface bool) (string, []voiceStripHit, int) {
	text, hits, stripH := m.callStripFrame(convW)
	if stripH == 0 {
		return text, hits, 0
	}
	minPane := stripH + 1
	if !surface {
		minPane = stripH + 8
	}
	if paneH < minPane {
		return "", nil, 0
	}
	return text, hits, stripH
}

func (m Model) callStripLines(convW int) ([]line, []voiceStripHit) {
	c := m.callState()
	g := m.glyphsFor()
	mo := m.motionFor()
	var marker string
	switch {
	case c.state == "ringing" || c.state == "connecting" || c.state == voiceStateLiveWord:
		marker = mo.Pulse(g)
	case c.state == "muted":
		marker = g.Text(GlyphWorkingHollow)
	case c.state == "ended":
		marker = g.Text(GlyphVerified)
	case c.state == "error" || (c.state == "idle" && c.sentence != ""):
		marker = g.Text(GlyphFailed)
	default:
		marker = g.Text(GlyphNone)
	}
	buttons := []struct {
		text, id string
		kind     RegionKind
	}{
		{"[Start call]", "start", RegionCallStart},
	}
	if c.active {
		buttons = buttons[:0]
		muteLabel := "[Mute]"
		if c.mutedUser {
			muteLabel = "[Unmute]"
		}
		buttons = []struct {
			text, id string
			kind     RegionKind
		}{
			{"[End]", "end", RegionCallEnd},
			{muteLabel, "mute", RegionCallMute},
		}
	}
	buttons = append(buttons, struct {
		text, id string
		kind     RegionKind
	}{
		"[Devices]", "devices", RegionCallDevices})
	head := marker + " voice call " + c.label()
	if c.state != "idle" || c.elapsedMs > 0 {
		head += " " + callDurationText(c.elapsedMs)
	}
	// Buttons ride their own row under the head: a muted head plus its
	// buttons plus the mock tag overflows a narrow pane on one line and
	// the last button truncates away, which would drop a control the
	// mouse test promises (swarm-rcmc.2). Hits therefore sit on row 1.
	var plainButtons string
	for i, b := range buttons {
		if i > 0 {
			plainButtons += " "
		}
		plainButtons += b.text
	}
	var hits []voiceStripHit
	for _, b := range buttons {
		i := strings.Index(plainButtons, b.text)
		if i < 0 {
			continue
		}
		// Width in cells: the buttons line is ASCII, so byte-to-cell
		// mapping holds for the offsets. Keep the measurement honest
		// with the visible width helper instead of assuming it.
		x := visibleWidth(plainButtons[:i])
		hits = append(hits, voiceStripHit{row: 1, x: x,
			w: visibleWidth(b.text), kind: b.kind, id: b.id})
	}
	if c.mock || c.transport == "mock" {
		plainButtons += " " + g.Text(GlyphMock) + " mock"
	}
	out := []line{{text: head}, {text: plainButtons}}
	if c.state == "error" || (c.state == "idle" && c.sentence != "") {
		what := "the voice call failed"
		if c.state == "idle" {
			what = "voice calls are not available on this transport"
		}
		kept := "the chat was not changed"
		if c.state == "idle" {
			kept = "no call was started"
		}
		anatomy := m.voiceNoticePlain(what, c.sentence, remedyFor(c.sentence), kept)
		if c.cleanupError != "" {
			anatomy += " " + g.Text(GlyphSep) + " cleanup: " + c.cleanupError
		}
		for _, row := range strings.Split(WrapBody(anatomy, ContentWidth(max(convW, 1))), "\n") {
			out = append(out, line{text: row})
		}
	}
	if c.devicesOpen {
		out = append(out, m.callDeviceLines(convW)...)
	}
	return out, hits
}

func visibleWidth(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

func (m Model) callDeviceLines(convW int) []line {
	c := m.callState()
	g := m.glyphsFor()
	head := "audio devices"
	if c.mock || c.transport == "mock" {
		head += " " + g.Text(GlyphMock) + " mock"
	}
	out := []line{{text: head}}
	d := c.devices
	if d == nil {
		out = append(out, line{text: "asking muse-core for audio devices" + m.ell()})
		return out
	}
	if d.sentence != "" && !d.ok {
		for _, row := range strings.Split(WrapBody(d.sentence, ContentWidth(max(convW, 1))), "\n") {
			out = append(out, line{text: row})
		}
		out = append(out, line{text: remedyFor(d.sentence)})
		return out
	}
	add := func(word string, devs []voiceDevice, defIdx int, hasDef bool) {
		shown := devs
		more := 0
		if len(shown) > 4 {
			more = len(shown) - 4
			shown = shown[:4]
		}
		for _, dev := range shown {
			row := word + ": " + dev.name
			if hasDef && dev.index == defIdx {
				row += " (default)"
			}
			out = append(out, line{text: row})
		}
		if more > 0 {
			out = append(out, line{text: fmt.Sprintf("%s %d more %s devices",
				g.Text(GlyphEllipsis), more, word)})
		}
		if len(devs) == 0 {
			out = append(out, line{text: word + ": none enumerated"})
		}
	}
	add("input", d.inputs, d.defIn, d.hasDefIn)
	add("output", d.outputs, d.defOut, d.hasDefOut)
	sel := d.selection
	if sel == "" {
		sel = "OS defaults only in v1"
	}
	for _, row := range strings.Split(WrapBody(sel, ContentWidth(max(convW, 1))), "\n") {
		out = append(out, line{text: row})
	}
	return out
}
