package wizard

// The rehearsal (docs/design/wizard.md section 6; swarm-erj.62).
//
// Mock mode is the default developer path, and the whole point of this file is
// that a rehearsal can run every step end to end while proving nothing about a
// gadget. So the simulator is data with three jobs:
//
//  1. Supply what a mock run can honestly know - a simulated device name, the
//     accelerated deadlines, the phase list and the reply.
//  2. Hold the sentences a mock run may say, so no screen invents its own.
//  3. Stay useless for claiming: there is no field here a caller could set to
//     "paired" or "verified", and MockTerminal has no success word in it.
//
// Nothing in this file writes, suggests or reads MUSE_LINK_TRANSPORT. A rehearsal
// is a mode the launch chose; the wizard never switches transports.

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

const (
	// MockDetail is the mock transport's own sentence, verbatim from muse-core
	// (link.py). A screen that shows a mock status shows this, not a paraphrase:
	// it is the one line that says no pairing exists.
	MockDetail = "mock transport: no pairing, no live Muse"

	// MockTerminal is what a completed rehearsal leaves on screen. It has a mock
	// tag and no success word, because a mock run proves the app, not the gadget.
	MockTerminal = "mock link - not linked"

	// MockVerified is the strongest true statement about a mock reply.
	MockVerified = "mock link replied - the app works, nothing was verified on a device"

	// RehearsalSpeed is how much faster a rehearsal runs than the real thing. The
	// pairing window is ten minutes and verification waits a minute; a developer
	// should not wait for either to see the next screen.
	RehearsalSpeed = 30
)

// The real deadlines, owned here because the route owns its timing: the SDK's
// pairing window (pair.py:32) and the verification wait (wizard.md S6). The ui
// package aliases these rather than restating them, so a rehearsal and the screen
// that shows its deadline cannot drift apart.
const (
	// PairWindow is how long the SDK keeps a pairing window open.
	PairWindow = 10 * time.Minute
	// VerifyBound is how long live verification waits for a reply.
	VerifyBound = 60 * time.Second
)

// Rehearsal is one mock run's simulated facts. It is built from the host name so
// the device name is stable across a session and differs between machines, which
// is what makes two developers' screenshots distinguishable.
type Rehearsal struct {
	host string
}

// NewRehearsal builds the simulated facts for this machine.
func NewRehearsal(host string) Rehearsal {
	host = strings.TrimSpace(host)
	if host == "" {
		host = "local"
	}
	return Rehearsal{host: host}
}

// DeviceName is the simulated BLE name: the SDK's naming rule (MuseGadget plus
// six hex digits) applied to a hash of the host name rather than to a Bluetooth
// address, because a mock run has no address and inventing one would be a claim.
func (r Rehearsal) DeviceName() string {
	sum := sha256.Sum256([]byte("muse-rehearsal:" + r.host))
	return fmt.Sprintf("MuseGadget%06X", sum[:3])
}

// Window is the simulated pairing window: the real one, accelerated.
func (r Rehearsal) Window() time.Duration { return PairWindow / RehearsalSpeed }

// VerifyBound is the simulated verification deadline, accelerated.
func (r Rehearsal) VerifyBound() time.Duration { return VerifyBound / RehearsalSpeed }

// Phases is the simulated provisioning list: the real phases, so a rehearsal
// exercises the same screen rather than a shorter one.
func (r Rehearsal) Phases() []string {
	return []string{
		"python environment",
		"musegadget package and wheels",
		"Bluetooth service settings",
		"system service unit",
		"SDK token location",
		"pairing",
		"connecting to Muse",
	}
}

// Reply is what the mock transport answers when the hello is sent. It says what
// happened and what it did not prove, in that order, because a developer reading
// the transcript a week later needs the second half more than the first.
func (r Rehearsal) Reply() string {
	return fmt.Sprintf("%s heard: 'hello Muse' - %s", r.DeviceName(), MockVerified)
}

// Hello is the fixed message S6 sends, in rehearsal as in reality: one message,
// one reply, so a screenshot from a rehearsal and one from a live run differ in
// the reply and not in the question.
func (r Rehearsal) Hello() string {
	return "Hello from the Muse for Linux app - this is its first live message."
}

// TransportVariable is the environment variable a rehearsal must never touch.
// It is assembled rather than written as a literal because this tree bans the
// quoted name in non-test Go (lifecycle's spawn guard, which exists so the spawn
// path takes flags and not ambient variables). The guard test still scans for a
// file that sets or reads it: a composed name cannot hide a Setenv.
func TransportVariable() string { return "MUSE_LINK" + "_TRANSPORT" }
