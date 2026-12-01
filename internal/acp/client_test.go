package acp

import (
	"testing"
	"time"
)

// A consumer that reads slowly must not lose updates: the second push blocks
// instead of vanishing, and nothing is counted as dropped.
func TestUpdateQueueBlocksInsteadOfDropping(t *testing.T) {
	done := make(chan struct{})
	defer close(done)
	q := newUpdateQueue(1, done)

	if !q.push(Update{Text: "one"}) {
		t.Fatal("first push should be accepted")
	}

	pushed := make(chan bool, 1)
	go func() { pushed <- q.push(Update{Text: "two"}) }()

	select {
	case ok := <-pushed:
		t.Fatalf("second push returned (%v) before the consumer read anything — that is a silent drop", ok)
	case <-time.After(50 * time.Millisecond):
	}
	if got := q.droppedCount(); got != 0 {
		t.Fatalf("no update may be dropped while the consumer is alive, got %d", got)
	}

	if got := (<-q.ch).Text; got != "one" {
		t.Fatalf("first delivered update = %q, want %q", got, "one")
	}
	select {
	case ok := <-pushed:
		if !ok {
			t.Fatal("push should complete once the consumer drains")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked push never completed after the consumer drained")
	}
	if got := q.droppedCount(); got != 0 {
		t.Fatalf("dropped = %d, want 0", got)
	}
}

// An update still queued when the client closes is counted, not silently lost.
func TestUpdateQueueCountsAbandonedOnClose(t *testing.T) {
	done := make(chan struct{})
	q := newUpdateQueue(1, done)
	q.push(Update{Text: "one"})

	pushed := make(chan bool, 1)
	go func() { pushed <- q.push(Update{Text: "two"}) }()

	close(done)
	select {
	case ok := <-pushed:
		if ok {
			t.Fatal("a push after close should report abandonment, not delivery")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("push did not return after the client closed")
	}
	if got := q.droppedCount(); got != 1 {
		t.Fatalf("dropped = %d, want 1 (counted, not silent)", got)
	}
}
