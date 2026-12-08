package provision

// swarm-l47d.7: the installer's own words, not just its exit number.
//
// The defect: OSExec.Run merged both streams into a builder nobody read, so
// every refusal upstream prints - "couldn't write $dest: it is a directory or a
// symbolic link", the --run-as and doas refusals - reached the person as "the
// installer exited N".
//
// These tests run REAL children through the real OSExec, because the discard
// lived in that code path: a recording Exec returns an exit code and never had
// any output to throw away, so it could not have measured this. The escalation
// prefix is a stand-in script (fakeEscalationPrefix), never the system binary:
// the escalation seam refuses the real prefix inside a test process by design
// (swarm-l47d.11), and that refusal is not worked around here.
//
// The fixture installer ignores its arguments. What is under test is what this
// app does with the child's output, not what the child decides from argv.

import (
	"context"
	"strings"
	"testing"
)

// fakeInstallerRefusal is upstream's own sentence (install.sh's die() for
// write_root_file), the one the audit found arriving as a bare number.
const fakeInstallerRefusal = "couldn't write /opt/musegadget: it is a directory or a symbolic link"

// fakeInstallerRun writes an installer that prints progress on stdout, prints
// the given line on stderr - through an ANSI colour code, the way upstream's
// die() does - and exits with the given status.
func fakeInstallerRun(t *testing.T, line string, code int) SDKInstaller {
	t.Helper()
	body := "#!/bin/sh\n" +
		"printf '==> Installing the Muse SDK\\n'\n" +
		"printf '\\033[31merror:\\033[0m %s\\n' \"" + line + "\" >&2\n" +
		"exit " + itoa(code) + "\n"
	return pinned(t, body)
}

// installerFailure runs the installer through the real OSExec behind a stand-in
// escalation, and returns the sentence the person would be shown.
func installerFailure(t *testing.T, installer SDKInstaller) string {
	t.Helper()
	err := installer.RunInstaller(context.Background(), Privilege{
		Prefix: []string{fakeEscalationPrefix(t)},
	})
	if err == nil {
		t.Fatal("the installer refused and the app reported success")
	}
	return sentenceFor(err)
}

// sentenceFor is what a screen shows for a classified failure: the class, and
// the class-specific fact the error carries.
func sentenceFor(err error) string {
	class, ok := Classify(err)
	if !ok {
		// Not dressed as a known class: a test that reaches here would be
		// asserting on a sentence the screen would never show.
		return "UNCLASSIFIED: " + err.Error()
	}
	return FailureFor(class, DetailOf(err)).Sentence
}

// TestTheInstallersOwnRefusalReachesTheSentence is this bead's acceptance test.
//
// RED on the pre-fix tree: OSExec.Run sent both streams to a builder nobody
// read, so the sentence was "The Muse service didn't start: the installer
// exited 3." - the installer's own sentence was gone before it could be shown.
func TestTheInstallersOwnRefusalReachesTheSentence(t *testing.T) {
	installer := fakeInstallerRun(t, fakeInstallerRefusal, 3)
	installer.Exec = OSExec{}

	// The whole sentence, exactly: the catalogue's line for the class, the exit
	// status, and the installer's own words. A containment check would pass on a
	// sentence that had gained a second, wrong quote beside it.
	want := "The Muse service didn't start: the installer exited 3 and said: error: " + fakeInstallerRefusal + "."
	if sentence := installerFailure(t, installer); sentence != want {
		t.Fatalf("failure sentence = %q\nwant %q", sentence, want)
	}
	// Upstream's die() colours that line; what reaches the screen is the words.
	// A terminal escape written into a sentence is a rendering accident, not a
	// fact, and the fixture above really does print one.
	if sentence := installerFailure(t, installer); strings.ContainsAny(sentence, "\x1b\r") {
		t.Fatalf("the sentence carries terminal control bytes: %q", sentence)
	}
}

// A successful installer must gain no noise: no failure sentence exists to
// quote, and a later failure must not inherit this run's output.
func TestASuccessfulInstallerAddsNoNoiseAndLeavesNoTailBehind(t *testing.T) {
	// The same Exec value, two runs: a chatty success, then a refusal. The
	// capture is per-run, so the refusal sentence must not quote the success's
	// last line. A tail kept on the Exec instead of on the run would pass the
	// first check and fail this one.
	execer := OSExec{}
	good := pinned(t, "#!/bin/sh\nprintf 'install: everything is fine\\n'\nexit 0\n")
	good.Exec = execer
	if err := good.RunInstaller(context.Background(), Privilege{
		Prefix: []string{fakeEscalationPrefix(t)},
	}); err != nil {
		t.Fatalf("a successful installer was reported as a failure: %v", err)
	}

	bad := fakeInstallerRun(t, fakeInstallerRefusal, 3)
	bad.Exec = execer
	sentence := installerFailure(t, bad)
	if !strings.Contains(sentence, fakeInstallerRefusal) {
		t.Fatalf("the second run's refusal is missing: %q", sentence)
	}
	if strings.Contains(sentence, "everything is fine") {
		t.Fatalf("the failure quotes the PREVIOUS run's output: %q", sentence)
	}
}

// An installer that prints nothing must still produce a sentence, and it must
// not end in a dangling quote: the exit status is all there is to say.
func TestAnInstallerThatPrintsNothingStillGetsASaneSentence(t *testing.T) {
	installer := pinned(t, "#!/bin/sh\nexit 3\n")
	installer.Exec = OSExec{}

	sentence := installerFailure(t, installer)
	want := "The Muse service didn't start: the installer exited 3."
	if sentence != want {
		t.Fatalf("silent-installer sentence = %q, want %q", sentence, want)
	}
}

// The capture is bounded, and a hostile installer cannot use this app as a
// buffer. The bound is asserted on the value the run produced, not inferred
// from a sentence that was clipped later.
func TestTheInstallerOutputCaptureIsBounded(t *testing.T) {
	// 2 MiB with no newline, then the refusal. The byte cap must cut the wall of
	// text; the refusal printed after it must still be what the sentence quotes.
	const hostile = `#!/bin/sh
head -c 2097152 /dev/zero | tr '\0' 'x'
printf '\nerror: the last words are the ones that matter\n' >&2
exit 4
`
	installer := pinned(t, hostile)
	installer.Exec = OSExec{}
	sentence := installerFailure(t, installer)
	if !strings.Contains(sentence, "the last words are the ones that matter") {
		t.Fatalf("2 MiB of output pushed the refusal out of the capture: %q", sentence)
	}

	// The direct bound, measured on the capture itself: four mebibytes written
	// through the same writer the child writes to.
	tail := newInstallerTail()
	chunk := make([]byte, 64*1024)
	for i := range chunk {
		chunk[i] = 'x'
	}
	for i := 0; i < 64; i++ {
		if _, err := tail.Write(chunk); err != nil {
			t.Fatalf("tail write: %v", err)
		}
	}
	if kept := tail.Bytes(); kept > tailByteCap {
		t.Fatalf("the capture kept %d bytes, cap is %d", kept, tailByteCap)
	}
	if lines := len(tail.Lines()); lines > tailLineCap {
		t.Fatalf("the capture kept %d lines, cap is %d", lines, tailLineCap)
	}
}

// A single line longer than a sentence can hold is clipped at the quote, so one
// runaway printf cannot turn the failure screen into a paragraph.
func TestARunawayLineIsClippedAtTheQuote(t *testing.T) {
	tail := newInstallerTail()
	if _, err := tail.Write([]byte(strings.Repeat("y", 4096) + "\n")); err != nil {
		t.Fatalf("tail write: %v", err)
	}
	quote := tail.Last()
	if len(quote) > quoteMax {
		t.Fatalf("the quote is %d bytes, cap is %d", len(quote), quoteMax)
	}
	if !strings.HasSuffix(quote, "...") {
		t.Fatalf("a clipped quote does not say it was clipped: %q", quote)
	}
}

// The interactive path (a run carrying the token) prints on a pty, and its
// output used to be kept only long enough to match a prompt. The same refusal
// must reach the same sentence there, or the primary production path - the one
// with a token - would still say "exited N".
func TestTheRefusalReachesTheSentenceOnTheTokenPathToo(t *testing.T) {
	installer := pinned(t, `#!/usr/bin/env bash
printf 'Muse SDK token (mgst_...; input hidden, Enter to keep/skip): ' >/dev/tty
IFS= read -r -s SDK_TOKEN </dev/tty || true
printf '\nerror: the pty path refuses too\n' >&2
exit 5
`)
	installer.Exec = OSExec{}

	err := installer.RunInstaller(context.Background(), Privilege{
		Prefix: []string{fakeEscalationPrefix(t)},
		Token:  NewSecret(token()),
	})
	if err == nil {
		t.Fatal("the installer refused and the app reported success")
	}
	sentence := sentenceFor(err)
	if !strings.Contains(sentence, "the pty path refuses too") {
		t.Fatalf("the token path still discards the installer's refusal: %q", sentence)
	}
}
