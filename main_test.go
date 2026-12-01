package main

// The headless end-to-end run is this project's primary proof artifact, so the
// health line it prints must resolve the hostname the same way every internal
// render path does: from the normalised envelope's payload first, with the
// deprecated flat top-level keys read only when there is no payload at all.
// muse-core's bead swarm-q9v deletes the flat layer, so a flat-only read here
// would silently print "<nil>" while the run still looked successful.

import (
	"strings"
	"testing"
)

func TestHealthLineResolvesPayloadThenFlatFallback(t *testing.T) {
	const want = "device.health hostname: vici"

	payloadOnly := map[string]any{
		"ok":     true,
		"method": "device.health",
		"error":  nil,
		"payload": map[string]any{
			"hostname": "vici",
		},
	}
	if got := healthLine(payloadOnly); got != want {
		t.Fatalf("payload-only reply: health line = %q, want %q", got, want)
	}

	flatOnly := map[string]any{
		"ok":       true,
		"method":   "device.health",
		"hostname": "vici",
	}
	if got := healthLine(flatOnly); got != want {
		t.Fatalf("flat-only reply: health line = %q, want %q", got, want)
	}

	// A payload that omits the hostname is authoritative: the deprecated flat
	// copy must not fill it in, and the line must not claim a host.
	payloadWithoutHost := map[string]any{
		"payload":  map[string]any{"uptime_seconds": float64(1)},
		"hostname": "stale-flat-host",
	}
	if got := healthLine(payloadWithoutHost); got == want || strings.Contains(got, "stale-flat-host") {
		t.Fatalf("a hostname the payload omits must not come from the flat layer: %q", got)
	}
}
