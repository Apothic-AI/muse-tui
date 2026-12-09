package relay

import (
	"fmt"
	"time"
)

// AgeState is how current the synced tree is.
//
// The thresholds are a DISPLAY decision, not a promise about Muse's cadence.
// The bead's original 6-hour cadence was superseded by the file-based read leg
// (Muse, 2026-12-09), which makes minutes possible; so "fresh" is generous and
// the honest line is always the age itself.
type AgeState string

const (
	// AgeNever means no manifest has landed. It is not an error and must not
	// read as an empty feed.
	AgeNever AgeState = "never"
	// AgeFresh is under six hours.
	AgeFresh AgeState = "fresh"
	// AgeAging is six to twenty-four hours.
	AgeAging AgeState = "aging"
	// AgeStale is over twenty-four hours: the sync has stopped, and the panel
	// says stale rather than pretending the data is current.
	AgeStale AgeState = "stale"
)

const (
	FreshFor = 6 * time.Hour
	AgingFor = 24 * time.Hour
)

// SyncAge is the one line the panels show about how old the data is.
type SyncAge struct {
	State AgeState
	Age   time.Duration
	Line  string
}

// DescribeAge renders the sync-age line for a snapshot.
//
// present is whether a manifest was read at all; generatedAt is the manifest's
// own generated_at, which is the writer's statement of when the data was
// produced. File mtimes are deliberately not used: an rsync moves them without
// changing content.
func DescribeAge(dir string, present bool, generatedAt time.Time, now time.Time) SyncAge {
	if !present {
		return SyncAge{
			State: AgeNever,
			Line:  fmt.Sprintf("never synced — no relay tree at %s", dir),
		}
	}
	if generatedAt.IsZero() {
		return SyncAge{
			State: AgeStale,
			Line:  "synced, but the manifest carries no readable generated_at — age unknown, not current",
		}
	}
	age := now.Sub(generatedAt)
	if age < 0 {
		// A clock behind the writer is not staleness. Say which side is ahead
		// rather than printing a negative age.
		return SyncAge{
			State: AgeFresh,
			Age:   age,
			Line:  fmt.Sprintf("synced at %s — that is %s ahead of this machine's clock", stamp(generatedAt), human(-age)),
		}
	}
	switch {
	case age < FreshFor:
		return SyncAge{
			State: AgeFresh, Age: age,
			Line: fmt.Sprintf("synced %s ago · %s", human(age), stamp(generatedAt)),
		}
	case age < AgingFor:
		return SyncAge{
			State: AgeAging, Age: age,
			Line: fmt.Sprintf("synced %s ago · last sync %s", human(age), stamp(generatedAt)),
		}
	default:
		return SyncAge{
			State: AgeStale, Age: age,
			Line: fmt.Sprintf("last sync %s ago — stale: Muse's sync has not run since %s", human(age), stamp(generatedAt)),
		}
	}
}

// human is a short, honest age: just now, Nm, Nh, Nd. It rounds down, because
// an age that rounds up claims data is older than it is.
func human(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < AgingFor:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}

// stamp is the UTC form of the manifest's generated_at, to the minute.
func stamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04Z")
}

// BytesLine renders a size the way a reader checks it against the manifest.
func BytesLine(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
