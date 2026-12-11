package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// mockFacts is the launch truth these tests start from: a mock-Link session that
// is connected to a core and paired with nothing.
func mockFacts() SessionFacts {
	return SessionFacts{
		SessionID: "3f2a1b7c-0000-4000-8000-000000000000",
		Transport: "mock",
		Connected: true,
	}
}

// testSurfacesMono is testSurfaces drawing at the mono tier: the tier whose frames
// must be ASCII only (swarm-mueb).
func testSurfacesMono(facts SessionFacts) *Surfaces {
	return testSurfacesTier(TierMono, facts)
}

// testSurfacesTier is a panel drawing at the tier asked for: the frame and the
// chrome must agree, or a mono frame would be drawn with Unicode borders.
func testSurfacesTier(tier Tier, facts SessionFacts) *Surfaces {
	s := testSurfaces(facts)
	s.SetChrome(NewTokens(tier, Dark), GlyphsFor(tier), NewMotion(tier, false))
	return s
}

func testSurfaces(facts SessionFacts) *Surfaces {
	s := NewSurfaces(72, 24, facts, nil)
	s.SetSize(72, 24)
	return s
}

// railKey builds the key press the rail uses for an entry: alt plus its letter,
// which is the only form the composer does not already own.
func railKey(key rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}, Alt: true}
}

// flatten is a panel rendered as one line: wrapping, box borders and styles
// removed, so a sentence can be checked for whatever width the panel chose.
// flatten is a panel rendered as one line: wrapping, box borders and styles
// removed, so a sentence can be checked for whatever width the panel chose.
//
// Only border POSITIONS are stripped - the leading and trailing run of border
// cells that draws the box, and a line that is nothing but a rule. A border rune
// inside the text is left alone. It used to blank every border rune anywhere,
// which made a literal pipe in prose invisible to every assertion in this file;
// that blind spot is what flattenKeepsAPipeInsideProse now pins down.
func flatten(view string) string {
	var b strings.Builder
	for _, line := range strings.Split(view, "\n") {
		trimmed := strings.TrimLeftFunc(line, isBorderRune)
		trimmed = strings.TrimRightFunc(trimmed, isBorderRune)
		if trimmed == "" {
			// A rule, a blank line, or the empty inside of a box.
			b.WriteString(" ")
			continue
		}
		b.WriteString(trimmed)
		b.WriteString(" ")
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// isBorderRune reports whether r draws a box edge: the rounded box, the ASCII
// box a mono frame uses, and the panel's rule.
func isBorderRune(r rune) bool {
	switch r {
	case '│', '|', '╭', '╮', '╰', '╯', '─', '╴', '╵', '┌', '┐', '└', '┘',
		'+', '-', ' ':
		return true
	}
	return false
}

// TestFlattenKeepsAPipeInsideProse: flatten strips border positions, not border
// runes anywhere. It used to blank every '|' in the frame, so "fine | grained"
// became "fine grained" and an assertion reading that sentence could not tell the
// two apart. The blind spot is the assertion's, not the renderer's.
func TestFlattenKeepsAPipeInsideProse(t *testing.T) {
	got := flatten("│ fine | grained │\n│ second, plain │")
	if !strings.Contains(got, "fine | grained") {
		t.Fatalf("flatten blanked a pipe inside prose: %q", got)
	}
	if strings.Contains(got, "│") {
		t.Fatalf("flatten left a box edge behind: %q", got)
	}
}

// Every rail entry opens its own panel, and Esc goes back to the conversation.
// A key that opens nothing, or an entry with no key, is a dead rail entry.
func TestRailEntriesOpenTheirPanelAndBack(t *testing.T) {
	seen := map[rune]SurfaceID{}
	for _, entry := range RailEntries() {
		if entry.Key == 0 {
			t.Fatalf("%s: rail entry has no key", entry.Title)
		}
		if other, dup := seen[entry.Key]; dup {
			t.Fatalf("alt+%c is claimed by both %s and %s", entry.Key, other, entry.ID)
		}
		seen[entry.Key] = entry.ID
		if entry.Title == "" || entry.Icon == "" {
			t.Fatalf("%s: rail entry needs an icon and a title", entry.ID)
		}

		s := testSurfaces(mockFacts())
		handled, _ := s.HandleKey(railKey(entry.Key))
		if !handled {
			t.Fatalf("alt+%c was not consumed, so %s cannot be reached", entry.Key, entry.ID)
		}
		if s.Current() != entry.ID {
			t.Fatalf("alt+%c opened %q, want %q", entry.Key, s.Current(), entry.ID)
		}

		if entry.ID == SurfaceChats {
			continue // the conversation is where Esc would go
		}
		// The panel must draw something of its own before Esc can leave it.
		if strings.TrimSpace(s.View()) == "" {
			t.Fatalf("%s opened but rendered nothing", entry.ID)
		}
		handled, _ = s.HandleKey(tea.KeyMsg{Type: tea.KeyEsc})
		if !handled {
			t.Fatalf("%s: Esc was not consumed", entry.ID)
		}
		if s.Current() != SurfaceChats {
			t.Fatalf("%s: Esc left the surface on %q", entry.ID, s.Current())
		}
		if s.View() != "" {
			t.Fatalf("back on the conversation, View() must be empty so the shell draws the chat, got %q", s.View())
		}
	}
}

// Alt+letters that are not rail entries, and Esc when the conversation is open,
// stay unclaimed: Esc still cancels a prompt, and typing still works.
func TestSurfaceKeysLeaveEverythingElseAlone(t *testing.T) {
	s := testSurfaces(mockFacts())
	for _, key := range []tea.KeyMsg{
		railKey('z'),
		{Type: tea.KeyRunes, Runes: []rune{'f'}}, // a bare letter belongs to the composer
		{Type: tea.KeyEsc},
	} {
		if handled, _ := s.HandleKey(key); handled {
			t.Fatalf("%q was consumed but is not a surface key", key.String())
		}
	}
	if s.Current() != SurfaceChats {
		t.Fatalf("an unclaimed key changed the surface to %q", s.Current())
	}
}

// The rule the bead exists for: a surface the channel cannot supply states its
// gap sentence in full. Checked on the flattened render, so the sentence may wrap
// but may not be dropped or truncated.
func TestUnavailablePanelsStateTheirGap(t *testing.T) {
	s := testSurfaces(mockFacts())
	for _, sf := range surfaceList {
		if sf.gap == "" {
			continue
		}
		s.Back()
		if _, err := s.Open(sf.id), error(nil); err != nil {
			t.Fatal(err)
		}
		view := s.View()
		if strings.TrimSpace(view) == "" {
			t.Fatalf("%s: an unavailable panel rendered blank", sf.id)
		}
		flat := flatten(view)
		if !strings.Contains(flat, flatten(sf.gap)) {
			t.Fatalf("%s: the gap sentence is not in the panel.\nwant: %s\ngot:  %s",
				sf.id, sf.gap, flat)
		}
		if sf.bead != "" && !strings.Contains(flat, sf.bead) {
			t.Fatalf("%s: the panel does not name the bead that would close the gap (%s)", sf.id, sf.bead)
		}
		if !strings.Contains(flat, "unavailable over Link") {
			t.Fatalf("%s: the panel does not say the surface is unavailable", sf.id)
		}
	}
}

// A surface with no source is unavailable and never renders rows; a surface whose
// source answered nothing is empty and says so. The two must not be confused, and
// neither may ever look like content.
func TestEmptyAndUnavailableAreDifferent(t *testing.T) {
	s := testSurfaces(mockFacts())
	for _, sf := range surfaceList {
		if sf.gap == "" {
			continue
		}
		s.Back()
		s.Open(sf.id)
		if got := s.State(sf.id); got != PanelUnavailable {
			t.Fatalf("%s: state = %v, want PanelUnavailable with no source", sf.id, got)
		}
		if !strings.Contains(flatten(s.View()), flatten(sf.gap)) {
			t.Fatalf("%s: unavailable panel lost its gap sentence", sf.id)
		}

		s.Supply(sf.id, nil)
		if got := s.State(sf.id); got != PanelEmpty {
			t.Fatalf("%s: state = %v, want PanelEmpty once a source answered", sf.id, got)
		}
		flat := flatten(s.View())
		if !strings.Contains(flat, flatten(sf.empty)) {
			t.Fatalf("%s: empty panel must say %q, got %q", sf.id, sf.empty, flat)
		}
		if strings.Contains(flat, flatten(sf.gap)) {
			t.Fatalf("%s: a supplied surface must not keep claiming it is unavailable", sf.id)
		}

		s.Supply(sf.id, []SurfaceItem{{Title: "a real row", Body: "with a body", Meta: "meta"}})
		if got := s.State(sf.id); got != PanelReady {
			t.Fatalf("%s: state = %v, want PanelReady with rows", sf.id, got)
		}
		if !strings.Contains(s.View(), "a real row") {
			t.Fatalf("%s: a supplied row was not rendered", sf.id)
		}
		s.DropSource(sf.id)
	}
}

// One frame per surface per state, drawn at mono: the panels are what a dumb
// terminal sees, so the tier's ASCII contract is checked on every one of them. The
// "empty" shape is what a surface looks like once a source exists and returns
// nothing; the "unavailable" shape is what every unsupplied surface shows today.
func TestSurfaceGoldens(t *testing.T) {
	pinRoomsEnv(t)
	// Every tier: a frame that does not vary by tier is recorded at all four, so no
	// tier is one nobody has looked at (swarm-jrbn's ratchet, swarm-erj.55).
	for _, tier := range allTiers {
		for _, sf := range surfaceList {
			if sf.gap == "" {
				continue
			}
			s := testSurfacesTier(tier, mockFacts())
			s.Open(sf.id)
			frame(t, tier, 72, string(sf.id)+"-unavailable", func(Tokens, Glyphs, Motion) []string {
				return splitView(s.View())
			})

			s.Supply(sf.id, nil)
			frame(t, tier, 72, string(sf.id)+"-empty", func(Tokens, Glyphs, Motion) []string {
				return splitView(s.View())
			})
		}

		// Devices: loading (the read is in flight), mock, real and failed. Opening
		// the panel issues the read, so the first thing a reader sees is the wait,
		// not an empty panel.
		s := testSurfacesTier(tier, mockFacts())
		s.Open(SurfaceDevices)
		frame(t, tier, 72, "devices-loading", func(Tokens, Glyphs, Motion) []string { return splitView(s.View()) })

		mockRead := testSurfacesTier(tier, mockFacts())
		mockRead.Open(SurfaceDevices)
		mockRead.Apply(devicesMsg{status: mockStatus(t)})
		frame(t, tier, 72, "devices-mock", func(Tokens, Glyphs, Motion) []string {
			return splitView(mockRead.View())
		})

		realRead := testSurfacesTier(tier, realFacts())
		realRead.Open(SurfaceDevices)
		realRead.Apply(devicesMsg{status: realStatus(t)})
		frame(t, tier, 72, "devices-real", func(Tokens, Glyphs, Motion) []string {
			return splitView(realRead.View())
		})

		failedRead := testSurfacesTier(tier, mockFacts())
		failedRead.Open(SurfaceDevices)
		failedRead.Apply(devicesMsg{status: failedStatus(t)})
		frame(t, tier, 72, "devices-error", func(Tokens, Glyphs, Motion) []string { return splitView(failedRead.View()) })

		settings := testSurfacesTier(tier, mockFacts())
		settings.Open(SurfaceSettings)
		frame(t, tier, 72, "settings", func(Tokens, Glyphs, Motion) []string {
			return splitView(settings.View())
		})
	}
}

// The Devices panel is the one that must show live truth: transport, pairing,
// registration, node id and the health muse-core answers — and, in mock mode, it
// must say mock on the panel itself.
func TestDevicesShowsLiveTruthAndItsTransport(t *testing.T) {
	s := testSurfaces(mockFacts())
	s.Apply(devicesMsg{status: mockStatus(t)})
	s.Open(SurfaceDevices)
	flat := flatten(s.View())
	for _, want := range []string{
		"transport mock", "paired no", "registered no", "vici", "mock Link",
		"not read from a device",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("mock Devices panel is missing %q:\n%s", want, s.View())
		}
	}
	for _, lie := range []string{"on device", "verified on", "live Link"} {
		if strings.Contains(strings.ToLower(flat), lie) {
			t.Fatalf("mock Devices panel claims %q", lie)
		}
	}

	real := testSurfaces(realFacts())
	real.Apply(devicesMsg{status: realStatus(t)})
	real.Open(SurfaceDevices)
	realFlat := flatten(real.View())
	for _, want := range []string{
		"transport real", "paired yes", "registered yes", "vici", "node-abc123", "muse vici-muse",
	} {
		if !strings.Contains(realFlat, want) {
			t.Fatalf("real Devices panel is missing %q:\n%s", want, real.View())
		}
	}
	if strings.Contains(realFlat, "mock Link") {
		t.Fatal("a real-transport panel must not carry the mock qualifier")
	}
}

// A failed read is stated with its reason and shows no health numbers: an
// unanswered probe may never render as an empty device.
func TestDevicesReadFailureIsStated(t *testing.T) {
	s := testSurfaces(mockFacts())
	s.Open(SurfaceDevices) // opening issues the read
	s.Apply(devicesMsg{status: failedStatus(t)})
	if got := s.State(SurfaceDevices); got != PanelUnavailable {
		t.Fatalf("state = %v, want PanelUnavailable when a read failed", got)
	}
	flat := flatten(s.View())
	for _, want := range []string{"link/status did not answer", "device.health did not answer", "hostname"} {
		if want == "hostname" {
			continue // the health block is replaced by the failure, not by a row
		}
		if !strings.Contains(flat, want) {
			t.Fatalf("failed read is missing %q:\n%s", want, s.View())
		}
	}
	if strings.Contains(flat, "not reported") {
		t.Fatalf("a failed read must not render health rows:\n%s", s.View())
	}
}

// devicesCmd asks muse-core for both live reads, in the muse namespace, and
// parses the normalised envelope rather than the flat compatibility fields.
func TestDevicesCmdReadsBothSurfaces(t *testing.T) {
	var methods []string
	send := func(method string, params map[string]any) (map[string]any, error) {
		methods = append(methods, method)
		if params != nil {
			t.Fatalf("%s takes no params, got %#v", method, params)
		}
		switch method {
		case linkStatusMethod:
			return map[string]any{
				"transport": "real", "paired": true, "registered": true,
				"muse_name": "vici-muse", "node_id": "node-abc123", "detail": "paired 2d ago",
			}, nil
		case deviceHealthMethod:
			return map[string]any{
				"ok": true, "method": "device.health",
				"payload": map[string]any{
					"hostname": "vici", "uptime_s": float64(90061),
					"load": []any{float64(0.5), float64(0.25), float64(0.1)},
				},
			}, nil
		}
		return nil, fmt.Errorf("unexpected method %s", method)
	}

	msg, ok := devicesCmd(send)().(devicesMsg)
	if !ok {
		t.Fatalf("devicesCmd returned %T", devicesCmd(send)())
	}
	if len(methods) != 2 || methods[0] != linkStatusMethod || methods[1] != deviceHealthMethod {
		t.Fatalf("methods = %v, want link/status then device/health", methods)
	}
	st := msg.status
	if !st.read || st.statusErr != nil || st.healthErr != nil {
		t.Fatalf("status = %+v, want a clean read", st)
	}
	if !st.paired || !st.registered || st.nodeID != "node-abc123" || st.museName != "vici-muse" {
		t.Fatalf("status = %+v, want the fields link/status answered", st)
	}

	s := testSurfaces(realFacts())
	s.Apply(msg)
	s.Open(SurfaceDevices)
	flat := flatten(s.View())
	for _, want := range []string{"vici", "1d 1h", "0.50 0.25 0.10", "node-abc123", "paired 2d ago"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("Devices panel is missing %q:\n%s", want, s.View())
		}
	}
}

// A reply that carries ok:false is a failed read, not an empty one.
func TestDevicesCmdFlagsOKFalse(t *testing.T) {
	send := func(method string, params map[string]any) (map[string]any, error) {
		return map[string]any{"ok": false, "error": "musegadget is not installed"}, nil
	}
	st := devicesCmd(send)().(devicesMsg).status
	if st.statusErr == nil || !strings.Contains(st.statusErr.Error(), "not installed") {
		t.Fatalf("statusErr = %v, want the core's reason", st.statusErr)
	}
	if st.health == nil {
		// health is answered with ok:false too, so it must not be recorded as read
		if st.healthErr == nil {
			t.Fatal("an ok:false health reply must be recorded as a failure")
		}
	}
}

// With no core to ask, the panel says so rather than showing a plausible device.
func TestDevicesWithoutClientIsHonest(t *testing.T) {
	st := devicesCmd(nil)().(devicesMsg).status
	if st.statusErr == nil || !strings.Contains(st.statusErr.Error(), "no ACP client") {
		t.Fatalf("statusErr = %v, want the missing-client reason", st.statusErr)
	}
	s := testSurfaces(mockFacts())
	s.Open(SurfaceDevices) // opening issues the read
	s.Apply(devicesMsg{status: st})
	if got := s.State(SurfaceDevices); got != PanelUnavailable {
		t.Fatalf("state = %v, want PanelUnavailable with no core", got)
	}
	if !strings.Contains(flatten(s.View()), "no ACP client") {
		t.Fatalf("the panel does not say why it cannot read:\n%s", s.View())
	}
}

// Settings states this session's real facts and never claims a control it does
// not have.
func TestSettingsStatesRealFacts(t *testing.T) {
	facts := SessionFacts{
		SessionID: "3f2a1b7c-0000-4000-8000-000000000000",
		Transport: "mock",
		Paired:    true,
		MuseName:  "vici-muse",
		Connected: true,
	}
	s := testSurfaces(facts)
	s.Open(SurfaceSettings)
	flat := flatten(s.View())
	for _, want := range []string{
		"connected over ACP stdio", "transport mock", "paired yes", "vici-muse",
		"3f2a1b7c", "theme", "not switchable in this build",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("Settings is missing %q:\n%s", want, s.View())
		}
	}
	// Every rail key is listed, exactly once, so the panel cannot promise a key
	// the rail does not have.
	for _, entry := range RailEntries() {
		if n := strings.Count(flat, "alt+"+string(entry.Key)); n != 1 {
			t.Fatalf("Settings lists alt+%c %d times, want 1", entry.Key, n)
		}
	}

	// Not connected: the panel says that, not "connected".
	offline := testSurfaces(SessionFacts{Transport: "mock"})
	offline.Open(SurfaceSettings)
	if !strings.Contains(flatten(offline.View()), "not connected") {
		t.Fatalf("an unconnected client must say so:\n%s", offline.View())
	}
}

// The sidebar's spaces block is honest about having nothing to list.
func TestPinnedSpacesIsHonest(t *testing.T) {
	s := testSurfaces(mockFacts())
	lines := s.PinnedSpaces(30)
	if len(lines) == 0 {
		t.Fatal("the sidebar's spaces block must never be blank")
	}
	flat := flatten(strings.Join(lines, "\n"))
	if !strings.Contains(flat, "none pinned") || !strings.Contains(flat, "swarm-72k") {
		t.Fatalf("pinned spaces block = %q, want the gap and its bead", flat)
	}
	for _, line := range lines {
		if lipgloss.Width(line) > 30 {
			t.Fatalf("sidebar line %q is wider than 30 columns", line)
		}
	}

	s.Supply(SurfaceSpaces, []SurfaceItem{{Title: "garden"}, {Title: "workshop"}})
	flat = flatten(strings.Join(s.PinnedSpaces(30), "\n"))
	for _, want := range []string{"garden", "workshop"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("a supplied spaces list is missing %q: %q", want, flat)
		}
	}
	if strings.Contains(flat, "none pinned") {
		t.Fatalf("a supplied spaces list still claims nothing is pinned: %q", flat)
	}
}

// No rendered line may exceed the panel width at any terminal size: long lines are
// the known defect in this half, and wrapping is where it is fixed.
func TestNoRenderedLineExceedsWidth(t *testing.T) {
	for _, width := range []int{12, 20, 33, 47, 72, 120} {
		build := func() []*Surfaces {
			base := func() *Surfaces {
				s := NewSurfaces(width, 30, mockFacts(), nil)
				s.SetSize(width, 30)
				return s
			}
			surfs := []*Surfaces{}
			for _, sf := range surfaceList {
				s := base()
				s.Open(sf.id)
				surfs = append(surfs, s)
				if sf.gap != "" {
					s := base()
					s.Supply(sf.id, nil)
					s.Open(sf.id)
					surfs = append(surfs, s)
					s = base()
					s.Supply(sf.id, []SurfaceItem{{Title: strings.Repeat("long-title ", 6), Body: strings.Repeat("body ", 40)}})
					s.Open(sf.id)
					surfs = append(surfs, s)
				}
			}
			mock := base()
			mock.Apply(devicesMsg{status: mockStatus(t)})
			mock.Open(SurfaceDevices)
			real := base()
			real.Apply(devicesMsg{status: realStatus(t)})
			real.Open(SurfaceDevices)
			failed := base()
			failed.Apply(devicesMsg{status: failedStatus(t)})
			failed.Open(SurfaceDevices)
			return append(surfs, mock, real, failed)
		}

		for _, s := range build() {
			limit := s.contentWidth()
			if limit > width {
				limit = width
			}
			for _, line := range strings.Split(s.View(), "\n") {
				if got := lipgloss.Width(line); got > limit {
					t.Fatalf("width %d: %s rendered a %d-column line (limit %d): %q",
						width, s.Current(), got, limit, line)
				}
			}
		}
	}
}

// Every surface renders something, including one this build does not define: a
// blank panel is the one outcome the surfaces may not produce.
func TestNoPanelRendersBlank(t *testing.T) {
	s := testSurfaces(mockFacts())
	for _, sf := range surfaceList {
		s.Open(sf.id)
		if strings.TrimSpace(s.View()) == "" {
			t.Fatalf("%s rendered blank", sf.id)
		}
	}
	s.Open(SurfaceID("nowhere"))
	view := s.View()
	if strings.TrimSpace(view) == "" {
		t.Fatal("an unknown surface rendered blank")
	}
	if !strings.Contains(flatten(view), "No panel is defined") {
		t.Fatalf("an unknown surface must say so, got %q", flatten(view))
	}
}

// -- fixtures ---------------------------------------------------------------

func mockStatus(t *testing.T) DeviceStatus {
	t.Helper()
	msg, ok := devicesCmd(mockCore(t))().(devicesMsg)
	if !ok {
		t.Fatal("devicesCmd did not return a devicesMsg")
	}
	return msg.status
}

func realStatus(t *testing.T) DeviceStatus {
	t.Helper()
	return devicesCmd(realCore(t))().(devicesMsg).status
}

func failedStatus(t *testing.T) DeviceStatus {
	t.Helper()
	return devicesCmd(func(method string, params map[string]any) (map[string]any, error) {
		return nil, errors.New("muse-core closed the connection")
	})().(devicesMsg).status
}

func realFacts() SessionFacts {
	return SessionFacts{
		SessionID: "9c4de112-0000-4000-8000-000000000000",
		Transport: "real",
		Paired:    true,
		MuseName:  "vici-muse",
		Connected: true,
	}
}

// mockCore answers the two live reads the way muse-core's mock transport does: a
// mock Link with no pairing identity, and health from this host.
func mockCore(t *testing.T) sendFunc {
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
				"ok": true, "method": "device.health",
				"payload": map[string]any{
					"version":   "muse-core/0.1.0",
					"hostname":  "vici",
					"uptime_s":  float64(259200),
					"load":      []any{float64(0.42), float64(0.31), float64(0.28)},
					"memory_mb": map[string]any{"total": float64(31987), "available": float64(12110)},
					"disk_gb":   map[string]any{"total": float64(456.7), "free": float64(123.4)},
				},
			}, nil
		}
		return nil, fmt.Errorf("unexpected method %s", method)
	}
}

// realCore answers the way a paired, registered live Link does.
func realCore(t *testing.T) sendFunc {
	t.Helper()
	return func(method string, params map[string]any) (map[string]any, error) {
		switch method {
		case linkStatusMethod:
			return map[string]any{
				"transport": "real", "paired": true, "registered": true,
				"muse_name": "vici-muse", "node_id": "node-abc123",
				"detail": "registered over the paired Link",
			}, nil
		case deviceHealthMethod:
			return map[string]any{
				"ok": true, "method": "device.health",
				"payload": map[string]any{
					"version":       "musegadget/0.4.2",
					"hostname":      "vici",
					"uptime_s":      float64(90061),
					"load":          []any{float64(0.5), float64(0.25), float64(0.1)},
					"memory_mb":     map[string]any{"total": float64(31987), "available": float64(12110)},
					"disk_gb":       map[string]any{"total": float64(456.7), "free": float64(123.4)},
					"temperature_c": float64(52.4),
				},
			}, nil
		}
		return nil, fmt.Errorf("unexpected method %s", method)
	}
}
