package wizard

// The durable document: <state root>/wizard.json, 0600, written atomically
// (docs/design/wizard.md section 7).
//
// There is no field here that a token could be written into. Evidence carries
// the SDK's fingerprint shape and never the secret, a prefix of it, or a hash of
// it. RecordToken is the only way the token step is recorded, and it takes a
// fingerprint - so "just this once, store the token" has nowhere to be typed.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Version is the schema this build writes and accepts.
const Version = 1

// FingerprintPattern is the documented fingerprint shape: the SDK's own
// sentence, "48 chars, sha256 <digest>". It is the only token-adjacent value the
// file may contain, and it cannot be turned back into the token.
var FingerprintPattern = regexp.MustCompile("^48 chars, sha256 [0-9a-f]{4,64}$")

// TokenPrefix is the SDK token's prefix. It lives here so the refusal below and
// the test that scans the file for it share one constant, not two literals that
// could drift apart.
const TokenPrefix = "mgst_"

// Document is the whole of the wizard's durable state.
type Document struct {
	Version int `json:"version"`
	// Step is a resume hint, not the decision: Resume re-checks the evidence
	// before trusting it.
	Step      StepID   `json:"step,omitempty"`
	Completed []StepID `json:"completed,omitempty"`
	Evidence  Evidence `json:"evidence,omitempty"`
	// Mode is "mock" or "real": which world this evidence came from. A mock run
	// can never resume as if a device had been proved.
	Mode string `json:"mode,omitempty"`
	// Cancel records a cancellation as a fact. Without it, resume would see an
	// unfinished wizard and start at step 1 as though nothing had happened.
	Cancel *CancelRow `json:"cancel,omitempty"`
}

// CancelRow is the cancellation a resume repeats.
type CancelRow struct {
	Step     StepID    `json:"step"`
	At       time.Time `json:"at"`
	Sentence string    `json:"sentence"`
	// Landed is what was left behind, so resume never has to guess.
	Landed string `json:"landed"`
}

// Evidence is what the steps leave behind, keyed by step id so a step can record
// facts without a schema change.
type Evidence map[StepID]StepEvidence

// StepEvidence is one step's facts. Every field is a fact about the machine or
// the run's progress; none is a credential.
type StepEvidence struct {
	At time.Time `json:"at,omitempty"`

	Adapter string `json:"adapter,omitempty"`
	Powered bool   `json:"powered,omitempty"`

	ManifestVersion string `json:"manifest_version,omitempty"`

	// Fingerprint is the SDK fingerprint's shape. Never the token.
	Fingerprint string `json:"fingerprint,omitempty"`

	PairedAt *time.Time `json:"paired_at,omitempty"`

	Registered bool   `json:"registered,omitempty"`
	NodeID     string `json:"node_id,omitempty"`

	VerifiedAt *time.Time `json:"verified_at,omitempty"`
	Transport  string     `json:"transport,omitempty"`
}

// ErrTokenInDocument is the refusal. Nothing that fails it is ever written.
var ErrTokenInDocument = errors.New("wizard: refusing to store a token or a prefix of one")

// ErrNewerVersion is a document from a later build: ignored, never interpreted.
var ErrNewerVersion = errors.New("wizard: saved progress is from a newer version")

// looksSecret reports the token prefix, or a long unbroken base64url run, which
// is what a token is. A fingerprint does not match: words and spaces sit in front
// of its digest.
func looksSecret(s string) bool {
	if strings.Contains(s, TokenPrefix) {
		return true
	}
	run := 0
	for _, r := range s {
		ok := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			run = 0
			continue
		}
		run++
		if run >= 40 {
			return true
		}
	}
	return false
}

// Check refuses evidence that could carry a secret, and a fingerprint that is
// not the documented shape. It runs on write and on read: a file that contains
// one is corrupt, which is a discard, not a start.
func (e Evidence) Check() error {
	for id, ev := range e {
		if _, ok := StepFor(id); !ok {
			return fmt.Errorf("wizard: evidence for unknown step %q", id)
		}
		for _, f := range []string{ev.Fingerprint, ev.Adapter, ev.ManifestVersion, ev.NodeID, ev.Transport} {
			if looksSecret(f) {
				return ErrTokenInDocument
			}
		}
		if ev.Fingerprint != "" && !FingerprintPattern.MatchString(ev.Fingerprint) {
			return fmt.Errorf("wizard: %q is not the documented fingerprint shape", ev.Fingerprint)
		}
		if id == Token && ev.Fingerprint == "" {
			return fmt.Errorf("wizard: the token step has no fingerprint to re-check")
		}
	}
	return nil
}

// Validate checks the document's own invariants.
func (d Document) Validate() error {
	if d.Version != Version {
		if d.Version > Version {
			return ErrNewerVersion
		}
		return fmt.Errorf("wizard: unsupported version %d", d.Version)
	}
	if _, ok := StepFor(d.Step); !ok {
		return ErrNoSuchStep
	}
	if d.Mode != "" && d.Mode != "mock" && d.Mode != "real" {
		return fmt.Errorf("wizard: unknown mode %q", d.Mode)
	}
	if d.Cancel != nil {
		if _, ok := StepFor(d.Cancel.Step); !ok {
			return fmt.Errorf("wizard: cancellation names unknown step %q", d.Cancel.Step)
		}
		if strings.TrimSpace(d.Cancel.Sentence) == "" {
			return fmt.Errorf("wizard: cancellation has no sentence")
		}
	}
	seen := make(map[StepID]bool, len(d.Completed))
	for _, id := range d.Completed {
		if _, ok := StepFor(id); !ok {
			return fmt.Errorf("wizard: completed step %q is not in the route", id)
		}
		if seen[id] {
			return fmt.Errorf("wizard: step %q completed twice", id)
		}
		seen[id] = true
	}
	// A completed token step with no fingerprint is not resumable evidence. .59
	// writes the fingerprint before it records the step, so this can only be a
	// hand-edited or half-written file - refused rather than trusted.
	if d.Has(Token) && d.Evidence[Token].Fingerprint == "" {
		return fmt.Errorf("wizard: the token step is completed but has no fingerprint")
	}
	return d.Evidence.Check()
}

// Has reports whether id is in the completed list.
func (d Document) Has(id StepID) bool {
	for _, c := range d.Completed {
		if c == id {
			return true
		}
	}
	return false
}

// Complete records id once, in route order, stamped with at.
func (d *Document) Complete(id StepID, at time.Time) {
	if d.Evidence == nil {
		d.Evidence = Evidence{}
	}
	ev := d.Evidence[id]
	ev.At = at
	d.Evidence[id] = ev
	if d.Has(id) {
		return
	}
	d.Completed = append(d.Completed, id)
	sortSteps(d.Completed)
}

// RecordToken is the only door to the token step. It takes a fingerprint,
// checks its shape, and stores nothing else.
func (d *Document) RecordToken(fingerprint string, at time.Time) error {
	if !FingerprintPattern.MatchString(fingerprint) {
		return fmt.Errorf("wizard: %q is not the documented fingerprint shape", fingerprint)
	}
	d.Complete(Token, at)
	ev := d.Evidence[Token]
	ev.Fingerprint = fingerprint
	d.Evidence[Token] = ev
	return nil
}

// sortSteps orders completed ids by the route, so two equal wizards marshal to
// equal bytes.
func sortSteps(ids []StepID) {
	r := Route()
	pos := make(map[StepID]int, len(r))
	for i, s := range r {
		pos[s.ID] = i
	}
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && pos[ids[j]] < pos[ids[j-1]]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}
