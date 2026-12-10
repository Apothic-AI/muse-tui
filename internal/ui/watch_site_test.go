package ui

// The call site is behind an injectable factory, so these tests exercise the seam
// itself: what happens when no stream is configured, and what happens when one is.

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNoFactoryMeansNoStreamAndNoComplaint(t *testing.T) {
	m := &Model{}
	m.maybeStartPiRooms()
	if m.piRoomsCancel != nil {
		t.Fatal("a session with no wiring must not claim a stream")
	}
	// The absence is a state, not a failure, so it must not be rendered as one.
	if strings.Contains(shown(m), "no stream") {
		t.Fatalf("an absent stream must not be reported as a failure: %s", shown(m))
	}
}

func TestAFactoryStartsTheStreamOnce(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"tom","body":"once","at":"x"}`
	m := &Model{}
	starts := 0
	m.piRoomsStart = func() (streamSource, func(), error) {
		starts++
		return linesOf(line), func() {}, nil
	}
	m.maybeStartPiRooms()
	m.maybeStartPiRooms()
	if starts != 1 {
		t.Fatalf("want exactly one start, got %d", starts)
	}
	if m.piRoomsCancel == nil {
		t.Fatal("the session must hold the stream's cancel")
	}
	for i := 0; i < 2000 && len(m.queued) == 0; i++ {
		time.Sleep(time.Millisecond)
	}
	if len(m.queued) != 1 || m.queued[0] != "once" {
		t.Fatalf("want the delivered prompt queued, got %#v", m.queued)
	}
	m.stopPiRooms()
}

func TestAFailingFactoryIsStatedOnce(t *testing.T) {
	m := &Model{}
	m.piRoomsStart = func() (streamSource, func(), error) {
		return nil, nil, errors.New("no pi-rooms store")
	}
	m.maybeStartPiRooms()
	if m.piRoomsCancel != nil {
		t.Fatal("a failed start must not hold a cancel")
	}
	if !strings.Contains(shown(m), "no stream") {
		t.Fatalf("the reason must be stated: %s", shown(m))
	}
}
