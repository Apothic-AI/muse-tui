package monitor

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeCall struct {
	session string
	text    string
}

// fakeDest records every send. Results are returned in order; once they run
// out, every send is delivered.
type fakeDest struct {
	mu      sync.Mutex
	calls   []fakeCall
	results []Result
}

func (f *fakeDest) Send(_ context.Context, session, text string) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeCall{session, text})
	if len(f.results) == 0 {
		return Result{Outcome: Delivered}
	}
	r := f.results[0]
	f.results = f.results[1:]
	return r
}

func (f *fakeDest) sent() []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCall(nil), f.calls...)
}

func fixedID() (string, error) { return "abc123def456", nil }

func TestNewSpecDefaults(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	m, err := NewSpec(AddOptions{When: "true", Message: "ping", Mode: ModePoll}, now, fixedID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Chat != ChatDedicated || m.Name != m.ID || m.Status != StatusActive {
		t.Fatalf("defaults: %+v", m)
	}
	if m.Every() != DefaultEvery {
		t.Fatalf("every = %s", m.Every())
	}
	if got := m.ExpiresAt.Sub(now); got != DefaultTTL {
		t.Fatalf("ttl = %s", got)
	}
	if !m.NextRunAt.Equal(now) {
		t.Fatalf("first run should be due at once, got %s", m.NextRunAt)
	}
}

func TestNewSpecRejects(t *testing.T) {
	cases := map[string]AddOptions{
		"empty when":      {Message: "x", Mode: ModePoll},
		"empty message":   {When: "true", Mode: ModePoll},
		"bad chat":        {When: "true", Message: "x", Mode: ModePoll, Chat: "not-a-uuid"},
		"every too short": {When: "true", Message: "x", Mode: ModePoll, Every: time.Second},
		"match on poll":   {When: "true", Message: "x", Mode: ModePoll, Match: "ok"},
		"every on stream": {When: "true", Message: "x", Mode: ModeStream, Every: time.Minute},
		"bad regexp":      {When: "true", Message: "x", Mode: ModeStream, Match: "("},
		"unknown mode":    {When: "true", Message: "x", Mode: "sometimes"},
		"negative ttl":    {When: "true", Message: "x", Mode: ModePoll, TTL: -time.Hour},
	}
	for name, o := range cases {
		if _, err := NewSpec(o, time.Now(), fixedID); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNewSpecAcceptsChats(t *testing.T) {
	for _, chat := range []string{ChatMain, ChatDedicated, "7f9c2a4e-1b3d-4c5e-8f60-123456789abc"} {
		if _, err := NewSpec(AddOptions{When: "true", Message: "x", Mode: ModePoll, Chat: chat}, time.Now(), fixedID); err != nil {
			t.Errorf("%s: %v", chat, err)
		}
	}
}

func TestComposeLeadsWithNameAndEndsWithFooter(t *testing.T) {
	got := Compose("build", "tests passed", "ok 42")
	want := "[build] tests passed\n\nok 42\n\nReply in one short sentence."
	if got != want {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("é", 2000)
	c := Compose("x", "m", long)
	if !strings.Contains(c, " ...(truncated)") || len([]rune(c)) > 1700 {
		t.Fatalf("evidence not capped: %d runes", len([]rune(c)))
	}
}

func TestParseDuration(t *testing.T) {
	if d, err := ParseDuration("7d"); err != nil || d != 7*24*time.Hour {
		t.Fatalf("7d: %v %v", d, err)
	}
	if d, err := ParseDuration("90s"); err != nil || d != 90*time.Second {
		t.Fatalf("90s: %v %v", d, err)
	}
	if _, err := ParseDuration("0d"); err == nil {
		t.Fatal("0d accepted")
	}
}

func TestEnsureDedicatedChatIsStable(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "monitors"))
	a, err := EnsureDedicatedChat(store)
	if err != nil {
		t.Fatal(err)
	}
	b, err := EnsureDedicatedChat(store)
	if err != nil {
		t.Fatal(err)
	}
	if a != b || !uuidRE.MatchString(a) {
		t.Fatalf("dedicated chat %q then %q", a, b)
	}
}

func TestUnitTextRunsTheDaemon(t *testing.T) {
	u := unitText("/home/me/bin/muse tui", "/run/x.sock")
	for _, want := range []string{
		`ExecStart="/home/me/bin/muse tui" monitor run`,
		"Environment=MUSEGADGET_SOCKET=/run/x.sock",
		"WantedBy=default.target",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unit missing %q:\n%s", want, u)
		}
	}
}

// fakeService listens on a Unix socket and answers each connection with reply
// (nothing, when reply is empty). It reports each request line it reads.
func fakeService(t *testing.T, reply string) (string, <-chan string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "mon")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "gadget.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	requests := make(chan string, 8)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveOne(conn, reply, requests)
		}
	}()
	return socket, requests
}

func serveOne(conn net.Conn, reply string, requests chan<- string) {
	defer conn.Close()
	line, _ := bufio.NewReader(conn).ReadString('\n')
	requests <- line
	if reply != "" {
		conn.Write([]byte(reply + "\n"))
	}
}

func TestGadgetClientDelivers(t *testing.T) {
	sock, requests := fakeService(t, `{"ok": true}`)
	r := GadgetClient{Socket: sock}.Send(context.Background(), "side-chat", "hello")
	if r.Outcome != Delivered {
		t.Fatalf("outcome %v: %v", r.Outcome, r.Err)
	}
	var req map[string]any
	if err := json.Unmarshal([]byte(<-requests), &req); err != nil {
		t.Fatal(err)
	}
	if req["message"] != "hello" || req["session_id"] != "side-chat" {
		t.Fatalf("request %v", req)
	}
}

func TestGadgetClientOmitsSessionForMainChat(t *testing.T) {
	sock, requests := fakeService(t, `{"ok": true}`)
	GadgetClient{Socket: sock}.Send(context.Background(), "", "hi")
	var req map[string]any
	if err := json.Unmarshal([]byte(<-requests), &req); err != nil {
		t.Fatal(err)
	}
	if _, ok := req["session_id"]; ok {
		t.Fatalf("main chat request carries session_id: %v", req)
	}
}

func TestGadgetClientOutcomes(t *testing.T) {
	cases := []struct {
		name  string
		reply string
		want  Outcome
	}{
		{"not connected is not sent", `{"ok": false, "error": "not connected to the Muse"}`, NotSent},
		{"explicit unknown", `{"ok": false, "sent": "unknown", "error": "Muse did not acknowledge"}`, Unknown},
		{"other refusal may have sent", `{"ok": false, "error": "ConnectionError: link dropped"}`, Unknown},
		{"no reply at all", ``, Unknown},
	}
	for _, c := range cases {
		sock, _ := fakeService(t, c.reply)
		r := GadgetClient{Socket: sock}.Send(context.Background(), "", "hi")
		if r.Outcome != c.want {
			t.Errorf("%s: outcome %v, want %v (%v)", c.name, r.Outcome, c.want, r.Err)
		}
	}
}

func TestGadgetClientMissingSocketIsNotSent(t *testing.T) {
	r := GadgetClient{Socket: filepath.Join(t.TempDir(), "absent.sock")}.Send(context.Background(), "", "hi")
	if r.Outcome != NotSent {
		t.Fatalf("outcome %v", r.Outcome)
	}
}

func newTestSender(dest Deliverer, backoff []time.Duration) (*Sender, context.CancelFunc) {
	s := NewSender(dest, func() (string, error) { return "dedicated-uuid", nil }, NewLogger(io.Discard), backoff)
	ctx, cancel := context.WithCancel(context.Background())
	go s.Run(ctx)
	return s, cancel
}

func TestSenderRetriesNotSentThenDelivers(t *testing.T) {
	dest := &fakeDest{results: []Result{{Outcome: NotSent}, {Outcome: NotSent}}}
	s, cancel := newTestSender(dest, []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond})
	defer cancel()
	s.Enqueue("m", ChatDedicated, "text")
	if !s.Close(10 * time.Second) {
		t.Fatal("sender did not drain")
	}
	if n := len(dest.sent()); n != 3 {
		t.Fatalf("attempts = %d, want 3", n)
	}
}

func TestSenderNeverRetriesUnknown(t *testing.T) {
	dest := &fakeDest{results: []Result{{Outcome: Unknown}}}
	s, cancel := newTestSender(dest, []time.Duration{time.Millisecond, time.Millisecond})
	defer cancel()
	s.Enqueue("m", ChatDedicated, "text")
	if !s.Close(10 * time.Second) {
		t.Fatal("sender did not drain")
	}
	if n := len(dest.sent()); n != 1 {
		t.Fatalf("attempts = %d, want 1", n)
	}
}

func TestSenderGivesUpAfterBackoff(t *testing.T) {
	dest := &fakeDest{results: []Result{{Outcome: NotSent}, {Outcome: NotSent}, {Outcome: NotSent}, {Outcome: NotSent}, {Outcome: NotSent}}}
	s, cancel := newTestSender(dest, []time.Duration{time.Millisecond, time.Millisecond})
	defer cancel()
	s.Enqueue("m", ChatDedicated, "text")
	if !s.Close(10 * time.Second) {
		t.Fatal("sender did not drain")
	}
	if n := len(dest.sent()); n != 3 {
		t.Fatalf("attempts = %d, want 3", n)
	}
}

func TestSenderRoutesChats(t *testing.T) {
	dest := &fakeDest{}
	s, cancel := newTestSender(dest, DefaultBackoff)
	defer cancel()
	s.Enqueue("a", ChatDedicated, "one")
	s.Enqueue("b", ChatMain, "two")
	if !s.Close(10 * time.Second) {
		t.Fatal("sender did not drain")
	}
	calls := dest.sent()
	if len(calls) != 2 || calls[0].session != "dedicated-uuid" || calls[1].session != "" {
		t.Fatalf("calls %+v", calls)
	}
}
