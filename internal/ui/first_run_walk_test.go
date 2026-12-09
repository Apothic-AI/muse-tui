package ui

// The first-run walk (bead swarm-bjzj): from a machine that has never run the
// app to a conversation, following the app's own words.
//
// What this walks is the user's path: keystrokes into Update, and whatever the
// ladder decides on its own. It never calls openWizard directly, because an
// opener a test calls is not the door a person uses; the two doors here are the
// startup rule and the /link command the help lists.
//
// What it deliberately does NOT do:
//   - it does not render a terminal. The frames it asserts are the frames the
//     model produces, and the terminal is transport; the same frames are goldened
//     per tier elsewhere.
//   - it does not talk to a core for the turn it completes: the byte-level turn
//     (session id, stopReason, mock-labelled reply) is proved end to end against a
//     real process in internal/provision's clean-machine clause, and duplicating
//     that here with a stub would prove the stub.
//
// Mock only. A live first run needs a paired gadget, which no lane may pair, so
// the real walk remains an operator step and nothing here claims otherwise.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// walkBound bounds every loop that advances a screen: a walk that spins is a
// failure with the screen it was looking at, never a hang.
const walkBound = 40

// screen is what the person would be looking at.
func screen(m Model) string { return plain(m.View()) }

// requireQualified fails when a screen types a claim word without "mock" in the
// same breath. The mechanism is claims.go's; this is the walk's use of it.
func requireQualified(t *testing.T, where, text string) {
	t.Helper()
	for _, word := range claimWords() {
		for _, line := range strings.Split(text, "\n") {
			if !hasWordIn(line, word) {
				continue
			}
			if !strings.Contains(strings.ToLower(line), "mock") {
				t.Fatalf("%s: the word %q appears without mock in the same line, which claims a fact this run cannot have; screen:\n%s", where, word, text)
			}
		}
	}
}

// requireMockTagged fails when a wizard frame carries no mock tag.
func requireMockTagged(t *testing.T, where, text string) {
	t.Helper()
	if !strings.Contains(strings.ToLower(text), "mock") {
		t.Fatalf("%s: the frame carries no mock tag, so a developer cannot tell this from a live run; screen:\n%s", where, text)
	}
}

// send presses a message into the model the way the runtime does, and follows a
// command's message back into Update once. It does not follow ticks: a tick
// schedules another tick, so following them is a loop, and the walk does not need
// the clock to move.
func send(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, cmd := m.Update(msg)
	model, ok := next.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want ui.Model", next)
	}
	if cmd == nil {
		return model
	}
	produced := cmd()
	if produced == nil {
		return model
	}
	if batch, isBatch := produced.(tea.BatchMsg); isBatch {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			if inner := sub(); inner != nil {
				next, _ := model.Update(inner)
				if asModel, ok := next.(Model); ok {
					model = asModel
				}
			}
		}
		return model
	}
	next, _ = model.Update(produced)
	if asModel, ok := next.(Model); ok {
		return asModel
	}
	return model
}

// typeLine types a line and presses enter, one key message per rune as the
// terminal delivers them.
func typeLine(t *testing.T, m Model, line string) Model {
	t.Helper()
	m = send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(line)})
	return send(t, m, tea.KeyMsg{Type: tea.KeyEnter})
}

// TestFirstRunWalkLadderOpensOnAnUnpairedLaunch is acceptance 1 for the half that
// is reachable without a gadget: the startup rule, not a test, decides that an
// unpaired launch opens the wizard, and it opens at the route's first step.
//
// The transport is set to real INSIDE the body, deliberately not in the name: no
// device is touched here, nothing is paired, and no call leaves the process, so a
// name that said "real launch" would travel into a status report as a claim this
// test cannot support.
func TestFirstRunWalkLadderOpensOnAnUnpairedLaunch(t *testing.T) {
	m := withRead(launchModel(t, "real", false), "real", false, false, "")

	// The startup rule the app runs at launch: the ladder, not an opener. It
	// decides on the first link/status read (swarm-c8b4).
	m.MaybeAutoOpenWizard()

	if m.wizard == nil {
		t.Fatalf("an unlinked real launch did not open the wizard; screen:\n%s", screen(m))
	}
	if !m.WizardAutoOpened() {
		t.Errorf("the wizard is open but the model does not record that the ladder opened it")
	}
	first := wizard.Route()[0].ID
	if got := m.wizard.step; got != first {
		t.Fatalf("the ladder opened at %q, want the route's first step %q; screen:\n%s", got, first, screen(m))
	}
	requireQualified(t, "the auto-opened first screen", screen(m))
}

// TestFirstRunWalkRehearsalThroughTheUserDoor is acceptance 1-3 for the mock
// half: the ladder's own rule is that mock opens nothing by itself, the person
// opens it with /link, every frame on the way carries the mock tag, and the shell
// is still reachable with one turn.
func TestFirstRunWalkRehearsalThroughTheUserDoor(t *testing.T) {
	m := launchModel(t, "mock", false)

	// The ladder decides, and its decision in mock is "do not trap a developer".
	m.MaybeAutoOpenWizard()
	if m.wizard != nil {
		t.Fatalf("a mock launch auto-opened the wizard at %q; the ladder must not open it in mock; screen:\n%s", m.wizard.step, screen(m))
	}

	// The door the help lists.
	m = typeLine(t, m, "/link")
	if m.wizard == nil {
		t.Fatalf("typing /link did not open the wizard; screen:\n%s", screen(m))
	}
	if got, want := m.wizard.step, wizard.Readiness; got != want {
		t.Fatalf("/link opened at %q, want %q; screen:\n%s", got, want, screen(m))
	}
	if m.WizardAutoOpened() {
		t.Errorf("a command-opened wizard recorded itself as ladder-opened")
	}

	// Every frame on the route, as the walk's model renders them: mock tag, and
	// no claim word without it in the same breath.
	sawRehearsal := false
	for _, s := range wizard.Route() {
		m.wizard.step = s.ID
		text := screen(m)
		requireMockTagged(t, "step "+string(s.ID), text)
		requireQualified(t, "step "+string(s.ID), text)
		if strings.Contains(strings.ToLower(text), "rehearsal") {
			sawRehearsal = true
		}
	}
	// A mock run is a rehearsal and says so: the terminal sentence a person leaves
	// with must be the rehearsal one, never a success claim.
	if !sawRehearsal {
		t.Fatalf("no wizard frame on the route said \"rehearsal\"; a mock run must name itself on the way through; screen:\n%s", screen(m))
	}
	if !strings.Contains(wizard.MockTerminal, "mock") || !strings.Contains(wizard.MockTerminal, "not linked") {
		t.Fatalf("the mock terminal sentence is %q, and a rehearsal must both qualify itself and refuse the claim", wizard.MockTerminal)
	}

	// Back to the shell with the key the wizard answers to.
	m = send(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.wizard != nil {
		t.Fatalf("Esc left the wizard open at %q; screen:\n%s", m.wizard.step, screen(m))
	}

	// The shell takes keystrokes: the composer is the user's path back in.
	m = send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hello Muse")})
	if got := m.input.Value(); got != "hello Muse" {
		t.Fatalf("the shell's composer did not take keystrokes; it holds %q; screen:\n%s", got, screen(m))
	}

	// One turn, completed by the message the core's completion produces. The
	// in-flight state is the one the app sets when a prompt is sent; the
	// byte-level turn against a real core is internal/provision's clean-machine
	// clause, and repeating it here with a stub would prove the stub.
	m.working = true
	m = send(t, m, promptDoneMsg{stopReason: "end_turn"})
	if m.turnStopReason != "end_turn" {
		t.Fatalf("the turn's stop reason is %q, want end_turn; status says %q", m.turnStopReason, m.statusText())
	}
	if got := m.statusText(); !strings.Contains(got, "end_turn") {
		t.Fatalf("the completed turn is not reported on screen; status says %q", got)
	}
	if m.working {
		t.Fatalf("the shell is still waiting after the turn ended")
	}

	// And it re-opens through the same single door. This time by the shortcut,
	// which is the same function the rail's /link calls, so the walk proves both
	// gestures end in one place rather than two.
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlL})
	if m.wizard == nil {
		t.Fatalf("/link did not re-open the wizard after a turn; screen:\n%s", screen(m))
	}
	if got, want := m.wizard.step, wizard.Readiness; got != want {
		t.Errorf("the second /link opened at %q, want %q: two doors would be two behaviours", got, want)
	}
}
