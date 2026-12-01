package main

// The headless end-to-end run is this project's primary proof artifact, so the
// health line it prints must resolve the hostname the same way every internal
// render path does: from the normalised envelope's payload first, with the
// deprecated flat top-level keys read only when there is no payload at all.
// muse-core's bead swarm-q9v deletes the flat layer, so a flat-only read here
// would silently print "<nil>" while the run still looked successful.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/session"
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

// The core is spawned with an environment it can actually start in. The launcher
// needs HOME (it looks for its venv there) and PATH (it calls python3), and the
// mock state root is passed explicitly so the child never re-derives XDG.
func TestCoreEnvFillsWhatACleanLaunchLacks(t *testing.T) {
	roots := session.Roots{Home: "/home/passwd-entry", State: "/state", Data: "/data"}
	t.Setenv("PATH", "") // env -i has no PATH

	env := coreEnv(nil, roots, true)
	got := envMap(env)
	if got["HOME"] != roots.Home {
		t.Fatalf("HOME = %q, want %q", got["HOME"], roots.Home)
	}
	if got["PATH"] != "/usr/bin:/bin" {
		t.Fatalf("PATH = %q, want the OS default", got["PATH"])
	}
	if got["MUSE_LINK_TRANSPORT"] != "mock" {
		t.Fatalf("MUSE_LINK_TRANSPORT = %q, want mock from --mock", got["MUSE_LINK_TRANSPORT"])
	}
	if want := filepath.Join(roots.State, "mock"); got["MUSE_MOCK_STATE_DIR"] != want {
		t.Fatalf("MUSE_MOCK_STATE_DIR = %q, want %q", got["MUSE_MOCK_STATE_DIR"], want)
	}
}

// --mock wins over an inherited variable, and a run without --mock does not
// invent one: mock is chosen by the flag, not by a variable going missing.
func TestCoreEnvOverridesAndPreserves(t *testing.T) {
	roots := session.Roots{Home: "/home/h", State: "/state"}
	t.Setenv("PATH", "/usr/local/bin")
	base := []string{
		"HOME=/stale",
		"PATH=/usr/local/bin",
		"MUSE_LINK_TRANSPORT=real",
		"LANG=en_US.UTF-8",
		"HERDR_PANE_ID=w7D:p1",
	}

	got := envMap(coreEnv(base, roots, true))
	if got["HOME"] != roots.Home {
		t.Errorf("HOME = %q, want the resolved home %q", got["HOME"], roots.Home)
	}
	if got["MUSE_LINK_TRANSPORT"] != "mock" {
		t.Errorf("--mock must win: MUSE_LINK_TRANSPORT = %q", got["MUSE_LINK_TRANSPORT"])
	}
	if got["PATH"] != "/usr/local/bin" {
		t.Errorf("an existing PATH must be kept, got %q", got["PATH"])
	}
	if got["LANG"] != "en_US.UTF-8" || got["HERDR_PANE_ID"] != "w7D:p1" {
		t.Errorf("unrelated variables were dropped: %#v", got)
	}

	plain := envMap(coreEnv(base, roots, false))
	if plain["MUSE_LINK_TRANSPORT"] != "real" {
		t.Errorf("without --mock the inherited transport must stand, got %q", plain["MUSE_LINK_TRANSPORT"])
	}
	if _, ok := plain["MUSE_MOCK_STATE_DIR"]; ok {
		t.Errorf("without --mock no mock state dir may be passed: %#v", plain)
	}

	// A clean base yields only what the child needs: HOME is always passed, PATH
	// only when the parent has none, and nothing is invented beyond that.
	clean := envMap(coreEnv([]string{"LANG=C"}, roots, false))
	if len(clean) != 2 || clean["HOME"] != roots.Home || clean["LANG"] != "C" {
		t.Fatalf("clean env = %#v, want HOME and LANG only", clean)
	}
}

// envMap turns an environ slice into a map for assertions.
func envMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, kv := range env {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		out[key] = value
	}
	return out
}
