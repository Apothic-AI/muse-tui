// Package acp is a minimal Agent Client Protocol client.
//
// It speaks NDJSON JSON-RPC 2.0 over a child process's stdio: requests carry
// an incrementing id and await their response; notifications (notably
// session/update, which streams agent message chunks) are delivered on the
// Updates channel. Extension methods — any method starting with "_" — are
// sent verbatim, e.g. "_ai.apothic/muse/device/health".
package acp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
)

// Update is one streamed session/update notification from the agent.
type Update struct {
	SessionID string
	Kind      string // e.g. agent_message_chunk, agent_thought_chunk
	Text      string
	Raw       map[string]any
}

// updateBuffer is how many delivered-but-unread updates the queue holds before
// pushes start blocking. Blocking is the point: it applies backpressure up the
// pipe instead of discarding chunks.
const updateBuffer = 64

// updateQueue delivers session updates to the consumer without silent loss.
//
// A push blocks until the consumer takes the update or the client closes, so a
// drop is impossible while the client is alive — a chatty agent is throttled by
// the pipe instead. The only update that can be abandoned is one still queued
// when the client closes, and those are counted so the UI can say the transcript
// is incomplete instead of showing a clean, truncated reply.
type updateQueue struct {
	ch      chan Update
	done    <-chan struct{}
	dropped atomic.Uint64
}

func newUpdateQueue(size int, done <-chan struct{}) *updateQueue {
	return &updateQueue{ch: make(chan Update, size), done: done}
}

// push delivers u, blocking for the consumer. It reports false when the client
// closed before the update could be delivered, counting that update.
func (q *updateQueue) push(u Update) bool {
	select {
	case q.ch <- u:
		return true
	case <-q.done:
		q.dropped.Add(1)
		return false
	}
}

// droppedCount is how many updates were abandoned because the client closed.
func (q *updateQueue) droppedCount() uint64 { return q.dropped.Load() }

// Client is a running ACP agent subprocess plus its JSON-RPC plumbing.
type Client struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	updates *updateQueue

	mu      sync.Mutex
	nextID  int
	pending map[int]chan rpcMessage
	done    chan struct{}
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int            `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("ACP error %d: %s", e.Code, e.Message) }

// Spawn starts the ACP agent at argv[0] (plus args) and returns a client.
func Spawn(argv []string, env []string) (*Client, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("no agent command given")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if len(env) > 0 {
		cmd.Env = env
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = nil // agent stderr goes nowhere; run.sh keeps stdio clean
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting ACP agent %v: %w", argv, err)
	}
	done := make(chan struct{})
	c := &Client{
		cmd: cmd, stdin: stdin,
		updates: newUpdateQueue(updateBuffer, done),
		pending: make(map[int]chan rpcMessage),
		done:    done,
	}
	go c.readLoop(bufio.NewReader(stdout))
	return c, nil
}

// Updates returns the channel streamed session/update notifications arrive on.
// Delivery is lossless while the client is alive: reading slowly throttles the
// agent instead of dropping chunks.
func (c *Client) Updates() <-chan Update { return c.updates.ch }

// Dropped reports how many updates were abandoned because the client closed
// before the consumer took them. A non-zero value means a transcript may be
// incomplete and should say so.
func (c *Client) Dropped() uint64 { return c.updates.droppedCount() }

// Close kills the agent process.
func (c *Client) Close() error {
	close(c.done)
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	return c.cmd.Wait()
}

func (c *Client) readLoop(r *bufio.Reader) {
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Method == "session/update" {
			c.dispatchUpdate(msg.Params)
			continue
		}
		if msg.ID != nil {
			c.mu.Lock()
			ch, ok := c.pending[*msg.ID]
			if ok {
				delete(c.pending, *msg.ID)
			}
			c.mu.Unlock()
			if ok {
				ch <- msg
			}
		}
	}
}

func (c *Client) dispatchUpdate(params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			SessionUpdate string `json:"sessionUpdate"`
			Content       struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Title string `json:"title"`
		} `json:"update"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	var raw map[string]any
	_ = json.Unmarshal(params, &raw)
	text := p.Update.Content.Text
	if text == "" {
		text = p.Update.Title
	}
	c.updates.push(Update{SessionID: p.SessionID, Kind: p.Update.SessionUpdate, Text: text, Raw: raw})
}

// Call sends a request and awaits its result.
func (c *Client) Call(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan rpcMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
	if err != nil {
		return nil, err
	}
	if _, err := c.stdin.Write(append(payload, '\n')); err != nil {
		return nil, err
	}
	msg := <-ch
	if msg.Error != nil {
		return nil, msg.Error
	}
	return msg.Result, nil
}

// Notify sends a one-way JSON-RPC notification (no id, no response).
func (c *Client) Notify(method string, params any) error {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "method": method, "params": params,
	})
	if err != nil {
		return err
	}
	_, err = c.stdin.Write(append(payload, '\n'))
	return err
}

// -- ACP core methods -------------------------------------------------------

// Initialize negotiates protocol version 1 and returns the agent's
// capabilities (including the _meta Muse extension advertisement).
func (c *Client) Initialize() (map[string]any, error) {
	raw, err := c.Call("initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs": map[string]any{"readTextFile": false, "writeTextFile": false},
		},
		"clientInfo": map[string]any{"name": "muse-tui", "version": "0.1.0"},
	})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// NewSession mints a session (a fresh Muse side-chat UUID on the server).
func (c *Client) NewSession(cwd string) (string, error) {
	raw, err := c.Call("session/new", map[string]any{
		"cwd": cwd, "mcpServers": []any{},
	})
	if err != nil {
		return "", err
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.SessionID, nil
}

// LoadSession resumes a session by id and returns the history ACP replays for
// it, in arrival order.
//
// The replay arrives as ordinary session/update notifications *during* the
// session/load request, so they are drained while the response is still
// outstanding. That is not an optimisation: the update queue applies
// backpressure, so a chat longer than the queue would block the reader before
// the response line ever arrived, and the load would deadlock instead of
// returning the history.
//
// The returned updates are restored history — produced by an earlier run, not
// by this one — and the caller must render them as such.
func (c *Client) LoadSession(sessionID, cwd string) ([]Update, error) {
	stop := make(chan struct{})
	collected := make(chan []Update, 1)
	go func() {
		var history []Update
		for {
			select {
			case u := <-c.updates.ch:
				history = append(history, u)
			case <-stop:
				// Every replayed update was pushed before the response was
				// delivered, so whatever is queued now is the whole remainder:
				// take it and nothing more can arrive.
				for {
					select {
					case u := <-c.updates.ch:
						history = append(history, u)
					default:
						collected <- history
						return
					}
				}
			}
		}
	}()
	_, err := c.Call("session/load", map[string]any{
		"sessionId": sessionID, "cwd": cwd, "mcpServers": []any{},
	})
	close(stop)
	history := <-collected
	if err != nil {
		return nil, err
	}
	return history, nil
}

// Prompt sends a text prompt; the reply arrives as session/update chunks
// and the final stop reason in the response.
func (c *Client) Prompt(sessionID, text string) (string, error) {
	raw, err := c.Call("session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []any{map[string]any{"type": "text", "text": text}},
	})
	if err != nil {
		return "", err
	}
	var out struct {
		StopReason string `json:"stopReason"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.StopReason, nil
}

// Cancel notifies the agent to stop the in-flight prompt.
func (c *Client) Cancel(sessionID string) error {
	return c.Notify("session/cancel", map[string]any{"sessionId": sessionID})
}

// Extension calls a "_"-prefixed Muse extension method.
func (c *Client) Extension(method string, params map[string]any) (map[string]any, error) {
	if params == nil {
		params = map[string]any{}
	}
	raw, err := c.Call(method, params)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
