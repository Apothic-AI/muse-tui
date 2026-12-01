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
func TestFailingDiagnosticsLogDoesNotBreakTheClient(t *testing.T) {
	script := "echo 'noise on stderr' >&2; " +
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

	deadline := time.Now().Add(3 * time.Second)
	for c.StderrEmpty() {
		if time.Now().After(deadline) {
			t.Fatal("the in-memory ring stopped capturing after the log failed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c.DiagnosticsErr() == nil {
		t.Fatal("the log failure was not recorded for the UI")
	}
}
