package ui

// The panels' gap copy is a claim about the other half of the app, so these tests
// check it against the other half's own words (swarm-erj.75).
//
// The fixture is a recording, not a hope: testdata/fixtures/capability/core-surfaces.json is
// what this worktree's muse-core answered when asked _ai.apothic/muse/core/surfaces,
// captured with its own module importable. A test that compared the client against a
// string hand-written here would agree with itself forever.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recordedCapabilities is the core's answer as it was recorded.
func recordedCapabilities(t *testing.T) map[string]any {
	t.Helper()
	// A recorded payload, not a rendered frame (swarm-51sj): fixtures live under
	// testdata/fixtures/<subject>/ so a directory can never be mistaken for a tier
	// family, and the golden guard can keep frames and payloads apart.
	raw, err := os.ReadFile(filepath.Join("testdata", "fixtures", "capability", "core-surfaces.json"))
	if err != nil {
		t.Fatalf("read the recorded core answer: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("the recorded core answer is not JSON: %v", err)
	}
	return out
}

// coreSource stands in for muse-core: it answers the capability method with the
// recording, and fails every other method the panel might try.
func coreSource(t *testing.T) sendFunc {
	t.Helper()
	recorded := recordedCapabilities(t)
	return func(method string, params map[string]any) (map[string]any, error) {
		if method == capabilityMethod {
			return recorded, nil
		}
		t.Errorf("the client called %q while reading capabilities; that read must be the one it asked for", method)
		return nil, nil
	}
}

// A client that never answers is the state this suite is most often in.
func silentSource(t *testing.T) sendFunc {
	t.Helper()
	return func(method string, params map[string]any) (map[string]any, error) {
		return nil, errNoAnswer
	}
}

type nameErr string

func (e nameErr) Error() string { return string(e) }

const errNoAnswer = nameErr("no core answered this request")

// askCapabilities runs the model's capability command the way the runtime does and
// returns the panel host after the answer has been applied.
func askCapabilities(t *testing.T, send sendFunc) *Surfaces {
	t.Helper()
	s := testSurfaces(mockFacts())
	s.send = send
	cmd := s.Capability()
	if cmd == nil {
		t.Fatal("a host with a client issued no capability question")
	}
	s.Apply(cmd())
	return s
}

// The five panels the Link cannot supply name their bead and the core's sentence
// together: the sentence says what is missing, the bead says who is closing it.
func TestAbsenceIsStatedWithItsBeadForTheFive(t *testing.T) {
	s := askCapabilities(t, coreSource(t))
	for _, sf := range surfaceList {
		if sf.gap == "" {
			continue
		}
		s.Back()
		s.Open(sf.id)

		flat := flatten(s.View())
		if got := s.State(sf.id); got != PanelUnavailable {
			t.Fatalf("%s: state = %v, want PanelUnavailable", sf.id, got)
		}
		if !strings.Contains(flat, "unavailable over Link") {
			t.Fatalf("%s: the panel does not say it is unavailable:\n%s", sf.id, flat)
		}
		if !strings.Contains(flat, sf.bead) {
			t.Fatalf("%s: the panel does not name the bead that closes the gap (%s):\n%s",
				sf.id, sf.bead, flat)
		}
	}

	// The recording must be the evidence for that, not an assumption about it: a
	// core that says nothing is readable would make the test above pass for the
	// wrong reason.
	recorded := recordedCapabilities(t)
	surfaces, _ := recorded["surfaces"].(map[string]any)
	for _, name := range []string{"feed", "ideas", "goals", "library", "spaces"} {
		entry, ok := surfaces[name].(map[string]any)
		if !ok {
			t.Fatalf("the recording has no entry for %q", name)
		}
		if supported, _ := entry["supported"].(bool); supported {
			t.Fatalf("the recording says %q is supported; this test is asserting an absence that no longer exists, "+
				"and the bead note must say which method appeared", name)
		}
	}
}

// What the panel draws is the core's sentence, not this build's memory of it. Two
// cores that disagree must produce two different panels: if they do not, the copy
// was never sourced and this bead did nothing.
func TestTheCoreReasonOutranksTheLocalCopy(t *testing.T) {
	recorded := recordedCapabilities(t)
	surfaces, _ := recorded["surfaces"].(map[string]any)
	feed, _ := surfaces["feed"].(map[string]any)
	feed["reason"] = "a reason no one wrote in this client"
	feed["would_close_it"] = "a door no one wrote in this client"
	surfaces["feed"] = feed

	answered := askCapabilities(t, func(method string, params map[string]any) (map[string]any, error) {
		return recorded, nil
	})
	answered.Open(SurfaceFeed)
	flat := flatten(answered.View())

	for _, want := range []string{"a reason no one wrote in this client", "a door no one wrote in this client", "swarm-72k"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("the panel does not carry the core's own words (%q):\n%s", want, flat)
		}
	}
	if strings.Contains(flat, staticGapLines(surfaceByID(SurfaceFeed))[2].text) {
		t.Fatalf("the panel drew this build's copy even though the core answered:\n%s", flat)
	}
}

// A core that does not answer changes nothing on the screen: silence is not a new
// fact about the Link, and an unreachable core must not be reported as a gap.
func TestNoCoreAnswerKeepsThisBuildsCopy(t *testing.T) {
	silent := askCapabilities(t, silentSource(t))
	for _, sf := range surfaceList {
		if sf.gap == "" {
			continue
		}
		silent.Back()
		silent.Open(sf.id)
		flat := flatten(silent.View())

		if !strings.Contains(flat, flatten(sf.gap)) {
			t.Fatalf("%s: with no core answer the panel lost this build's sentence:\n%s", sf.id, flat)
		}
		if !strings.Contains(flat, sf.bead) {
			t.Fatalf("%s: with no core answer the panel lost its bead (%s):\n%s", sf.id, sf.bead, flat)
		}
		if strings.Contains(flat, "checked:") {
			t.Fatalf("%s: the panel claims evidence from a core that never answered:\n%s", sf.id, flat)
		}
	}

	// And the same for a client built with no seam at all.
	byHand := testSurfaces(mockFacts())
	byHand.Open(SurfaceFeed)
	if !strings.Contains(flatten(byHand.View()), flatten(surfaceByID(SurfaceFeed).gap)) {
		t.Fatal("a host with no client stopped drawing this build's own copy")
	}
}

// An advertised read is a wait from the keystroke, and an answered one says so
// without inventing rows. This is the shape the five take the day Link grows them.
func TestAnAdvertisedReadIsAWaitThenAnAnswer(t *testing.T) {
	advertised := map[SurfaceID]capabilityEntry{
		SurfaceFeed: {
			supported:    true,
			via:          []string{"ai.apothic/muse/feed", "ai.apothic/muse/link/status"},
			wouldCloseIt: "",
		},
	}
	s := testSurfaces(mockFacts())
	s.send = func(method string, params map[string]any) (map[string]any, error) {
		if method == "ai.apothic/muse/feed" {
			return map[string]any{"posts": []any{}}, nil
		}
		return nil, nameErr("unexpected method " + method)
	}
	s.Apply(capabilitiesMsg{capabilities: advertised, checked: "now"})

	if cmd := s.Open(SurfaceFeed); cmd == nil {
		t.Fatal("an advertised surface opened with no read")
	}
	if got := s.State(SurfaceFeed); got != PanelLoading {
		t.Fatalf("state just after opening = %v, want PanelLoading", got)
	}
	if !s.Loading(SurfaceFeed) {
		t.Fatal("the panel does not report its read as in flight, so the shell will not arm the engine")
	}
	if got := flatten(s.View()); !strings.Contains(got, "reading") || strings.TrimSpace(got) == "" {
		t.Fatalf("an advertised read must be a wait: %q", got)
	}
	// The method the client chose is the one the core named, not a guess from the id.
	if !strings.Contains(flatten(s.View()), "ai.apothic/muse/feed") {
		t.Fatalf("the wait does not name the method being read:\n%s", s.View())
	}

	s.Apply(surfaceReadMsg{id: SurfaceFeed, method: "ai.apothic/muse/feed"})
	if s.Loading(SurfaceFeed) {
		t.Fatal("the panel still reports the read in flight after the answer")
	}
	flat := flatten(s.View())
	if !strings.Contains(flat, "answered") || !strings.Contains(flat, "ai.apothic/muse/feed") {
		t.Fatalf("the answered panel does not say what answered:\n%s", flat)
	}
	if !strings.Contains(flat, "No rows are drawn here") {
		t.Fatalf("the answered panel draws rows it has no renderer for:\n%s", flat)
	}
	if strings.Contains(flat, "unavailable over Link") {
		t.Fatalf("an answered surface is drawn as a Link gap:\n%s", flat)
	}
}

// A read that fails is a failure with its own sentence, not a blank and not a
// wait forever.
func TestAnAdvertisedReadThatFailsSaysSo(t *testing.T) {
	s := testSurfaces(mockFacts())
	s.send = func(method string, params map[string]any) (map[string]any, error) {
		return nil, nameErr("the gadget went away mid-read")
	}
	s.Apply(capabilitiesMsg{capabilities: map[SurfaceID]capabilityEntry{
		SurfaceFeed: {supported: true, via: []string{"ai.apothic/muse/feed"}},
	}})

	s.Apply(surfaceReadMsg{id: SurfaceFeed, method: "ai.apothic/muse/feed", err: nameErr("the gadget went away mid-read")})
	s.Open(SurfaceFeed)

	flat := flatten(s.View())
	if !strings.Contains(flat, "did not answer") {
		t.Fatalf("a failed advertised read is not stated:\n%s", flat)
	}
	if !strings.Contains(flat, "the gadget went away mid-read") {
		t.Fatalf("the panel lost the reason:\n%s", flat)
	}
}

// The clause the bead was asked for: the day Link grows a read for one of the five,
// that panel must already be a wait and then an answer, never a blank.
//
// It is a test over both answers rather than one that skips while the answer is
// "unsupported". A skip is invisible in the suite, and a skip written today would
// be copied by the next five beads without anyone re-reading why it was there; this
// runs now, fails now if the wait or the answer path regresses, and needs no edit
// when the map changes.
func TestEveryUnreadablePanelTakesBothAnswers(t *testing.T) {
	five := []SurfaceID{SurfaceFeed, SurfaceIdeas, SurfaceGoals, SurfaceLibrary, SurfaceSpaces}

	for _, id := range five {
		method := "ai.apothic/muse/link/" + string(id)

		t.Run(string(id)+"/unsupported", func(t *testing.T) {
			reason := "CORE-SAYS-NO-" + strings.ToUpper(string(id))
			s := testSurfaces(mockFacts())
			s.Apply(capabilitiesMsg{capabilities: map[SurfaceID]capabilityEntry{
				id: {supported: false, reason: reason, evidence: "checked the SDK", wouldCloseIt: "an upstream read"},
			}})
			// Open issues no read for an unsupported surface: nothing to answer.
			if cmd := s.Open(id); cmd != nil {
				t.Fatalf("%s: an unsupported surface issued a read", id)
			}
			flat := flatten(s.View())
			for _, want := range []string{reason, "swarm-72k", "No rows are drawn here"} {
				if !strings.Contains(flat, want) {
					t.Fatalf("%s: unsupported panel is missing %q:\n%s", id, want, flat)
				}
			}
			if strings.Contains(flat, "reading") {
				t.Fatalf("%s: an unsupported surface claims to be reading:\n%s", id, flat)
			}
			if strings.Contains(flat, "the Link can read this") {
				t.Fatalf("%s: an unsupported surface claims the Link can read it:\n%s", id, flat)
			}
		})

		t.Run(string(id)+"/supported-no-reader", func(t *testing.T) {
			s := testSurfaces(mockFacts())
			s.send = func(got string, params map[string]any) (map[string]any, error) {
				if got != method {
					t.Errorf("the client read %q, want the method the core named (%q)", got, method)
				}
				return map[string]any{"rows": []any{}}, nil
			}
			s.Apply(capabilitiesMsg{capabilities: map[SurfaceID]capabilityEntry{
				id: {supported: true, via: []string{method}},
			}})

			if cmd := s.Open(id); cmd == nil {
				t.Fatalf("%s: the core advertises a read and the panel issues none", id)
			}
			places := flatten(s.View())
			if !strings.Contains(places, "reading "+method) {
				t.Fatalf("%s: the wait does not say it is reading %q:\n%s", id, method, places)
			}
			if !strings.Contains(places, "esc to leave") {
				t.Fatalf("%s: an advertised read's wait does not name the way out:\n%s", id, places)
			}

			s.Apply(surfaceReadMsg{id: id, method: method})
			if s.Loading(id) {
				t.Fatalf("%s: the panel still claims to be reading after the answer", id)
			}
			answered := flatten(s.View())
			for _, want := range []string{"answered · " + method, "No rows are drawn here"} {
				if !strings.Contains(answered, want) {
					t.Fatalf("%s: answered panel is missing %q:\n%s", id, want, answered)
				}
			}
			if strings.Contains(answered, "unavailable over Link") {
				t.Fatalf("%s: an answered surface is drawn as a Link gap:\n%s", id, answered)
			}
		})
	}
}
