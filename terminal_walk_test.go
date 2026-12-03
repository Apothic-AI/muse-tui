//go:build linux

package main

// swarm-lln6: the real program in a real terminal.
//
// Every other UI clause in this repo asserts the MODEL's frames - swarm-bjzj says so
// in its own header ("it does not render a terminal. The frames it asserts are the
// frames the model produces"). That was right for a first-run walk and it leaves the
// program itself unproven, which is the one failure mode a built artifact has and a
// model test cannot see: it starts, draws something no test renders, and leaves an
// orphan on exit.
//
// MOCK EVERY TIME. This is a real process in a real terminal with a mock link. It is
// not a live-Muse result and must never be reported as one: nothing here touches a
// paired gadget.
//
// What this deliberately does NOT do: it does not assert the wizard's screens (they
// have goldens at four tiers) and it does not judge layout - it asserts that the
// terminal was entered, that keystrokes arrive, that a resize is answered, and that
// quitting leaves nothing running.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// composerLine is the prompt the program draws when it will take a message. A frame
// carrying it is a frame with a live input, which is the difference between an
// interactive program and one that printed a transcript and stopped.
const composerLine = "Message Muse"

// terminalBound is how long the program may take to reach its first frame. A build
// has already happened by then, so this covers spawning the core and the first draw.
const terminalBound = 30 * time.Second

// terminalCols/rows is a full-layout terminal, so the frame shows the rail, the
// column and the conversation rather than the collapsed form.
const (
	terminalCols = 100
	terminalRows = 30
)

// mockTerminalRun starts the real program on a pty against the scripted core, in mock
// Link, and returns it once the composer is on screen.
func mockTerminalRun(t *testing.T) (*terminal, string) {
	return mockTerminalRunWithFault(t, "mock_ok")
}

// mockTerminalRunWithFault is the same run against a double with a chosen fault, so a
// clause can put an obstruction in the way and still assert the same promise.
func mockTerminalRunWithFault(t *testing.T, fault string) (*terminal, string) {
	t.Helper()
	program := buildProgram(t)
	core := buildCoreDouble(t, fault)
	stateDir := t.TempDir()
	argv := []string{program, "--mock", "--tier", "mono", "--state-dir", stateDir, "--core", core}
	tm := startTerminal(t, argv, terminalEnv(stateDir), terminalCols, terminalRows)
	tm.waitFor(composerLine, terminalBound)
	return tm, stateDir
}

// TestTerminalMockReplyAndComposer types a message into the real program and reads the
// mock-labelled reply back out of the terminal transcript.
func TestTerminalMockReplyAndComposer(t *testing.T) {
	tm, _ := mockTerminalRun(t)

	// Keystrokes have to reach the program through Bubble Tea's own event loop, which
	// is the half no model test can prove.
	tm.send("hello Muse\r")
	tm.waitFor("[mock core] heard you", terminalBound)

	// The reply must still say what world it came from: a real process in a real
	// terminal does not make this a device result.
	visible := tm.visible()
	if !strings.Contains(strings.ToLower(visible), "mock") {
		t.Errorf("the terminal transcript never says mock; a real-terminal run must not read as a live one:\n%s", tm.tail())
	}

	// Still interactive, proved the only way a terminal allows: make it speak again.
	// A terminal writes DIFFS, so an unchanged composer is never re-emitted - a second
	// turn is what shows the input loop is live after the first reply.
	tm.send("and again\r")
	tm.waitForCount("[mock core] heard you", 2, terminalBound)

	tm.send("\x03")
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Errorf("quitting the converged program exited %d, want 0; terminal tail:\n%s", code, tm.tail())
	}
}

// TestTerminalQuitLeavesAltScreenAndNoChild quits the real program and checks the two
// things a model test cannot see: the alternate screen was left, and no child of it
// survived - the swarm-njji class, read from the process tree rather than trusted from
// the supervisor.
func TestTerminalQuitLeavesAltScreenAndNoChild(t *testing.T) {
	tm, stateDir := mockTerminalRun(t)

	// A turn first, so a core has really run: "no surviving child" is only a claim
	// worth making about a process that existed. The core is spawned for the turn, not
	// for the frame - the first version of this clause quit before asking it anything
	// and proved nothing.
	tm.send("hello Muse\r")
	tm.waitFor("[mock core] heard you", terminalBound)

	// The core's own pid file, written by the double itself: the proof that a core
	// really ran, so the orphan check is about a real process and not a hypothetical.
	corePid := waitForCorePid(t, stateDir, terminalBound)
	if corePid == "" {
		t.Fatalf("the core double never wrote its pid, so this clause would prove nothing about orphaning; state tree:\n%s", treeOf(stateDir))
	}
	if _, err := os.Stat("/proc/" + corePid); err != nil {
		t.Fatalf("the core (pid %s) is already gone before the quit, so this run measured nothing: %v", corePid, err)
	}

	tm.send("\x03")
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Fatalf("the program exited %d on the quit gesture, want 0; terminal tail:\n%s", code, tm.tail())
	}

	raw := tm.rawText()
	enter := strings.LastIndex(raw, "\x1b[?1049h")
	leave := strings.LastIndex(raw, "\x1b[?1049l")
	if enter < 0 {
		t.Errorf("the program never entered the alternate screen on a real terminal")
	}
	if leave < 0 {
		t.Errorf("the program never left the alternate screen, so the person's shell is left in it")
	}
	if enter >= 0 && leave >= 0 && leave < enter {
		t.Errorf("the last alternate-screen event is an entry, not a leave: the shell is left inside the app's screen")
	}

	// No surviving child, bounded: an orphan can take a moment to be reaped, but not
	// this long.
	gone := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat("/proc/" + corePid); err != nil {
			gone = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !gone {
		cmdline := ""
		if raw, err := os.ReadFile("/proc/" + corePid + "/cmdline"); err == nil {
			cmdline = strings.ReplaceAll(string(raw), "\x00", " ")
		}
		t.Fatalf("the core (pid %s) survived the app's exit - the orphan swarm-njji exists for; its cmdline: %s", corePid, cmdline)
	}

	// And the whole tree, not only the pid we happened to know: anything still running
	// with this run's state root in its command line is an orphan from it.
	if survivors := survivorsMentioning(t, stateDir); len(survivors) > 0 {
		t.Fatalf("the app exited and left %d process(es) holding this run's state root:\n%s", len(survivors), strings.Join(survivors, "\n"))
	}
}

// TestTerminalResizeReRenders is the width contract's only real-terminal proof: the
// contract is checked in the model, but only a terminal can say what the program does
// when the window changes underneath it.
func TestTerminalResizeReRenders(t *testing.T) {
	tm, _ := mockTerminalRun(t)

	// A turn first, so there is a full frame with content to re-lay-out.
	tm.send("hello Muse\r")
	tm.waitFor("[mock core] heard you", terminalBound)

	const narrow = 60
	mark := tm.mark()
	tm.setSize(narrow, 24)

	// Wait for the program to write again: a re-render is bytes after the mark.
	deadline := time.Now().Add(terminalBound)
	for time.Now().Before(deadline) && len(tm.since(mark)) < 200 {
		time.Sleep(25 * time.Millisecond)
	}
	after := tm.since(mark)
	if strings.TrimSpace(after) == "" {
		t.Fatalf("the program wrote nothing after the resize, so the resize was never handled; terminal tail:\n%s", tm.tail())
	}
	if strings.Contains(after, "panic:") || strings.Contains(after, "goroutine ") {
		t.Fatalf("the program panicked on a mid-run resize; output after the resize:\n%s", after)
	}
	// The width contract, measured against the width the terminal now reports. Both
	// bounds: an upper bound alone is satisfied by a frame that collapsed to nothing,
	// which is why this also demands the frame USE the new width.
	w := widestLine(after)
	t.Logf("after resizing to %d columns the widest line drawn was %d columns", narrow, w)
	if w > narrow {
		t.Errorf("after resizing to %d columns the program drew a %d column line:\n%s", narrow, w, after)
	}
	if w < narrow-20 {
		t.Errorf("after resizing to %d columns the widest line drawn was only %d, so the frame did not re-lay-out to the new width", narrow, w)
	}

	// And back, so the clause also proves the program survives a second resize rather
	// than only the first.
	mark = tm.mark()
	tm.setSize(terminalCols, terminalRows)
	deadline = time.Now().Add(terminalBound)
	for time.Now().Before(deadline) && len(tm.since(mark)) < 200 {
		time.Sleep(25 * time.Millisecond)
	}
	if strings.Contains(tm.since(mark), "panic:") {
		t.Fatalf("the program panicked when resized back; output after the resize:\n%s", tm.since(mark))
	}

	tm.send("\x03")
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Errorf("the program exited %d after resizes, want 0; terminal tail:\n%s", code, tm.tail())
	}
}

// waitForCorePid finds the pid file the double writes under the app's state root,
// wherever the app decided to put it. Searching rather than assuming keeps the clause
// about the program's teardown instead of about a path.
func waitForCorePid(t *testing.T, root string, bound time.Duration) string {
	t.Helper()
	for deadline := time.Now().Add(bound); time.Now().Before(deadline); {
		var pid string
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != "fake-core.pid" || pid != "" {
				return nil
			}
			if raw, err := os.ReadFile(path); err == nil {
				pid = strings.TrimSpace(string(raw))
			}
			return nil
		})
		if pid != "" {
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	return ""
}

// treeOf lists the state tree for a failure message.
func treeOf(root string) string {
	var b strings.Builder
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil {
			b.WriteString(path + "\n")
		}
		return nil
	})
	return b.String()
}

// survivorsMentioning scans the process tree for any process whose command line
// mentions needle. Reading the tree rather than trusting the supervisor is the point:
// the supervisor reports what it thinks it did, and an orphan is precisely the case
// where that report and the machine disagree.
func survivorsMentioning(t *testing.T, needle string) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatalf("reading the process table: %v", err)
	}
	var found []string
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		cmdline := strings.ReplaceAll(string(raw), "\x00", " ")
		if strings.Contains(cmdline, needle) {
			found = append(found, e.Name()+": "+strings.TrimSpace(cmdline))
		}
	}
	return found
}

// TestTerminalQuitsPastACoreThatTrapsTerm asserts the PROMISE, not the policy: a core
// that refuses to die on SIGTERM must still be gone after the app quits, with the same
// exit status as always.
//
// Deliberately not asserted: HOW. The app sends SIGTERM to the core's process group and
// escalates to SIGKILL after its grace, and that is a policy - a clause written against
// the grace would fail for a legitimate change of it. What the person is promised is
// that quitting leaves nothing running, so that is what this measures: the obstruction
// is named here, and only its outcome is judged.
func TestTerminalQuitsPastACoreThatTrapsTerm(t *testing.T) {
	tm, stateDir := mockTerminalRunWithFault(t, "ignore_term")

	// A turn first: the obstruction only means something if the core was really there.
	tm.send("hello Muse\r")
	tm.waitFor("[mock core] heard you", terminalBound)
	corePid := waitForCorePid(t, stateDir, terminalBound)
	if corePid == "" {
		t.Fatalf("the core double never wrote its pid; state tree:\n%s", treeOf(stateDir))
	}
	if _, err := os.Stat("/proc/" + corePid); err != nil {
		t.Fatalf("the core (pid %s) was already gone before the quit", corePid)
	}

	tm.send("\x03")
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Fatalf("quitting past a core that traps TERM exited %d, want 0; terminal tail:\n%s", code, tm.tail())
	}
	// The promise: gone, within a wait long enough to include the app's own grace and
	// short enough that "it would have gone eventually" cannot pass.
	gone := false
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat("/proc/" + corePid); err != nil {
			gone = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !gone {
		cmdline := ""
		if raw, err := os.ReadFile("/proc/" + corePid + "/cmdline"); err == nil {
			cmdline = strings.ReplaceAll(string(raw), "\x00", " ")
		}
		t.Fatalf("a core that traps SIGTERM survived the app's exit (pid %s): %s", corePid, cmdline)
	}
	if survivors := survivorsMentioning(t, stateDir); len(survivors) > 0 {
		t.Fatalf("the app exited and left %d process(es) holding this run's state root:\n%s", len(survivors), strings.Join(survivors, "\n"))
	}
}

// TestTerminalWizardScreenHoldsOneStepHeader closes a question rather than fixing a bug:
// a live capture showed "step 6 of 6" and "step 5 of 6" at once, and the explanation is
// that each wizard frame replaces the previous one in the transcript while a pty
// capture accumulates every frame ever written. So the older step is history in the
// byte stream, not a second live state.
//
// The distinction only exists if something reads the SCREEN, so this asserts on a
// rendered grid and never on the stream - a count of the stream is exactly the
// instrument whose reading caused the report.
//
// WHAT IT DOES NOT COVER, stated because the question was S5 to S6: a mock run cannot
// reach S5. wizard.Classify returns LevelMock before it considers any rung (nothing
// observable in a mock run is a fact about a device), and OpeningStep sends mock to
// Readiness - so every reachable wizard frame in this harness is S0. The transition the
// report saw needs LevelPairedNotRegistered, which needs a live transport, which needs
// a paired gadget: the operator's run, not a lane's. The assertion is the same line
// there - screen.count("step 6 of 6") == 1 - and this clause proves the mechanism it
// depends on, on the transition a mock run can perform: open, leave, and open again.
func TestTerminalWizardScreenHoldsOneStepHeader(t *testing.T) {
	tm, _ := mockTerminalRun(t)
	header := regexp.MustCompile("step [0-9]+ of 6")

	// onScreen reports how many step headers the rendered screen carries, and refuses to
	// answer at all if the model met a sequence it does not implement: a model that
	// silently drops what it does not know would certify a screen it never drew.
	onScreen := func(label string) int {
		t.Helper()
		sc := tm.screen()
		if len(sc.unknown) > 0 {
			t.Fatalf("%s: the screen model met control sequences it does not implement (%v), so it cannot certify what is on screen", label, sc.unknown)
		}
		return len(header.FindAllString(sc.text(), -1))
	}

	tm.send("/link\r")
	step := tm.waitForScreenMatch(header, terminalBound)
	t.Logf("the wizard opened at %q", step)
	if n := onScreen("opened"); n != 1 {
		t.Errorf("with the wizard open the screen carries %d step headers, want exactly 1; screen:\n%s", n, tm.screen().text())
	}

	// Left: no wizard on screen at all.
	tm.send("\x1b")
	deadline := time.Now().Add(terminalBound)
	for time.Now().Before(deadline) && onScreen("escaping") > 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if n := onScreen("escaped"); n != 0 {
		t.Errorf("after leaving the wizard the screen still carries %d step headers; screen:\n%s", n, tm.screen().text())
	}

	// Re-opened: the frame is written a SECOND time into the stream, and the screen must
	// still carry one header - the swap, not an append.
	tm.send("/link\r")
	step2 := tm.waitForScreenMatch(header, terminalBound)
	t.Logf("re-opened at %q", step2)
	if n := onScreen("reopened"); n != 1 {
		t.Errorf("after re-opening the wizard the screen carries %d step headers, want exactly 1 - a replaced entry must not leave the old frame behind; screen:\n%s", n, tm.screen().text())
	}

	// A repaint (resize) writes the frame a third time. Still one.
	mark := tm.mark()
	tm.setSize(terminalCols, terminalRows-4)
	for deadline := time.Now().Add(terminalBound); time.Now().Before(deadline) && len(tm.since(mark)) < 100; {
		time.Sleep(25 * time.Millisecond)
	}
	if n := onScreen("repainted"); n != 1 {
		t.Errorf("after a repaint the screen carries %d step headers, want exactly 1; screen:\n%s", n, tm.screen().text())
	}

	// The stream really does hold more than the screen: that is what makes the assertion
	// above worth anything. If this were equal, the clause would be measuring the stream
	// and would have closed nothing.
	raw := len(header.FindAllString(tm.visible(), -1))
	if raw < 3 {
		t.Fatalf("the byte stream carries only %d step headers, so this run never wrote the extra frames that make the screen/stream distinction testable", raw)
	}
	t.Logf("stream carries %d step headers, screen carries %d", raw, onScreen("final"))

	tm.send("\x03")
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Errorf("the program exited %d, want 0; terminal tail:\n%s", code, tm.tail())
	}
}
