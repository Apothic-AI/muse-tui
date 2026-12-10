package ui

// The shell and the surfaces meet in exactly one place: whichever panel is open
// takes the conversation pane, and the conversation itself is never touched. The
// tests here hold that seam — rail keys with the composer focused and blurred,
// Esc back to the chat, a live Devices read when the panel opens, last-good
// values when a refresh fails, and a transcript identical before and after a
// visit to every surface.

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// altKey is the rail key press: alt plus the entry's letter, the same form the
// surface host advertises.
func altKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true}
}

// deliver runs a command and feeds its message back, following a batch the way
// the Bubble Tea runtime does. Opening a panel batches the read with the tick, so
// a test that called cmd() once and stopped would never see the read's reply.
func deliver(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			m = deliver(t, m, sub)
		}
		return m
	}
	if msg == nil {
		return m
	}
	m, _ = press(t, m, msg)
	return m
}

func press(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	got, ok := next.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", next)
	}
	return got, cmd
}

// devicesSource is a stub muse-core: the two reads the Devices panel makes in
// mock mode, answered from the same field shapes the real core answers with.
func devicesSource(t *testing.T, health map[string]any) sendFunc {
	t.Helper()
	return func(method string, params map[string]any) (map[string]any, error) {
		switch method {
		case linkStatusMethod:
			return map[string]any{
				"transport": "mock", "paired": false, "registered": false,
				"muse_name": nil, "node_id": nil,
				"detail": "mock transport: no gadget, no pairing",
			}, nil
		case deviceHealthMethod:
			return map[string]any{
				"ok": true, "method": "device.health", "payload": health,
			}, nil
		}
		return nil, errors.New("unexpected method " + method)
	}
}

// withDevices wires a Devices source into a fixture, the way New does at launch.
func withDevices(t *testing.T, m Model, send sendFunc) Model {
	t.Helper()
	m.send = send
	m.surfaces = NewSurfaces(m.layout.Conversation, 20, m.surfaceFacts(), send)
	return m
}

func mockHealth() map[string]any {
	return map[string]any{
		"version":   "muse-core/0.1.0",
		"hostname":  "vici",
		"uptime_s":  float64(259200),
		"load":      []any{float64(0.42), float64(0.31), float64(0.28)},
		"memory_mb": map[string]any{"total": float64(31987), "available": float64(12110)},
		"disk_gb":   map[string]any{"total": float64(456.7), "free": float64(123.4)},
	}
}

// Every rail entry is reachable with alt+<key> — with the composer focused and
// with it blurred — and Esc brings the conversation back exactly as it was.
func TestRailKeysReachEverySurfaceAndEscReturns(t *testing.T) {
	for _, focus := range []bool{true, false} {
		for _, entry := range RailEntries() {
			m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 80, 14)
			if !focus {
				m.input.Blur()
			}
			before := trimmed(m.View())

			m, _ = press(t, m, altKey(entry.Key))
			if m.panel != string(entry.ID) {
				t.Fatalf("focus=%t: alt+%c left the rail marker on %q, want %q",
					focus, entry.Key, m.panel, entry.ID)
			}
			if got := m.surfaces.Current(); got != entry.ID {
				t.Fatalf("focus=%t: alt+%c opened %q, want %q", focus, entry.Key, got, entry.ID)
			}
			if entry.ID == SurfaceChats {
				continue // the conversation is what Chats means
			}
			if strings.TrimSpace(trimmed(m.View())) == "" {
				t.Fatalf("%s rendered a blank frame", entry.ID)
			}

			m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
			if m.surfaces.Current() != SurfaceChats || m.panel != "chats" {
				t.Fatalf("focus=%t: %s: Esc left the app on %q/%q",
					focus, entry.ID, m.surfaces.Current(), m.panel)
			}
			if got := trimmed(m.View()); got != before {
				t.Fatalf("focus=%t: the conversation frame changed after visiting %s:\n--- before ---\n%s\n--- after ---\n%s",
					focus, entry.ID, before, got)
			}
		}
	}
}

// Opening every surface in turn, and closing each, leaves the conversation model
// untouched: same session, same transcript, same viewport.
func TestSurfacesLeaveTheConversationUntouched(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 80, 14)
	m = withDevices(t, m, devicesSource(t, mockHealth()))

	session := m.sessionID
	lines := len(m.messages)
	transcript := m.transcript(m.layout.Conversation)
	viewport := m.viewport.View()
	frame := trimmed(m.View())

	for _, entry := range RailEntries() {
		if entry.ID == SurfaceChats {
			continue
		}
		m, _ = press(t, m, altKey(entry.Key))
		if len(m.messages) != lines || m.sessionID != session {
			t.Fatalf("%s changed the conversation: session %q→%q, %d→%d lines",
				entry.ID, session, m.sessionID, lines, len(m.messages))
		}
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	}

	if m.sessionID != session {
		t.Fatalf("session changed: %q, want %q", m.sessionID, session)
	}
	if len(m.messages) != lines {
		t.Fatalf("transcript length changed: %d, want %d", len(m.messages), lines)
	}
	if got := m.transcript(m.layout.Conversation); got != transcript {
		t.Fatalf("transcript text changed:\n--- before ---\n%s\n--- after ---\n%s", transcript, got)
	}
	if got := m.viewport.View(); got != viewport {
		t.Fatal("the viewport was reset by opening a surface")
	}
	if got := trimmed(m.View()); got != frame {
		t.Fatalf("the frame changed after the round trip:\n--- before ---\n%s\n--- after ---\n%s", frame, got)
	}
}

// Opening Devices issues a live read of both surfaces and the panel shows what
// the core answered.
func TestDevicesReadsLiveTruthWhenOpened(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 20)
	m = withDevices(t, m, devicesSource(t, mockHealth()))

	m, cmd := press(t, m, altKey('d'))
	if cmd == nil {
		t.Fatal("opening Devices must issue a link/status + device.health read")
	}
	m = deliver(t, m, cmd)

	// The two pi-rooms rows (swarm-lf4g) took the panel past a 20-line frame, so the
	// content check reads the panel and the frame keeps its own check: not blank.
	// This is the shape TestDevicesKeepsLastGoodValuesWhenRefreshFails already uses,
	// so the two tests read the same thing rather than one of them reading the frame
	// and calling its clipping a missing row.
	flat := trimmed(m.surfaces.View())
	for _, want := range []string{"Devices", "transport", "mock", "registered", "hostname", "vici",
		"mock Link", "not read from a device", "rooms identity", "rooms store"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("the Devices panel is missing %q:\n%s", want, flat)
		}
	}
	if strings.TrimSpace(trimmed(m.View())) == "" {
		t.Fatal("the shell frame went blank once the rooms rows were added")
	}
}

// A failed refresh keeps the values that were read successfully and states why
// they may be stale; it never blanks the panel.
func TestDevicesKeepsLastGoodValuesWhenRefreshFails(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 20)
	m = withDevices(t, m, devicesSource(t, mockHealth()))
	m, cmd := press(t, m, altKey('d'))
	m = deliver(t, m, cmd)

	// The same panel, and now the core stops answering.
	m, _ = press(t, m, devicesMsg{status: DeviceStatus{
		read: true, statusErr: errors.New("muse-core closed the connection"),
		healthErr: errors.New("muse-core closed the connection"),
	}})

	flat := flatten(m.surfaces.View())
	for _, want := range []string{
		"vici",                  // the last good hostname is still there
		"last successful read",  // and it is labelled as such
		"closed the connection", // with the reason the refresh failed
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("after a failed refresh the panel is missing %q:\n%s", want, m.surfaces.View())
		}
	}
	if strings.Contains(flat, "No health numbers are shown") {
		t.Fatalf("a failed refresh must not claim there are no numbers when last-good values exist:\n%s", m.surfaces.View())
	}
	// The frame clips a long panel like any other content, so it is only checked
	// for not going blank.
	if got := trimmed(m.View()); strings.TrimSpace(got) == "" {
		t.Fatal("a failed refresh blanked the shell frame")
	}
}

// A first read that fails has nothing to keep: the panel states the reason and
// draws no rows — an empty device is not the same as an unreadable one.
func TestDevicesFirstReadFailureShowsReasonAndNoRows(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 20)
	m = withDevices(t, m, func(method string, params map[string]any) (map[string]any, error) {
		return nil, errors.New("no ACP client: this client is not connected to muse-core")
	})

	m, cmd := press(t, m, altKey('d'))
	m = deliver(t, m, cmd)

	// The panel is read rather than the frame, for the reason above: it is longer
	// than a 20-line frame, and the frame is checked separately for not being blank.
	flat := trimmed(m.surfaces.View())
	if !strings.Contains(flat, "did not answer") || !strings.Contains(flat, "not connected") {
		t.Fatalf("the failed read is not stated:\n%s", flat)
	}
	if strings.Contains(flat, "hostname") {
		t.Fatalf("a failed first read must not draw health rows:\n%s", flat)
	}
	if strings.TrimSpace(trimmed(m.View())) == "" {
		t.Fatal("a failed first read blanked the shell frame")
	}
}

// No surface renders blank inside the shell: an unavailable one still states its
// gap sentence, which is the rule the surfaces exist to keep.
func TestNoSurfaceRendersBlankInTheShell(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 100, 20)
	for _, sf := range surfaceList {
		m, _ = press(t, m, altKey(sf.key))
		flat := trimmed(m.View())
		if strings.TrimSpace(flat) == "" {
			t.Fatalf("%s rendered a blank frame", sf.id)
		}
		if sf.gap != "" {
			// The sentence is checked in the panel itself: in the frame every line is
			// interleaved with the rail and chats columns, so a sentence that wraps
			// is no longer contiguous there.
			if !strings.Contains(flatten(m.surfaces.View()), flatten(sf.gap)) {
				t.Fatalf("%s: the panel lost the gap sentence:\n%s", sf.id, m.surfaces.View())
			}
			if !strings.Contains(flat, "unavailable over Link") {
				t.Fatalf("%s: the shell frame does not show the panel is unavailable:\n%s", sf.id, flat)
			}
		}
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	}
}

// Typing while a surface is open is not silently buffered into the hidden
// composer: the key is dropped, and the box is empty when the chat comes back.
func TestTypingWhileASurfaceIsOpenIsNotBuffered(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 80, 14)
	m, _ = press(t, m, altKey('f'))
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h', 'i'}})
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if got := m.input.Value(); got != "" {
		t.Fatalf("keys typed while a surface was open ended up in the composer: %q", got)
	}
}

// Ctrl+C still quits from a surface: navigation must never trap the reader.
func TestCtrlCQuitsFromASurface(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 80, 14)
	m, _ = press(t, m, altKey('l'))
	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if !m.quitting || cmd == nil {
		t.Fatalf("Ctrl+C from a surface: quitting=%t cmd=%v", m.quitting, cmd)
	}
}

// -- golden frames ----------------------------------------------------------

// The Devices panel inside the real shell frame: rail, chats column and the
// panel in place of the conversation, with the live read it made when it opened.
func TestGoldenDevicesInTheShell(t *testing.T) {
	for _, tier := range allTiers {
		m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), 100, 28)
		m = withDevices(t, m, devicesSource(t, mockHealth()))
		m, cmd := press(t, m, altKey('d'))
		m = deliver(t, m, cmd)
		frame(t, tier, 100, "shell-devices", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(m.View())) })
	}
}

// A failed first read: the reason, and no rows standing in for a device.
func TestGoldenDevicesFirstReadFailure(t *testing.T) {
	for _, tier := range allTiers {
		m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), 100, 28)
		m = withDevices(t, m, func(method string, params map[string]any) (map[string]any, error) {
			return nil, errors.New("muse-core closed the connection")
		})
		m, cmd := press(t, m, altKey('d'))
		m = deliver(t, m, cmd)
		frame(t, tier, 100, "shell-devices-failed", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(m.View())) })
	}
}

// An unavailable surface in the shell: its layout and its gap sentence, with the
// conversation intact behind it.
func TestGoldenFeedUnavailableInTheShell(t *testing.T) {
	for _, tier := range allTiers {
		m := sized(t, fixtureTier(t, tier, "chat-main-1", goldenEntries()), 100, 14)
		m, _ = press(t, m, altKey('f'))
		frame(t, tier, 100, "shell-feed-unavailable", func(Tokens, Glyphs, Motion) []string { return splitView(trimmed(m.View())) })
	}
}
