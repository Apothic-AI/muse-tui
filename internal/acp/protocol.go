package acp

// Version negotiation, docs/design/lifecycle.md 5.
//
// Two numbers describe a core, and they answer different questions. The
// `--version` line is what the artifact claims about itself on disk; the
// `_meta["ai.apothic/muse"].protocol` integer in the initialize result is what
// the running process actually speaks. Only the second one is authoritative,
// because it is answered after the protocol channel exists: a core whose version
// line says 1 and whose handshake says 2 will run a full turn against an
// extension surface this app does not know.
//
// A mismatch is fatal but repairable, and it is never a protocol error. "-32601
// Method not found" is what a mismatch looks like when nobody checked: the turn
// fails later, in the middle of something, with a sentence about a method. One
// sentence here, naming both numbers and the action, is the whole point.
//
// Absence is not compatibility. A handshake with no Muse block is "core too old,
// protocol unknown" and takes the same sentence as a core that declares an older
// number.

import "fmt"

// MuseMeta is the reverse-DNS namespace the Muse surface lives under.
const MuseMeta = "ai.apothic/muse"

// HandshakeProtocol reads the protocol integer a running core advertises in its
// initialize result. known is false when the block or the field is absent, which
// means the core predates the check rather than that it agrees.
func HandshakeProtocol(init map[string]any) (proto int, known bool) {
	caps, _ := init["agentCapabilities"].(map[string]any)
	meta, _ := caps["_meta"].(map[string]any)
	muse, _ := meta[MuseMeta].(map[string]any)
	if muse == nil {
		return 0, false
	}
	switch n := muse["protocol"].(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	}
	return 0, false
}

// MuseCoreVersion is the core_version the handshake advertised, for diagnostics
// only. It is never a gate: gating on semver makes a rebuild mandatory for a
// cosmetic change.
func MuseCoreVersion(init map[string]any) string {
	caps, _ := init["agentCapabilities"].(map[string]any)
	meta, _ := caps["_meta"].(map[string]any)
	muse, _ := meta[MuseMeta].(map[string]any)
	if muse == nil {
		return ""
	}
	v, _ := muse["core_version"].(string)
	return v
}

// ProtocolMismatch is a core this app cannot speak to.
type ProtocolMismatch struct {
	// Want is the protocol this app speaks.
	Want int
	// Found is what the handshake advertised; meaningful only when Known.
	Found int
	// Known is false when the handshake carried no protocol at all.
	Known bool
}

// Error is the one sentence a person reads. It says which number is which and
// what to do; it never mentions a JSON-RPC code, because by the time this is
// reported no request beyond initialize has been sent.
func (e *ProtocolMismatch) Error() string {
	if !e.Known {
		return fmt.Sprintf(
			"This app needs a newer muse-core (protocol %d, found none). Press r to update it.", e.Want)
	}
	if e.Found < e.Want {
		return fmt.Sprintf(
			"This app needs a newer muse-core (protocol %d, found %d). Press r to update it.",
			e.Want, e.Found)
	}
	return fmt.Sprintf(
		"This app is older than its muse-core (protocol %d, app speaks %d). Press r to update the app.",
		e.Found, e.Want)
}

// TooOld reports whether the core is behind this app, which is the direction a
// core reinstall can fix.
func (e *ProtocolMismatch) TooOld() bool { return !e.Known || e.Found < e.Want }

// NegotiateProtocol compares the handshake against the protocol this app speaks
// and returns a *ProtocolMismatch when they disagree.
func NegotiateProtocol(init map[string]any, want int) error {
	if want <= 0 {
		// No compiled requirement means this build does not negotiate; treating
		// that as agreement would silently accept any core.
		return nil
	}
	found, known := HandshakeProtocol(init)
	if known && found == want {
		return nil
	}
	return &ProtocolMismatch{Want: want, Found: found, Known: known}
}
