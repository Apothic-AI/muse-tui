package acp

// The agent may ask the client things, and every request it sends is entitled to
// exactly one response. These tests pin that: a permission request is parsed,
// answered once, refused a second time, and never left hanging — including when
// nobody answers at all. They also pin the typed updates, because a chip that
// shows a tool call is only as good as the parse behind it.

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// outBuffer collects what the client writes back. A buffer, not an io.Pipe: the
// client writes a response while the test is still inside the call that sends
// it, and a synchronous pipe would deadlock the test exactly as it would a UI.
type outBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *outBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *outBuffer) Close() error { return nil }

// takeLine removes and returns the first complete line, if one is buffered.
func (w *outBuffer) takeLine() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.buf.String()
	i := strings.IndexByte(s, '\n')
	if i < 0 {
		return "", false
	}
	w.buf.Reset()
	w.buf.WriteString(s[i+1:])
	return s[:i], true
}

func (w *outBuffer) pending() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Contains(w.buf.String(), "\n")
}

// pipeClient wires a client to an in-memory agent: agentW writes requests and
// updates to the client, out collects what the client writes back.
type pipeClient struct {
	client *Client
	agentW *io.PipeWriter
	out    *outBuffer
}

func newPipeClient(t *testing.T) pipeClient {
	t.Helper()
	toClientR, toClientW := io.Pipe()
	out := &outBuffer{}
	c := newClient(toClientR, out)
	t.Cleanup(func() {
		c.Close()
		toClientW.Close()
	})
	return pipeClient{client: c, agentW: toClientW, out: out}
}

func (p pipeClient) send(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(p.agentW, line+"\n"); err != nil {
		t.Fatalf("write to client: %v", err)
	}
}

// readLine waits for one line the client wrote, so a dropped response fails the
// test instead of hanging it.
func (p pipeClient) readLine(t *testing.T) map[string]any {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if line, ok := p.out.takeLine(); ok {
			var msg map[string]any
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				t.Fatalf("client wrote invalid JSON %q: %v", line, err)
			}
			return msg
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("client did not answer within 2s — the request hung")
	return nil
}

// noLine asserts the client writes nothing more.
func (p pipeClient) noLine(t *testing.T) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	if p.out.pending() {
		line, _ := p.out.takeLine()
		t.Fatalf("client wrote a second response: %q", line)
	}
}

func (p pipeClient) nextRequest(t *testing.T) Request {
	t.Helper()
	select {
	case req := <-p.client.Requests():
		return req
	case <-time.After(2 * time.Second):
		t.Fatal("client never surfaced the agent request")
		return Request{}
	}
}

func (p pipeClient) nextUpdate(t *testing.T) Update {
	t.Helper()
	select {
	case u := <-p.client.Updates():
		return u
	case <-time.After(2 * time.Second):
		t.Fatal("client never surfaced the session update")
		return Update{}
	}
}

const permissionRequest = `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"call-1","title":"read_file","kind":"read","status":"pending","rawInput":{"path":"plan.md"},"locations":[{"path":"plan.md","line":1}]},"options":[{"optionId":"allow-once","name":"Allow once","kind":"allow_once"},{"optionId":"reject-once","name":"Reject","kind":"reject_once"}]}}`

// A permission request is answered exactly once, with the chosen option, and a
// second answer is refused rather than written.
func TestPermissionRequestAnsweredExactlyOnce(t *testing.T) {
	p := newPipeClient(t)
	p.send(t, permissionRequest)

	req := p.nextRequest(t)
	if req.Method != "session/request_permission" || req.ID != 7 || req.Session != "sess-1" {
		t.Fatalf("request parsed as %+v", req)
	}
	if req.ToolCall.ID != "call-1" || req.ToolCall.Title != "read_file" || req.ToolCall.Kind != "read" {
		t.Fatalf("tool call parsed as %+v", req.ToolCall)
	}
	if req.ToolCall.RawInput != `{"path":"plan.md"}` {
		t.Fatalf("raw input = %q", req.ToolCall.RawInput)
	}
	if len(req.Options) != 2 || req.Options[0].OptionID != "allow-once" || !req.Options[0].Allow() {
		t.Fatalf("options parsed as %+v", req.Options)
	}
	if req.Options[1].Allow() {
		t.Fatal("a reject option reports as allow")
	}

	if err := p.client.RespondPermission(req.ID, "allow-once"); err != nil {
		t.Fatalf("respond: %v", err)
	}
	msg := p.readLine(t)
	id, _ := msg["id"].(float64)
	if int(id) != 7 {
		t.Fatalf("response id = %v, want 7", msg["id"])
	}
	result, _ := msg["result"].(map[string]any)
	outcome, _ := result["outcome"].(map[string]any)
	if outcome["outcome"] != "selected" || outcome["optionId"] != "allow-once" {
		t.Fatalf("permission response = %v, want selected allow-once", msg)
	}

	if err := p.client.RespondPermission(req.ID, "reject-once"); err == nil {
		t.Fatal("a second answer for the same request was accepted")
	}
	p.noLine(t)
}

// Cancelled is a real answer, not a missing one.
func TestPermissionCancelledOutcome(t *testing.T) {
	p := newPipeClient(t)
	p.send(t, permissionRequest)
	req := p.nextRequest(t)
	if err := p.client.RespondPermission(req.ID, ""); err != nil {
		t.Fatalf("respond cancelled: %v", err)
	}
	msg := p.readLine(t)
	result, _ := msg["result"].(map[string]any)
	outcome, _ := result["outcome"].(map[string]any)
	if outcome["outcome"] != "cancelled" {
		t.Fatalf("cancelled response = %v", msg)
	}
}

// If nobody answers, the client cancels the request itself: one response, no
// hang, and the read loop keeps serving updates afterwards.
func TestPermissionTimeoutAnswersCancelledAndDoesNotHang(t *testing.T) {
	p := newPipeClient(t)
	p.client.SetPermissionTimeout(50 * time.Millisecond)
	p.send(t, permissionRequest)
	req := p.nextRequest(t)

	msg := p.readLine(t)
	result, _ := msg["result"].(map[string]any)
	outcome, _ := result["outcome"].(map[string]any)
	if outcome["outcome"] != "cancelled" {
		t.Fatalf("timeout response = %v, want cancelled", msg)
	}
	if err := p.client.RespondPermission(req.ID, "allow-once"); err == nil {
		t.Fatal("the timeout answer did not reserve the request")
	}
	p.noLine(t)

	// The client is still alive: a later update is delivered.
	p.send(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"still here"}}}}`)
	if u := p.nextUpdate(t); u.Text != "still here" {
		t.Fatalf("update after timeout = %+v", u)
	}
}

// An agent request the client cannot serve (fs/*) gets one JSON-RPC error
// instead of being dropped.
func TestUnsupportedAgentRequestIsAnsweredWithAnError(t *testing.T) {
	p := newPipeClient(t)
	p.send(t, `{"jsonrpc":"2.0","id":9,"method":"fs/read_text_file","params":{"path":"x"}}`)
	msg := p.readLine(t)
	errObj, ok := msg["error"].(map[string]any)
	if !ok {
		t.Fatalf("unsupported request got no error response: %v", msg)
	}
	if code, _ := errObj["code"].(float64); int(code) != -32601 {
		t.Fatalf("error code = %v, want -32601", errObj["code"])
	}
	if got := p.client.UnsupportedRequests(); got != 1 {
		t.Fatalf("unsupported count = %d, want 1", got)
	}
	p.noLine(t)
}

// Structured updates are parsed into typed events instead of being reduced to
// their title.
func TestToolPlanAndCommandUpdatesAreTyped(t *testing.T) {
	p := newPipeClient(t)

	p.send(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"c1","title":"read_file","kind":"read","status":"in_progress","rawInput":{"path":"plan.md"},"content":[{"type":"content","content":{"type":"text","text":"line one"}}]}}}`)
	u := p.nextUpdate(t)
	if u.Kind != "tool_call" || u.Tool == nil {
		t.Fatalf("tool_call parsed as %+v", u)
	}
	if u.Tool.ID != "c1" || u.Tool.Title != "read_file" || u.Tool.Kind != "read" || u.Tool.Status != "in_progress" {
		t.Fatalf("tool call = %+v", u.Tool)
	}
	if u.Tool.RawInput != `{"path":"plan.md"}` {
		t.Fatalf("raw input = %q", u.Tool.RawInput)
	}
	if len(u.Tool.Content) != 1 || u.Tool.Content[0].Type != "content" || u.Tool.Content[0].Text != "line one" {
		t.Fatalf("content = %+v", u.Tool.Content)
	}

	p.send(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","rawOutput":"done","content":[{"type":"diff","path":"plan.md","oldText":"a","newText":"b"}]}}}`)
	u = p.nextUpdate(t)
	if u.Tool == nil || u.Tool.ID != "c1" || u.Tool.Status != "completed" || u.Tool.RawOutput != "done" {
		t.Fatalf("tool_call_update = %+v", u.Tool)
	}
	if len(u.Tool.Content) != 1 || u.Tool.Content[0].Type != "diff" || u.Tool.Content[0].Path != "plan.md" ||
		u.Tool.Content[0].OldText != "a" || u.Tool.Content[0].NewText != "b" {
		t.Fatalf("diff content = %+v", u.Tool.Content)
	}

	p.send(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"plan","entries":[{"content":"read it","priority":"high","status":"in_progress"},{"content":"fix it","priority":"low","status":"pending"}]}}}`)
	u = p.nextUpdate(t)
	if len(u.Plan) != 2 || u.Plan[0].Content != "read it" || u.Plan[1].Status != "pending" {
		t.Fatalf("plan = %+v", u.Plan)
	}

	p.send(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"Summarise the chat"}]}}}`)
	u = p.nextUpdate(t)
	if len(u.Commands) != 1 || u.Commands[0].Name != "compact" || u.Commands[0].Description != "Summarise the chat" {
		t.Fatalf("commands = %+v", u.Commands)
	}

	// Message chunks still arrive as text, so the streaming path is unchanged.
	p.send(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}}`)
	if u := p.nextUpdate(t); u.Text != "hello" || u.Kind != "agent_message_chunk" {
		t.Fatalf("message chunk = %+v", u)
	}
}
