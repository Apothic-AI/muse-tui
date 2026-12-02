package supervisor

// The restart budget, pinned as numbers. docs/design/lifecycle.md 3.4: the
// pauses are 0.5s, 1s, 2s, 4s and 8s, and at most Max crashes are forgiven inside
// Window. These tests exist so a future edit to the table has to say so out
// loud rather than drift into a faster loop.

import (
	"testing"
	"time"
)

func TestDefaultPolicyIsTheDesignTable(t *testing.T) {
	p := DefaultPolicy()
	want := []time.Duration{
		500 * time.Millisecond,
		time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
	}
	if len(p.Pauses) != len(want) {
		t.Fatalf("pauses = %v, want %d entries", p.Pauses, len(want))
	}
	for i := range want {
		if p.Pauses[i] != want[i] {
			t.Fatalf("pause %d = %s, want %s", i+1, p.Pauses[i], want[i])
		}
	}
	if p.Window != time.Minute {
		t.Fatalf("window = %s, want 1m", p.Window)
	}
	if p.Max != 5 {
		t.Fatalf("max = %d, want 5", p.Max)
	}
}

func TestDelayCountsFromOneAndSaturates(t *testing.T) {
	p := DefaultPolicy()
	for attempt, want := range map[int]time.Duration{
		1: 500 * time.Millisecond,
		2: time.Second,
		5: 8 * time.Second,
		6: 8 * time.Second, // past the table: never faster than the last pause
		9: 8 * time.Second,
	} {
		if got := p.Delay(attempt); got != want {
			t.Fatalf("Delay(%d) = %s, want %s", attempt, got, want)
		}
	}
	if got := p.Delay(0); got != 0 {
		t.Fatalf("Delay(0) = %s, want 0: attempts count from 1", got)
	}
}

func TestWithinPrunesCrashesOutsideTheWindow(t *testing.T) {
	p := DefaultPolicy()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	got := p.Within([]time.Time{
		now.Add(-90 * time.Second),
		now.Add(-30 * time.Second),
		now,
	}, now)
	if len(got) != 2 {
		t.Fatalf("kept %d crashes, want 2 inside the window: %v", len(got), got)
	}
	for _, at := range got {
		if now.Sub(at) >= p.Window {
			t.Fatalf("kept a crash %s old, outside %s", now.Sub(at), p.Window)
		}
	}
}

func TestExhaustedAfterMaxCrashesInTheWindow(t *testing.T) {
	p := DefaultPolicy()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var crashes []time.Time
	for i := 0; i < p.Max; i++ {
		if p.Exhausted(crashes, now) {
			t.Fatalf("exhausted after %d crashes, want %d allowed", i, p.Max)
		}
		crashes = append(crashes, now.Add(-time.Duration(i)*time.Second))
	}
	if !p.Exhausted(crashes, now) {
		t.Fatalf("not exhausted after %d crashes in %s", p.Max, p.Window)
	}

	// The same count, but the oldest fell out of the window: budget back.
	old := make([]time.Time, 0, len(crashes))
	old = append(old, now.Add(-2*p.Window))
	for i := 1; i < len(crashes); i++ {
		old = append(old, crashes[i])
	}
	if p.Exhausted(old, now) {
		t.Fatalf("exhausted with only %d crashes inside %s", len(old)-1, p.Window)
	}
}

func TestExhaustedWhenMaxIsZeroOrNegative(t *testing.T) {
	now := time.Now()
	for _, max := range []int{0, -1} {
		p := Policy{Pauses: []time.Duration{time.Second}, Window: time.Minute, Max: max}
		if !p.Exhausted(nil, now) {
			t.Fatalf("Max %d must allow no restart at all", max)
		}
	}
}
