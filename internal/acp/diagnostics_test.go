package acp

// The on-disk mirror of the core's stderr. These tests hold the two promises that
// make it safe to rely on in a crash report: it receives the core's stderr and
// nothing else (no prompt text), and a failing log can never break the session.

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a bytes.Buffer safe for the stderr copier's goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// failingWriter is a diagnostics destination that always fails, like a full disk.
type failingWriter struct{}

func (failingWriter) Write(p []byte) (int, error) { return 0, errors.New("no space left on device") }

// waitFor polls a string until it contains want, so the test does not assume the
// stderr copier has finished when the ACP response arrives.
func waitFor(t *testing.T, what string, get func() string, want string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		got := get()
		if strings.Contains(got, want) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s = %q, want it to contain %q", what, got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The log receives the core's stderr, and nothing else: the prompt sent over ACP
// must never appear in it.
func TestSpawnMirrorsStderrToTheDiagnosticsLog(t *testing.T) {
	script := "echo 'ValueError: unknown transport service' >&2; sleep 1; " +
		"printf '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\\n'"
	var mirror syncBuffer
	c, err := Spawn([]string{"/bin/sh", "-c", script}, nil, WithDiagnostics(&mirror))
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer c.Close()

	const prompt = "SECRET-PROMPT-TEXT"
	if _, err := c.Call("session/prompt", map[string]any{"text": prompt}); err != nil {
		t.Fatalf("call: %v", err)
	}

	logged := waitFor(t, "diagnostics log", mirror.String, "unknown transport service")
	if strings.Contains(logged, prompt) {
		t.Fatalf("the diagnostics log contains prompt text: %q", logged)
	}
	if err := c.DiagnosticsErr(); err != nil {
		t.Fatalf("a healthy log reported an error: %v", err)
	}
}

// A failing log must not stop the stderr capture or the ACP call: diagnostics are
// never the reason a session fails.
//
// swarm-1hw9: both facts are WAITED for, never sampled once. The old version polled
// the ring and read DiagnosticsErr() the moment the ring had a line, assuming "the
// ring captured" implies "the sink was tried". It does not: the pump is
// io.MultiWriter(ring, sink), so the ring is written first and the sink's lock is
// taken after, and a read landing between them sees "not yet failed" and calls it
// "did not fail". Measured, the window is a few instructions wide and is CLOSED by
// a slow sink rather than widened by it (DiagnosticsErr blocks on the mutex the
// write holds), which is exactly why the old shape failed once in ten thousand
// loaded runs instead of always. Same class as swarm-erj.36 (stdout EOF read as an
// exit) and swarm-erj.39 (/proc cmdline read inside the fork/exec window): an
// observation of "not yet" reported as "did not". The product is right and the
// TEST was wrong, so the fix is a poll with a deadline.
func TestFailingDiagnosticsLogDoesNotBreakTheClient(t *testing.T) {
	script := "echo 'noise on stderr' >&2; ( sleep 0.2; echo 'noise after the failure' >&2 ) & " +
		"printf '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\\n'; sleep 1"
	c, err := Spawn([]string{"/bin/sh", "-c", script}, nil, WithDiagnostics(failingWriter{}))
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer c.Close()

	raw, err := c.Call("ping", nil)
	if err != nil {
		t.Fatalf("a failing log must not fail the call: %v", err)
	}
	if got, want := string(raw), `{"ok":true}`; got != want {
		t.Fatalf("result = %s, want %s", got, want)
	}

	// The failed write is an EVENT the sink records once, so poll for it. Reading
	// it the instant the ring has a line is what swarm-1hw9 did: that samples the
	// gap between the ring write and the sink write and reports "not yet failed"
	// as "did not fail".
	waitFor(t, "diagnostics error", func() string {
		if err := c.DiagnosticsErr(); err != nil {
			return err.Error()
		}
		return ""
	}, "no space left on device")

	// And the capture continued past that failure: this line is written by the core
	// in a later chunk, after the log was already broken, so it can only arrive if
	// the copy goroutine survived the write error. Returning that error to io.Copy
	// instead of swallowing it stops the pump and the line never appears.
	tail := waitFor(t, "stderr ring", func() string {
		return strings.Join(c.StderrTail(10), "\n")
	}, "noise after the failure")
	if !strings.Contains(tail, "noise on stderr") {
		t.Fatalf("the ring kept %q; the line written before the log failed is missing", tail)
	}
}
