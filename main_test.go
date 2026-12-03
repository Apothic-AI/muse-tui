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

	"github.com/Apothic-AI/muse-tui/internal/lifecycle"
	"github.com/Apothic-AI/muse-tui/internal/wizard"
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

// The core is told how to run by argument. Nothing on the spawn path carries a
// MUSE_* variable, so a mock run is mock because it was asked for and the state
// root cannot disagree with the TUI's.
func TestSpawnArgvCarriesTheFlags(t *testing.T) {
	core := lifecycle.Core{Path: "/opt/core/bin/muse-core", Source: lifecycle.SourceManaged}
	argv := core.Argv(lifecycle.Spawn{Transport: "mock", StateDir: "/state/mock"})
	want := []string{"/opt/core/bin/muse-core", "--transport", "mock", "--state-dir", "/state/mock"}
	if strings.Join(argv, " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %q, want %q", argv, want)
	}
	for _, word := range argv {
		if strings.HasPrefix(word, "MUSE_") || strings.Contains(word, "MUSE_") {
			t.Fatalf("argv carries a variable: %q", argv)
		}
	}

	// The optional flags are omitted when they were not given. An empty transport is
	// the SERVICE socket (swarm-q9h5): real is the direct-Link fallback a person asks
	// for, and defaulting to it made every flagless run fail while the service socket
	// sat unused.
	full := core.Argv(lifecycle.Spawn{Transport: "real", StateDir: "/s", SDKSource: "/sdk", Endpoint: "/sock"})
	if got := strings.Join(full, " "); got != "/opt/core/bin/muse-core --transport real --state-dir /s --sdk-src /sdk --endpoint /sock" {
		t.Fatalf("full argv = %q", got)
	}
	bare := core.Argv(lifecycle.Spawn{})
	if got := strings.Join(bare, " "); got != "/opt/core/bin/muse-core --transport service" {
		t.Fatalf("bare argv = %q, want the service socket", got)
	}
	for _, word := range bare {
		if word == "real" {
			t.Fatalf("the flagless spawn asks for the direct-Link fallback: %q", bare)
		}
	}
}

// swarm-q9h5: the product promise is that a flagless run means the SERVICE socket.
// This is the mechanical red proof the bead asked for - no flag, no "real" - and it
// exists because nothing asserted it while the code spawned the fallback.
func TestFlaglessTransportIsTheServiceSocket(t *testing.T) {
	for _, tc := range []struct {
		name          string
		mock, real    bool
		wantTransport string
	}{
		{"neither flag", false, false, "service"},
		{"--mock", true, false, "mock"},
		{"--real", false, true, "real"},
	} {
		if got := transportFor(tc.mock, tc.real); got != tc.wantTransport {
			t.Errorf("%s: transport = %q, want %q", tc.name, got, tc.wantTransport)
		}
	}
	core := lifecycle.Core{Path: "/opt/core/bin/muse-core"}
	argv := core.Argv(lifecycle.Spawn{Transport: transportFor(false, false)})
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "--transport service") {
		t.Fatalf("a flagless launch builds %q, want --transport service", joined)
	}
	if strings.Contains(joined, "--transport real") {
		t.Fatalf("a flagless launch still asks for the direct-Link fallback: %q", joined)
	}
}

// The child environment is an allowlist, not the parent's environment with a few
// overrides: a token or a transport variable in the parent cannot reach the core.
func TestChildEnvIsOnlyTheAllowlist(t *testing.T) {
	parent := []string{
		"HOME=/stale", "PATH=/usr/local/bin", "LANG=en_US.UTF-8", "LC_ALL=C.UTF-8",
		"TMPDIR=/tmp/x", "HERDR_PANE_ID=w7D:p1",
		"MUSE_LINK_TRANSPORT=real", "MUSE_MOCK_STATE_DIR=/tmp/m", "MUSEGADGET_STATE_DIR=/tmp/g",
		"MUSE_SDK_TOKEN=secret", "GITHUB_TOKEN=secret",
	}
	env := lifecycle.ChildEnv("/home/passwd-entry", parent)
	got := envMap(env)
	if got["HOME"] != "/home/passwd-entry" {
		t.Fatalf("HOME = %q, want the resolved home", got["HOME"])
	}
	if got["PATH"] != lifecycle.FixedPATH {
		t.Fatalf("PATH = %q, want the fixed %q", got["PATH"], lifecycle.FixedPATH)
	}
	for _, key := range []string{"LANG", "LC_ALL", "TMPDIR", "HERDR_PANE_ID"} {
		if _, ok := got[key]; !ok {
			t.Errorf("allowed key %q was dropped: %#v", key, got)
		}
	}
	for _, key := range []string{"MUSE_LINK_TRANSPORT", "MUSE_MOCK_STATE_DIR", "MUSEGADGET_STATE_DIR", "MUSE_SDK_TOKEN", "GITHUB_TOKEN"} {
		if _, ok := got[key]; ok {
			t.Errorf("%q reached the child: %#v", key, got)
		}
	}
	for key := range got {
		if !lifecycle.Allowed(key) {
			t.Errorf("%q is not on the allowlist", key)
		}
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

// swarm-jrzb: the wizard's readiness rule must treat every transport this product
// can launch as the product does.
//
// shell fixed the flagless default to the service socket in swarm-q9h5, and the
// wizard's registration rule kept testing for the string "real" - so on the ordinary
// path the app answered Muse and its own wizard said Muse could not see the machine.
// The cause was a rule stated over ONE literal; the fix states it over the SET, and
// this guard walks the set the flags can actually produce, so a fourth transport (or
// a mapping change) fails here rather than on a person's first screen.
func TestEveryLaunchedTransportIsClassifiedByTheWizard(t *testing.T) {
	launched := map[string]bool{} // transport -> reachable from the flags
	for _, tc := range []struct {
		mock, real bool
	}{
		{false, false}, // the flagless default
		{true, false},
		{false, true},
	} {
		launched[transportFor(tc.mock, tc.real)] = true
	}

	// The set the wizard classifies and the set the flags produce must be the same
	// set: a transport the app can launch and the wizard has never heard of is how a
	// live link reads as "not real".
	declared := map[string]bool{}
	for _, transport := range wizard.Transports() {
		declared[transport] = true
	}
	for transport := range launched {
		if !declared[transport] {
			t.Errorf("the app can launch transport %q and wizard.Transports() does not declare it, "+
				"so nothing classifies it as live or mock", transport)
		}
	}
	for transport := range declared {
		if !launched[transport] {
			t.Errorf("wizard.Transports() declares %q and no flag combination launches it", transport)
		}
	}

	// And the classification itself, over the whole set rather than one case: the
	// service socket and the direct Link are live, the mock is not, and an unknown
	// value is not live either.
	for _, transport := range wizard.Transports() {
		wantLive := transport != wizard.TransportMock
		if got := wizard.Live(transport); got != wantLive {
			t.Errorf("wizard.Live(%q) = %v, want %v", transport, got, wantLive)
		}
		// The wizard's registration rule must agree with that classification, with all
		// three other facts true, so the transport is the only variable.
		facts := wizard.RegistrationFacts{Transport: transport, Paired: true, Registered: true, NodeID: "node-1"}
		reg := wizard.RegistrationOf(facts)
		if wantLive {
			if reg.Phase != wizard.RegReady || !reg.Ready {
				t.Errorf("transport %q is live and all four facts hold, yet registration is %v (%q): "+
					"this is the flagless path being told it is not live", transport, reg.Phase, reg.Blocked)
			}
			continue
		}
		if reg.Ready {
			t.Errorf("transport %q is not live and registration is ready", transport)
		}
		if !strings.Contains(strings.ToLower(reg.Blocked), "mock") {
			t.Errorf("the mock refusal says %q; it must name the mock link as the reason", reg.Blocked)
		}
	}

	// The default is the case that broke: no flags must be a LIVE transport, whatever
	// the vocabulary is today.
	if def := transportFor(false, false); !wizard.Live(def) {
		t.Fatalf("a flagless launch uses transport %q and the wizard does not consider it live, "+
			"so the ordinary path can never register", def)
	}
}
