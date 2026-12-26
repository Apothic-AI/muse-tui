//go:build linux

package main

// swarm-wd8e, second cell: the SAME real run, but started with the operator's
// environment instead of terminalEnv's isolated one.

// The first cell (real_terminal_test.go) never reached the composer; it stopped on
// the pairing-escalation line printed before the steps run. terminalEnv gives the
// child HOME=<stateDir> and a PATH with no polkit agent, so a privilege dialog has
// nobody to answer it. This cell changes the environment and nothing else, which
// separates two readings: an artefact of the isolated environment, or the TUI's
// real-transport path itself.

import (
	"os"
	"strings"
	"testing"
)

// operatorEnv keeps the parent environment and adds only TERM. HOME therefore stays
// the real one, which is what identify() and pkexec both resolve against.
func operatorEnv() []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, kv := range base {
		if strings.HasPrefix(kv, "TERM=") {
			replaced = true
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, "TERM=xterm-256color")
	}
	return out
}

func TestRealTransportWithTheOperatorsEnvironment(t *testing.T) {
	requireLiveTransportOptIn(t)
	if _, err := os.Stat(provisionedRoot); err != nil {
		t.Skipf("no provisioned root at %s: %v", provisionedRoot, err)
	}
	program := buildProgram(t)
	argv := []string{program, "--real", "--tier", "mono", "--state-dir", provisionedRoot}

	tm := startTerminal(t, argv, operatorEnv(), terminalCols, terminalRows)
	defer func() {
		t.Logf("exit code %d", settleTerminal(tm))
	}()

	// The first frame is whatever the state calls for. This cell's question is whether
	// the OPERATOR environment changes what arrives, so a non-composer frame is a
	// result to report rather than a failure.
	composer := pollUntil(tm, composerLine, terminalBound)
	t.Logf("COMPOSER_REACHED=%v with the operator environment; blockedOnInstall=%v", composer, blockedOnInstall(tm))
}
