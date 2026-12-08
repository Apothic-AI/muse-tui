package provision

// The pairing window and the elevation chain (swarm-erj.60, mechanics half).
//
// The screen belongs to the wizard (swarm-erj.58/.60 in internal/ui). This file
// owns what the screen has to be able to ask: may I elevate, by which path, what
// does the helper report, is a window already open, what happens when a person
// cancels, and what does resuming do after a crash.
//
// Two decisions are fixed by docs/design/wizard.md section 5 and are not
// negotiable here: elevation happens once, through the provisioning privilege
// path, and the command is FIXED (musegadget pair, no arguments). Nothing the
// person types and nothing derived from the token ever reaches that argv, which
// is the property the test asserts rather than the shape of the code.
//
// The window is a file on disk, not a variable, because the states that matter
// are the ones where the process is gone: a crash must leave the helper running
// until its own 10-minute timer, and a resume must reattach to it rather than
// open a second window.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PairWindowDuration is the SDK's own window: 10 minutes (design section 4, S4).
const PairWindowDuration = 10 * time.Minute

// PairOutcome is what the helper reported, in the design's own vocabulary.
type PairOutcome string

const (
	PairPaired             PairOutcome = "PAIRED"
	PairWindowClosed       PairOutcome = "WINDOW_CLOSED"
	PairAlreadyPaired      PairOutcome = "ALREADY_PAIRED"
	PairInvalidSDKToken    PairOutcome = "INVALID_SDK_TOKEN"
	PairAuthFailed         PairOutcome = "auth_failed"
	PairStorageError       PairOutcome = "error_storage"
	PairTrustStore         PairOutcome = "trust_store"
	PairServiceUnreachable PairOutcome = "service_unreachable"
	// PairWindowStillOpen: the person cancelled but the helper could not be
	// stopped. It is deliberately NOT "nothing was paired" - an open window is a
	// pairing surface, and claiming it closed is a claim the machine cannot keep.
	PairWindowStillOpen PairOutcome = "WINDOW_STILL_OPEN"
)

// PairSentence is the one line each outcome is shown with.
//
// ASCII only: these are drawn in the TUI, whose mono tier folds anything above
// 0x7F at the draw site. A sentence that needs a fact the helper did not give
// says so rather than guessing at one.
func PairSentence(outcome PairOutcome) string {
	switch outcome {
	case PairPaired:
		return "Paired with your Muse."
	case PairWindowClosed:
		return "Pairing window closed - nothing was paired."
	case PairAlreadyPaired:
		return "This machine is already paired with a Muse."
	case PairInvalidSDKToken:
		return "That token isn't a Muse SDK token (it should start with mgst_ and be 48 characters)."
	case PairAuthFailed:
		return "Pairing could not be approved, so nothing was paired."
	case PairStorageError:
		return "Pairing worked, but the device credentials could not be saved."
	case PairTrustStore:
		return "Pairing refused to continue because this machine's CA certificates are not trusted."
	case PairServiceUnreachable:
		return "The Muse service isn't running, so pairing could not start."
	case PairWindowStillOpen:
		return "The pairing window could not be closed and is still open."
	}
	return "Pairing stopped unexpectedly. The details are in the app log."
}

// ClassifyPairOutput maps the helper's exit status and output to an outcome.
//
// The helper's vocabulary is matched first, because it is authoritative; the
// exit code is the fallback, and the trust-store check comes before anything
// generic so exit 78 can never be reported as a plain failure.
func ClassifyPairOutput(stdout, stderr string, code int) PairOutcome {
	text := strings.ToLower(stdout + "\n" + stderr)
	for _, known := range []struct {
		needle  string
		outcome PairOutcome
	}{
		{"already_paired", PairAlreadyPaired},
		{"invalid_sdk_token", PairInvalidSDKToken},
		{"auth_failed", PairAuthFailed},
		{"error_storage", PairStorageError},
		{"trust_store", PairTrustStore},
		{"service_unreachable", PairServiceUnreachable},
		{"window_closed", PairWindowClosed},
		{"paired", PairPaired},
	} {
		if strings.Contains(text, known.needle) {
			return known.outcome
		}
	}
	switch code {
	case 0:
		return PairPaired
	case ExitTrustStore:
		return PairTrustStore
	case ExitNotAuthorized, ExitNoAgent:
		return PairAuthFailed
	}
	return PairWindowClosed
}

// -- elevation ------------------------------------------------------------

// ElevationPath is how a privileged step would be launched on this machine.
type ElevationPath string

const (
	// PathPreauthorised: a policy grants it with no prompt at all.
	PathPreauthorised ElevationPath = "preauthorised"
	// PathDialog: polkit is present, so the OS will mediate.
	PathDialog ElevationPath = "dialog"
	// PathNoAgent: no privilege dialog exists, so the exact command is printed
	// and the result is picked up by polling.
	PathNoAgent ElevationPath = "no-agent"
	// PathDeclined: the person refused, or is not permitted.
	PathDeclined ElevationPath = "declined"
)

// ElevationFacts is what the app can observe before it asks for anything.
type ElevationFacts struct {
	// PkexecPresent: /usr/bin/pkexec exists.
	PkexecPresent bool
	// AgentPresent: a polkit authentication agent is registered on the session
	// bus. Without one, pkexec cannot show a dialog.
	AgentPresent bool
	// Preauthorised: a policy grants this action without authentication. It is
	// a fact only a probe can assert, never an inference from a missing dialog.
	Preauthorised bool
}

// ElevationPlan is the path, the sentence the screen shows, and - when there is
// no dialog - the exact command a person can copy.
type ElevationPlan struct {
	Path     ElevationPath
	Sentence string
	Command  string
	// NeedsPolling is true on PathNoAgent: the app watches for the result
	// instead of waiting on a child it never spawned.
	NeedsPolling bool
}

// PlanElevation chooses the path. The order is the design's: a pre-authorised
// grant first (no prompt at all), the OS dialog second, the printed command
// last. Declining is not a path this function can detect in advance - it is
// what happens when someone says no - but it is named here so no caller has to
// invent a fourth case.
func PlanElevation(facts ElevationFacts, installerPath string) ElevationPlan {
	switch {
	case facts.Preauthorised && facts.PkexecPresent:
		return ElevationPlan{
			Path:     PathPreauthorised,
			Sentence: "Opening a Bluetooth pairing window. This is already allowed on this machine, so you won't be asked.",
		}
	case facts.PkexecPresent && facts.AgentPresent:
		return ElevationPlan{
			Path:     PathDialog,
			Sentence: "Opening a Bluetooth pairing window. Your system will ask you to approve it.",
		}
	case facts.PkexecPresent || installerPath != "":
		return ElevationPlan{
			Path:         PathNoAgent,
			Sentence:     "This machine has no privilege dialog, so pairing needs one command run by you. Nothing is paired until it finishes.",
			Command:      CommandLine(pairInstallerPath(installerPath)),
			NeedsPolling: true,
		}
	}
	return ElevationPlan{
		Path:     PathDeclined,
		Sentence: "Pairing needs administrator permission, and this machine has no way to ask for it.",
	}
}

// pairInstallerPath is the command the fallback prints. It is the fixed pairing
// command, never an argument list: nothing from the token or from the person's
// input is ever appended to it.
func pairInstallerPath(installerPath string) string {
	if installerPath != "" {
		return installerPath
	}
	return strings.Join(PairingCommand(), " ")
}

// -- the window -----------------------------------------------------------

// windowFile is the record of an open window, in the state root.
const windowFile = "pairing-window.json"

// windowRecord is what survives a crash.
//
// There is deliberately no pid here. The helper's liveness is bounded by
// ExpiresAt and by nothing else we can observe: OSExec.Run does not surface the
// child's pid, and a crash is supposed to leave the helper advertising until its
// own 10-minute timer runs out (design section 4), so "open until expires_at" is
// the truthful model rather than a guess at a pid we never recorded. Stopping a
// live helper therefore needs the pid to be plumbed through Exec - named on
// swarm-erj.60 as a gap, not faked here.
type windowRecord struct {
	StartedAt string `json:"started_at"`
	ExpiresAt string `json:"expires_at"`
	Helper    bool   `json:"helper_running"`
	// PID and StartTicks identify the helper we started, so a cancel can stop it
	// and a crashed helper is not mistaken for a live window. Absent when the
	// window was opened through the synchronous seam (a test, or a fallback).
	PID        int    `json:"pid,omitempty"`
	StartTicks string `json:"start_ticks,omitempty"`
}

// WindowState is the FACTS the screen draws from, never a rendering.
//
// OpenedAt and ExpiresAt are handed over as times so the wizard's wait grammar
// (swarm-erj.65) computes its own countdown and its own pulse from them; a
// pre-rendered "5 min left" here would be a second clock, and a second clock
// disagrees with the first one eventually on exactly the screen a person is
// staring at. SecondsLeft is here for tests and for a screen that wants a
// number without re-deriving the parse.
type WindowState struct {
	Open        bool
	OpenedAt    time.Time
	ExpiresAt   time.Time
	SecondsLeft int
	Reattached  bool
}

// PairWindow owns the helper's lifecycle for one state root.
type PairWindow struct {
	StateRoot string
	// Prefix is the escalation prefix; empty when unprivileged (a test).
	Prefix []string
	// Exec starts the helper. Nil means the real one.
	Exec Exec
	// Launch starts the helper without waiting. Nil uses the real one; when it is
	// nil AND Exec is set, the window falls back to the synchronous seam.
	Launch Starter
	// Terminate stops a recorded helper. Nil uses the real one; a test injects
	// a failure to prove the honest sentence rather than the clean lie.
	Terminate func(pid int, ticks string) error
	// Now exists so a test can move the clock without sleeping.
	Now func() time.Time
	// Duration defaults to PairWindowDuration.
	Duration time.Duration
}

func (w PairWindow) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w PairWindow) duration() time.Duration {
	if w.Duration > 0 {
		return w.Duration
	}
	return PairWindowDuration
}

func (w PairWindow) exec() Exec {
	if w.Exec != nil {
		return w.Exec
	}
	return OSExec{}
}

func (w PairWindow) path() string { return filepath.Join(w.StateRoot, windowFile) }

// Load reads the window record; absent means no window has ever been opened.
func (w PairWindow) Load() (windowRecord, bool, error) {
	raw, err := os.ReadFile(w.path())
	if errors.Is(err, os.ErrNotExist) {
		return windowRecord{}, false, nil
	}
	if err != nil {
		return windowRecord{}, false, err
	}
	var record windowRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		// A corrupt record must not look like "no window": that would open a
		// second helper beside a running one. It is reported, and the caller
		// treats it as closed-and-unknown rather than as permission to start.
		return windowRecord{}, false, fmt.Errorf("provision: the pairing window record is unreadable")
	}
	return record, true, nil
}

// State reports whether a window is open, by the record AND by the helper being
// alive: a record whose helper is gone is a crash, and the window is closed.
func (w PairWindow) State() WindowState {
	record, ok, err := w.Load()
	if err != nil || !ok {
		return WindowState{}
	}
	expires, parseErr := time.Parse(time.RFC3339, record.ExpiresAt)
	if parseErr != nil {
		return WindowState{}
	}
	left := expires.Sub(w.now())
	if left <= 0 {
		return WindowState{}
	}
	if !record.Helper {
		return WindowState{}
	}
	if record.PID > 0 && !helperAlive(record.PID, record.StartTicks) {
		// The helper is gone: the window is over, whatever the record says.
		return WindowState{}
	}
	opened, _ := time.Parse(time.RFC3339, record.StartedAt)
	return WindowState{
		Open:        true,
		OpenedAt:    opened,
		ExpiresAt:   expires,
		SecondsLeft: int(left / time.Second),
	}
}

// Start opens the window, or reattaches to one already open.
//
// This is the resume rule and it is the point of the record: a second window
// beside a running one would advertise twice, and two advertisements is how a
// phone pairs with the wrong instance.
func (w PairWindow) Start(ctx context.Context) (WindowState, PairOutcome, error) {
	// Same seam as RunPairing, at this window's own spawn site: a test process
	// may not start the real escalation, and the refusal happens before the
	// record is written, before the helper exists (swarm-l47d.11).
	if err := guardEscalation(w.Prefix); err != nil {
		return WindowState{}, "", err
	}
	if state := w.State(); state.Open {
		state.Reattached = true // a record was already open: nothing new starts
		return state, "", nil
	}
	record := windowRecord{
		StartedAt: w.now().UTC().Format(time.RFC3339),
		ExpiresAt: w.now().Add(w.duration()).UTC().Format(time.RFC3339),
		Helper:    true,
	}
	if err := w.save(record); err != nil {
		return WindowState{}, "", err
	}

	argv := append([]string{}, w.Prefix...)
	argv = append(argv, PairingCommand()...)

	// Preferred path: start it without waiting, so the pid is known and the
	// window's liveness and a later cancel are both real.
	if starter := w.starter(); starter != nil {
		pid, ticks, err := starter.Start(ctx, argv, map[string]string{})
		if err != nil {
			w.close()
			return WindowState{}, PairServiceUnreachable, fmt.Errorf("%w: the pairing window could not be opened", ErrService)
		}
		record.PID = pid
		record.StartTicks = ticks
		if err := w.save(record); err != nil {
			return WindowState{}, "", err
		}
		return WindowState{Open: true, OpenedAt: w.mustParse(record.StartedAt),
			ExpiresAt: w.mustParse(record.ExpiresAt), SecondsLeft: int(w.duration() / time.Second)}, "", nil
	}

	code, err := w.exec().Run(ctx, argv, map[string]string{})
	if err != nil {
		w.close()
		return WindowState{}, PairServiceUnreachable, fmt.Errorf("%w: the pairing window could not be opened", ErrService)
	}
	outcome := ClassifyPairOutput("", "", code)
	// Through the synchronous seam the helper runs for the length of the window,
	// so a helper that has returned has finished it: success or failure, the
	// record goes.
	w.close()
	return WindowState{}, outcome, nil
}

// starter is the asynchronous launcher, when one is configured. An explicit
// Launch wins; otherwise Exec is used only as the synchronous seam.
func (w PairWindow) starter() Starter { return w.Launch }

// mustParse is for values this package just wrote.
func (w PairWindow) mustParse(stamp string) time.Time {
	parsed, _ := time.Parse(time.RFC3339, stamp)
	return parsed
}

// CancelResult is what cancelling actually achieved.
type CancelResult struct {
	Outcome PairOutcome
	// State is the window that is still open when Outcome is PairWindowStillOpen.
	State WindowState
}

// PairSentenceAt is the sentence for an outcome that names a time.
//
// Only the still-open case needs one now, and it needs the real deadline rather
// than a vague promise: "it will close at 09:37" is checkable by the person
// reading it.
func PairSentenceAt(outcome PairOutcome, expires time.Time) string {
	if outcome != PairWindowStillOpen {
		return PairSentence(outcome)
	}
	if expires.IsZero() {
		return PairSentence(PairWindowStillOpen)
	}
	return "The pairing window could not be closed and is still open. It closes by " +
		expires.UTC().Format("15:04 UTC") + " on its own."
}

// Cancel stops the window, and says nothing was paired ONLY when that is true.
//
// Order matters: stop the helper first, then forget it. Closing the record first
// would lose the pid and leave the advertisement running with nothing left to
// identify it by - and the record is the only thing that makes a later cleanup
// possible.
func (w PairWindow) Cancel() CancelResult {
	record, ok, err := w.Load()
	if err != nil || !ok {
		w.close()
		return CancelResult{Outcome: PairWindowClosed}
	}
	if record.PID > 0 {
		terminate := w.Terminate
		if terminate == nil {
			terminate = terminateHelper
		}
		if stopErr := terminate(record.PID, record.StartTicks); stopErr != nil {
			// Keep the record: it is the truth, and it is what a later attempt
			// needs to try again.
			state := w.State()
			return CancelResult{Outcome: PairWindowStillOpen, State: state}
		}
	}
	w.close()
	return CancelResult{Outcome: PairWindowClosed}
}

// close removes the record. It is not an error to close a window that is not
// open: a person pressing cancel twice has done nothing wrong.
func (w PairWindow) close() {
	_ = os.Remove(w.path())
}

func (w PairWindow) save(record windowRecord) error {
	if err := os.MkdirAll(w.StateRoot, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	tmp := w.path() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, w.path())
}

// DeviceName is the name the phone must look for, or "" when the address did
// not yield one.
//
// The suffix IS the discriminator: wizard.md:376 defines the name as
// MuseGadget + the last six hex digits, because that is what makes it findable
// in a phone's Bluetooth list. Without it the value is name-SHAPED but names
// nothing - no phone can show "MuseGadget" - and a person would be told to look
// for a device that cannot exist (swarm-tugt).
//
// So there is no fallback name. "" means the identity could not be read: it is
// unambiguous here precisely because no legitimate device name is empty, so the
// zero value cannot be mistaken for a real one. Callers word the instruction
// with a pronoun (PhoneSteps does exactly that). This is testing.md:33 applied
// to a name rather than a verdict - an unreadable observation is not a licence
// to invent a reading.
//
// The guarantee, and the guard asserts the PROPERTY rather than cases: a
// non-empty return is exactly "MuseGadget" + six uppercase hex digits, and an
// empty return never carries the prefix.
func DeviceName(mac string) string {
	hexDigits := make([]byte, 0, 12)
	for _, r := range mac {
		switch {
		case r >= '0' && r <= '9':
			hexDigits = append(hexDigits, byte(r))
		case r >= 'a' && r <= 'f':
			hexDigits = append(hexDigits, byte(r)-'a'+'A')
		case r >= 'A' && r <= 'F':
			hexDigits = append(hexDigits, byte(r))
		}
	}
	if len(hexDigits) < 6 {
		return ""
	}
	return "MuseGadget" + string(hexDigits[len(hexDigits)-6:])
}

// PhoneSteps is the exact instruction the pairing screen shows.
//
// One copy, because two derivations of "what to look for" eventually disagree and
// the person reads the wrong one. With no name - DeviceName returned "" because
// the identity could not be read - it says "your gadget": a pronoun loses nothing
// and claims nothing, where an invented name would send someone looking for a
// device that cannot appear (swarm-tugt).
func PhoneSteps(name string) []string {
	device := "your gadget"
	if name != "" {
		device = name
	}
	return []string{
		"On your phone, open Settings, then Bluetooth.",
		"Turn Bluetooth on if it is off.",
		"Wait for " + device + " to appear, then tap it.",
		"Confirm the pairing code on both screens.",
	}
}
