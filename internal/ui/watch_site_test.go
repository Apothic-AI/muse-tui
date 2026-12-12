package ui

// The call site is behind an injectable factory, so these tests exercise the seam
// itself: what happens when no stream is configured, and what happens when one is.

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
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

// swarm-lf4g.2: the fresh-mint path must open the stream too. Before the
// fix, maybeStartPiRooms had exactly one production caller (resumeDoneMsg),
// so a first launch never started a stream until a later resume did.
func TestFreshMintStartsThePiRoomsStream(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"fresh-sender","body":"fresh mint probe","at":"x"}`
	m := New(nil, Start{SessionID: "old-1", Transport: "mock"})
	starts := 0
	m.piRoomsStart = func() (streamSource, func(), error) {
		starts++
		return linesOf(line), func() {}, nil
	}
	delivered := make(chan tea.Msg, 4)
	m.piRoomsSend = func(msg tea.Msg) { delivered <- msg }
	next, _ := m.Update(newSessionMsg{sessionID: "fresh-1"})
	updated := next.(Model)
	if starts != 1 {
		t.Fatalf("fresh mint started the stream %d times, want exactly 1", starts)
	}
	if updated.piRoomsCancel == nil {
		t.Fatal("the freshly minted session must hold the stream cancel")
	}
	select {
	case got := <-delivered:
		prompt, ok := got.(deliveredPromptMsg)
		if !ok || prompt.From != "fresh-sender" || prompt.Text != "fresh mint probe" {
			t.Fatalf("want the fresh stream prompt through the seam, got %#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the fresh stream delivered nothing through the program seam")
	}
	updated.stopPiRooms()
}

// swarm-lf4g.2: a session minted before New (the first launch of a state
// root, where session.Prepare mints and Start.Resumed is false) never passes
// through newSessionMsg, so Init must schedule the stream start and Update
// must do it inside the event loop, after the program seam is bound.
func TestInitialMintStartsThePiRoomsStreamAtInit(t *testing.T) {
	line := `{"kind":"dm","room":"ops","seq":1,"id":"a","from":"init-sender","body":"init mint probe","at":"x"}`
	m := New(nil, Start{SessionID: "minted-1", Transport: "mock"})
	starts := 0
	m.piRoomsStart = func() (streamSource, func(), error) {
		starts++
		return linesOf(line), func() {}, nil
	}
	delivered := make(chan tea.Msg, 4)
	m.piRoomsSend = func(msg tea.Msg) { delivered <- msg }
	if starts != 0 {
		t.Fatalf("stream started %d times before Init, want 0 - starts belong inside the event loop", starts)
	}
	// No surfaces: Init would otherwise append the capability read, whose
	// command dereferences a nil client when executed by the walk below.
	// The scheduling under test is in the no-resume branch either way.
	m.surfaces = nil
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init returned no command")
	}
	var startMsg tea.Msg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, inner := range batch {
				walk(inner)
			}
			return
		}
		if _, ok := msg.(piRoomsStartMsg); ok {
			startMsg = msg
		}
	}
	walk(cmd)
	if startMsg == nil {
		t.Fatal("Init scheduled no piRoomsStartMsg for an initially minted session")
	}
	next, _ := m.Update(startMsg)
	updated := next.(Model)
	if starts != 1 {
		t.Fatalf("initial mint started the stream %d times, want exactly 1", starts)
	}
	if updated.piRoomsCancel == nil {
		t.Fatal("the initially minted session must hold the stream cancel")
	}
	select {
	case got := <-delivered:
		prompt, ok := got.(deliveredPromptMsg)
		if !ok || prompt.From != "init-sender" || prompt.Text != "init mint probe" {
			t.Fatalf("want the init stream prompt through the seam, got %#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the init stream delivered nothing through the program seam")
	}
	updated.stopPiRooms()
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
