package provision

// The offline and partial states (provisioning.md section 5).
//
// failure.go answers "setup stopped, what now". This file answers a different
// question: "nothing stopped, but something on this machine is not right" -
// offline with a core already installed, a half-extracted artifact, a stale
// SDK, a leftover pairing copy. Those are not exceptions; they are conditions,
// and each one is detected from facts the runner can actually observe, said in
// one sentence, and offered one repair.
//
// The facts are a struct rather than direct OS calls for two reasons: a test
// can produce every state without a network, a gadget or a root-owned
// directory, and the detection cannot quietly become "whatever we could read
// today". Nothing here writes anything; a repair that touches the operator's
// files is offered, never taken (section 5: deleting someone's file without
// asking is not a repair).

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// PinnedSDKCommit is the upstream commit the bundled SDK subset was built from
// (muse-core/src/muse_core/_vendor/PROVENANCE.json). A provisioned SDK whose
// provenance names a different commit is stale.
const PinnedSDKCommit = "11995aabfb415dd3818a0ab62234b8e0b6da4c46"

// State is one offline or partial condition (provisioning.md section 5).
type State int

const (
	// OfflineNothingInstalled: no network, and no core resolved yet.
	OfflineNothingInstalled State = iota
	// OfflineServicePending: no network, but the core is installed and works.
	OfflineServicePending
	// CorruptCache: the artifact hashes wrong, or a stale .part sits beside it.
	CorruptCache
	// HalfExtractedArtifact: current dangles or its manifest will not parse.
	HalfExtractedArtifact
	// StaleSDK: the provisioned SDK's provenance is not the pinned commit, or
	// the seam reports the bundled fileops as a stand-in.
	StaleSDK
	// StalePairingCopy: ~/.musegadget-state is still on the machine.
	StalePairingCopy
	// ServiceDownPaired: the socket refuses but a pairing exists.
	ServiceDownPaired
	// stateCount bounds the table; keep it last.
	stateCount
)

// Facts is what the machine looks like, as the runner can observe it.
//
// Every field is a plain fact a probe can answer without privileges and
// without a gadget, so diagnosing a machine never needs root and never needs
// Muse to be present. Each fact is *affirmatively bad* when set - the zero
// value means "nothing known to be wrong", never "fine": a probe that did not
// run must not raise a repair it cannot justify.
type Facts struct {
	// NetworkUnreachable is set when a small DNS+connect probe failed.
	NetworkUnreachable bool
	// ServiceInstallPending is true when P3 has not completed on this machine.
	ServiceInstallPending bool

	// CoreCurrentPresent: <data root>/core/current exists.
	CoreCurrentPresent bool
	// CoreCurrentDangling: it exists but resolves to nothing (a bad symlink).
	CoreCurrentDangling bool
	// CoreManifestBroken: current's manifest.json exists but does not parse.
	CoreManifestBroken bool
	// CorePreviousPresent: a rollback target exists.
	CorePreviousPresent bool
	// ArtifactHashMismatch: the artifact disagrees with its recorded sha256.
	ArtifactHashMismatch bool
	// StalePartFile: a .part file is older than the manifest it belongs to.
	StalePartFile bool

	// ProvenanceCommit: the commit the provisioned SDK names, "" when unknown.
	ProvenanceCommit string
	// FileopsBranch: the seam's branch for fileops ("real" or "stand-in").
	FileopsBranch string

	// LegacyPairingDir: ~/.musegadget-state exists.
	LegacyPairingDir bool
	// ServiceSocketRefused: the service socket answered ECONNREFUSED.
	ServiceSocketRefused bool
	// PairingExists: the service's state dir is readable and holds a pairing.
	PairingExists bool
}

// StateFor is the condition, its one sentence, and the repairs offered with it.
//
// Sentences are the document's, verbatim. ASCII only: they are drawn in the TUI,
// whose mono tier folds anything above 0x7F at the draw site (swarm-mueb), so an
// em dash here would be folded before anyone saw it and the test below would
// assert a string no screen ever shows.
func StateFor(state State) (sentence string, remedies []Remedy) {
	switch state {
	case OfflineNothingInstalled:
		return "Can't reach the internet to finish setup.",
			[]Remedy{{"retry", Retry}}
	case OfflineServicePending:
		return "The app works, but live Muse needs the SDK - that download needs internet.",
			[]Remedy{{"continue in mock", ContinueInMock}, {"retry", Retry}}
	case CorruptCache:
		return "The downloaded copy of muse-core is damaged.",
			[]Remedy{{"download again", DeleteCacheEntry}, {"retry", Retry}}
	case HalfExtractedArtifact:
		return "The app's copy of muse-core is incomplete.",
			[]Remedy{{"repair", FlipToPrevious}, {"reinstall", Reinstall}}
	case StaleSDK:
		return "The bundled Muse SDK is out of date.",
			[]Remedy{{"reinstall", Reinstall}}
	case StalePairingCopy:
		return "An old copy of pairing data is on this machine and is no longer used.",
			[]Remedy{{"delete it", DeleteStateCopy}}
	case ServiceDownPaired:
		return "The Muse service isn't running.",
			[]Remedy{{"start it", StartService}}
	}
	return "", nil
}

// StateName is the state in words, for a log line or a test id. Never the
// number: the number is stable only until the table grows.
func StateName(state State) string {
	switch state {
	case OfflineNothingInstalled:
		return "offline, nothing installed"
	case OfflineServicePending:
		return "offline, service install pending"
	case CorruptCache:
		return "corrupt cache"
	case HalfExtractedArtifact:
		return "half-extracted artifact"
	case StaleSDK:
		return "stale SDK"
	case StalePairingCopy:
		return "stale pairing copy"
	case ServiceDownPaired:
		return "service down, paired before"
	}
	return fmt.Sprintf("state %d", int(state))
}

// Holding reports whether the machine is in this state, and why.
//
// The why is a clause for the log, never for the screen: it exists so an
// operator reading a log knows which fact tripped, without the screen ever
// showing a path, an errno or a syscall name.
func (f Facts) Holding(state State) (bool, string) {
	switch state {
	case OfflineNothingInstalled:
		if f.NetworkUnreachable && !f.CoreCurrentPresent {
			return true, "no network and no core resolved"
		}
	case OfflineServicePending:
		if f.NetworkUnreachable && f.CoreCurrentPresent && f.ServiceInstallPending {
			return true, "no network, core resolved, P3 not done"
		}
	case CorruptCache:
		if f.ArtifactHashMismatch {
			return true, "artifact sha256 does not match its manifest"
		}
		if f.StalePartFile {
			return true, "a partial download is older than the manifest"
		}
	case HalfExtractedArtifact:
		if !f.CoreCurrentPresent {
			return false, ""
		}
		if f.CoreCurrentDangling {
			return true, "core/current is dangling"
		}
		if f.CoreManifestBroken {
			return true, "core/current's manifest does not parse"
		}
	case StaleSDK:
		// Never for executor or description: those are stand-ins by design
		// (executor needs the Link names only in specs(), description IS
		// link_client). Only fileops is a fact about staleness.
		if f.ProvenanceCommit != "" && f.ProvenanceCommit != PinnedSDKCommit {
			return true, "provenance names " + firstN(f.ProvenanceCommit, 12)
		}
		if f.FileopsBranch == "stand-in" {
			return true, "the bundled fileops did not import"
		}
	case StalePairingCopy:
		if f.LegacyPairingDir {
			return true, "the retired state directory is still present"
		}
	case ServiceDownPaired:
		if f.ServiceSocketRefused && f.PairingExists {
			return true, "socket refused and a pairing exists"
		}
	}
	return false, ""
}

// Finding is one condition as the person meets it: the state, its sentence and
// the repairs offered. It carries no error, no path and no exit code.
type Finding struct {
	State    State
	Name     string
	Sentence string
	Remedies []Remedy
	// Why is for the log only and is deliberately not in the rendered text.
	Why string
}

// Diagnose returns every condition that holds, in table order.
//
// Order is stable and intentional: a half-extracted artifact outranks a stale
// cache entry, because repairing the first rewrites what the second describes.
// The table order already encodes that, so it is not re-sorted by severity.
func Diagnose(facts Facts) []Finding {
	findings := make([]Finding, 0, int(stateCount))
	for state := State(0); state < stateCount; state++ {
		holding, why := facts.Holding(state)
		if !holding {
			continue
		}
		sentence, remedies := StateFor(state)
		findings = append(findings, Finding{
			State:    state,
			Name:     StateName(state),
			Sentence: sentence,
			Remedies: remedies,
			Why:      why,
		})
	}
	return findings
}

// RepairOrder is the order repairs should be offered in when several hold:
// the artifact is repaired before anything that reads it.
func RepairOrder(findings []Finding) []Finding {
	rank := func(state State) int {
		switch state {
		case HalfExtractedArtifact:
			return 0
		case CorruptCache:
			return 1
		case OfflineNothingInstalled, OfflineServicePending:
			return 2
		default:
			return 3
		}
	}
	ordered := append([]Finding(nil), findings...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return rank(ordered[i].State) < rank(ordered[j].State)
	})
	return ordered
}

// partAgeHelper keeps the .part comparison honest in one place: a .part is
// stale only once the manifest beside it is newer, never merely because it
// exists.
func partIsStale(partModTime, manifestModTime time.Time) bool {
	return !partModTime.IsZero() && partModTime.Before(manifestModTime)
}

// firstN is s truncated to n bytes, safe on any input. A provenance commit is
// a fact read from a file, so it is not trusted to be 40 hex characters long.
func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// TrimWhy makes a why clause safe for a log line: one line, bounded.
func TrimWhy(why string) string {
	line := strings.Join(strings.Fields(why), " ")
	if len(line) > 200 {
		return line[:200] + "..."
	}
	return line
}
