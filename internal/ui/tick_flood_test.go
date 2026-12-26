package ui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/supervisor"
)

// tickLedger follows the tick commands a model creates and the ticks the runtime
// delivers back. A tick is in flight from the moment its command is created until
// its message is delivered, so created minus delivered is what is still pending.
type tickLedger struct {
	created   map[time.Duration]int
	delivered map[time.Duration]int
}

// newTickLedger counts every tick command created while the test runs.
func newTickLedger(t *testing.T) *tickLedger {
	t.Helper()
	l := &tickLedger{created: map[time.Duration]int{}, delivered: map[time.Duration]int{}}
	orig := tickAt
	tickAt = func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		l.created[d]++
		return orig(d, fn)
	}
	t.Cleanup(func() { tickAt = orig })
	return l
}

// inFlight is how many ticks of one interval are still waiting to be delivered.
func (l *tickLedger) inFlight(d time.Duration) int {
	return l.created[d] - l.delivered[d]
}

// deliver hands msg to Update the way the runtime does, and counts a tick message
// as delivered. The commands Update returns are not run: creating a tick is what
// is counted, and running one would wait out its interval.
func (l *tickLedger) deliver(m tea.Model, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case motionTickMsg:
		l.delivered[TickInterval]++
	case relayTickMsg:
		l.delivered[relayTickInterval]++
	}
	return m.Update(msg)
}

func assertAtMostOneMotionTick(t *testing.T, led *tickLedger, after string) {
	t.Helper()
	if n := led.inFlight(TickInterval); n > 1 {
		t.Fatalf("after %s: %d motion ticks in flight, want at most 1", after, n)
	}
}

// A running turn that takes chunks, supervision events and keystrokes keeps one
// motion tick in flight. No event may add a second, and each delivered tick
// re-arms exactly one.
func TestEventFloodKeepsOneMotionTick(t *testing.T) {
	led := newTickLedger(t)
	var m tea.Model = convModel(t, true)
	for i := 0; i < 300; i++ {
		m, _ = led.deliver(m, updateMsg{u: acp.Update{Kind: "agent_message_chunk", Text: "x"}})
		assertAtMostOneMotionTick(t, led, "a stream chunk")
	}
	for i := 0; i < 200; i++ {
		ev := supervisor.Event{Kind: supervisor.Restarting, Attempt: i + 1, Max: 999, Delay: time.Second}
		m, _ = led.deliver(m, supervisionMsg{ev: ev})
		assertAtMostOneMotionTick(t, led, "a supervision event")
	}
	for i := 0; i < 200; i++ {
		m, _ = led.deliver(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
		assertAtMostOneMotionTick(t, led, "a keystroke")
	}
	if n := led.inFlight(TickInterval); n != 1 {
		t.Fatalf("a running turn has %d motion ticks in flight after the flood, want 1", n)
	}
	for i := 0; i < 100; i++ {
		m, _ = led.deliver(m, turnTickMsg{})
		if n := led.inFlight(TickInterval); n != 1 {
			t.Fatalf("delivered tick %d: %d motion ticks in flight, want 1", i+1, n)
		}
	}
}

// Each relay tick and the refresh it starts leave exactly one relay tick in
// flight, however many cycles run.
func TestRelayCyclesKeepOneRelayTick(t *testing.T) {
	led := newTickLedger(t)
	m := convModel(t, false)
	m.width, m.height = 160, 40
	m.relayHost = NewRelayHost(t.TempDir(), "")
	var tm tea.Model
	tm, _ = led.deliver(m, relayReadyMsg{})
	if n := led.inFlight(relayTickInterval); n != 1 {
		t.Fatalf("the first relay result left %d relay ticks in flight, want 1", n)
	}
	for cycle := 1; cycle <= 6; cycle++ {
		tm, _ = led.deliver(tm, relayTickMsg{})
		tm, _ = led.deliver(tm, relayReadyMsg{})
		if n := led.inFlight(relayTickInterval); n != 1 {
			t.Fatalf("relay cycle %d: %d relay ticks in flight, want 1", cycle, n)
		}
	}
}

// Init runs on a copy of the model, so a tick it armed would be lost. It must
// create none: the first Update that reaches the model arms the chains.
func TestInitCreatesNoTickOnItsCopy(t *testing.T) {
	led := newTickLedger(t)
	m := convModel(t, false)
	m.width, m.height = 160, 40
	m.relayHost = NewRelayHost(t.TempDir(), "")
	_ = m.Init()
	if n := led.created[TickInterval] + led.created[relayTickInterval]; n != 0 {
		t.Fatalf("Init created %d tick commands on its copy, want 0", n)
	}
}
