package acp

// The exit seam: a core that stops must fail the calls that were waiting on it,
// promptly and with a cause a caller can branch on (swarm-erj.36 acceptance 2).

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// An in-flight Call fails with ErrCoreExited instead of blocking on a channel
// nothing will ever write to. The child is killed while the request is
// outstanding, which is the shape of a real crash mid-turn.
func TestInFlightCallFailsWithErrCoreExitedWhenTheChildIsKilled(t *testing.T) {
	c, err := Spawn([]string{"/bin/sh", "-c", "sleep 30"}, nil)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer c.Close()

	// initialize is never answered: the child only sleeps.
	type result struct {
		err error
	}
	done := make(chan result, 1)
	go func() {
		_, callErr := c.Call("initialize", nil)
		done <- result{err: callErr}
	}()

	// Give the reader a moment to be blocked in the call, then kill the child.
	time.Sleep(150 * time.Millisecond)
	if err := c.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill: %v", err)
	}

	select {
	case got := <-done:
		if got.err == nil {
			t.Fatal("a call whose child died must fail")
		}
		if !errors.Is(got.err, ErrCoreExited) {
			t.Fatalf("call error = %v, want errors.Is(..., ErrCoreExited)", got.err)
		}
		if !strings.Contains(got.err.Error(), "muse-core") {
			t.Fatalf("the error must name the core, got %q", got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("an in-flight Call blocked after the child was killed: this is the hang the bead is about")
	}
}

// A call made after the child is gone fails immediately, and says so with the
// same cause: the seam is not only for requests that were already waiting.
func TestCallAfterExitFailsFast(t *testing.T) {
	c, err := Spawn([]string{"/bin/sh", "-c", "exit 0"}, nil)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer c.Close()

	select {
	case <-c.Exited():
	case <-time.After(3 * time.Second):
		t.Fatal("the child exited but Exited() never closed")
	}

	start := time.Now()
	if _, err := c.Call("initialize", nil); err == nil {
		t.Fatal("a call on a dead core must fail")
	} else if !errors.Is(err, ErrCoreExited) {
		t.Fatalf("call error = %v, want ErrCoreExited", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("the call waited %s on a dead core; it must fail at once", waited)
	}
}

// The child is reaped whether it exits on its own or is killed: no zombie, and
// the exit status stays readable after it is gone (acceptance 5).
func TestTheChildIsReapedAndItsStatusStaysReadable(t *testing.T) {
	cases := []struct {
		name   string
		script string
		kill   bool
	}{
		{name: "exits-on-its-own", script: "exit 3"},
		{name: "is-killed", script: "sleep 30", kill: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Spawn([]string{"/bin/sh", "-c", tc.script}, nil)
			if err != nil {
				t.Fatalf("spawn: %v", err)
			}
			defer func() { _ = c.Close() }()
			pid := c.Pid()
			if pid <= 0 {
				t.Fatalf("pid = %d, want the child's own pid", pid)
			}
			if tc.kill {
				time.Sleep(100 * time.Millisecond)
				if err := c.cmd.Process.Kill(); err != nil {
					t.Fatalf("kill: %v", err)
				}
			}

			select {
			case <-c.Exited():
			case <-time.After(5 * time.Second):
				t.Fatal("the child is gone but Exited() never closed: it was not reaped")
			}

			// The status first: reading it is what proves the reaper ran, and a
			// reap still in flight is not a lost status. Only then does "is the
			// pid still in the table" say anything about zombies.
			if _, ok := c.WaitErr(); !ok {
				t.Fatal("the child is gone but its wait result is not readable: the exit status was lost")
			}

			// The process is gone from the table, not a zombie waiting for us.
			if raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
				fields := strings.Fields(string(raw))
				if len(fields) > 2 && fields[2] == "Z" {
					t.Fatalf("pid %d is a zombie: the child was not reaped", pid)
				}
			}
		})
	}
}

// Close is idempotent: the app defers it and the supervisor calls it for the same
// client, so a double close must be a no-op rather than a panic.
func TestCloseIsIdempotent(t *testing.T) {
	c, err := Spawn([]string{"/bin/sh", "-c", "sleep 30"}, nil)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	first := c.Close()
	second := c.Close()
	if first != nil && second == nil {
		t.Fatalf("the second Close hid the first result: %v then nil", first)
	}
}
