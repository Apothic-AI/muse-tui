package monitor

import (
	"context"
	"sync"
	"time"
)

// DefaultBackoff is how long a not-sent alert waits before each retry.
var DefaultBackoff = []time.Duration{10 * time.Second, 30 * time.Second, 90 * time.Second}

const queueSize = 256

// alert is one message waiting to be posted. The monitor name is for the log only.
type alert struct {
	monitor string
	chat    string
	text    string
}

// Sender posts alerts one at a time, in the order they were queued. A message
// that did not leave the device is retried on the backoff. One that may have
// reached Muse is logged and dropped, never resent.
type Sender struct {
	dest      Deliverer
	dedicated func() (string, error)
	log       *Logger
	backoff   []time.Duration

	mu       sync.Mutex
	closed   bool
	queue    chan alert
	finished chan struct{}
}

// NewSender returns a sender that is not yet running. dedicated resolves the
// dedicated side chat id, creating it on first use.
func NewSender(dest Deliverer, dedicated func() (string, error), log *Logger, backoff []time.Duration) *Sender {
	return &Sender{
		dest: dest, dedicated: dedicated, log: log, backoff: backoff,
		queue: make(chan alert, queueSize), finished: make(chan struct{}),
	}
}

// Enqueue queues one alert. It refuses, and logs why, when the sender is closed or full.
func (s *Sender) Enqueue(monitor, chat, text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.log.Printf("alert for %s dropped: the daemon is stopping", monitor)
		return false
	}
	select {
	case s.queue <- alert{monitor: monitor, chat: chat, text: text}:
		return true
	default:
		s.log.Printf("alert for %s dropped: the outbox is full", monitor)
		return false
	}
}

// Run delivers queued alerts until ctx ends or Close empties the queue.
func (s *Sender) Run(ctx context.Context) {
	defer close(s.finished)
	for {
		select {
		case <-ctx.Done():
			s.dropQueued("the daemon is stopping")
			return
		case a, ok := <-s.queue:
			if !ok {
				return
			}
			s.deliver(ctx, a)
		}
	}
}

// Close refuses new alerts and waits up to timeout for the queue to empty. It
// reports false when the wait ran out; the caller then cancels Run's context.
func (s *Sender) Close(timeout time.Duration) bool {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-s.finished:
		return true
	case <-t.C:
		return false
	}
}

func (s *Sender) dropQueued(reason string) {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	for a := range s.queue {
		s.log.Printf("alert for %s dropped: %s", a.monitor, reason)
	}
}

func (s *Sender) deliver(ctx context.Context, a alert) {
	for attempt := 0; ; attempt++ {
		session, err := s.session(a.chat)
		if err != nil {
			s.log.Printf("alert for %s dropped: %v", a.monitor, err)
			return
		}
		r := s.dest.Send(ctx, session, a.text)
		switch r.Outcome {
		case Delivered:
			s.log.Printf("delivered an alert for %s (%d bytes)", a.monitor, len(a.text))
			return
		case Unknown:
			s.log.Printf("alert for %s may have reached Muse, not resent: %v", a.monitor, r.Err)
			return
		}
		if attempt >= len(s.backoff) {
			s.log.Printf("alert for %s not delivered after %d attempts, dropped: %v", a.monitor, attempt+1, r.Err)
			return
		}
		wait := s.backoff[attempt]
		s.log.Printf("alert for %s not delivered, retrying in %s: %v", a.monitor, wait, r.Err)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			s.log.Printf("alert for %s dropped: the daemon is stopping", a.monitor)
			return
		case <-t.C:
		}
	}
}

func (s *Sender) session(chat string) (string, error) {
	if chat != ChatDedicated {
		return SessionID(chat, ""), nil
	}
	return s.dedicated()
}
