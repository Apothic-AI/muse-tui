package ui

// The header and the wizard must not give two answers about one field (swarm-ch33).
//
// Found by launching the built app one minute after swarm-jrzb landed: the top bar
// read "link: service - paired: yes" and the wizard directly below read "Missing: a
// pairing. this machine is not paired yet". Both read the same model field, by two
// routes: the bar rendered m.paired every frame, while the wizard's facts filled
// Paired only inside the Devices status read - so on the startup ladder, before that
// read settled, the wizard had false where the bar had true.
//
// The fix is one accessor both sides read (m.linkFacts). The guard is not "the wizard
// is right" and not "the bar is right": it is that the two answers are EQUAL, checked
// in one assertion, so a future split shows up as a disagreement rather than as two
// green tests that each look plausible from where they stand.

import (
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// headerField is one field the top bar renders, read back out of the RENDERED bar.
// Reading the frame rather than the model is the point: the person sees the bar.
func headerField(bar, name string) (string, bool) {
	for _, field := range strings.Split(plain(bar), " ") {
		_ = field
	}
	marker := name + ": "
	i := strings.Index(plain(bar), marker)
	if i < 0 {
		return "", false
	}
	rest := plain(bar)[i+len(marker):]
	if j := strings.IndexAny(rest, " "); j >= 0 {
		rest = rest[:j]
	}
	return strings.TrimSpace(rest), true
}

// deviceRead builds a Devices status as the service would answer it.
func deviceRead(transport string, paired, registered bool, nodeID, museName string) DeviceStatus {
	return DeviceStatus{
		read: true, transport: transport, paired: paired,
		registered: registered, nodeID: nodeID, museName: museName,
	}
}

// TestTheHeaderAndTheWizardAgreeAboutTheLink is the same-assertion check: for each
// state the app can be in, the bar's rendered answer and the wizard's facts must be
// the same answer, and the wizard must say what follows from it.
func TestTheHeaderAndTheWizardAgreeAboutTheLink(t *testing.T) {
	cases := []struct {
		name    string
		model   func(t *testing.T) Model
		paired  bool
		missing string // what the wizard must report missing, "" for ready
	}{
		{
			// The defect: the launch knows it is paired and the status read has not
			// landed. The wizard must not say the pairing is missing.
			name: "launch knows the pairing, no status read yet",
			model: func(t *testing.T) Model {
				return launchModel(t, wizard.TransportService, true)
			},
			paired: true,
		},
		{
			name: "launch knows there is no pairing",
			model: func(t *testing.T) Model {
				return launchModel(t, wizard.TransportService, false)
			},
			paired:  false,
			missing: "a pairing",
		},
		{
			name: "the status read says paired, the launch did not know",
			model: func(t *testing.T) Model {
				m := launchModel(t, wizard.TransportService, false)
				m.surfaces.devices = deviceRead(wizard.TransportService, true, false, "", "")
				return m
			},
			paired: true,
			// Registered is still false, so the step is the waiting one: it says what
			// it is doing rather than what is missing.
			missing: "",
		},
		{
			name: "the status read says not paired, the launch did",
			model: func(t *testing.T) Model {
				m := launchModel(t, wizard.TransportService, true)
				m.surfaces.devices = deviceRead(wizard.TransportService, false, false, "", "")
				return m
			},
			paired:  false,
			missing: "a pairing",
		},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			m := sized(t, c.model(t), 120, 40)
			facts := m.registerFacts()
			bar := m.topBar(120)

			barPaired, ok := headerField(bar, "paired")
			if !ok {
				t.Fatalf("the bar does not render a pairing field: %q", plain(bar))
			}
			// THE SAME ASSERTION: the bar's word and the wizard's fact.
			if got, want := barPaired, boolStr(facts.Paired); got != want {
				t.Fatalf("the bar says paired: %s and the wizard's facts say %v "+
					"(bar %q, facts %+v): one field, two answers",
					got, facts.Paired, plain(bar), facts)
			}
			barLink, ok := headerField(bar, "link")
			if !ok {
				t.Fatalf("the bar does not render a transport field: %q", plain(bar))
			}
			if barLink != facts.Transport {
				t.Fatalf("the bar says link: %s and the wizard's facts say %q: one field, two answers",
					barLink, facts.Transport)
			}

			// And what the wizard then says must follow from those facts, not from the
			// older value it used to read.
			m.openWizard(wizard.Register)
			body := squash(plain(strings.Join(m.wizardFrame(wizard.Register), "\n")))
			if c.missing == "" {
				if strings.Contains(body, "Missing: a pairing") || strings.Contains(body, "Missing: registration") {
					t.Fatalf("the step reports something missing while the facts hold:\n%s", body)
				}
				return
			}
			_ = body
			if !strings.Contains(body, "Missing: "+c.missing) {
				t.Fatalf("the step does not report %q missing:\n%s", c.missing, body)
			}
			if c.missing != "a pairing" && strings.Contains(body, "Missing: a pairing") {
				t.Fatalf("the step reports the pairing missing while the bar says paired: yes:\n%s", body)
			}
		})
	}
}

// The action is named once per frame (swarm-ch33, second copy defect): the notice
// carries it and the footer does not repeat it, or the reverse - never both.
func TestTheBlockedStepNamesTheCheckKeyOnce(t *testing.T) {
	tok, g, mo := NewTokens(TierMono, Dark), GlyphsFor(TierMono), NewMotion(TierMono, false)
	body := plain(strings.Join(WizardRegisterBlockedScreen(tok, g, mo, 80, RegisterScreen{
		Facts: wizard.RegistrationFacts{Transport: wizard.TransportService, Paired: false},
	}), "\n"))
	// One instruction, however it is worded: counting a fixed list of phrasings would
	// measure what I remembered, so the count is over the two ways this frame can name
	// the key, summed.
	named := strings.Count(body, "press r") + strings.Count(body, "r checks")
	if named != 1 {
		t.Fatalf("the frame names the check key %d times; it must name it once, next to the reason:\n%s", named, body)
	}
	if !strings.Contains(body, "press r to check again") {
		t.Fatalf("the frame does not name the check key at all:\n%s", body)
	}
	if !strings.Contains(body, "esc goes back") {
		t.Fatalf("the frame does not keep esc in the footer:\n%s", body)
	}
}
