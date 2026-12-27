package monitor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

// Outcome says what one send attempt tells us about the message.
type Outcome int

const (
	// Delivered means the musegadget service accepted the message.
	Delivered Outcome = iota
	// NotSent means the message certainly did not leave this device, so a retry
	// cannot post a second Muse turn.
	NotSent
	// Unknown means the message may have reached Muse. It is never retried.
	Unknown
)

// Result is one attempt's outcome, with the reason as text for the log.
type Result struct {
	Outcome Outcome
	Err     error
}

// Deliverer posts one message to a side chat ("" for the main chat).
type Deliverer interface {
	Send(ctx context.Context, sessionID, text string) Result
}

const (
	socketEnv      = "MUSEGADGET_SOCKET"
	defaultSocket  = "/run/musegadget/musegadget.sock"
	connectTimeout = 5 * time.Second
	replyTimeout   = 90 * time.Second
)

// notSentErrors are refusals the service returns before it forwards anything to
// Muse, so a retry cannot duplicate a message. Any other failure after the
// connection opens may have reached Muse, because the service can fail after
// the Link already has the message.
var notSentErrors = []string{"not connected to the Muse"}

// SocketPath is the musegadget service socket, chosen the way musegadget chooses it.
func SocketPath() string {
	if p := os.Getenv(socketEnv); p != "" {
		return p
	}
	return defaultSocket
}

// GadgetClient sends over the musegadget service socket: one JSON request line,
// one JSON reply line.
type GadgetClient struct {
	Socket string
}

type gadgetReply struct {
	OK    bool   `json:"ok"`
	Sent  any    `json:"sent"`
	Error string `json:"error"`
}

// Send posts text to sessionID ("" for the main chat).
func (c GadgetClient) Send(ctx context.Context, sessionID, text string) Result {
	dctx, cancel := context.WithTimeout(ctx, connectTimeout)
	var d net.Dialer
	conn, err := d.DialContext(dctx, "unix", c.Socket)
	cancel()
	if err != nil {
		return Result{Outcome: NotSent, Err: fmt.Errorf("could not reach the musegadget service: %w", err)}
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(replyTimeout)); err != nil {
		return Result{Outcome: Unknown, Err: err}
	}
	req := map[string]string{"message": text}
	if sessionID != "" {
		req["session_id"] = sessionID
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return Result{Outcome: NotSent, Err: err}
	}
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return Result{Outcome: Unknown, Err: err}
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return Result{Outcome: Unknown, Err: fmt.Errorf("no reply from the service: %w", err)}
	}
	var reply gadgetReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return Result{Outcome: Unknown, Err: fmt.Errorf("unreadable reply: %w", err)}
	}
	if reply.OK {
		return Result{Outcome: Delivered}
	}
	refusal := errors.New(reply.Error)
	if reply.Error == "" {
		refusal = errors.New("the service refused the message")
	}
	if reply.Sent != "unknown" && isNotSent(reply.Error) {
		return Result{Outcome: NotSent, Err: refusal}
	}
	return Result{Outcome: Unknown, Err: refusal}
}

func isNotSent(msg string) bool {
	for _, s := range notSentErrors {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}
