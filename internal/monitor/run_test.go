package monitor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestRunOnceReportsExitAndOutput(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	res := RunOnce(ctx, "echo hi; echo oops >&2; exit 3", dir)
	if res.Exit != 3 || res.Stdout != "hi\n" || !strings.Contains(res.Stderr, "oops") {
		t.Fatalf("result %+v", res)
	}
	if got := RunOnce(ctx, "exit 0", dir).Exit; got != 0 {
		t.Fatalf("exit 0 reported as %d", got)
	}
	if got := RunOnce(ctx, "definitely-not-a-command-xyz", dir).Exit; got != 127 {
		t.Fatalf("missing command reported as %d", got)
	}
}

func TestRunOnceCapsOutput(t *testing.T) {
	res := RunOnce(context.Background(), "head -c 200000 /dev/zero", t.TempDir())
	if len(res.Stdout) != outputCap {
		t.Fatalf("stdout %d bytes, want %d", len(res.Stdout), outputCap)
	}
}

type streamRecorder struct {
	mu    sync.Mutex
	emits []string
	ended chan endRecord
}

type endRecord struct {
	reason   endReason
	exit     int
	evidence string
}

func (r *streamRecorder) emit(evidence string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emits = append(r.emits, evidence)
}

func (r *streamRecorder) emitted() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.emits...)
}

func startTestStream(t *testing.T, when, match string, expires time.Time) (*streamRecorder, *Stream) {
	t.Helper()
	rec := &streamRecorder{ended: make(chan endRecord, 1)}
	spec := &Spec{Name: "t", When: when, Match: match, ExpiresAt: expires}
	end := func(reason endReason, exit int, evidence string) {
		rec.ended <- endRecord{reason, exit, evidence}
	}
	s, err := StartStream(spec, t.TempDir(), rec.emit, end, NewLogger(io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	return rec, s
}

func waitEnd(t *testing.T, rec *streamRecorder) endRecord {
	t.Helper()
	select {
	case e := <-rec.ended:
		return e
	case <-time.After(20 * time.Second):
		t.Fatal("stream did not end")
	}
	return endRecord{}
}

func TestStreamBatchesAndDedupes(t *testing.T) {
	rec, _ := startTestStream(t, `printf 'a\na\nb\n'`, "", time.Now().Add(time.Hour))
	end := waitEnd(t, rec)
	if got := rec.emitted(); len(got) != 1 || got[0] != "a\nb" {
		t.Fatalf("emits %q", got)
	}
	if end.reason != endExited || end.exit != 0 {
		t.Fatalf("end %+v", end)
	}
}

func TestStreamMatchFilters(t *testing.T) {
	rec, _ := startTestStream(t, `printf 'drop\nkeep1\nno\nkeep2\n'`, "^keep", time.Now().Add(time.Hour))
	waitEnd(t, rec)
	if got := rec.emitted(); len(got) != 1 || got[0] != "keep1\nkeep2" {
		t.Fatalf("emits %q", got)
	}
}

func TestStreamRateLimitStopsAfterFiveAlerts(t *testing.T) {
	rec, _ := startTestStream(t, "for i in 1 2 3 4 5 6 7; do echo line$i; sleep 0.3; done", "", time.Now().Add(time.Hour))
	end := waitEnd(t, rec)
	if end.reason != endRateLimited {
		t.Fatalf("end reason %d, want rate limited", end.reason)
	}
	if got := len(rec.emitted()); got != maxPerMinute {
		t.Fatalf("%d alerts, want %d", got, maxPerMinute)
	}
}

func TestStreamStopIsRecordedWithReason(t *testing.T) {
	rec, s := startTestStream(t, "sleep 30", "", time.Now().Add(time.Hour))
	s.Stop(endPaused)
	end := waitEnd(t, rec)
	if end.reason != endPaused || len(rec.emitted()) != 0 {
		t.Fatalf("end %+v emits %q", end, rec.emitted())
	}
}

func TestStreamExpires(t *testing.T) {
	rec, _ := startTestStream(t, "sleep 30", "", time.Now().Add(300*time.Millisecond))
	if end := waitEnd(t, rec); end.reason != endExpired {
		t.Fatalf("end reason %d, want expired", end.reason)
	}
}

func newTestDaemon(t *testing.T, dest Deliverer) (*Daemon, *Store) {
	t.Helper()
	store := NewStore(filepath.Join(t.TempDir(), "monitors"))
	d := NewDaemon(store, dest, NewLogger(io.Discard))
	d.tick = 10 * time.Millisecond
	return d, store
}

func addSpec(t *testing.T, store *Store, o AddOptions) *Spec {
	t.Helper()
	m, err := NewSpec(o, time.Now(), NewID)
	if err != nil {
		t.Fatal(err)
	}
	m.Cwd = t.TempDir()
	if err := store.Update(func(st *State) error {
		st.Monitors = append(st.Monitors, m)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return m
}

// startDaemon runs d in the background; the returned func stops it and waits.
func startDaemon(t *testing.T, d *Daemon) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	return func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("daemon did not stop")
		}
	}
}

func (d *Daemon) runningStreams() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.streams)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDaemonPollDeliversOnceAndFinishes(t *testing.T) {
	dest := &fakeDest{}
	d, store := newTestDaemon(t, dest)
	m := addSpec(t, store, AddOptions{Name: "ready", When: "true", Message: "build is ready", Mode: ModePoll})
	stop := startDaemon(t, d)
	waitFor(t, func() bool { return len(dest.sent()) == 1 })
	stop()
	calls := dest.sent()
	if len(calls) != 1 {
		t.Fatalf("%d sends, want 1", len(calls))
	}
	if !strings.HasPrefix(calls[0].text, "[ready] build is ready") || !strings.HasSuffix(calls[0].text, footer) {
		t.Fatalf("alert text %q", calls[0].text)
	}
	if calls[0].session == "" {
		t.Fatal("alert went to the main chat, want the dedicated side chat")
	}
	st, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got := st.byID(m.ID); got.Status != StatusDone || got.LastExit != 0 {
		t.Fatalf("state %+v", got)
	}
}

func TestDaemonStreamAlertsAndExitNote(t *testing.T) {
	dest := &fakeDest{}
	d, store := newTestDaemon(t, dest)
	addSpec(t, store, AddOptions{Name: "tail", When: "echo first; echo second", Message: "new output", Mode: ModeStream})
	stop := startDaemon(t, d)
	waitFor(t, func() bool { return len(dest.sent()) == 2 })
	stop()
	calls := dest.sent()
	if !strings.Contains(calls[0].text, "[tail] new output") || !strings.Contains(calls[0].text, "first\nsecond") {
		t.Fatalf("alert text %q", calls[0].text)
	}
	if !strings.Contains(calls[1].text, "ended with exit code 0") {
		t.Fatalf("exit note %q", calls[1].text)
	}
}

func TestDaemonPauseStopsStreamSilently(t *testing.T) {
	dest := &fakeDest{}
	d, store := newTestDaemon(t, dest)
	m := addSpec(t, store, AddOptions{Name: "watch", When: "sleep 30", Message: "x", Mode: ModeStream})
	stop := startDaemon(t, d)
	waitFor(t, func() bool { return d.runningStreams() == 1 })
	if err := store.Update(func(st *State) error {
		st.byID(m.ID).Status = StatusPaused
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return d.runningStreams() == 0 })
	stop()
	if n := len(dest.sent()); n != 0 {
		t.Fatalf("pause posted %d alerts", n)
	}
	st, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got := st.byID(m.ID); got.Status != StatusPaused || got.Running {
		t.Fatalf("state %+v", got)
	}
}

func TestDaemonRemoveStopsStreamSilently(t *testing.T) {
	dest := &fakeDest{}
	d, store := newTestDaemon(t, dest)
	m := addSpec(t, store, AddOptions{Name: "watch", When: "sleep 30", Message: "x", Mode: ModeStream})
	stop := startDaemon(t, d)
	waitFor(t, func() bool { return d.runningStreams() == 1 })
	if err := store.Update(func(st *State) error {
		st.Remove(m.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return d.runningStreams() == 0 })
	stop()
	if n := len(dest.sent()); n != 0 {
		t.Fatalf("removal posted %d alerts", n)
	}
}

func TestRecoverMarksStreamInterruptedAfterUncleanStop(t *testing.T) {
	d, store := newTestDaemon(t, &fakeDest{})
	m := addSpec(t, store, AddOptions{Name: "watch", When: "sleep 30", Message: "x", Mode: ModeStream})
	if err := store.Update(func(st *State) error {
		st.byID(m.ID).Running = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.recover(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got := st.byID(m.ID); got.Status != StatusInterrupted || got.Running {
		t.Fatalf("state %+v", got)
	}
}

func TestDaemonLockIsExclusive(t *testing.T) {
	dir := t.TempDir()
	first, err := LockDaemon(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	running, err := DaemonRunning(dir)
	if err != nil || !running {
		t.Fatalf("running = %v, err = %v", running, err)
	}
	if _, err := LockDaemon(dir); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("second lock: %v", err)
	}
}

func TestCLIAddListRemove(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	if code := Main([]string{"add", "--name", "ding", "--when", "true", "--message", "ping", "--state-dir", dir}, &out, &errb); code != 0 {
		t.Fatalf("add: exit %d: %s", code, errb.String())
	}
	out.Reset()
	if code := Main([]string{"list", "--state-dir", dir}, &out, &errb); code != 0 || !strings.Contains(out.String(), "ding") {
		t.Fatalf("list: exit %d: %s", code, out.String())
	}
	out.Reset()
	if code := Main([]string{"rm", "--state-dir", dir, "ding"}, &out, &errb); code != 0 {
		t.Fatalf("rm: exit %d: %s", code, errb.String())
	}
	out.Reset()
	Main([]string{"list", "--state-dir", dir}, &out, &errb)
	if !strings.Contains(out.String(), "no monitors") {
		t.Fatalf("after rm: %s", out.String())
	}
}
