package ui

// The wizard's entry: the linked-state decision in a live model, the startup rule,
// the two entry screens and the honesty rule over both (swarm-erj.57).

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// launchModel is a model that knows what a real launch knows.
func launchModel(t *testing.T, transport string, paired bool) Model {
	t.Helper()
	m := convModel(t, false)
	m.transport = transport
	m.paired = paired
	m.stateDir = "/home/vici/.local/state/muse"
	return m
}

// withRead gives the model the first link/status answer: the startup rule decides
// on a read, never on the launch's own pairing flag (swarm-c8b4).
func withRead(m Model, transport string, paired, registered bool, nodeID string) Model {
	m.surfaces = NewSurfaces(80, 20, SessionFacts{Transport: transport, Paired: paired}, nil)
	m.surfaces.devices.read = true
	m.surfaces.devices.transport = transport
	m.surfaces.devices.paired = paired
	m.surfaces.devices.registered = registered
	m.surfaces.devices.nodeID = nodeID
	return m
}

// A mock launch never opens the wizard by itself: mock is the developer path and
// everything is unlinked there, so auto-opening would trap every developer.
func TestMockNeverAutoOpens(t *testing.T) {
	m := launchModel(t, "mock", false)
	m.MaybeAutoOpenWizard()
	if m.wizard != nil {
		t.Fatalf("a mock launch auto-opened the wizard at %s", m.wizard.step)
	}
	if m.WizardAutoOpened() {
		t.Fatal("a mock launch recorded an auto-open")
	}
	// Even a mock status that claims a pairing cannot lift it off M.
	m.surfaces = NewSurfaces(80, 20, SessionFacts{Transport: "mock"}, nil)
	m.MaybeAutoOpenWizard()
	if m.wizard != nil {
		t.Fatalf("a mock launch with a lying status auto-opened at %s", m.wizard.step)
	}
}

// A real unlinked launch opens at S0, and an explicit /link still opens it later:
// the startup rule is once, the invitation is not.
func TestAutoOpenOnlyOnce(t *testing.T) {
	m := withRead(launchModel(t, "real", false), "real", false, false, "")
	m.MaybeAutoOpenWizard()
	if m.wizard == nil {
		t.Fatal("a real unlinked launch did not open the wizard")
	}
	if m.wizard.step != wizard.Readiness {
		t.Fatalf("opened at %s, want readiness", m.wizard.step)
	}
	m.closeWizard()
	if m.wizard != nil {
		t.Fatal("the wizard did not close")
	}
	m.MaybeAutoOpenWizard()
	if m.wizard != nil {
		t.Fatal("the startup rule opened a second time in one session")
	}
	// The invitation still works: the key returns a command, and the command's
	// message is what opens the block, exactly as the running app does it.
	m2, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyCtrlL})
	if cmd == nil {
		t.Fatal("ctrl+l produced no command")
	}
	msg := cmd()
	if _, ok := msg.(openWizardMsg); !ok {
		t.Fatalf("ctrl+l produced %#v, want an open request", msg)
	}
	m3, _ := press(t, m2, msg)
	if m3.wizard == nil {
		t.Fatal("ctrl+l did not open the wizard after a dismissal")
	}
}

// A machine whose service reports a pairing but no registration opens at
// connecting, skipping token and pairing: re-entering them could replace a working
// pairing.
func TestPairedNotRegisteredOpensAtConnecting(t *testing.T) {
	m := withRead(launchModel(t, "real", true), "real", true, false, "")
	m.MaybeAutoOpenWizard()
	if m.wizard == nil {
		t.Fatal("a paired but unregistered launch did not open the wizard")
	}
	if m.wizard.step != wizard.Register {
		t.Fatalf("opened at %s, want %s", m.wizard.step, wizard.Register)
	}
}

// The shape Tom's machine actually reports: registered over the live service with
// node_id null. It is not L3 (the ladder wants a node id), but it IS registered,
// so no wizard opens and the missing node id is said in one line instead of
// trapping the person behind a screen whose exit condition can never hold
// (swarm-c8b4).
func TestRegisteredWithoutNodeIDOpensNothingAndSaysWhy(t *testing.T) {
	m := withRead(launchModel(t, "service", true), "service", true, true, "")
	m.MaybeAutoOpenWizard()
	if m.wizard != nil {
		t.Fatalf("a registered machine opened the wizard at %s", m.wizard.step)
	}
	body := strings.Join(m.messages, "\n")
	if !strings.Contains(body, "registered with Muse") {
		t.Fatalf("transcript does not say the machine is registered: %q", body)
	}
	if !strings.Contains(body, "no node id") {
		t.Fatalf("transcript does not name the missing node id: %q", body)
	}
}

// A wizard that is already open closes itself when the read that lands says the
// machine is registered. A wizard a person cannot dismiss is not a wizard.
func TestOpenWizardClosesWhenTheReadSaysRegistered(t *testing.T) {
	m := withRead(launchModel(t, "service", true), "service", true, false, "")
	m.MaybeAutoOpenWizard()
	if m.wizard == nil || m.wizard.step != wizard.Register {
		t.Fatalf("setup: wizard = %+v, want an open S5", m.wizard)
	}
	// The read lands: the service has registered this machine since the launch.
	status := DeviceStatus{read: true, transport: "service", paired: true, registered: true}
	m2, _ := press(t, m, devicesMsg{status: status})
	if m2.wizard != nil {
		t.Fatalf("the wizard stayed open at %s after the read said registered", m2.wizard.step)
	}
	if body := strings.Join(m2.messages, "\n"); !strings.Contains(body, "registered with Muse") {
		t.Fatalf("closing the wizard said nothing in the transcript: %q", body)
	}
}

// A connected machine opens nothing: that is the nag the design forbids.
func TestLinkedLaunchOpensNothing(t *testing.T) {
	m := launchModel(t, "real", true)
	m.surfaces = NewSurfaces(80, 20, SessionFacts{Transport: "real", Paired: true}, nil)
	m.surfaces.devices.read = true
	m.surfaces.devices.transport = "real"
	m.surfaces.devices.paired = true
	m.surfaces.devices.registered = true
	m.surfaces.devices.nodeID = "a1b2c3"
	m.MaybeAutoOpenWizard()
	if m.wizard != nil {
		t.Fatalf("a linked machine opened the wizard at %s", m.wizard.step)
	}
}

// /link on a linked machine answers with the four facts instead of opening a flow
// that has nothing to do.
func TestLinkCommandOnALinkedMachineDoesNotOpenAWizard(t *testing.T) {
	m := launchModel(t, "real", true)
	m.surfaces = NewSurfaces(80, 20, SessionFacts{Transport: "real", Paired: true}, nil)
	m.surfaces.devices.read = true
	m.surfaces.devices.transport = "real"
	m.surfaces.devices.paired = true
	m.surfaces.devices.registered = true
	m.surfaces.devices.nodeID = "a1b2c3"

	msg := m.linkCmd()()
	if _, opened := msg.(openWizardMsg); opened {
		t.Fatal("/link opened a wizard on a linked machine")
	}
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want a result sentence, got %#v", msg)
	}
	if strings.Contains(strings.ToLower(res.body), "linked") && linkedWordIn(res.body) {
		t.Fatalf("/link's answer claims the machine is linked without the facts: %q", res.body)
	}
}

// No wizard screen may claim the machine is linked unless the evidence says L3.
func TestWizardScreensNeverClaimLinkedBelowL3(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	ready := Readiness{
		Core: "running (muse-core 0.1.0)", Transport: "real",
		StateDir: "/home/vici/.local/state/muse", Writable: true,
		Musegadget: "installed 0.4.0 at /opt/musegadget", Previous: "none",
	}
	frames := map[string][]string{
		"s0":    WizardReadinessFrame(tok, g, mo, 80, ready, false),
		"s1 ok": WizardBluetoothFrame(tok, g, mo, 80, wizard.AdapterReport{State: wizard.AdapterReady, Name: "hci0"}, false),
		"s1 no adapter": WizardBluetoothFrame(tok, g, mo, 80,
			wizard.AdapterReport{State: wizard.AdapterAbsent}, false),
		"s1 off": WizardBluetoothFrame(tok, g, mo, 80,
			wizard.AdapterReport{State: wizard.AdapterPoweredOff, Name: "hci0"}, false),
		"s1 unknown": WizardBluetoothFrame(tok, g, mo, 80,
			wizard.AdapterReport{State: wizard.AdapterUnknown, Detail: "bluetoothctl could not be run"}, false),
		"cancelled": WizardCancelledFrame(tok, g, mo, 80, wizard.Pairing, false),
	}
	for name, rows := range frames {
		body := strings.Join(rows, "\n")
		if linkedWordIn(body) {
			t.Fatalf("%s claims the machine is linked:\n%s", name, body)
		}
		for _, r := range body {
			if r > 0x7F {
				t.Fatalf("%s is not mono-safe: %q", name, r)
			}
		}
	}
}

// S1 has a sentence for every answer Bluetooth can give, and each names the next
// action rather than leaving a dead screen.
func TestBluetoothScreensNameTheNextAction(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	cases := []struct {
		report wizard.AdapterReport
		want   []string
	}{
		{
			report: wizard.AdapterReport{State: wizard.AdapterReady, Name: "hci0"},
			want:   []string{"hci0", "powered", "enter continues"},
		},
		{
			report: wizard.AdapterReport{State: wizard.AdapterAbsent},
			want:   []string{"no Bluetooth adapter", "mock link", "nothing was changed"},
		},
		{
			report: wizard.AdapterReport{State: wizard.AdapterPoweredOff, Name: "hci0"},
			want:   []string{"switched off", "rfkill unblock bluetooth", "press r"},
		},
		{
			report: wizard.AdapterReport{State: wizard.AdapterUnknown, Detail: "bluetoothctl could not be run"},
			want:   []string{"can't read the Bluetooth state", "bluetoothctl could not be run", "nothing was changed"},
		},
	}
	for _, tc := range cases {
		body := squash(strings.Join(WizardBluetoothFrame(tok, g, mo, 80, tc.report, false), "\n"))
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Fatalf("%v screen is missing %q:\n%s", tc.report.State, want, body)
			}
		}
	}
}

// The two entry screens, recorded at every tier.
func TestWizardEntryGoldens(t *testing.T) {
	ready := func(mock bool) Readiness {
		r := Readiness{
			Core: "running (muse-core 0.1.0)", Transport: "real",
			StateDir: "/home/vici/.local/state/muse", Writable: true,
			Musegadget: "installed 0.4.0 at /opt/musegadget", Previous: "none",
		}
		if mock {
			r.Transport = "mock"
		}
		return r
	}
	fixtures := []componentFixture{
		{"wizard_step0_real", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardReadinessFrame(t, g, mo, w, ready(false), false)
		}},
		{"wizard_step0_mock", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardReadinessFrame(t, g, mo, w, ready(true), true)
		}},
		{"wizard_step1_ok", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardBluetoothFrame(t, g, mo, w,
				wizard.AdapterReport{State: wizard.AdapterReady, Name: "hci0"}, false)
		}},
		{"wizard_step1_no_adapter", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardBluetoothFrame(t, g, mo, w,
				wizard.AdapterReport{State: wizard.AdapterAbsent}, false)
		}},
		{"wizard_step1_powered_off", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardBluetoothFrame(t, g, mo, w,
				wizard.AdapterReport{State: wizard.AdapterPoweredOff, Name: "hci0"}, false)
		}},
		{"wizard_step1_unknown", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardBluetoothFrame(t, g, mo, w,
				wizard.AdapterReport{State: wizard.AdapterUnknown, Detail: "bluetoothctl could not be run"}, false)
		}},
	}
	for _, tier := range allTiers {
		for _, f := range fixtures {
			f := f
			frame(t, tier, 80, f.name, func(t Tokens, g Glyphs, mo Motion) []string {
				return f.render(t, g, mo, 80)
			})
		}
	}
}

// A wizard screen keeps the frame's height whatever step it shows, so the block
// does not jump as a person moves through it.
func TestWizardEntryFramesShareTheirHeight(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	ready := Readiness{Core: "running", Transport: "real", StateDir: "/tmp/state", Writable: true}
	heights := map[string]int{}
	for name, rows := range map[string][]string{
		"s0": WizardReadinessFrame(tok, g, mo, 80, ready, false),
		"s1": WizardBluetoothFrame(tok, g, mo, 80, wizard.AdapterReport{State: wizard.AdapterAbsent}, false),
	} {
		heights[name] = len(rows)
	}
	if heights["s0"] != heights["s1"] {
		t.Fatalf("the frames differ in height: %v", heights)
	}
	_ = time.Now
}
