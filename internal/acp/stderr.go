package acp

// The agent's stderr is diagnostics, not conversation.
//
// ACP runs on stdout. muse-core explains the failures it can explain — a Python
// traceback, a LinkUnavailable reason, a packaging error, "unknown transport
// service" — on stderr. Discarding that stream (the old cmd.Stderr = nil) leaves
// the user with "ACP error -32603: Internal error" and no way to find the cause,
// while merging it into stdout would corrupt the only channel that carries the
// protocol. So stderr is read on its own pipe, kept in a bounded ring, and
// quoted as diagnostics where it is needed: in the failure path, and on demand.
//
// Bounded matters as much as captured: a long session with a chatty core must not
// grow the TUI's memory. The ring keeps the most recent DefaultStderrBytes and
// counts what it had to drop, so the reader is told the buffer is not the whole
// story rather than being shown a silently truncated one.

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// DefaultStderrBytes is how much of the core's stderr the client keeps. The
// number is stated wherever the buffer is shown, because "the last 64 KiB" and
// "everything the core said" are different claims.
const DefaultStderrBytes = 64 * 1024

// stderrRing is a bounded, order-preserving store of the agent's stderr lines.
//
// It is safe for concurrent use: the child's stderr is copied into it from a
// goroutine while the UI reads the tail.
type stderrRing struct {
	mu      sync.Mutex
	limit   int
	lines   []string
	bytes   int
	dropped int // whole lines discarded from the front to stay within limit
	// cutLine is set when a single line was longer than the whole buffer and
	// only its tail was kept: that is a different loss from dropped lines and is
	// reported differently.
	cutLine bool
	partial strings.Builder
}

func newStderrRing(limit int) *stderrRing {
	if limit <= 0 {
		limit = DefaultStderrBytes
	}
	return &stderrRing{limit: limit}
}

// Write implements io.Writer, so io.Copy can feed the ring straight from the
// child's stderr pipe. Every complete line is stored; a trailing fragment waits
// for its newline, so a partially written line is never presented as if it were
// a whole one.
func (r *stderrRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			r.addLocked(r.partial.String())
			r.partial.Reset()
			continue
		}
		r.partial.WriteByte(b)
	}
	// An unterminated fragment longer than the buffer cannot be kept whole; keep
	// the tail and say the line was cut.
	if r.partial.Len() > r.limit {
		s := r.partial.String()
		r.partial.Reset()
		r.partial.WriteString(s[len(s)-r.limit:])
		r.cutLine = true
	}
	return len(p), nil
}

// addLocked appends one complete line and trims the front until the buffer fits.
func (r *stderrRing) addLocked(line string) {
	if len(line)+1 > r.limit {
		// One line longer than the entire buffer: keep its tail, name the loss.
		r.cutLine = true
		line = line[len(line)-r.limit:]
	}
	r.lines = append(r.lines, line)
	// The bound is counted over the text kept, not over the newline bytes that
	// separated it: a line of exactly limit bytes must still fit, or a cut line
	// would be dropped by the accounting that produced it.
	r.bytes += len(line)
	for r.bytes > r.limit && len(r.lines) > 0 {
		r.bytes -= len(r.lines[0])
		r.lines = r.lines[1:]
		r.dropped++
	}
}

// tail returns the last n complete lines, oldest first.
func (r *stderrRing) tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	// A line still being written is shown too: it is what the core said last,
	// and holding it back until a newline may never come.
	lines := r.lines
	if r.partial.Len() > 0 {
		lines = append(append([]string{}, lines...), r.partial.String())
	} else {
		lines = append([]string{}, lines...)
	}
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// last returns the most recent non-blank line, for one-line error annotations.
func (r *stderrRing) last() string {
	lines := r.tail(6)
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}

// note describes what the buffer had to drop. It is empty when nothing was lost,
// so a caller never prints a "bounded" notice that is not true of this session.
func (r *stderrRing) note() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var parts []string
	if r.dropped > 0 {
		parts = append(parts, fmt.Sprintf("%d earlier line(s) dropped", r.dropped))
	}
	if r.cutLine {
		parts = append(parts, "one over-long line was cut")
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ") + fmt.Sprintf(" — the buffer keeps the last %s", humanBytes(r.limit))
}

// empty reports whether nothing has been captured at all.
func (r *stderrRing) empty() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.lines) == 0 && r.partial.Len() == 0
}

// humanBytes formats a byte count for a user-facing sentence.
func humanBytes(n int) string {
	switch {
	case n >= 1024*1024 && n%(1024*1024) == 0:
		return fmt.Sprintf("%d MiB", n/(1024*1024))
	case n >= 1024 && n%1024 == 0:
		return fmt.Sprintf("%d KiB", n/1024)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// clipLine shortens a diagnostic line for a single-line error message, keeping
// its head (where a Python exception names itself) and marking the cut.
func clipLine(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\t", " "))
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// -- the client's view of its child's stderr ---------------------------------

// StderrTail returns up to n of the most recent stderr lines, oldest first. It
// is the on-demand view: diagnostics, never rendered as something Muse said.
func (c *Client) StderrTail(n int) []string {
	if c == nil || c.stderr == nil {
		return nil
	}
	return c.stderr.tail(n)
}

// StderrNote says what the bounded buffer had to drop, and is empty when nothing
// was lost — a caller never prints a "bounded" notice that is untrue here.
func (c *Client) StderrNote() string {
	if c == nil || c.stderr == nil {
		return ""
	}
	return c.stderr.note()
}

// StderrEmpty reports whether the core has said nothing on stderr at all.
func (c *Client) StderrEmpty() bool {
	return c == nil || c.stderr == nil || c.stderr.empty()
}

// DiagnosticsErr is the first failure writing the on-disk log, if any. The
// session continues either way: the in-memory ring is unaffected, and the UI says
// the file stopped being written rather than pretending it is current.
func (c *Client) DiagnosticsErr() error {
	if c == nil || c.diagSink == nil {
		return nil
	}
	return c.diagSink.Err()
}

// StderrLimit is the buffer's size in bytes, so the UI can state it.
func (c *Client) StderrLimit() int {
	if c == nil || c.stderr == nil {
		return 0
	}
	return c.stderr.limit
}

// withStderr attaches the core's own last words to an error, so the transcript
// shows the cause rather than only a JSON-RPC code.
//
// It stays one line: errors travel through a status row and a transcript entry,
// and a multi-line blob is unreadable in both. Up to three of the last non-blank
// stderr lines are joined, so a traceback's exception and its context both
// appear; the full tail is available on demand through StderrTail.
func (c *Client) withStderr(err error) error {
	if err == nil || c == nil || c.stderr == nil {
		return err
	}
	c.awaitExplanation()
	var parts []string
	for _, line := range c.stderr.tail(3) {
		if s := strings.TrimSpace(line); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return err
	}
	return fmt.Errorf("%w · core stderr: %s", err, clipLine(strings.Join(parts, " · "), 300))
}

// withCoreSentence is for a reply the core REFUSED - a JSON-RPC error - where the code
// is not the actionable part. The core's own sentence replaces it whole, unclipped.
//
// It is deliberately NOT used where the core stopped existing: "muse-core exited
// (signal: killed)" is an EVENT, and the sentence alone would hide that the process
// died. swarm-q9h5 is about which words the person reads for a refusal, not about
// erasing liveness.
func (c *Client) withCoreSentence(err error) error {
	if err == nil || c == nil || c.stderr == nil {
		return err
	}
	c.awaitExplanation()
	if sentence, ok := coreSentence(c.stderr.tail(8)); ok {
		return &coreSaid{err: err, sentence: sentence}
	}
	return c.withStderr(err)
}

// awaitExplanation waits for the core to say something, when it has not yet. The core
// writes its reason to stderr and its error to the RPC channel: two events with no
// ordering guarantee. Measured on swarm-q9h5, the core had said the whole sentence but
// the ring was still empty when the RPC error arrived, so the person saw "ACP error
// -32603: Internal error" and the cause existed only in the log. Waited with a
// deadline, never sampled once (swarm-1hw9).
func (c *Client) awaitExplanation() {
	if c.stderr != nil && c.stderr.empty() {
		c.awaitStderr(stderrGrace)
	}
}

// coreSaid is the core's own sentence where a JSON-RPC code would otherwise stand.
// Error() returns the sentence alone - that is the whole point - while Unwrap keeps
// the original error reachable for errors.Is and errors.As.
type coreSaid struct {
	err      error
	sentence string
}

func (e *coreSaid) Error() string { return e.sentence }
func (e *coreSaid) Unwrap() error { return e.err }

// stderrGrace bounds the wait for the core to explain a failure. It is short because
// the core writes the reason while it is already failing; a longer wait would only
// make a silent core feel slower.
const stderrGrace = 250 * time.Millisecond

// awaitStderr waits up to d for the core to say anything at all.
func (c *Client) awaitStderr(d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if c.stderr != nil && !c.stderr.empty() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// coreSentence picks the core's own explanation out of its last stderr lines: the
// last line that reads as a sentence, with a leading exception class dropped
// ("muse_core.link.LinkUnavailable: ..." -> "..."), because the class names the code
// while its message names the fault and the fix. Traceback frames are skipped, and a
// fragment too short to be a sentence is not presented as one.
func coreSentence(lines []string) (string, bool) {
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "File \"") || strings.EqualFold(line, "Traceback (most recent call last):") {
			continue
		}
		sentence := line
		if at := strings.Index(line, ": "); at > 0 {
			head := line[:at]
			if !strings.Contains(head, " ") && strings.Contains(head, ".") {
				sentence = strings.TrimSpace(line[at+2:])
			}
		}
		if len(sentence) < 20 || !strings.Contains(sentence, " ") {
			continue
		}
		return sentence, true
	}
	return "", false
}

// exitError is what a request in flight gets when the agent's protocol channel
// closes. The child's exit status and its last stderr line are the whole point:
// "ACP error -32603" and "the core died" are not the same report.
func (c *Client) ExitError() error {
	waitErr, reaped := c.reaped(ReapStatusWait)

	err := exitedf("muse-core stopped answering on stdout")
	if reaped && waitErr != nil {
		err = exitedf(fmt.Sprintf("muse-core exited (%v)", waitErr))
	}
	return c.withStderr(err)
}

// reaped reports the child's wait result if the reaper goroutine has finished.
// The stdout EOF and the process exiting are two events, and the status is worth
// a short wait: "exited (exit status 3)" is a better report than "stopped
// answering", which cannot tell a crash from a closed pipe.
func (c *Client) reaped(timeout time.Duration) (error, bool) {
	if c.waited == nil {
		return nil, false
	}
	select {
	case <-c.waited:
	case <-time.After(timeout):
		return nil, false
	}
	c.waitMu.Lock()
	defer c.waitMu.Unlock()
	return c.waitErr, true
}

// exitError is the internal spelling used by a request that was waiting when the
// channel ended.
func (c *Client) exitError() error { return c.ExitError() }
