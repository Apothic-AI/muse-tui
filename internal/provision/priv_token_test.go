package provision

// swarm-l47d.6: the SDK token's only channel into the installer, and whether it
// arrives.
//
// The defect: install.sh reads the token from --sdk-token (argv, which this app
// refuses on purpose) or from a /dev/tty prompt. It has ZERO references to
// MUSEGADGET_SDK_TOKEN, and pkexec strips the environment anyway, so our env
// handover never reached the installer and /var/lib/musegadget/sdk_token was
// never written. The failure shows up later as "pairing stops", because the
// running service and P4 pair read the FILE.
//
// The fixture below runs upstream's own prompt_sdk_token(), save_sdk_token(),
// write_root_file(), ask() and choose_account() verbatim (muse-gadget-sdk
// 69256cc9 linux/install.sh, the HEAD named in
// docs/audit/2026-12-08-sdk-delta.md). Deviations, each because a test process
// is not root:
//
//   - STATE_DIR comes from MUSEGADGET_STATE_DIR instead of the hard-coded
//     /var/lib/musegadget. The RELATIONSHIP the bead asserts is preserved: the
//     installer writes <STATE_DIR>/sdk_token and the service reads that same
//     path; only the root-owned prefix is moved somewhere a test may look.
//   - id(), chown() and the sudo probe are stubbed: the fixture has to be able
//     to be "euid 0" and to write a file it owns without a root account.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const fakeInstallerToken = `#!/usr/bin/env bash
# Fixture for swarm-l47d.6. The token functions below are upstream's, verbatim.
set -euo pipefail

STATE_DIR="${MUSEGADGET_STATE_DIR:?the fixture needs a state dir}"
REPORT="${FAKE_REPORT:?the fixture needs a report}"
ELEVATE=""
RUN_AS=""
SDK_TOKEN=""
ASSUME_YES=0
NO_PAIR=0
SUDO_USER="${SUDO_USER-}"

record() { printf '%s\n' "$*" >>"$REPORT"; }
die() { printf '\033[31merror:\033[0m %s\n' "$*" >&2; record "DIED: $*"; exit 1; }
say() { printf '\033[1m==>\033[0m %s\n' "$*"; }
trap 'record "EXIT: $?"' EXIT

# --- the stubs the header in priv_token_test.go documents -------------------
id() { case "${1-}" in -u) echo 0 ;; -nG) echo users ;; *) return 0 ;; esac; }
chown() { return 0; }
as_root() { "$@"; }
pick_elevate() { ELEVATE=sudo; }

# --- upstream, verbatim ------------------------------------------------------
ask() {
    local prompt="$1" answer
    if [ "$ASSUME_YES" = 1 ]; then return 0; fi
    if [ ! -r /dev/tty ]; then die "no terminal to confirm on; rerun with --yes"; fi
    printf '%s [Y/n] ' "$prompt" >/dev/tty
    read -r answer </dev/tty || true
    case "$answer" in ""|y|Y|yes|YES) return 0 ;; *) return 1 ;; esac
}

write_root_file() (
    mode="$1" dest="$2" tmp=""
    trap 'if [ -n "$tmp" ]; then as_root rm -f -- "$tmp" </dev/null; fi' EXIT
    if as_root test -d "$dest" </dev/null || as_root test -L "$dest" </dev/null; then
        die "couldn't write $dest: it is a directory or a symbolic link. Move it away and rerun."
    fi
    tmp="$(as_root mktemp "${dest%/*}/.${dest##*/}.XXXXXX" </dev/null)" || die "couldn't write $dest."
    { as_root tee -- "$tmp" >/dev/null && as_root chown 0:0 "$tmp" </dev/null &&
        as_root chmod "$mode" "$tmp" </dev/null && as_root mv -f -- "$tmp" "$dest" </dev/null; } ||
        die "couldn't write $dest."
    tmp=""
)

choose_account() {
    if [ -z "$RUN_AS" ]; then
        if [ "$(id -u)" -ne 0 ]; then RUN_AS="$(id -un)"; else RUN_AS="${SUDO_USER:-}"; fi
    fi
    if [ -z "$RUN_AS" ] || [ "$RUN_AS" = root ]; then
        die "choose the account your Muse's commands run as with --run-as USER (running them as root is not supported)."
    fi
    id "$RUN_AS" >/dev/null 2>&1 || die "account '$RUN_AS' does not exist."

    local admin="" doas_conf
    pick_elevate
    if [ "$ELEVATE" = doas ]; then
        doas_conf="$(as_root cat -- "$DOAS_CONF" </dev/null 2>/dev/null || true)"
        if grep -qE '^[[:space:]]*permit[[:space:]]' <<<"$doas_conf" &&
            { grep -qE '^[[:space:]]*permit[[:space:]][^#]*\b'"$RUN_AS"'\b' <<<"$doas_conf" ||
              { id -nG "$RUN_AS" | tr ' ' '\n' | grep -qx wheel &&
                grep -qE '^[[:space:]]*permit[[:space:]][^#]*:wheel\b' <<<"$doas_conf"; }; }; then
            admin=" This account has administrator (doas) rights, so your Muse will be able to do anything on this machine, including reading the device's own credentials."
        fi
    elif as_root sudo -n -l -U "$RUN_AS" 2>/dev/null | grep -qE '\(ALL( : ALL)?\) (NOPASSWD: )?ALL'; then
        admin=" This account has administrator (sudo) rights, so your Muse will be able to do anything on this machine, including reading the device's own credentials."
    fi
    say "Your Muse will be able to run any command on this machine as '$RUN_AS', with that account's permissions.$admin"
    ask "Continue?" || die "cancelled. Rerun with --run-as to choose a different account."
}

save_sdk_token() {
    if [ -z "$SDK_TOKEN" ]; then
        if ! as_root test -s "$STATE_DIR/sdk_token"; then
            say "No SDK token yet. Get one at gadgets.muse.ai and rerun with --sdk-token; gadgets without one will stop pairing."
        fi
        return 0
    fi
    say "Saving your SDK token"
    as_root install -d -m 0700 "$STATE_DIR"
    printf '%s\n' "$SDK_TOKEN" | write_root_file 0600 "$STATE_DIR/sdk_token"
}

prompt_sdk_token() {
    if [ -n "$SDK_TOKEN" ] || [ "$NO_PAIR" = 1 ] || [ "$ASSUME_YES" = 1 ]; then return 0; fi
    [ -r /dev/tty ] || return 0
    printf 'Muse SDK token (mgst_...; input hidden, Enter to keep/skip): ' >/dev/tty
    IFS= read -r -s SDK_TOKEN </dev/tty || SDK_TOKEN=""
    printf '\n' >/dev/tty
    if [ -n "$SDK_TOKEN" ] && ! [[ "$SDK_TOKEN" =~ ^mgst_[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$ ]]; then
        die "that SDK token is not valid; copy it again from gadgets.muse.ai."
    fi
}

# --- the fixture's main, recording facts WITHOUT the token's value ----------
arguments_hold_token=unset
for a in "$@"; do case "$a" in *mgst_*) arguments_hold_token=set ;; esac; done
while [ $# -gt 0 ]; do
    case "$1" in
        --run-as) RUN_AS="${2:?--run-as needs a value}"; shift 2 ;;
        --sdk-token) SDK_TOKEN="${2:?--sdk-token needs a value}"; shift 2 ;;
        --yes|-y) ASSUME_YES=1; shift ;;
        --no-pair) NO_PAIR=1; shift ;;
        *) shift ;;
    esac
done
printf 'PID: %s\n' "$$"
record "PID: $$"
record "ARGV_TOKEN: $arguments_hold_token"
if [ -n "${MUSEGADGET_SDK_TOKEN+set}" ]; then record "ENV_TOKEN: set"; else record "ENV_TOKEN: unset"; fi
prompt_sdk_token
# A deliberate leak, used ONLY as the positive control for the terminal probe:
# it proves the probe can see a token that really reached the terminal, so "not
# found" in the production arm means something. Never set in the real arm.
if [ "${FAKE_ECHO_TOKEN:-0}" = 1 ] && [ -n "${SDK_TOKEN}" ]; then printf 'ECHOED: %s\n' "$SDK_TOKEN"; fi
record "TOKEN_PRESENT: ${SDK_TOKEN:+yes}"
choose_account
save_sdk_token
if [ -s "$STATE_DIR/sdk_token" ]; then record "TOKEN_FILE: $STATE_DIR/sdk_token"; fi
`

// fakeTokenInstaller writes the fixture and returns it pinned, the report path
// and the state directory the installer is told to write into.
func fakeTokenInstaller(t *testing.T) (SDKInstaller, string, string) {
	t.Helper()
	installer := pinned(t, fakeInstallerToken)
	root := t.TempDir()
	report := filepath.Join(root, "report.txt")
	state := filepath.Join(root, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatalf("state dir: %v", err)
	}
	t.Setenv("FAKE_REPORT", report)
	t.Setenv("MUSEGADGET_STATE_DIR", state)
	// Upstream would see no SUDO_USER under pkexec; the fixture models that.
	t.Setenv("SUDO_USER", "")
	return installer, report, state
}

// TestTheTokenReachesTheInstallersFileThroughItsTerminal is the acceptance
// test: the token is handed over with no gadget, and the file lands where the
// service reads it.
//
// RED on today's tree: our argv/exec gives the installer no terminal, so
// install.sh's own prompt_sdk_token() cannot print its prompt (the /dev/tty
// write fails with ENXIO under set -e), the installer exits 1, and
// <state>/sdk_token does not exist. The assertion that fails is the file.
func TestTheTokenReachesTheInstallersFileThroughItsTerminal(t *testing.T) {
	installer, report, state := fakeTokenInstaller(t)
	secret := NewSecret(token())

	// The real execution path: no fake escalation and no fake Exec here,
	// because what is under test is how the child is given a terminal.
	err := installer.RunInstaller(context.Background(), Privilege{Token: secret})
	if err != nil {
		t.Fatalf("the privileged step refused: %v\nfixture report:\n%s", err, readReport(t, report))
	}

	path := filepath.Join(state, "sdk_token")
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("the token never reached %s: %v\nfixture report:\n%s", path, readErr, readReport(t, report))
	}
	if got := strings.TrimSpace(string(raw)); got != token() {
		t.Fatalf("%s carries %d characters that are not the token (sha256 %s)", path, len(got), DisplayForm(got))
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		t.Fatalf("stat %s: %v", path, statErr)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("%s is mode %04o, want 0600: the service's token is root-only", path, perm)
	}

	// The channel was the prompt, and the token rode in neither argv nor the
	// environment: the fixture records presence only, never the value.
	evidence := readReport(t, report)
	for _, want := range []string{
		"ARGV_TOKEN: unset",
		"ENV_TOKEN: unset",
		"TOKEN_PRESENT: yes",
		"TOKEN_FILE: " + path,
	} {
		if !strings.Contains(evidence, want) {
			t.Fatalf("the fixture never recorded %q:\n%s", want, evidence)
		}
	}
	if strings.Contains(evidence, token()) {
		t.Fatal("the fixture report carries the token")
	}
}

// -- the security clause: argv, environment, and what the terminal kept ------

// pidLine finds the fixture's "PID: N" record in what the terminal printed.
var pidLine = regexp.MustCompile(`PID: ([0-9]+)`)

func pidFromOutput(text string) int {
	match := pidLine.FindStringSubmatch(text)
	if match == nil {
		return 0
	}
	pid, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return pid
}

// TestTheTokenIsOnNeitherTheChildsArgvNorItsEnvironmentNorItsTranscript reads
// the kernel's own copies while the installer is sitting at its token prompt.
//
// The moment matters: /proc/<pid>/cmdline and /proc/<pid>/environ only describe
// a live process, and the prompt is the one instant we know it is alive and
// holding the credential. The probe is driven from the pty's output, so it fires
// BEFORE the reply is typed.
func TestTheTokenIsOnNeitherTheChildsArgvNorItsEnvironmentNorItsTranscript(t *testing.T) {
	installer, report, state := fakeTokenInstaller(t)
	secret := NewSecret(token())

	var mu sync.Mutex
	var transcript strings.Builder
	var cmdline, environ []byte
	probed := false

	installer.Exec = OSExec{onOutput: func(chunk string) {
		mu.Lock()
		transcript.WriteString(chunk)
		if probed || !strings.Contains(transcript.String(), tokenPrompt) {
			mu.Unlock()
			return
		}
		probed = true
		seen := transcript.String()
		mu.Unlock()

		pid := pidFromOutput(seen)
		if pid == 0 {
			t.Errorf("the token prompt arrived before the fixture recorded its pid, so the child could not be inspected")
			return
		}
		// The kernel's copies, read while the child waits at the prompt.
		cmdline, _ = os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
		environ, _ = os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	}}

	if err := installer.RunInstaller(context.Background(), Privilege{Token: secret}); err != nil {
		t.Fatalf("the privileged step refused: %v; fixture report: %s", err, readReport(t, report))
	}

	mu.Lock()
	seen := transcript.String()
	mu.Unlock()

	if !probed {
		t.Fatal("the child was never observed at the token prompt, so nothing here was measured")
	}
	if len(cmdline) == 0 {
		t.Fatal("CANNOT MEASURE: /proc/<pid>/cmdline was empty, so the argv claim is unsupported")
	}
	if len(environ) == 0 {
		t.Fatal("CANNOT MEASURE: /proc/<pid>/environ was empty (only a same-uid process can read it), so the environment claim is unsupported")
	}
	if bytes.Contains(cmdline, []byte(token())) {
		t.Fatalf("the token is in the child's /proc/<pid>/cmdline: %q", cmdline)
	}
	if bytes.Contains(environ, []byte(token())) {
		t.Fatal("the token is in the child's /proc/<pid>/environ")
	}
	if strings.Contains(seen, token()) {
		t.Fatal("the token appears in what the terminal delivered, so a terminal with echo on would leak it")
	}
	if _, err := os.Stat(filepath.Join(state, "sdk_token")); err != nil {
		t.Fatalf("the token file was not written, so this is not the real run: %v", err)
	}
	if strings.Contains(readReport(t, report), token()) {
		t.Fatal("the fixture report carries the token")
	}
}

// TestTheTerminalProbeCanSeeATokenWhenTheInstallerEchoesIt is the positive
// control for the arm above: the fixture is told to print the token back to the
// terminal, and the same probe must find it. Without this, "the token is not in
// the transcript" would be a statement about the instrument rather than about
// the terminal.
func TestTheTerminalProbeCanSeeATokenWhenTheInstallerEchoesIt(t *testing.T) {
	installer, report, state := fakeTokenInstaller(t)
	t.Setenv("FAKE_ECHO_TOKEN", "1")

	var mu sync.Mutex
	var transcript strings.Builder
	installer.Exec = OSExec{onOutput: func(chunk string) {
		mu.Lock()
		transcript.WriteString(chunk)
		mu.Unlock()
	}}

	if err := installer.RunInstaller(context.Background(), Privilege{Token: NewSecret(token())}); err != nil {
		t.Fatalf("the control run refused: %v; fixture report: %s", err, readReport(t, report))
	}
	if _, err := os.Stat(filepath.Join(state, "sdk_token")); err != nil {
		t.Fatalf("the control run did not write the token file: %v", err)
	}
	mu.Lock()
	seen := transcript.String()
	mu.Unlock()
	if !strings.Contains(seen, token()) {
		t.Fatal("the probe cannot see a token the fixture deliberately printed to the terminal, so the other arm's absence is not evidence")
	}
}
