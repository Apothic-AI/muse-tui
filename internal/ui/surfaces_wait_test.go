package ui

// A panel that is waiting must not look like a panel that is empty, and it must
// never hold the keyboard: these are the two defects the wait grammar exists to
// prevent (a drawn bare -32603, and a wait that traps the reader). The tests here
// drive the real one-shot tick command through the model, so what they assert is
// what the shell draws.

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// loadingModel is a sized shell with a Devices source and an open Devices panel,
// whose read has been issued but deliberately not answered — a stubbed core that
// never replies.
func loadingModel(t *testing.T, width, height int) Model {
	t.Helper()
	return openDevices(t, sized(t, fixture(t, "chat-main-1", goldenEntries()), width, height))
}

// openDevices gives m a Devices source and opens the panel, whose read has been
// issued and is left unanswered.
func openDevices(t *testing.T, m Model) Model {
	t.Helper()
	m = withDevices(t, m, devicesSource(t, mockHealth()))
	m, _ = press(t, m, altKey('d'))
	return m
}

// loadingModel256 is loadingModel at the colour tier pinned at launch, which is
// what a golden frame needs: under `go test` stdout is not a terminal, so the
// process default is mono, and a golden recorded from that default would change
// with whoever ran the test.
func loadingModel256(t *testing.T, width, height int) Model {
	t.Helper()
	return openDevices(t, sized(t, fixture256(t, "chat-main-1", goldenEntries()), width, height))
}

// tickModel advances the app's one clock to at, the way a tick would.
func tickModel(t *testing.T, m Model, at time.Time) (Model, tea.Cmd) {
	t.Helper()
	m.now = func() time.Time { return at }
	return press(t, m, turnTickMsg{})
}

// panelView is the panel as the shell draws it. The chrome a panel draws with
// (tokens, glyphs, the one motion engine) is installed by the shell's render, so a
// test that read Surfaces.View directly would see the previous frame's clock.
func panelView(t *testing.T, m Model) string {
	t.Helper()
	_ = m.View()
	return flatten(m.surfaces.View())
}

// A read that never answers leaves a loading panel whose elapsed text and marker
// really move — in mono too, where colour cannot carry the signal.
func TestLoadingPanelShowsMovingElapsedInMono(t *testing.T) {
	m := loadingModel(t, 80, 24)
	m.motion = NewMotion(TierMono, false)
	if got := m.surfaces.State(SurfaceDevices); got != PanelLoading {
		t.Fatalf("state = %v, want PanelLoading while the read is out", got)
	}

	start := time.Date(2026, 12, 1, 4, 30, 0, 0, time.UTC)
	var cmd tea.Cmd
	m, cmd = tickModel(t, m, start)
	if cmd == nil {
		t.Fatal("a loading panel must keep the app's one ticker alive")
	}
	m, _ = tickModel(t, m, start.Add(4*time.Second))

	first := trimmed(m.View())
	if !strings.Contains(first, "reading device status") {
		t.Fatalf("the loading panel does not say what it is reading:\n%s", first)
	}
	if !strings.Contains(first, "4s") {
		t.Fatalf("the loading panel does not show the real elapsed time:\n%s", first)
	}
	if !strings.Contains(first, "esc leaves at once") {
		t.Fatalf("the loading panel does not say how to leave:\n%s", first)
	}

	m, _ = tickModel(t, m, start.Add(9*time.Second))
	second := trimmed(m.View())
	if second == first {
		t.Fatalf("two renders five seconds apart are identical, so the panel is frozen:\n%s", first)
	}
	if !strings.Contains(second, "9s") {
		t.Fatalf("the elapsed time did not advance:\n%s", second)
	}
	// Mono: the marker is ASCII text that changes, never colour alone.
	if strings.Contains(second, "●") || strings.Contains(second, "○") {
		t.Fatalf("a mono panel drew a Unicode marker:\n%s", second)
	}
}

// Esc leaves a loading panel at once: animation may never hold the keyboard.
func TestEscLeavesALoadingPanelImmediately(t *testing.T) {
	m := sized(t, fixture(t, "chat-main-1", goldenEntries()), 80, 14)
	m = withDevices(t, m, devicesSource(t, mockHealth()))
	before := trimmed(m.View())

	m, _ = press(t, m, altKey('d')) // the read is out and will never answer
	if m.surfaces.Current() != SurfaceDevices {
		t.Fatal("the panel did not open")
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.surfaces.Current() != SurfaceChats || m.panel != "chats" {
		t.Fatalf("esc left the app on %q/%q, want the conversation", m.surfaces.Current(), m.panel)
	}
	if got := trimmed(m.View()); got != before {
		t.Fatalf("the conversation did not come back intact:\n--- before ---\n%s\n--- after ---\n%s", before, got)
	}
}

// A read that is merely slow must never be reported as failed: failure is an
// error, not the passage of time.
func TestSlowReadThatSucceedsNeverFlashesFailed(t *testing.T) {
	m := loadingModel(t, 100, 30)
	start := time.Date(2026, 12, 1, 4, 30, 0, 0, time.UTC)
	m, _ = tickModel(t, m, start)
	m, _ = tickModel(t, m, start.Add(45*time.Second)) // well past every slow threshold

	slow := panelView(t, m)
	if !strings.Contains(slow, "muse-core has not answered yet") {
		t.Fatalf("a stuck read should say so rather than look busy:\n%s", slow)
	}
	if strings.Contains(slow, "failed") {
		t.Fatalf("a slow read was reported as failed:\n%s", slow)
	}

	m = deliver(t, m, func() tea.Msg { return devicesMsg{status: devicesSourceStatus(t)} })
	if got := m.surfaces.State(SurfaceDevices); got != PanelReady {
		t.Fatalf("state after the reply = %v, want PanelReady", got)
	}
	done := panelView(t, m)
	if !strings.Contains(done, "vici") {
		t.Fatalf("the answered panel does not show the values:\n%s", done)
	}
	if strings.Contains(done, "failed") {
		t.Fatalf("a successful read reported failure:\n%s", done)
	}
}

// A failed first read gives the reason and the next step, and still shows no
// invented rows.
func TestFailedFirstReadSaysWhatToDoNext(t *testing.T) {
	m := loadingModel(t, 100, 30)
	m, _ = press(t, m, devicesMsg{status: DeviceStatus{
		read:      true,
		statusErr: errors.New("muse-core closed the connection"),
		healthErr: errors.New("muse-core closed the connection"),
	}})

	flat := panelView(t, m)
	for _, want := range []string{
		"device.health did not answer",
		"muse-core closed the connection",
		"Press alt+d to read again",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("the failed panel is missing %q:\n%s", want, flat)
		}
	}
	if strings.Contains(flat, "hostname") {
		t.Fatalf("a failed first read drew health rows:\n%s", flat)
	}
	if strings.Contains(flat, "reading device status") {
		t.Fatalf("the panel still claims to be reading after the read failed:\n%s", flat)
	}
}

// A refresh that fails keeps the values and labels them, and stops claiming to
// be reading.
func TestStaleRefreshStopsLoadingAndKeepsValues(t *testing.T) {
	m := loadingModel(t, 100, 32)
	m = deliver(t, m, func() tea.Msg { return devicesMsg{status: devicesSourceStatus(t)} })

	m, _ = press(t, m, altKey('d')) // a second read
	if m.surfaces.State(SurfaceDevices) != PanelLoading {
		t.Fatal("a refresh did not put the panel back into loading")
	}
	m, _ = press(t, m, devicesMsg{status: DeviceStatus{
		read:      true,
		statusErr: errors.New("muse-core closed the connection"),
		healthErr: errors.New("muse-core closed the connection"),
	}})

	flat := panelView(t, m)
	for _, want := range []string{"vici", "last successful read", "closed the connection"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("stale panel is missing %q:\n%s", want, flat)
		}
	}
	if strings.Contains(flat, "reading device status") {
		t.Fatalf("the stale panel still claims to be reading:\n%s", flat)
	}
}

// No panel is blank in any state, at any of the three sizes the bead names.
func TestNoPanelIsBlankInAnyState(t *testing.T) {
	sizes := []struct{ w, h int }{{80, 24}, {60, 20}, {24, 24}}
	for _, size := range sizes {
		for _, sf := range surfaceList {
			// Unavailable: no source has answered.
			m := sized(t, fixture(t, "chat-main-1", goldenEntries()), size.w, size.h)
			m, _ = press(t, m, altKey(sf.key))
			assertNotBlank(t, size.w, sf.id, "unavailable", m.View())

			if sf.id == SurfaceDevices {
				// Loading, then answered, then a failed first read.
				m := loadingModel(t, size.w, size.h)
				assertNotBlank(t, size.w, SurfaceDevices, "loading", m.View())
				m = deliver(t, m, func() tea.Msg { return devicesMsg{status: devicesSourceStatus(t)} })
				assertNotBlank(t, size.w, SurfaceDevices, "ready", m.View())

				failed := loadingModel(t, size.w, size.h)
				failed, _ = press(t, failed, devicesMsg{status: DeviceStatus{
					read: true, statusErr: errors.New("no answer"), healthErr: errors.New("no answer"),
				}})
				assertNotBlank(t, size.w, SurfaceDevices, "failed", failed.View())
				continue
			}
			if sf.id == SurfaceSettings {
				continue
			}
			// Empty and ready, through the source seam every panel will use.
			for _, state := range []string{"empty", "ready"} {
				m := sized(t, fixture(t, "chat-main-1", goldenEntries()), size.w, size.h)
				if state == "empty" {
					m.surfaces.Supply(sf.id, nil)
				} else {
					m.surfaces.Supply(sf.id, []SurfaceItem{{Title: "a real row", Body: "with a body"}})
				}
				m, _ = press(t, m, altKey(sf.key))
				assertNotBlank(t, size.w, sf.id, state, m.View())
			}
		}
	}
}

// assertNotBlank checks that a frame is not empty and that no line runs past the
// terminal, whatever state it was drawn in.
func assertNotBlank(t *testing.T, width int, id SurfaceID, state, frame string) {
	t.Helper()
	if strings.TrimSpace(ansi.Strip(frame)) == "" {
		t.Fatalf("%s/%s at width %d rendered a blank frame", id, state, width)
	}
	for _, line := range strings.Split(ansi.Strip(frame), "\n") {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("%s/%s at width %d has a %d-column line: %q", id, state, width, got, line)
		}
	}
}

// devicesSourceStatus is one clean read, as the stub answers it.
func devicesSourceStatus(t *testing.T) DeviceStatus {
	t.Helper()
	return devicesCmd(devicesSource(t, mockHealth()))().(devicesMsg).status
}

// The loading panel has a golden frame of its own: the shell around it must not
// change when a wait is added.
func TestGoldenDevicesLoadingInTheShell(t *testing.T) {
	m := loadingModel256(t, 100, 28)
	golden(t, "shell-devices-loading", trimmed(m.View()))
}
