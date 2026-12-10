package ui

// The session owns the stream, so these tests assert ownership: a start holds a
// cancel, a failed start holds none, and stopping is safe twice.

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAStartedStreamIsOwnedByTheSession(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"owned","at":"x"}`
	m := &Model{}
	err := m.startPiRooms(func() (streamSource, func(), error) {
		return linesOf(line), func() {}, nil
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if m.piRoomsCancel == nil {
		t.Fatal("a started stream must be owned, so the session can end it")
	}
	// The pump runs in its own goroutine, so the queue is WAITED on rather than read
	// once. The first version looped 200 times without yielding, so the pump never ran
	// and the assertion read a nil queue - a race the test hid by not sleeping.
	for i := 0; i < 2000 && len(m.queued) == 0; i++ {
		time.Sleep(time.Millisecond)
	}
	if len(m.queued) != 1 {
		t.Fatalf("want the delivered prompt queued, got %#v", m.queued)
	}
	m.stopPiRooms()
	if m.piRoomsCancel != nil {
		t.Fatal("stopping must release the held cancel")
	}
}

func TestAFailedStartHoldsNothing(t *testing.T) {
	m := &Model{}
	err := m.startPiRooms(func() (streamSource, func(), error) {
		return nil, nil, errors.New("no pi-rooms store")
	})
	if err == nil {
		t.Fatal("a failed start must report the reason")
	}
	if m.piRoomsCancel != nil {
		t.Fatal("a failed start must not hold a cancel")
	}
	if !strings.Contains(shown(m), "no stream") {
		t.Fatalf("the failure must be stated: %s", shown(m))
	}
}

func TestStoppingTwiceIsNotAnError(t *testing.T) {
	m := &Model{}
	m.startPiRooms(func() (streamSource, func(), error) {
		return linesOf(""), func() {}, nil
	})
	m.stopPiRooms()
	m.stopPiRooms()
	if m.piRoomsCancel != nil {
		t.Fatal("the cancel must stay released")
	}
}
