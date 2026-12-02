package acp

// A handshake that never answers is the one wait the reader cannot see.
//
// initialize is the first request of a session and everything else queues
// behind it, so a core that accepts the pipe and then says nothing leaves the
// app connected to nothing, with no exit to report and no stderr to quote. The
// resolve-time probe in internal/lifecycle already bounds its --version word at
// five seconds; this bounds the other end of the same contract, the request the
// core answers once it is actually running.
//
// The bound is a user-visible decision, not a tuning knob: five seconds is long
// enough for a cold Python interpreter in a loaded sandbox and short enough that
// a person concludes "the core is not answering" rather than "the app is broken".

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// HandshakeTimeout bounds one initialize request.
const HandshakeTimeout = 5 * time.Second

// ErrHandshakeTimeout reports a core that accepted the connection and then did
// not answer initialize inside HandshakeTimeout.
//
// It is not marked Permanent: a wedged core is usually a transient cause (a
// stuck gadget read, a sandbox process starting slowly) and is exactly the case
// the restart budget exists for thread. A permanent cause is one that cannot
// change on the sixth try -- an absent entry point, a protocol this app does not
// speak -- and those are marked at their source (see permanent.go).
var ErrHandshakeTimeout = errors.New("muse-core did not answer initialize")

// timedCall is Call with a deadline. The request id stays registered so a reply
// that arrives late is delivered (and discarded by the reader) rather than
// corrupting the next request's channel; the call reports the timeout instead.
func (c *Client) timedCall(d time.Duration, method string, params any) (json.RawMessage, error) {
	if d <= 0 {
		return c.Call(method, params)
	}
	type answer struct {
		raw json.RawMessage
		err error
	}
	// Buffered, so an abandoned goroutine can always finish and exit: this
	// wrapper must not leak one per timed-out handshake.
	done := make(chan answer, 1)
	go func() {
		raw, err := c.Call(method, params)
		done <- answer{raw: raw, err: err}
	}()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case a := <-done:
		return a.raw, a.err
	case <-t.C:
		return nil, fmt.Errorf("%w within %s", ErrHandshakeTimeout, d)
	}
}
