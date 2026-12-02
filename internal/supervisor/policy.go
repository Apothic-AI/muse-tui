package supervisor

import "time"

// Policy bounds restarts.
//
// Implements docs/design/lifecycle.md section 3.4: the pauses are 0.5s, 1s, 2s,
// 4s and 8s, and at most Max crashes are forgiven inside Window. After
// that the supervisor stops and stays stopped. A loop that never ends hides the
// crash it is supposed to report, and animates a broken screen forever.
type Policy struct {
	// Pauses is the wait before each restart: Pauses[0] before attempt 1.
	// An exhausted list repeats its last entry.
	Pauses []time.Duration
	// Window is the rolling span Max is counted over.
	Window time.Duration
	// Max is how many restarts are allowed inside Window.
	Max int
}

// DefaultPolicy is the design's table.
func DefaultPolicy() Policy {
	return Policy{
		Pauses: []time.Duration{
			500 * time.Millisecond,
			time.Second,
			2 * time.Second,
			4 * time.Second,
			8 * time.Second,
		},
		Window: time.Minute,
		Max:    5,
	}
}

// Delay is the pause before attempt. Attempts count from 1, and an attempt
// past the end of the table waits the longest pause: a core that keeps dying
// gets a slower retry, never a faster one.
func (p Policy) Delay(attempt int) time.Duration {
	if len(p.Pauses) == 0 || attempt < 1 {
		return 0
	}
	if attempt > len(p.Pauses) {
		return p.Pauses[len(p.Pauses)-1]
	}
	return p.Pauses[attempt-1]
}

// Within prunes crash times to the window, newest last.
func (p Policy) Within(crashes []time.Time, now time.Time) []time.Time {
	out := make([]time.Time, 0, len(crashes))
	for _, at := range crashes {
		if now.Sub(at) < p.Window {
			out = append(out, at)
		}
	}
	return out
}

// Exhausted reports whether no restart may happen.
func (p Policy) Exhausted(crashes []time.Time, now time.Time) bool {
	if p.Max <= 0 {
		return true
	}
	return len(p.Within(crashes, now)) >= p.Max
}
