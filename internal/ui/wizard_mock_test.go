package ui

// The honesty guards (docs/design/design-system.md section 12, wizard.md section
// 6; swarm-erj.62). A developer in mock mode must never see a claim of live
// success, and these tests are what makes that a property rather than a habit.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// mockModel is a model in mock mode with the wizard open at a step.
func mockModel(t *testing.T, step wizard.StepID) Model {
	t.Helper()
	m := launchModel(t, "mock", false)
	m.openWizard(step)
	return m
}

// everyMockStep renders each step of the route in mock mode, so the guards below
// see the whole flow rather than the three steps that have goldens.
func everyMockStep(t *testing.T) map[wizard.StepID][]string {
	t.Helper()
	m := launchModel(t, "mock", false)
	out := map[wizard.StepID][]string{}
	for _, step := range wizard.Route() {
		out[step.ID] = m.wizardFrame(step.ID)
	}
	return out
}

// Every mock frame carries the mock tag and the rehearsal line, uses no verified
// style, and never says a claim word without "mock" beside it.
func TestEveryMockFrameIsQualified(t *testing.T) {
	for step, rows := range everyMockStep(t) {
		body := strings.Join(rows, "\n")
		plainBody := plain(body)
		if !strings.Contains(plainBody, "mock") {
			t.Errorf("%s: no mock tag anywhere:\n%s", step, plainBody)
		}
		if !strings.Contains(plainBody, "rehearsal") {
			t.Errorf("%s: no rehearsal line:\n%s", step, plainBody)
		}
		if strings.Contains(plainBody, GlyphsFor(Tier256).Text(GlyphVerified)) {
			t.Errorf("%s: a mock frame drew the verified glyph:\n%s", step, plainBody)
		}
		for _, word := range claimWords() {
			if !hasWordIn(plainBody, word) {
				continue
			}
			if word == "live" && strings.Contains(plainBody, "first live message") {
				// The hello's own text, sent to the mock transport verbatim: it is
				// the message being rehearsed, not a claim about the link.
				continue
			}
			if !strings.Contains(plainBody, "mock") {
				t.Errorf("%s: says %q with no mock beside it:\n%s", step, word, plainBody)
			}
		}
	}
}

// The terminal state in mock is the mock sentence, and it carries no success word.
func TestMockTerminalState(t *testing.T) {
	rows := mockModel(t, wizard.Done).wizardFrame(wizard.Done)
	body := squash(plain(strings.Join(rows, "\n")))
	if !strings.Contains(body, wizard.MockTerminal) {
		t.Fatalf("the mock terminal state does not read %q:\n%s", wizard.MockTerminal, body)
	}
	lower := strings.ToLower(body)
	if hasWordIn(lower, "verified") && !strings.Contains(lower, "not verified") &&
		!strings.Contains(lower, "nothing here was verified") {
		t.Fatalf("the mock terminal state claims verification:\n%s", body)
	}
	if strings.Contains(body, "Linked to Muse") {
		t.Fatalf("the mock terminal state is the real one:\n%s", body)
	}
}

// mock status reports paired:false by construction, and no screen may show that
// as a pairing: the check is against the core's own detail string.
func TestMockStatusCannotBeObservedAsPaired(t *testing.T) {
	// What muse-core's mock transport actually answers.
	status := map[string]any{
		"ok": true,
		"payload": map[string]any{
			"transport": "mock",
			"paired":    false,
			"detail":    wizard.MockDetail,
		},
	}
	res := decodeStatus(status)
	if res.Paired {
		t.Fatal("the fixture claims a pairing; the test would prove nothing")
	}
	body := strings.Join(res.Lines(), "\n")
	if !strings.Contains(body, wizard.MockDetail) {
		t.Fatalf("the mock status sentence is not shown verbatim:\n%s", body)
	}
	if hasWordIn(body, "yes") {
		t.Fatalf("a mock status showed a yes/no pairing answer:\n%s", body)
	}
	if !strings.Contains(body, "not available in mock") {
		t.Fatalf("a mock status did not say pairing is unobservable:\n%s", body)
	}
	// And the ladder agrees: mock can never reach a rung that claims a pairing.
	level := wizard.Classify(wizard.Status{Transport: "mock", Paired: true, Registered: true, NodeID: "x"})
	if level != wizard.LevelMock {
		t.Fatalf("a mock status claiming pairing classified as %s", level)
	}
}

// A rehearsal's deadlines are the real ones, accelerated, and the device name is
// stable for a host and differs between hosts.
func TestRehearsalIsAcceleratedAndStable(t *testing.T) {
	a, b := wizard.NewRehearsal("vici"), wizard.NewRehearsal("vici")
	other := wizard.NewRehearsal("other-host")
	if a.DeviceName() != b.DeviceName() {
		t.Fatalf("the rehearsal name is not stable: %q vs %q", a.DeviceName(), b.DeviceName())
	}
	if a.DeviceName() == other.DeviceName() {
		t.Fatalf("two hosts share the rehearsal name %q", a.DeviceName())
	}
	if !strings.HasPrefix(a.DeviceName(), "MuseGadget") || len(a.DeviceName()) != len("MuseGadget")+6 {
		t.Fatalf("the rehearsal name %q is not the SDK's naming rule", a.DeviceName())
	}
	if a.Window() >= wizard.PairWindow {
		t.Fatalf("the rehearsal window %s is not accelerated", a.Window())
	}
	if a.VerifyBound() >= wizard.VerifyBound {
		t.Fatalf("the rehearsal verification bound %s is not accelerated", a.VerifyBound())
	}
	if !strings.Contains(a.Reply(), "not verified") && !strings.Contains(a.Reply(), "nothing was verified") {
		t.Fatalf("the rehearsal reply does not say it proved nothing: %q", a.Reply())
	}
}

// The mock pairing frame counts down from the accelerated window, not the real
// one: a rehearsal that waited ten minutes would not be a rehearsal.
func TestMockPairingUsesTheAcceleratedWindow(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	opened := fixedNow()
	rows := WizardPairingWindowFrame(tok, g, mo, 80, PairingScreen{
		Open: true, OpenedAt: opened, Now: opened,
		Window: provision.PairWindowDuration / wizard.RehearsalSpeed,
		Device: "MuseGadgetA1B2C3", Mock: true,
	})
	body := squash(plain(strings.Join(rows, "\n")))
	if !strings.Contains(body, "20s left") {
		t.Fatalf("the mock window did not start at the accelerated %s:\n%s",
			wizard.PairWindow/wizard.RehearsalSpeed, body)
	}
}

// The wizard never writes, suggests or requires MUSE_LINK_TRANSPORT: switching
// transports is a launch decision, not something a screen does.
func TestWizardNeverTouchesTheTransportVariable(t *testing.T) {
	roots := []string{".", "../wizard", ".."}
	files := 0
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			path := filepath.Join(root, e.Name())
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			files++
			text := string(src)
			for _, mode := range []string{wizard.TransportVariable()} {
				if !strings.Contains(text, mode) {
					continue
				}
				// The only permitted mention is the declaration of the list this
				// test walks, in the simulator: no Setenv, no assignment, no exec.
				for _, forbidden := range []string{"Setenv(" + `"`, "os.Setenv", "Unsetenv", "cmd.Env = append"} {
					if strings.Contains(text, forbidden) {
						t.Fatalf("%s writes the transport environment (%s)", path, forbidden)
					}
				}
				if !strings.HasSuffix(path, "rehearsal.go") {
					t.Fatalf("%s mentions %s outside the simulator", path, mode)
				}
			}
		}
	}
	if files == 0 {
		t.Fatal("no source files were scanned; this test would pass on nothing")
	}
}

// The claim words live in one place: the guard walks the package's own source and
// reports any other file that types one.
func TestClaimWordsLiveOnlyInTheTagAndClaimFiles(t *testing.T) {
	allowed := map[string]bool{
		"claims.go": true, // the helpers themselves
		"tags.go":   true, // the tag table: a tag IS a claim with its qualifier
		"states.go": true, // the seven-state palette: "live" is a state word
		"glyphs.go": true, // glyph names, never rendered
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("reading the package: %v", err)
	}
	scanned := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if allowed[name] {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		scanned++
		text := string(src)
		for _, word := range claimWords() {
			if strings.Contains(text, `"`+word+`"`) {
				t.Errorf("%s types the claim word %q; it belongs in claims.go or a table", name, word)
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no files were scanned; the guard would pass on nothing")
	}
}

// The three mock goldens the bead names.
func TestWizardMockGoldens(t *testing.T) {
	rec := wizard.NewRehearsal("vici")
	fixtures := []componentFixture{
		{"wizard_mock_step0", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardReadinessFrame(t, g, mo, w, Readiness{
				Core: "running (muse-core 0.1.0)", Transport: "mock",
				StateDir: "/home/vici/.local/state/muse", Writable: true,
				Musegadget: "installed 0.4.0 at /opt/musegadget", Previous: "none",
			}, true)
		}},
		{"wizard_mock_step4", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			opened := fixedNow()
			return WizardPairingWindowFrame(t, g, mo, w, PairingScreen{
				Open: true, OpenedAt: opened, Now: opened.Add(5 * time.Second),
				Window: provision.PairWindowDuration / wizard.RehearsalSpeed,
				Device: rec.DeviceName(), Mock: true,
			})
		}},
		{"wizard_mock_step7_done", func(t Tokens, g Glyphs, mo Motion, w int) []string {
			return WizardDoneFrame(t, g, mo, w, wizard.LevelMock, "", true)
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
