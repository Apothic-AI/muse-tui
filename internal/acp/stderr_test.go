package acp

// The core's stderr is the only place it explains a failure, so these tests hold
// the three properties the client promises: the tail is kept in order and
// bounded (and says what it dropped), a failed request carries the tail, and the
// ACP channel on stdout stays clean no matter how chatty the diagnostics are.

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

// nopWriteCloser is a stdin for a client that has no child behind it.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// The ring keeps the newest lines, in order, and never grows past its bound; the
// note names both the loss and the bound rather than pretending the buffer is
// the whole stream.
func TestStderrRingKeepsNewestLinesAndDropsOldest(t *testing.T) {
	r := newStderrRing(64)
	for i := 0; i < 100; i++ {
		fmt.Fprintf(r, "line-%03d\n", i)
	}

	tail := r.tail(1000)
	if len(tail) == 0 {
		t.Fatal("the ring kept nothing")
	}
	if last := tail[len(tail)-1]; last != "line-099" {
		t.Fatalf("newest line = %q, want line-099", last)
	}
	if len(tail) >= 2 && tail[len(tail)-2] != "line-098" {
		t.Fatalf("lines are not in order: %q then %q", tail[len(tail)-2], tail[len(tail)-1])
	}
	for _, line := range tail {
		if line == "line-000" {
			t.Fatal("a line older than the bound was kept")
		}
	}
	if r.bytes > r.limit {
		t.Fatalf("ring holds %d bytes, more than its %d-byte bound", r.bytes, r.limit)
	}
	note := r.note()
	if !strings.Contains(note, "dropped") || !strings.Contains(note, "64 bytes") {
		t.Fatalf("note = %q, want the dropped count and the bound", note)
	}
}

// A buffer that has dropped nothing must not claim it did.
func TestStderrRingNotesNothingWhenNothingWasDropped(t *testing.T) {
	r := newStderrRing(DefaultStderrBytes)
	fmt.Fprintln(r, "one")
	fmt.Fprint(r, "two\n")
	if note := r.note(); note != "" {
		t.Fatalf("note = %q, want empty when nothing was dropped", note)
	}
	if r.empty() {
		t.Fatal("the ring reports empty after two lines")
	}
	if got := r.last(); got != "two" {
		t.Fatalf("last = %q, want two", got)
	}
}

// A single line longer than the whole buffer is kept as its tail and named as a
// cut, which is a different loss from dropped lines.
func TestStderrRingCutsAnOverlongLine(t *testing.T) {
	r := newStderrRing(16)
	fmt.Fprintf(r, "%s\n", strings.Repeat("x", 100))
	tail := r.tail(1)
	if len(tail) != 1 || len(tail[0]) > 16 {
		t.Fatalf("tail = %q, want at most 16 bytes", tail)
	}
	if note := r.note(); !strings.Contains(note, "over-long") {
		t.Fatalf("note = %q, want the cut named", note)
	}
}

// A failed request's error carries the core's own last line, so the transcript
// shows a cause instead of only a JSON-RPC code.
func TestCallErrorCarriesTheStderrTail(t *testing.T) {
	pr, pw := io.Pipe()
	c := newClient(pr, nopWriteCloser{io.Discard})
	defer c.Close()

	if _, err := c.stderr.Write([]byte(
		"Traceback (most recent call last):\nValueError: reply text missing\n")); err != nil {
		t.Fatalf("write stderr: %v", err)
	}
	go func() {
		fmt.Fprint(pw, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"Internal error"}}`+"\n")
	}()

	_, err := c.Call("session/prompt", nil)
	if err == nil {
		t.Fatal("a -32603 reply must be an error")
	}
	// swarm-q9h5: the core explained itself, so its sentence IS the report. The JSON-RPC
	// code is kept for machines (Unwrap) and kept OUT of the sentence a person reads.
	if got, want := err.Error(), "ValueError: reply text missing"; got != want {
		t.Fatalf("error = %q, want the core's sentence alone %q", got, want)
	}
	if strings.Contains(err.Error(), "-32603") {
		t.Fatalf("the report still leads with the RPC code: %q", err)
	}
	if errors.Unwrap(err) == nil {
		t.Fatal("the original error was discarded: a caller can no longer inspect the code")
	}
}

// swarm-q9h5, both halves of the sentence defect in one clause: the core's words
// arrive AFTER the RPC error (so a single sample finds an empty ring), and the
// actionable sentence is longer than the 300-character clip the old path applied.
func TestTheCoreSentenceArrivesWholeEvenWhenItIsLateAndLong(t *testing.T) {
	pr, pw := io.Pipe()
	c := newClient(pr, nopWriteCloser{io.Discard})
	defer c.Close()

	sentence := "musegadget.link_client not found at lib/muse_core/_vendor: the direct (real) transport " +
		"opens the Link itself, so it needs the full SDK, which ships with the musegadget service rather " +
		"than inside this app; use --transport service to reach Muse through the running service, or pass " +
		"--sdk-src PATH to a checkout of the SDK you want it to open instead"
	if len(sentence) <= 300 {
		t.Fatalf("the fixture sentence is %d chars: it would not prove the clip is gone", len(sentence))
	}

	go func() {
		// The error first, the explanation 60ms later: the ordering measured on a real
		// release tree, where the person saw only "ACP error -32603: Internal error".
		fmt.Fprintln(pw, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"Internal error"}}`)
		time.Sleep(60 * time.Millisecond)
		payload := `Traceback (most recent call last):
  File "link.py", line 717, in start
    raise LinkUnavailable(
    )
muse_core.link.LinkUnavailable: ` + sentence + `
`
		_, _ = c.stderr.Write([]byte(payload))
	}()

	_, err := c.Call("session/prompt", nil)
	if err == nil {
		t.Fatal("a -32603 reply must be an error")
	}
	if got := err.Error(); got != sentence {
		t.Fatalf("error = %q, want the core's sentence whole and only it (%d chars)", got, len(sentence))
	}
	for _, bad := range []string{"ACP error", "Internal error", "Traceback", "File ", "..."} {
		if strings.Contains(err.Error(), bad) {
			t.Fatalf("the report carries %q: %q", bad, err)
		}
	}
}

// A request whose channel ends fails with the child's last words instead of
// waiting forever for a reply that cannot arrive.
func TestCallFailsWithTheCoreLastWordsWhenStdoutEnds(t *testing.T) {
	pr, pw := io.Pipe()
	c := newClient(pr, nopWriteCloser{io.Discard})
	defer c.Close()

	if _, err := c.stderr.Write([]byte("ValueError: unknown transport service\n")); err != nil {
		t.Fatalf("write stderr: %v", err)
	}
	_ = pw.Close() // the agent's stdout ends

	done := make(chan error, 1)
	go func() {
		_, err := c.Call("initialize", nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a request whose channel ended must fail")
		}
		for _, want := range []string{"stopped answering", "unknown transport service"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q is missing %q", err, want)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Call waited forever after the agent's stdout closed")
	}
}

// A real child with a chatty stderr: the diagnostic stream is captured, and the
// ACP channel on stdout is unaffected — the response still parses.
func TestStdoutParsingSurvivesAChattyStderr(t *testing.T) {
	script := `i=0; while [ $i -lt 200 ]; do echo "noise $i" >&2; i=$((i+1)); done; ` +
		`printf '{"jsonrpc":"2.0","id":1,"result":{"ok":true}}\n'`
	c, err := Spawn([]string{"/bin/sh", "-c", script}, nil)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer c.Close()

	raw, err := c.Call("ping", nil)
	if err != nil {
		t.Fatalf("a chatty stderr must not affect ACP: %v", err)
	}
	if got, want := string(raw), `{"ok":true}`; got != want {
		t.Fatalf("result = %s, want %s (stderr must not reach stdout)", got, want)
	}

	// The stderr copier may still be draining when the response arrives; poll to
	// a deadline rather than assuming the order.
	deadline := time.Now().Add(3 * time.Second)
	for {
		tail := c.StderrTail(2)
		if len(tail) == 2 && tail[1] == "noise 199" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stderr tail = %q, want the captured noise lines", tail)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c.StderrEmpty() {
		t.Fatal("the client says it captured nothing while holding 200 lines")
	}
	if c.StderrLimit() != DefaultStderrBytes {
		t.Fatalf("limit = %d, want %d", c.StderrLimit(), DefaultStderrBytes)
	}
}

// A client with no child behind it states its bound and captures nothing, which
// is what the Settings panel renders.
func TestStderrAccessorsOnAClientWithNoChild(t *testing.T) {
	pr, _ := io.Pipe()
	c := newClient(pr, nopWriteCloser{io.Discard})
	defer c.Close()
	if !c.StderrEmpty() || c.StderrNote() != "" || c.StderrLimit() != DefaultStderrBytes {
		t.Fatalf("fresh client: empty=%t note=%q limit=%d",
			c.StderrEmpty(), c.StderrNote(), c.StderrLimit())
	}
	if tail := c.StderrTail(3); len(tail) != 0 {
		t.Fatalf("tail = %q, want nothing", tail)
	}
}
