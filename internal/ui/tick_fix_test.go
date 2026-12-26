package ui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// armed returns the model as the runtime holds it once the Update that began a
// wait has armed its tick. A model built by hand starts unarmed.
func armed(m Model) Model {
	next, _ := m.Update(tickArmMsg{})
	return next.(Model)
}

// The kick Init returns arms the relay chain on the real model. An idle
// conversation gets no motion tick.
func TestStartupKickArmsOneRelayTick(t *testing.T) {
	led := newTickLedger(t)
	m := convModel(t, false)
	m.width, m.height = 160, 40
	m.relayHost = NewRelayHost(t.TempDir(), "")
	led.deliver(m, tickArmMsg{})
	if n := led.inFlight(relayTickInterval); n != 1 {
		t.Fatalf("the startup kick left %d relay ticks in flight, want 1", n)
	}
	if n := led.inFlight(TickInterval); n != 0 {
		t.Fatalf("an idle conversation has %d motion ticks in flight, want 0", n)
	}
}

// An expired approval answers through a command that delivers the next tick.
// Update must arm nothing beside that tick, and the tick it delivers re-arms
// exactly one.
func TestApprovalExpiryKeepsOneMotionTick(t *testing.T) {
	led := newTickLedger(t)
	m := convModel(t, true)
	m.permissionTimeout = 60 * time.Second
	cur := fixedNow()
	m.now = func() time.Time { return cur }
	m.answerRequest = func(id int, optionID string) error { return nil }
	m.showPermission(approvalRequest())
	var tm tea.Model = armed(m)

	cur = fixedNow().Add(61 * time.Second)
	before := led.created[TickInterval]
	tm, cmd := led.deliver(tm, turnTickMsg{})
	if cmd == nil {
		t.Fatal("an expired approval produced no answer")
	}
	if n := led.created[TickInterval] - before; n != 0 {
		t.Fatalf("the expiry armed %d motion ticks beside its answer, want 0", n)
	}
	if !tm.(Model).motionArmed {
		t.Fatal("the expiry left no tick armed for its answer to deliver")
	}
	// The answer's own tick is not created through tickAt, so this checks only
	// what Update arms when that tick arrives.
	before = led.created[TickInterval]
	tm, _ = led.deliver(tm, turnTickMsg{})
	if n := led.created[TickInterval] - before; n != 1 {
		t.Fatalf("delivering the answer's tick armed %d motion ticks, want 1", n)
	}
}
