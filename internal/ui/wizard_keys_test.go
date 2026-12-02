package ui

// The copy/binding guard (swarm-otte): every keystroke a wizard screen's copy names
// must be a key that screen binds.
//
// This is the general shape the leader asked for, not a per-screen patch: one table
// of what each screen binds, one scanner for what its copy names, and a test that
// walks every state each screen can draw - including the failure notices, which is
// where .60's unbound p and l were hiding.

import (
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/provision"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// guardFrames is every frame a screen can draw, for the states that carry copy.
func guardFrames() map[wizardKeysStep][][]string {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	now := fixedNow()
	one := func(rows []string) [][]string { return [][]string{rows} }
	return map[wizardKeysStep][][]string{
		keysReadiness: one(WizardReadinessFrame(tok, g, mo, 80, Readiness{
			Core: "running", Transport: "real", StateDir: "/x", Writable: true,
		}, false)),
		keysBluetooth: append(one(WizardBluetoothFrame(tok, g, mo, 80, wizard.AdapterReport{}, false)),
			one(WizardBluetoothFrame(tok, g, mo, 80, wizard.AdapterReport{State: wizard.AdapterAbsent}, false))...),
		keysProvision: append(append(one(WizardProvisionScreen(tok, g, mo, 80, ProvisionScreen{Journal: journalAt(3, provision.Running, now), Elapsed: time.Second})),
			one(WizardProvisionBlockedScreen(tok, g, mo, 80, ProvisionScreen{Journal: journalAt(3, provision.Blocked, now)}))...),
			one(WizardProvisionStoppedScreen(tok, g, mo, 80, ProvisionScreen{Journal: journalAt(3, provision.Pending, now)}))...),
		keysToken: append(append(one(WizardTokenFrame(tok, g, mo, 80, TokenScreen{Typed: 12, Caret: true})),
			one(WizardTokenFrame(tok, g, mo, 80, TokenScreen{Typed: 12, Problem: wizard.TokenProblem{Reject: wizard.TokenShort, Length: 12}}))...),
			one(WizardTokenFrame(tok, g, mo, 80, TokenScreen{Saved: wizard.TokenFingerprint(fakeToken())}))...),
		keysElevation: append(one(WizardElevationScreen(tok, g, mo, 80, ElevationScreen{Plan: provision.PlanElevation(provision.ElevationFacts{PkexecPresent: true, AgentPresent: true}, ""), Elapsed: time.Second}, false)),
			one(WizardElevationScreen(tok, g, mo, 80, ElevationScreen{Plan: provision.PlanElevation(provision.ElevationFacts{}, "")}, false))...),
		keysPairing: append(append(one(WizardPairingWindowFrame(tok, g, mo, 80, PairingScreen{
			Open: true, OpenedAt: now, Now: now.Add(90 * time.Second),
			Window: provision.PairWindowDuration, Device: "MuseGadgetA1B2C3",
		})), one(WizardPairingOutcomeFrame(tok, g, mo, 80, provision.PairAuthFailed, provision.WindowState{}, false))...),
			one(WizardPairingOutcomeFrame(tok, g, mo, 80, provision.PairStorageError, provision.WindowState{}, false))...),
		keysRegister: append(one(WizardRegisterScreen(tok, g, mo, 80, RegisterScreen{
			Facts: wizard.RegistrationFacts{Transport: "real", Paired: true}, Elapsed: 4 * time.Second,
		})), one(WizardRegisterBlockedScreen(tok, g, mo, 80, RegisterScreen{
			Facts: wizard.RegistrationFacts{Transport: "real", Detail: "Cannot read the saved pairing."},
		}))...),
		keysVerify: append(append(one(WizardVerifyScreen(tok, g, mo, 80, time.Second, "hello", false)),
			one(WizardVerifyOutcomeScreen(tok, g, mo, 80, wizard.VerifyNoReply, 0, now, verifyAttempt{}, false))...),
			one(WizardVerifyOutcomeScreen(tok, g, mo, 80, wizard.VerifySaysNotPaired, 12, now, verifyAttempt{}, false))...),
		keysDone: one(WizardDoneFrame(tok, g, mo, 80, wizard.LevelLinked, "homelink-a1b2c3", false)),
	}
}

// A frame may only name keys its screen binds.
func TestEveryScreenBindsTheKeysItsCopyNames(t *testing.T) {
	for step, frames := range guardFrames() {
		set := keysFor(step)
		if len(set.Keys) == 0 {
			t.Fatalf("%s has no key set", step)
		}
		for _, rows := range frames {
			body := plain(strings.Join(rows, "\n"))
			for _, key := range keyMentionsIn(body) {
				if !set.has(key) {
					t.Fatalf("%s: the copy names %q and the screen does not bind it.\nBound: %v\n%s",
						step, key, set.sortedKeys(), body)
				}
			}
		}
	}
}

// The scanner reads the two shapes the copy is allowed to use, and nothing else.
func TestTheKeyScannerReadsTheTwoShapes(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"press r to resume", []string{"r"}},
		{"press p to pair again", []string{"p"}},
		{"esc leaves the wizard", []string{"esc"}},
		{"ctrl+c to quit", []string{"ctrl+c"}},
		{"enter to continue", []string{"enter"}},
		{"a sentence with no keys in it", nil},
		{"an ordinary word like adaptor is not a key", nil},
		{"press r, then press esc", []string{"r", "esc"}},
	}
	for _, c := range cases {
		got := keyMentionsIn(c.text)
		sort.Strings(got)
		want := append([]string{}, c.want...)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%q: scanned %v, want %v", c.text, got, want)
		}
	}
}

// The table is not decoration: each entry's keys are the ones the handlers actually
// answer. This reads the source of the key handlers and fails on a binding in the
// table that no handler mentions.
func TestTheKeyTableMatchesTheHandlers(t *testing.T) {
	files := []string{
		"wizard_entry.go", "wizard_token.go", "wizard_pairing.go",
		"wizard_register.go", "wizard_provision.go",
	}
	var handlers strings.Builder
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		handlers.WriteString(string(src))
	}
	source := handlers.String()
	for _, set := range screenKeyTable {
		for _, key := range set.Keys {
			if key == keysCtrlCQuits {
				continue // handled once, before any screen, in model.go
			}
			if !mentionsBinding(source, key) {
				t.Errorf("%s claims to bind %q and no handler does", set.Step, key)
			}
		}
	}
}

// mentionsBinding reports whether the handlers mention a key at all. It is a coarse
// check on purpose: the precise behaviour of each key is a screen test's job, and
// this one exists to catch a table entry nobody implemented.
func mentionsBinding(source, key string) bool {
	switch key {
	case "enter":
		return strings.Contains(source, "tea.KeyEnter")
	case "esc":
		return strings.Contains(source, "tea.KeyEsc")
	case "ctrl+v", "ctrl+shift+v":
		// A paste arrives as KeyRunes with the Paste flag: the field accepts it, so
		// the footer's promise is kept by the rune handler rather than a key name.
		return strings.Contains(source, "tea.KeyRunes")
	case "m":
		return strings.Contains(source, "'m'") || strings.Contains(source, "\"m\"")
	}
	return strings.Contains(source, "'"+key+"'") || strings.Contains(source, "\""+key+"\"")
}
