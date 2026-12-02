package ui

// The named reply frames swarm-erj.54 asks for: /health, /status in mock and in
// real, /info, /doctor with one failure, and an unknown extension - recorded in
// mono and 256 at 80 columns through the one recorder (swarm-erj.55).
//
// The decoders take no tier, so the two recordings are byte-identical below the
// header. That is the assertion, not an accident: this layer is text first and
// colour second (design-system 1), and TestReplyDecodersAreTierIndependent holds
// the pair to it.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// replyFixture is one named reply: a decoder, its payload, and nothing else.
type replyFixture struct {
	name  string
	reply func(map[string]any) (string, error)
	out   map[string]any
}

// replyFixtures are the six frames the bead names.
func replyFixtures() []replyFixture {
	return []replyFixture{
		{"reply-status-mock", statusReply, statusPayload(map[string]any{
			"transport": "mock",
			"detail":    "mock transport: no pairing, no live Muse",
		})},
		{"reply-status-real", statusReply, statusPayload(map[string]any{
			"transport":  "real",
			"paired":     true,
			"registered": true,
			"node_id":    "a1b2c3",
			"muse_name":  "Spark",
		})},
		{"reply-health", healthReply, healthPayload(map[string]any{
			"hostname":      "vici",
			"version":       "muse-core/0.1.0",
			"uptime_s":      float64(3*86400 + 4*3600),
			"load":          []any{float64(0.42), float64(0.51), float64(0.6)},
			"memory_mb":     map[string]any{"total": float64(15974), "available": float64(5324)},
			"disk_gb":       map[string]any{"total": float64(460), "free": float64(120.4)},
			"temperature_c": float64(42),
		})},
		{"reply-info", infoReply, map[string]any{"ok": true, "stdout": infoText, "stderr": ""}},
		{"reply-doctor-one-failure", doctorReply, map[string]any{"ok": true, "stdout": doctorText, "stderr": ""}},
		{"reply-unknown", unknownReply("_ai.apothic/muse/thing"), map[string]any{
			"ok": true, "method": "thing",
			"payload": map[string]any{"alpha": 1, "beta": 2, "gamma": 3, "delta": 4},
		}},
	}
}

// replyLines runs one fixture and returns its rows.
func replyLines(t *testing.T, f replyFixture) []string {
	t.Helper()
	body, err := f.reply(f.out)
	if err != nil {
		t.Fatalf("%s: %v", f.name, err)
	}
	return strings.Split(body, "\n")
}

// TestReplyGoldens records every fixture at all four tiers (swarm-jrbn): a tier
// that is not recorded is a tier nobody has looked at. A reply that changes its
// copy shows up as a diff of the whole block, at every tier.
func TestReplyGoldens(t *testing.T) {
	for _, tier := range allTiers {
		for _, f := range replyFixtures() {
			f := f
			frame(t, tier, 80, f.name, func(Tokens, Glyphs, Motion) []string {
				return replyLines(t, f)
			})
		}
	}
}

// TestReplyDecodersAreTierIndependent: the pair of recordings differs only in
// its header line, because nothing in this layer is styled.
func TestReplyDecodersAreTierIndependent(t *testing.T) {
	for _, f := range replyFixtures() {
		mono, err := goldenBody(filepath.Join("testdata", TierMono.String(), f.name+".golden"))
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		coloured, err := goldenBody(filepath.Join("testdata", Tier256.String(), f.name+".golden"))
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		if mono != coloured {
			t.Fatalf("%s: the two tiers drew different text:\nmono:\n%s\n256:\n%s", f.name, mono, coloured)
		}
	}
}

// TestNoReplyShowsPayloadMatter is the bead's own acceptance list, asserted
// rather than left to a reader of six files: none of the decoded replies may
// contain a map dump, a bare brace or a quoted key.
func TestNoReplyShowsPayloadMatter(t *testing.T) {
	for _, f := range replyFixtures() {
		body := strings.Join(replyLines(t, f), "\n")
		for _, bad := range []string{"map[", "{", "}", `":`} {
			if strings.Contains(body, bad) {
				t.Fatalf("%s contains %q:\n%s", f.name, bad, body)
			}
		}
	}
}

// goldenBody reads a recorded frame without its header line, so two recordings
// can be compared as what they draw rather than as the tier and width they claim.
func goldenBody(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	text := string(raw)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return text[i+1:], nil
	}
	return "", nil
}
