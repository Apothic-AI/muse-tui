package provision

// The state machine and the words (swarm-erj.47).
//
// This file owns two things and deliberately not a third:
//
//   - the order the steps run in, and what each is called in words;
//   - the sentence and the one wired action for every way it can stop.
//
// It does not own the animation (swarm-erj.28) or the widget (swarm-erj.58).
// Those consume Progress and Finding; a person never sees an error type, an
// exit code or a stack trace from here.

import (
	"time"
)

// Heartbeat is the longest a step may run without a visible change
// (provisioning.md 4.2: "nothing waits silently for more than 300 ms").
// The runner emits a Progress on this interval while a step is in flight.
const Heartbeat = 300 * time.Millisecond

// Progress is one step-list row, as the UI draws it.
type Progress struct {
	Step   Step
	Done   int
	Total  int
	Detail string
}

// StepName is the step in words, without the number. It is what the row
// shows when the person asks "what is it doing".
func StepName(step Step) string {
	switch step {
	case Preflight:
		return "Checking this machine"
	case CoreArtifact:
		return "Installing muse-core"
	case SDKService:
		return "Installing the Muse SDK"
	case SDKToken:
		return "Waiting for the SDK token"
	case Pairing:
		return "Pairing with your Muse"
	case PairingAccess:
		return "Making the pairing readable"
	case DropinTools:
		return "Installing the drop-in agent tools"
	case Verify:
		return "Talking to Muse once"
	case Finalize:
		return "Finishing up"
	}
	return "Provisioning"
}

// NeedsOperator reports whether the step stops for a person to act. Those rows
// say what to do and what happens next (provisioning.md 4.2), and the tests hold
// them to it.
//
// PairingAccess is deliberately NOT one of them: it may put a system privilege
// dialog on the screen, but the dialog is the OS's, and the step finishes either
// way. A row that waited for an action here would hold the run open behind a
// window this app does not own.
func NeedsOperator(step Step) bool {
	switch step {
	case SDKToken, Pairing:
		return true
	}
	return false
}

// OperatorWords is what a step that needs the person says: the action, and the
// why line for the security-minded. Empty for a step that needs nobody.
func OperatorWords(step Step) (action, why string) {
	switch step {
	case SDKToken:
		return "Paste your Muse SDK token below (it starts with mgst_).",
			"the token is stored root-only by the Muse SDK installer; this app never keeps a copy."
	case Pairing:
		return "Open Bluetooth on your phone and pair with the device named MuseGadget below.",
			"pairing is done by Muse Core and your phone; this app never asks for or stores a pairing key."
	}
	return "", ""
}
