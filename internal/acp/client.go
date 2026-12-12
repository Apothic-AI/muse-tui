// Package acp is a minimal Agent Client Protocol client.
//
// It speaks NDJSON JSON-RPC 2.0 over a child process's stdio: requests carry an
// incrementing id and await their response; notifications (notably
// session/update, which streams agent message chunks) are delivered on the
// Updates channel. Extension methods — any method starting with "_" — are sent
// verbatim, e.g. "_ai.apothic/muse/device/health".
//
// It also serves the agent, which is the half ACP clients usually forget: an
// agent may send the client a request (session/request_permission, fs/*) and is
// entitled to exactly one response. Those arrive on Requests, and a request the
// client cannot serve is answered with a JSON-RPC error rather than left
// unanswered — an unanswered request is a hung turn.
package acp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Update is one streamed session/update notification from the agent.
//
// Kind is the sessionUpdate discriminator. Text carries message content; the
// typed fields (Tool, Plan, Commands) carry the structured updates an agent
// sends for tool calls, plans and command lists. A caller that only knows Text
// still works, so older render paths keep streaming.
type Update struct {
	SessionID string
	Kind      string // e.g. agent_message_chunk, agent_thought_chunk
	Text      string
	Raw       map[string]any
	Tool      *ToolCall
	Plan      []PlanEntry
	Commands  []Command
	// Voice carries a live voice-call event when this update is one
	// (swarm-rcmc.2). The core forwards call events as ordinary
	// agent_message_chunk / agent_thought_chunk updates whose _meta
	// carries {"voice": {...}}; dispatchUpdate reads that block and, when
	// it names a voice kind, promotes it to Kind and sets this field, so
	// the UI never has to mistake call words for chat words.
	Voice *VoiceEvent
}

// VoiceEvent is one live voice-call event from the core driver
// (muse_core.voice). Kind is one of the voiceKinds below. The pointer
// bools are nil when the core did not carry the fact on this event, so
// absence never reads as false.
type VoiceEvent struct {
	Kind         string
	State        string
	CallPhase    string
	CallID       string
	SessionID    string
	Transport    string
	Text         string
	ResponseID   string
	Reason       string
	Sentence     string
	CleanupError string
	ElapsedMs    int64
	MutedUser    *bool
	ProviderHeld *bool
	Speaking     *bool
	Working      *bool
	Mock         bool
}

// voiceKinds are the _meta.voice kind strings the core emits. Anything
// outside this set is not a voice event, whatever rode along in _meta.
var voiceKinds = map[string]bool{
	"voice_state":            true,
	"voice_transcript_delta": true,
	"voice_transcript_done":  true,
	"voice_error":            true,
	"voice_caller_activity":  true,
}

// ToolContent is one content block of a tool call.
type ToolContent struct {
	// Type is "content" for text, "diff" for a file change, "terminal" for a
	// terminal reference, or the raw type when it is something this client does
	// not render yet.
	Type    string
	Text    string
	Path    string
	OldText string
	NewText string
}

// ToolCall is a typed tool_call / tool_call_update event.
//
// A tool_call_update carries only the fields the agent changed, so the UI merges
// it into the call with the same ID rather than replacing it wholesale.
type ToolCall struct {
	ID        string
	Title     string
	Kind      string // read, edit, execute, think, fetch, other
	Status    string // pending, in_progress, completed, failed
	Content   []ToolContent
	Locations []string
	RawInput  string // the call's arguments, rendered as text
	RawOutput string // the call's output, rendered as text
}

// PlanEntry is one step of a plan update.
type PlanEntry struct {
	Content  string
	Priority string
	Status   string // pending, in_progress, completed
}

// Command is one entry of an available_commands_update.
type Command struct {
	Name        string
	Description string
}

// PermissionOption is one choice in a session/request_permission request.
type PermissionOption struct {
	OptionID string
	Name     string
	Kind     string // allow_once, allow_always, reject_once, reject_always
}

// Allow reports whether the option permits the action. An option with an
// unrecognised kind is treated as a rejection: never answer "allow" to a choice
// whose meaning is unknown.
func (o PermissionOption) Allow() bool {
	switch o.Kind {
	case "allow_once", "allow_always":
		return true
	}
	return false
}

// Request is an agent-to-client JSON-RPC request. The client must answer it
// exactly once, through RespondPermission for session/request_permission.
type Request struct {
	ID      int
	Method  string
	Params  map[string]any
	Session string

	// Permission requests only.
	ToolCall ToolCall
	Options  []PermissionOption
}

// updateBuffer is how many delivered-but-unread updates the queue holds before
// pushes start blocking. Blocking is the point: it applies backpressure up the
// pipe instead of discarding chunks.
const updateBuffer = 64

// requestBuffer is how many agent requests may wait for the consumer. Requests
// are rare (one per approval), and the same backpressure rule applies.
const requestBuffer = 4

// DefaultPermissionTimeout is the client-side backstop for a permission request
// nobody answers. The UI answers well before this; this is what keeps a turn
// from hanging forever when nothing is reading.
const DefaultPermissionTimeout = 120 * time.Second

// exitDrain bounds how long the reaper waits for the stdout and stderr readers
// to drain after the child is reaped. It is a courtesy to the last buffered
// lines, never a reason to keep a dead core on the books.
const exitDrain = 250 * time.Millisecond

// ReapStatusWait bounds how long a client whose channel has ended waits for the
// reaper's exit status. It covers both drains (stdout is already done when the
// EOF is what ended the channel; a grandchild holding stderr open is the other),
// and it is short enough that a status that never arrives is reported as absent
// rather than as a hang.
const ReapStatusWait = 2 * exitDrain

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
	closed  atomic.Bool
	finish  sync.Once
}

func newUpdateQueue(size int, done <-chan struct{}) *updateQueue {
	return &updateQueue{ch: make(chan Update, size), done: done}
}

// push delivers u, blocking for the consumer. It reports false when the client
// closed before the update could be delivered, counting that update.
func (q *updateQueue) push(u Update) bool {
	if q.closed.Load() {
		q.dropped.Add(1)
		return false
	}
	select {
	case q.ch <- u:
		return true
	case <-q.done:
		q.dropped.Add(1)
		return false
	}
}

// end closes the delivery channel once the agent's stdout is gone, so a consumer
// waiting for the next update learns the session ended instead of waiting
// forever. Nothing is pushed after it: the reader goroutine has returned.
func (q *updateQueue) end() {
	q.finish.Do(func() {
		q.closed.Store(true)
		close(q.ch)
	})
}

// droppedCount is how many updates were abandoned because the client closed.
func (q *updateQueue) droppedCount() uint64 { return q.dropped.Load() }

// Client is a running ACP agent subprocess plus its JSON-RPC plumbing.
type Client struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	updates *updateQueue
	done    chan struct{}

	// stderr is the child's diagnostic stream, kept bounded and in order. It is
	// never merged into stdout: stdout is the protocol, stderr is the reason a
	// request failed.
	stderr *stderrRing
	// diagSink mirrors stderr onto disk. It swallows its own errors so the copy
	// goroutine never stops; DiagnosticsErr reports them to the UI.
	diagSink *safeWriter

	// readDone is closed when the agent's stdout reaches EOF. The protocol
	// channel is gone at that point, so a request in flight fails with the
	// child's own last words instead of waiting forever for a reply that cannot
	// arrive.
	readDone chan struct{}
	readOnce sync.Once

	// stderrDone closes when the stderr pump has drained the pipe, so the reaper
	// can retire the client after the child's last words are readable.
	stderrDone chan struct{}

	// exited closes once the child is gone (stdout EOF or the reaper's wait
	// result), so Call fails fast instead of blocking on a writer that left.
	exited   chan struct{}
	exitOnce sync.Once

	// requests carries agent-to-client requests the UI must answer.
	requests chan Request

	// writeMu serialises writes: a permission answer from the UI and a prompt
	// from the composer can be in flight at once, and interleaved NDJSON lines
	// would corrupt the channel.
	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int
	pending map[int]chan rpcMessage
	// answered records request ids already answered, so a race between the UI
	// and the timeout backstop cannot send two responses to one request.
	answered map[int]bool

	permissionTimeout time.Duration
	unsupported       atomic.Uint64

	// closeOnce makes Close idempotent: the app defers it and the supervisor
	// calls it for the same client, and the second close(done) would panic.
	closeOnce sync.Once
	closeErr  error

	// waited is closed by the goroutine that reaps the child; waitErr is what
	// that wait returned. A nil waited means there is no child (tests drive the
	// plumbing over pipes).
	waited  chan struct{}
	waitMu  sync.Mutex
	waitErr error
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

// SpawnOption configures a spawned client.
type SpawnOption func(*spawnConfig)

type spawnConfig struct {
	diagnostics io.Writer
}

// WithDiagnostics mirrors the core's stderr into w as it arrives — normally the
// on-disk log ring. A write failure is swallowed and reported through
// DiagnosticsErr: a full disk must never stop the stderr copy, and diagnostics
// must never be the reason a session fails.
func WithDiagnostics(w io.Writer) SpawnOption {
	return func(c *spawnConfig) {
		if w != nil {
			c.diagnostics = w
		}
	}
}

// safeWriter mirrors writes to a diagnostics destination and never reports an
// error. io.Copy stops on a write error, so a failing log would otherwise end the
// stderr capture for the rest of the session.
type safeWriter struct {
	mu  sync.Mutex
	w   io.Writer
	err error
}

func (s *safeWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w == nil || s.err != nil {
		return len(p), nil
	}
	if _, err := s.w.Write(p); err != nil {
		s.err = err
	}
	return len(p), nil
}

func (s *safeWriter) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Spawn starts the ACP agent at argv[0] (plus args) and returns a client.
func Spawn(argv []string, env []string, opts ...SpawnOption) (*Client, error) {
	cfg := spawnConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("no agent command given")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if len(env) > 0 {
		cmd.Env = env
	}
	// Its own process group, so stopping the core stops whatever a launcher
	// started under it. Relying on run.sh's exec would make that a property of
	// one shell script instead of a property of this spawn.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// os.Pipe, not cmd.Std{in,out,err}Pipe: Wait closes those pipes' parent ends
	// the instant the child is reaped, which races the reader for the last lines
	// in the buffer. Owning them keeps the exit diagnostics readable; the child's
	// ends still close when it exits, so EOF is still delivered.
	inR, stdin, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdout, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// stderr is captured, never discarded and never merged into stdout: it is
	// where the core says why a request failed.
	stderrPipe, errW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting ACP agent %v: %w", argv, err)
	}
	// The child holds its own copies of these three now.
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	c := newClient(stdout, stdin)
	c.cmd = cmd
	c.diagSink.w = cfg.diagnostics
	c.waited = make(chan struct{})
	c.stderrDone = make(chan struct{})
	// The reaper runs from spawn, not from Close: an unclosed client must not
	// leave a zombie, and Wait is the only place the exit status exists.
	go func() {
		err := cmd.Wait()
		c.waitMu.Lock()
		c.waitErr = err
		c.waitMu.Unlock()
		// Record the status before retiring the client (ExitError reads it), but
		// retire it only after both readers drained: cleanup closes Exited, and a
		// Call that sees Exited must not race past a reply already in the buffer.
		drain := func(done <-chan struct{}) {
			select {
			case <-done:
			case <-time.After(exitDrain):
			}
		}
		drain(c.readDone)
		drain(c.stderrDone)
		c.cleanup()
		close(c.waited)
	}()
	go func() {
		// io.Copy into the bounded ring, mirrored to the on-disk log: the pipe is
		// always drained, so a chatty core can never block on a full stderr pipe,
		// and a failing log cannot stop the copy (safeWriter never errors).
		_, _ = io.Copy(io.MultiWriter(c.stderr, c.diagSink), stderrPipe)
		_ = stderrPipe.Close()
		close(c.stderrDone)
	}()
	return c, nil
}

// newClient wires a client to a stream pair and starts its read loop. Spawn
// uses it with the child's stdio; tests use it with a pipe, so the request and
// update paths can be exercised without a process.
func newClient(r io.Reader, w io.WriteCloser) *Client {
	done := make(chan struct{})
	c := &Client{
		stdin:             w,
		updates:           newUpdateQueue(updateBuffer, done),
		requests:          make(chan Request, requestBuffer),
		done:              done,
		stderr:            newStderrRing(DefaultStderrBytes),
		diagSink:          &safeWriter{},
		readDone:          make(chan struct{}),
		stderrDone:        doneChan(),
		exited:            make(chan struct{}),
		pending:           make(map[int]chan rpcMessage),
		answered:          make(map[int]bool),
		permissionTimeout: DefaultPermissionTimeout,
	}
	go c.readLoop(bufio.NewReader(r))
	return c
}

// Updates returns the channel streamed session/update notifications arrive on.
// Delivery is lossless while the client is alive: reading slowly throttles the
// agent instead of dropping chunks. The channel is closed when the agent's
// stdout ends, which is how a consumer learns the core is gone.
func (c *Client) Updates() <-chan Update { return c.updates.ch }

// markReadDone records that the agent's stdout has ended: the protocol channel
// is gone, so waiters are released with the child's own last words.
func (c *Client) markReadDone() {
	c.readOnce.Do(func() {
		c.updates.end()
		close(c.readDone)
	})
}

// cleanup retires the client exactly once: the update channel ends and Exited is
// closed. Both detection sources call it (readLoop's EOF and the reaper), so an
// orderly exit with no pipe and a closed pipe with no exit are each still seen.
func (c *Client) cleanup() {
	c.exitOnce.Do(func() {
		c.markReadDone()
		close(c.exited)
	})
}

// Exited is closed when the child is gone (or its stdout reached EOF). A consumer
// selects on it to learn the core stopped instead of reading a dead channel.
func (c *Client) Exited() <-chan struct{} { return c.exited }

// Pid is the child's process id, or 0 for a client with no child (tests). It is
// for a log line and for proving in a test that the child was reaped.
func (c *Client) Pid() int {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

// WaitErr reports the child's wait result once it has been reaped: nil for an
// orderly exit, an *exec.ExitError for a non-zero exit, a signal for a killed child.
// ok is false while the child is still running.
//
// A client whose protocol channel has already ended waits briefly for the
// reaper. Stdout EOF and cmd.Wait returning are two events, and the EOF usually
// wins: without this wait a caller that just saw Exited would be told the
// status does not exist yet, and the crash sentence would say "stopped
// answering" where the core actually said "exit status 3". The wait is bounded
// and only applies after the end, so a running child is still reported as
// running.
func (c *Client) WaitErr() (err error, ok bool) {
	if c.waited == nil {
		return nil, false
	}
	select {
	case <-c.waited:
		c.waitMu.Lock()
		defer c.waitMu.Unlock()
		return c.waitErr, true
	default:
	}
	// Not reaped yet: only a client whose channel has ended is worth waiting
	// for, and only for the bounded reap window.
	select {
	case <-c.exited:
		return c.reaped(ReapStatusWait)
	default:
		return nil, false
	}
}

// Requests returns the channel agent-to-client requests arrive on. Every
// request must be answered; an unanswered permission request is a hung turn.
func (c *Client) Requests() <-chan Request { return c.requests }

// Dropped reports how many updates were abandoned because the client closed
// before the consumer took them. A non-zero value means a transcript may be
// incomplete and should say so.
func (c *Client) Dropped() uint64 { return c.updates.droppedCount() }

// UnsupportedRequests is how many agent requests this client answered with an
// error because it does not implement the method (fs/*, for example — the
// client advertises no filesystem capabilities).
func (c *Client) UnsupportedRequests() uint64 { return c.unsupported.Load() }

// SetPermissionTimeout sets the client-side backstop for unanswered permission
// requests. Zero disables it; the UI still answers on its own timer.
func (c *Client) SetPermissionTimeout(d time.Duration) { c.permissionTimeout = d }

// Close kills the agent process. It is idempotent: whoever gets there first
// retires the client, and every later call gets the same wait result.
func (c *Client) Close() error {
	c.closeOnce.Do(func() { c.closeErr = c.close() })
	return c.closeErr
}

func (c *Client) close() error {
	close(c.done)
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd == nil || c.cmd.Process == nil {
		return nil
	}
	// SIGTERM to the group, then SIGKILL after CloseGrace: a core that can shut
	// itself down should, and one that cannot must not outlive the app.
	c.terminateGroup(CloseGrace)
	if c.waited != nil {
		// The reaper goroutine owns cmd.Wait; waiting on it here is what keeps
		// the exit status readable after the process is gone.
		<-c.waited
	}
	c.waitMu.Lock()
	err := c.waitErr
	c.waitMu.Unlock()
	return err
}

func (c *Client) readLoop(r *bufio.Reader) {
	defer c.cleanup()
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		switch {
		case msg.Method == "session/update":
			c.dispatchUpdate(msg.Params)
		case msg.Method != "" && msg.ID != nil:
			// An agent-to-client request. It is not a response to anything of
			// ours, and dropping it would hang the agent's turn.
			c.dispatchRequest(*msg.ID, msg.Method, msg.Params)
		case msg.Method != "":
			// An agent notification this client does not handle. There is no
			// response to send, and no turn waits on it.
		case msg.ID != nil:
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

// write sends one JSON-RPC message, serialised against other writers.
func (c *Client) write(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(append(payload, '\n'))
	return err
}

// answerRequest sends the one response a request is entitled to. A second answer
// for the same id is refused, so the UI and the timeout backstop cannot both
// reply.
func (c *Client) answerRequest(id int, result any) error {
	return c.answer(id, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// answerError sends the one error response a request is entitled to.
func (c *Client) answerError(id, code int, message string) error {
	return c.answer(id, map[string]any{
		"jsonrpc": "2.0", "id": id,
		"error": rpcError{Code: code, Message: message},
	})
}

// answer marks a request answered and writes its single response.
func (c *Client) answer(id int, msg map[string]any) error {
	c.mu.Lock()
	if c.answered[id] {
		c.mu.Unlock()
		return fmt.Errorf("acp: request %d was already answered", id)
	}
	c.answered[id] = true
	c.mu.Unlock()
	return c.write(msg)
}

// dispatchRequest routes an agent-to-client request.
func (c *Client) dispatchRequest(id int, method string, params json.RawMessage) {
	if method != "session/request_permission" {
		// The client advertises no fs capabilities, so an fs/* request is a
		// contract violation — but the agent is still waiting, and a dropped
		// request is a hung turn. Answer it exactly once, with an error, rather
		// than swallowing it.
		c.unsupported.Add(1)
		_ = c.answerError(id, -32601, "muse-tui does not implement "+method)
		return
	}

	req := parsePermissionRequest(id, params)
	select {
	case c.requests <- req:
	case <-c.done:
		return
	}
	if d := c.permissionTimeout; d > 0 {
		go c.permissionBackstop(id, d)
	}
}

// permissionBackstop answers cancelled when nobody else answers in time. It is
// the last line of defence against a hung turn; the UI normally answers first.
func (c *Client) permissionBackstop(id int, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		_ = c.RespondPermission(id, "")
	case <-c.done:
	}
}

// RespondPermission answers a session/request_permission request. An empty
// optionID means cancelled. It returns an error when the request was already
// answered.
func (c *Client) RespondPermission(id int, optionID string) error {
	if optionID == "" {
		return c.answerRequest(id, map[string]any{
			"outcome": map[string]any{"outcome": "cancelled"},
		})
	}
	return c.answerRequest(id, map[string]any{
		"outcome": map[string]any{"outcome": "selected", "optionId": optionID},
	})
}

// parsePermissionRequest decodes a session/request_permission payload.
func parsePermissionRequest(id int, params json.RawMessage) Request {
	var p struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string            `json:"toolCallId"`
			Title      string            `json:"title"`
			Kind       string            `json:"kind"`
			Status     string            `json:"status"`
			RawInput   json.RawMessage   `json:"rawInput"`
			Locations  []json.RawMessage `json:"locations"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(params, &p)
	req := Request{ID: id, Method: "session/request_permission", Session: p.SessionID}
	req.ToolCall = ToolCall{
		ID: p.ToolCall.ToolCallID, Title: p.ToolCall.Title,
		Kind: p.ToolCall.Kind, Status: p.ToolCall.Status,
		RawInput: compactJSON(p.ToolCall.RawInput),
	}
	for _, loc := range p.ToolCall.Locations {
		if path := locationPath(loc); path != "" {
			req.ToolCall.Locations = append(req.ToolCall.Locations, path)
		}
	}
	for _, o := range p.Options {
		req.Options = append(req.Options, PermissionOption{OptionID: o.OptionID, Name: o.Name, Kind: o.Kind})
	}
	return req
}

// dispatchUpdate decodes one session/update notification into a typed Update.
// The typed fields are additive: a caller that only reads Text keeps working.
func (c *Client) dispatchUpdate(params json.RawMessage) {
	var p struct {
		SessionID string                     `json:"sessionId"`
		Update    map[string]json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	u := Update{SessionID: p.SessionID, Kind: rawString(p.Update["sessionUpdate"])}
	switch u.Kind {
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
		u.Text = contentText(p.Update["content"])
	case "tool_call", "tool_call_update":
		u.Tool = parseToolCall(p.Update)
		u.Text = u.Tool.Title
	case "plan":
		u.Plan = parsePlan(p.Update["entries"])
	case "available_commands_update":
		u.Commands = parseCommands(p.Update["availableCommands"])
	default:
		u.Text = rawString(p.Update["title"])
	}
	// A voice-call event rides an ordinary chunk/remove update in _meta
	// (swarm-rcmc.2). When _meta.voice names a known voice kind, promote
	// it: Kind becomes the voice kind and Voice carries the typed event,
	// so call words can never be mistaken for chat words downstream.
	if ev := parseVoiceEvent(p.Update["_meta"]); ev != nil {
		u.Voice = ev
		u.Kind = ev.Kind
		if u.Text == "" {
			u.Text = ev.Text
		}
	}
	var raw map[string]any
	_ = json.Unmarshal(params, &raw)
	u.Raw = raw
	c.updates.push(u)
}

// parseVoiceEvent decodes the _meta.voice block of a session update,
// or returns nil when the update is not a voice-call event. Unknown
// kinds are not promoted: a future core event this client does not know
// stays an ordinary chunk rather than a call state nobody can render.
func parseVoiceEvent(raw json.RawMessage) *VoiceEvent {
	if len(raw) == 0 {
		return nil
	}
	var meta struct {
		Voice json.RawMessage `json:"voice"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || len(meta.Voice) == 0 {
		return nil
	}
	var v struct {
		Kind         string `json:"kind"`
		State        string `json:"state"`
		CallPhase    string `json:"call_phase"`
		CallID       string `json:"call_id"`
		SessionID    string `json:"session_id"`
		Transport    string `json:"transport"`
		Text         string `json:"text"`
		ResponseID   string `json:"response_id"`
		Reason       string `json:"reason"`
		Sentence     string `json:"sentence"`
		CleanupError string `json:"cleanup_error"`
		ElapsedMs    int64  `json:"elapsed_ms"`
		MutedUser    *bool  `json:"muted_user"`
		ProviderHeld *bool  `json:"provider_held"`
		Speaking     *bool  `json:"speaking"`
		Working      *bool  `json:"working"`
		Mock         bool   `json:"mock"`
	}
	if err := json.Unmarshal(meta.Voice, &v); err != nil {
		return nil
	}
	if !voiceKinds[v.Kind] {
		return nil
	}
	return &VoiceEvent{
		Kind: v.Kind, State: v.State, CallPhase: v.CallPhase,
		CallID: v.CallID, SessionID: v.SessionID, Transport: v.Transport,
		Text: v.Text, ResponseID: v.ResponseID, Reason: v.Reason,
		Sentence: v.Sentence, CleanupError: v.CleanupError,
		ElapsedMs: v.ElapsedMs, MutedUser: v.MutedUser,
		ProviderHeld: v.ProviderHeld, Speaking: v.Speaking,
		Working: v.Working, Mock: v.Mock,
	}
}

// contentText decodes a message content block to its text.
func contentText(raw json.RawMessage) string {
	var content struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &content); err != nil {
		return ""
	}
	return content.Text
}

// parseToolCall decodes a tool_call or tool_call_update payload. Update fields
// are absent when the agent only reports a status change; the UI merges.
func parseToolCall(update map[string]json.RawMessage) *ToolCall {
	tc := &ToolCall{
		ID:       rawString(update["toolCallId"]),
		Title:    rawString(update["title"]),
		Kind:     rawString(update["kind"]),
		Status:   rawString(update["status"]),
		RawInput: compactJSON(update["rawInput"]),
	}
	tc.RawOutput = compactJSON(update["rawOutput"])
	for _, loc := range rawArray(update["locations"]) {
		if path := locationPath(loc); path != "" {
			tc.Locations = append(tc.Locations, path)
		}
	}
	for _, block := range rawArray(update["content"]) {
		tc.Content = append(tc.Content, parseToolContent(block))
	}
	return tc
}

// parseToolContent decodes one tool call content block.
func parseToolContent(raw json.RawMessage) ToolContent {
	var outer struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
		Path    string          `json:"path"`
		OldText *string         `json:"oldText"`
		NewText *string         `json:"newText"`
	}
	if err := json.Unmarshal(raw, &outer); err != nil {
		return ToolContent{Type: "unknown"}
	}
	c := ToolContent{Type: outer.Type, Path: outer.Path}
	switch outer.Type {
	case "content":
		var inner struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		_ = json.Unmarshal(outer.Content, &inner)
		c.Type = "content"
		c.Text = inner.Text
	case "diff":
		if outer.OldText != nil {
			c.OldText = *outer.OldText
		}
		if outer.NewText != nil {
			c.NewText = *outer.NewText
		}
	case "terminal":
		c.Text = rawString(outer.Content)
	}
	if c.Type == "" {
		c.Type = "unknown"
	}
	return c
}

// parsePlan decodes a plan's entries.
func parsePlan(raw json.RawMessage) []PlanEntry {
	var entries []struct {
		Content  string `json:"content"`
		Priority string `json:"priority"`
		Status   string `json:"status"`
	}
	_ = json.Unmarshal(raw, &entries)
	out := make([]PlanEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, PlanEntry{Content: e.Content, Priority: e.Priority, Status: e.Status})
	}
	return out
}

// parseCommands decodes available_commands_update.
func parseCommands(raw json.RawMessage) []Command {
	var cmds []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(raw, &cmds)
	out := make([]Command, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, Command{Name: c.Name, Description: c.Description})
	}
	return out
}

// rawString decodes a JSON string, empty when absent.
func rawString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 {
		return ""
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

// rawArray decodes a JSON array of raw values.
func rawArray(raw json.RawMessage) []json.RawMessage {
	var out []json.RawMessage
	if len(raw) == 0 {
		return nil
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// compactJSON renders a raw JSON value as one line of text, empty when absent.
// A string value is unquoted so arguments read like text rather than JSON.
func compactJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return string(raw)
	}
	return string(out)
}

// locationPath pulls the path out of a tool call location.
func locationPath(raw json.RawMessage) string {
	var loc struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(raw, &loc)
	return loc.Path
}

// Call sends a request and awaits its result.
func (c *Client) Call(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan rpcMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.write(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		// A write can fail because the agent's stdin closed as it exited: that is
		// the same report as a vanished channel, and the caller deserves the exit
		// status and the core's last stderr line rather than a bare pipe error.
		select {
		case <-c.readDone:
			return nil, c.exitError()
		default:
		}
		return nil, c.withStderr(err)
	}
	select {
	case msg := <-ch:
		if msg.Error != nil {
			// The core refused the request: its own sentence is the report (swarm-q9h5).
			return nil, c.withCoreSentence(msg.Error)
		}
		return msg.Result, nil
	case <-c.exited:
		// The child is gone. A response that arrived just before the EOF
		// is still the answer: take it if it is there, and only then report the
		// channel as gone with the child's own last words.
		select {
		case msg := <-ch:
			if msg.Error != nil {
				return nil, c.withCoreSentence(msg.Error)
			}
			return msg.Result, nil
		default:
		}
		return nil, c.exitError()
	case <-c.done:
		return nil, c.withStderr(fmt.Errorf("ACP client closed before %s answered", method))
	}
}

// Notify sends a one-way JSON-RPC notification (no id, no response).
func (c *Client) Notify(method string, params any) error {
	return c.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// -- ACP core methods -------------------------------------------------------

// Initialize negotiates protocol version 1 and returns the agent's
// capabilities (including the _meta Muse extension advertisement).
//
// It is bounded by HandshakeTimeout: a core that accepts the pipe and then does
// not answer would otherwise leave the app connected to nothing, with no exit to
// report and no stderr to quote (handshake.go).
func (c *Client) Initialize() (map[string]any, error) {
	raw, err := c.timedCall(HandshakeTimeout, "initialize", map[string]any{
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
			case u, ok := <-c.updates.ch:
				if !ok {
					collected <- history
					return
				}
				history = append(history, u)
			case <-stop:
				// Every replayed update was pushed before the response was
				// delivered, so whatever is queued now is the whole remainder:
				// take it and nothing more can arrive.
				for {
					select {
					case u, ok := <-c.updates.ch:
						if !ok {
							collected <- history
							return
						}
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
