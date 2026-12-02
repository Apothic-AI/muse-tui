package acp

// Version negotiation, docs/design/lifecycle.md 5. The handshake is the
// authoritative claim: an artifact's --version line describes what is on disk,
// while _meta["ai.apothic/muse"].protocol describes the process that is actually
// answering. A core that disagrees with itself must be refused, not trusted at
// the friendlier of its two numbers.

import (
	"strings"
	"testing"
)

// handshake builds an initialize result in the shape a core sends.
func handshake(muse map[string]any) map[string]any {
	caps := map[string]any{}
	if muse != nil {
		caps["_meta"] = map[string]any{MuseMeta: muse}
	}
	return map[string]any{"protocolVersion": 1, "agentCapabilities": caps}
}

func TestNegotiationAcceptsTheProtocolThisAppSpeaks(t *testing.T) {
	init := handshake(map[string]any{"protocol": 1, "core_version": "0.1.0"})
	if err := NegotiateProtocol(init, 1); err != nil {
		t.Fatalf("an agreeing handshake was refused: %v", err)
	}
	if got := MuseCoreVersion(init); got != "0.1.0" {
		t.Fatalf("core_version = %q", got)
	}
}

// The sharpest clause in .40's wall: a core whose --version said protocol 1 and
// whose handshake says 2 runs a full turn today. It must be refused instead, and
// the sentence must name the handshake's number, not the version line's.
func TestHandshakeProtocolBeatsTheVersionLine(t *testing.T) {
	init := handshake(map[string]any{"protocol": 2})
	err := NegotiateProtocol(init, 1)
	if err == nil {
		t.Fatal("a core speaking protocol 2 was accepted by an app that speaks 1")
	}
	mismatch, ok := err.(*ProtocolMismatch)
	if !ok {
		t.Fatalf("error = %T, want *ProtocolMismatch", err)
	}
	if mismatch.TooOld() {
		t.Fatal("protocol 2 is newer than this app, not older")
	}
	msg := err.Error()
	if !strings.Contains(msg, "protocol 2") || !strings.Contains(msg, "app speaks 1") {
		t.Fatalf("sentence does not name both numbers: %q", msg)
	}
	if !strings.Contains(msg, "Press r") {
		t.Fatalf("sentence names no action: %q", msg)
	}
	// The failure must never read as a protocol error: that is what this check
	// exists to prevent.
	for _, bad := range []string{"-32601", "method not found", "JSON-RPC"} {
		if strings.Contains(msg, bad) {
			t.Fatalf("sentence reads like a protocol error (%q): %q", bad, msg)
		}
	}
}

func TestOlderCoreGetsTheUpdateTheCoreSentence(t *testing.T) {
	err := NegotiateProtocol(handshake(map[string]any{"protocol": 0}), 1)
	if err == nil {
		t.Fatal("a core speaking protocol 0 was accepted by an app that speaks 1")
	}
	mismatch := err.(*ProtocolMismatch)
	if !mismatch.TooOld() {
		t.Fatal("protocol 0 is older than this app")
	}
	msg := err.Error()
	if !strings.Contains(msg, "needs a newer muse-core") {
		t.Fatalf("wrong direction: %q", msg)
	}
	if !strings.Contains(msg, "found 0") {
		t.Fatalf("sentence does not name what it found: %q", msg)
	}
}

// Absence is not compatibility: a core with no Muse block predates the check.
func TestMissingMuseBlockIsTreatedAsTooOld(t *testing.T) {
	for name, init := range map[string]map[string]any{
		"no capabilities": {},
		"no _meta":        {"agentCapabilities": map[string]any{}},
		"no muse block":   handshake(nil),
		"no protocol key": handshake(map[string]any{"core_version": "0.1.0"}),
	} {
		err := NegotiateProtocol(init, 1)
		if err == nil {
			t.Fatalf("%s: a handshake with no protocol was accepted", name)
		}
		mismatch, ok := err.(*ProtocolMismatch)
		if !ok || mismatch.Known {
			t.Fatalf("%s: error = %#v, want an unknown-protocol mismatch", name, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "needs a newer muse-core") || !strings.Contains(msg, "found none") {
			t.Fatalf("%s: unknown protocol did not take the too-old sentence: %q", name, msg)
		}
	}
}

// A build with no compiled requirement does not negotiate, and must not pretend
// the handshake agreed: it returns nil only because it has nothing to compare.
func TestNoCompiledRequirementSkipsTheCheck(t *testing.T) {
	if err := NegotiateProtocol(handshake(map[string]any{"protocol": 7}), 0); err != nil {
		t.Fatalf("a build with no required protocol refused a core: %v", err)
	}
}

// The protocol may arrive as a float from JSON; an int in a hand-built result is
// equally valid, and both must be read.
func TestProtocolIsReadFromFloatAndInt(t *testing.T) {
	if p, ok := HandshakeProtocol(handshake(map[string]any{"protocol": float64(2)})); !ok || p != 2 {
		t.Fatalf("float protocol read as %d (known=%v)", p, ok)
	}
	if p, ok := HandshakeProtocol(handshake(map[string]any{"protocol": 2})); !ok || p != 2 {
		t.Fatalf("int protocol read as %d (known=%v)", p, ok)
	}
	if _, ok := HandshakeProtocol(handshake(map[string]any{"protocol": "2"})); ok {
		t.Fatal("a string protocol was accepted as a number")
	}
}
