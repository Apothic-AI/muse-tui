//go:build linux

package main

// swarm-wd8e, third cell: does the registration wizard ever finish?

// The second cell ended on a frame that NAMES the next move - "press enter to run
// the install step - nothing has been registered with Muse yet" - with the link
// unlinked at step 6 of 6. This cell makes that move and measures what answers.
// The answer is reported, not assumed: registration may complete, may refuse, or may
// need a privilege dialog, and all three are results worth having.

import (
	"os"
	"testing"
	"time"
)

// registrationBound covers the install steps the wizard may run.
const registrationBound = 90 * time.Second

// installPrompt is the line the second cell's frame carried.
const installPrompt = "press enter to run the install step"

func TestRealTransportRegistrationAdvance(t *testing.T) {
	if _, err := os.Stat(provisionedRoot); err != nil {
		t.Skipf("no provisioned root at %s: %v", provisionedRoot, err)
	}
	program := buildProgram(t)

	argv := []string{program, "--real", "--tier", "mono", "--state-dir", provisionedRoot}
	for _, candidate := range coreCandidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			argv = append(argv, "--core", candidate)
			break
		}
	}

	tm := startTerminal(t, argv, terminalEnv(provisionedRoot), terminalCols, terminalRows)
	defer func() {
		if code := tm.waitExit(5 * time.Second); code != 0 {
			t.Logf("exit code %d", code)
		}
	}()

	// The wizard is what the program actually drew, so the wait is for the wizard and
	// for the line that names the move. Waiting only for the composer would fail before
	// the measurement could be taken.
	if !pollUntil(tm, installPrompt, terminalBound) {
		t.Fatalf("the program never offered the install step; terminal tail:\n%s", tm.tail())
	}
	t.Logf("INSTALL_STEP_OFFERED=true")

	mark := tm.mark()
	tm.send("\r")

	composer := pollUntil(tm, composerLine, registrationBound)
	stillOffering := pollUntil(tm, installPrompt, 5*time.Second)
	residue := tm.since(mark)
	t.Logf("COMPOSER_AFTER_ENTER=%v INSTALL_STEP_STILL_OFFERED=%v BYTES_SINCE=%d", composer, stillOffering, len(residue))
	t.Logf("SINCE_ENTER:\n%s", residue)

	// MEASUREMENT, asserted loosely on purpose: the property under test is what the
	// machine does, not what this test hopes for. The composer is reported either way.
	if composer {
		t.Logf("REGISTRATION_ADVANCED_TO_CONVERSATION=true")
	}
}
