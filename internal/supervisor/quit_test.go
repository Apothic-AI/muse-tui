package supervisor

// A clean quit is not a crash, docs/design/lifecycle.md 3.5 and swarm-njji
// acceptance 3: stopping the app must produce no restart sentence, no give-up
// banner and no exit error in the transcript.
//
// That is not a cosmetic rule. The transcript is the only record of what
// happened, so a quit that paints "muse-core exited (signal: terminated)" teaches
// the person that the app is unreliable when they were the one who closed it, and
// it makes the one moment a crash sentence appears worthless.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// stoppingIsSilent stops a live client and collects every event the supervisor
// emitted. A clean stop must emit none that describe a failure.
func stoppingIsSilent(t *testing.T, client *acp.Client, sup *Supervisor, emit func()) []Event {
	t.Helper()
	emit()
	var got []Event
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-sup.Events():
			if !ok {
				return got
			}
			got = append(got, ev)
		case <-deadline:
			t.Fatalf("the supervision stream did not close after a clean stop; events: %v", kindsOf(got))
		}
	}
}

func kindsOf(events []Event) string {
	names := make([]string, len(events))
	for i, ev := range events {
		names[i] = ev.Kind.String()
	}
	return strings.Join(names, ", ")
}

// Stop() cancels supervision and then closes the client, so Exited() and the
// cancellation are both ready at the same instant. A loop that selects on them
// without asking which one won will sometimes call a deliberate quit a crash.
func TestCleanStopEmitsNoCrashEvents(t *testing.T) {
	for i := 0; i < 25; i++ {
		c, err := acp.Spawn([]string{"/bin/sh", "-c", "sleep 30"}, nil)
		if err != nil {
			t.Fatalf("spawn: %v", err)
		}
		sup := New(Options{
			Spawn: func(_ context.Context, _ string) (*acp.Client, string, error) {
				return nil, "", ErrBudget
			},
			Sleep: func(context.Context, time.Duration) bool { return true },
		})
		sup.Attach(c, "sess-quit", "muse-core 0.1.0 protocol 1")
		got := stoppingIsSilent(t, c, sup, sup.Stop)
		for _, ev := range got {
			switch ev.Kind {
			case Stopped, Restarting, Recovered, GaveUp:
				t.Fatalf("run %d: a clean stop emitted %s (events: %s)", i, ev.Kind, kindsOf(got))
			}
		}
		if ev := lastErr(got); ev != "" {
			t.Fatalf("run %d: a clean stop reported %q", i, ev)
		}
	}
}

func lastErr(events []Event) string {
	for _, ev := range events {
		if ev.Err != nil {
			return ev.Err.Error()
		}
	}
	return ""
}
