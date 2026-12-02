package supervisor

// The loop's acceptance evidence, swarm-erj.36 items 1, 3 and 4.
//
// Every client here is a real child process (/bin/sh), not a fake. The point of
// these tests is that a core which dies is noticed and replaced by one that
// takes its place, and a fake client would only prove the fake agrees with
// itself. Backoff is injected only where the test walks the whole budget; the
// waits this file does measure are real.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// deadClient is a core that has already crashed: it exits the moment it runs.
func deadClient(t *testing.T) *acp.Client {
	t.Helper()
	c, err := acp.Spawn([]string{"/bin/sh", "-c", "exit 3"}, nil)
	if err != nil {
		t.Fatalf("spawn a dead core: %v", err)
	}
	return c
}

// liveClient is a core that stays up until it is closed.
func liveClient(t *testing.T) *acp.Client {
	t.Helper()
	c, err := acp.Spawn([]string{"/bin/sh", "-c", "sleep 30"}, nil)
	if err != nil {
		t.Fatalf("spawn a live core: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// next reads one supervision fact, or fails the test after d.
func next(t *testing.T, s *Supervisor, d time.Duration) Event {
	t.Helper()
	select {
	case e, ok := <-s.Events():
		if !ok {
			t.Fatal("the supervision stream closed early")
		}
		return e
	case <-time.After(d):
		t.Fatal("no supervision event within " + d.String())
	}
	return Event{}
}

// expect is next, insisting on the kind the design says comes at this point.
func expect(t *testing.T, s *Supervisor, want Kind) Event {
	t.Helper()
	e := next(t, s, 5*time.Second)
	if e.Kind != want {
		t.Fatalf("event = %s (%+v), want %s", e.Kind, e, want)
	}
	return e
}

// A restart re-opens the chat the person is in: same session id, and the spawner
// is asked for that id rather than for a fresh one (acceptance 3).
func TestRestartRecoversTheSameSessionID(t *testing.T) {
	var mu sync.Mutex
	asked := []string{}

	sup := New(Options{
		Spawn: func(_ context.Context, sessionID string) (*acp.Client, string, error) {
			mu.Lock()
			asked = append(asked, sessionID)
			mu.Unlock()
			return liveClient(t), "0.1.0", nil
		},
		Sleep: func(context.Context, time.Duration) bool { return true },
	})
	defer sup.Stop()

	sup.Attach(deadClient(t), "sess-same", "0.1.0")

	stopped := expect(t, sup, Stopped)
	if stopped.SessionID != "sess-same" {
		t.Fatalf("Stopped session = %q, want sess-same", stopped.SessionID)
	}
	again := expect(t, sup, Restarting)
	if again.Attempt != 1 || again.Max != 5 {
		t.Fatalf("restarting = attempt %d of %d, want 1 of 5", again.Attempt, again.Max)
	}
	if again.Delay != 500*time.Millisecond {
		t.Fatalf("first pause = %s, want 500ms", again.Delay)
	}
	back := expect(t, sup, Recovered)
	if back.Client == nil {
		t.Fatal("Recovered carries no client: nowhere to send the next prompt")
	}
	if back.SessionID != "sess-same" {
		t.Fatalf("recovered session = %q, want the same one", back.SessionID)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != "sess-same" {
		t.Fatalf("spawner was asked for %v, want exactly [sess-same]", asked)
	}
	if sup.Client() == nil {
		t.Fatal("after Recovered the supervisor has no client")
	}
	if got := sup.SessionID(); got != "sess-same" {
		t.Fatalf("SessionID() = %q, want sess-same", got)
	}
}

// Six crashes inside the window give up: five restarts, then a sentence, and no
// sixth spawn (acceptance 4).
func TestCrashesBeyondTheBudgetGiveUpAndStopSpawning(t *testing.T) {
	var mu sync.Mutex
	spawns := 0

	sup := New(Options{
		Spawn: func(context.Context, string) (*acp.Client, string, error) {
			mu.Lock()
			spawns++
			mu.Unlock()
			return deadClient(t), "0.1.0", nil
		},
		Sleep: func(context.Context, time.Duration) bool { return true },
		Log:   func(string) {},
	})
	defer sup.Stop()

	sup.Attach(deadClient(t), "sess-crashy", "0.1.0")

	var attempts []int
	var giveUp Event
	deadline := time.After(20 * time.Second)
	for giveUp.Kind != GaveUp {
		select {
		case e := <-sup.Events():
			switch e.Kind {
			case Restarting:
				attempts = append(attempts, e.Attempt)
			case GaveUp:
				giveUp = e
			}
		case <-deadline:
			t.Fatalf("no give-up after %d restarts: %v", len(attempts), attempts)
		}
	}

	if len(attempts) != 5 {
		t.Fatalf("restart attempts = %v, want 5 before giving up", attempts)
	}
	for i, a := range attempts {
		if a != i+1 {
			t.Fatalf("attempt %d reported number %d", i+1, a)
		}
	}
	if !errors.Is(giveUp.Err, ErrBudget) {
		t.Fatalf("give-up reason = %v, want ErrBudget", giveUp.Err)
	}
	if giveUp.Max != 5 {
		t.Fatalf("give-up Max = %d, want 5", giveUp.Max)
	}

	// The stream ends and nothing spawns afterwards: the wall must not keep
	// animating a loop that has been abandoned.
	select {
	case _, ok := <-sup.Events():
		if ok {
			t.Fatal("an event arrived after GaveUp: supervision should have ended")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the supervision stream never closed after GaveUp")
	}
	select {
	case <-sup.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done never closed after GaveUp")
	}

	mu.Lock()
	defer mu.Unlock()
	if spawns != 5 {
		t.Fatalf("spawns = %d, want exactly 5: a give-up must not start a sixth core", spawns)
	}
}

// A permanent spawn cause is reported once and never retried (acceptance 3's
// other half: a missing binary must not become a loop).
func TestPermanentSpawnCauseIsNotRetried(t *testing.T) {
	var mu sync.Mutex
	spawns := 0
	boom := errors.New("no muse-core at /nowhere/bin/muse-core")

	sup := New(Options{
		Spawn: func(context.Context, string) (*acp.Client, string, error) {
			mu.Lock()
			spawns++
			mu.Unlock()
			return nil, "", acp.Permanent(boom)
		},
		Sleep: func(context.Context, time.Duration) bool { return true },
		Log:   func(string) {},
	})
	defer sup.Stop()

	sup.Attach(deadClient(t), "sess-perm", "0.1.0")

	expect(t, sup, Stopped)
	expect(t, sup, Restarting)
	done := expect(t, sup, GaveUp)
	if !done.Permanent {
		t.Fatal("GaveUp for a permanent cause must say Permanent")
	}
	select {
	case <-sup.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the loop did not end after a permanent cause")
	}

	mu.Lock()
	defer mu.Unlock()
	if spawns != 1 {
		t.Fatalf("spawns = %d, want 1: a permanent cause must not be retried", spawns)
	}
}

// Stop before anyone attached still closes the streams, so a caller waiting on
// Done cannot wait forever.
func TestStopBeforeAttachClosesTheStreams(t *testing.T) {
	sup := New(Options{
		Spawn: func(context.Context, string) (*acp.Client, string, error) {
			t.Fatal("a stopped supervisor must not spawn")
			return nil, "", nil
		},
	})
	sup.Stop()
	sup.Stop() // idempotent

	select {
	case <-sup.Done():
	case <-time.After(time.Second):
		t.Fatal("Stop before Attach left Done open")
	}
	select {
	case _, ok := <-sup.Events():
		if ok {
			t.Fatal("an event arrived from a supervisor that never attached")
		}
	case <-time.After(time.Second):
		t.Fatal("Stop before Attach left the events channel open")
	}
}

// Stop ends supervision of a live core: the child is closed and the loop
// returns, rather than leaving a goroutine spinning.
func TestStopEndsSupervisionOfALiveCore(t *testing.T) {
	sup := New(Options{
		Spawn: func(context.Context, string) (*acp.Client, string, error) {
			t.Fatal("Stop must not restart")
			return nil, "", nil
		},
		Sleep: func(context.Context, time.Duration) bool { return true },
		Log:   func(string) {},
	})
	client := liveClient(t)
	sup.Attach(client, "sess-live", "0.1.0")

	sup.Stop()

	select {
	case <-sup.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not end supervision of a live core")
	}
	select {
	case <-client.Exited():
	case <-time.After(3 * time.Second):
		t.Fatal("Stop left the core running")
	}
}
