package provision

// swarm-l47d.5: the installer's own account step, and the argv that lets it
// happen under pkexec.
//
// The defect: install.sh's choose_account() sets RUN_AS from SUDO_USER when
// euid is 0, and pkexec sets PKEXEC_UID instead, so RUN_AS is empty and the
// installer dies with "choose the account ... with --run-as USER". Our argv was
// [pkexec, install.sh] with no flags, so the primary path could not complete on
// any machine.
//
// The fixture below runs upstream's choose_account() VERBATIM (copied from
// facebookincubator/muse-gadget-sdk@69256cc9 linux/install.sh, the HEAD named in
// docs/audit/2026-12-08-sdk-delta.md). Three stubs are documented in the script
// itself, each because a test process cannot be root and is not a terminal:
//
//   - id(): FAKE_EUID answers `id -u`, so the fixture can be "euid 0" without
//     being root;
//   - as_root(): choose_account's sudo probe is not run against the real sudo;
//   - ask(): the "Continue?" prompt is recorded instead of read. Answering that
//     prompt is swarm-l47d.6's subject (it needs the pty); this bead's subject
//     is the account check that runs BEFORE it.
//
// The fixture records what it did in FAKE_REPORT rather than on stderr, because
// the report is this test's instrument, not a change to what the child prints:
// a report file survives the run and is readable after it, while stderr is a
// stream. (This used to add "because OSExec discards the child's output"; that
// reason expired when swarm-l47d.7 kept the installer's last line for the failure
// sentence, so the fixture keeps its report for the reason that still holds.)

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

const fakeInstallerAccount = `#!/usr/bin/env bash
# Fixture for swarm-l47d.5. choose_account() below is upstream's, verbatim.
set -euo pipefail

REPORT="${FAKE_REPORT:?}"
FAKE_EUID="${FAKE_EUID:-0}"
ELEVATE=""
RUN_AS=""
ASSUME_YES=0
SUDO_USER="${SUDO_USER-}"

die() { printf '\033[31merror:\033[0m %s\n' "$*" >&2; printf 'DIED: %s\n' "$*" >>"$REPORT"; exit 1; }
say() { printf '\033[1m==>\033[0m %s\n' "$*"; }

# --- the three stubs the header in priv_account_test.go documents ------------
id() { case "${1-}" in -u) echo "$FAKE_EUID" ;; -nG) echo users ;; *) return 0 ;; esac; }
as_root() { return 1; }
pick_elevate() { ELEVATE=sudo; }
ask() { printf 'ASK: %s\n' "$1" >>"$REPORT"; return 0; }

# --- upstream, verbatim ------------------------------------------------------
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

while [ $# -gt 0 ]; do
    case "$1" in
        --run-as) RUN_AS="${2:?--run-as needs a value}"; shift 2 ;;
        --yes|-y) ASSUME_YES=1; shift ;;
        --sdk-token) shift 2 ;;
        *) shift ;;
    esac
done
choose_account
printf 'ACCOUNT: %s\n' "$RUN_AS" >>"$REPORT"
`

// fakeEscalation is the stand-in for pkexec: it never asks anyone for
// permission, it execs the rest of its argv. The fixture uses it because a real
// polkit dialog is operator-only (the audit's "do not claim the dialog was
// seen" rule); what this bead tests is the argv after the escalation, not the
// dialog in front of it.
const fakeEscalation = `#!/bin/sh
exec "$@"
`

// fakeEscalationPrefix writes the stand-in and returns its path.
func fakeEscalationPrefix(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-escalation")
	if err := os.WriteFile(path, []byte(fakeEscalation), 0o700); err != nil {
		t.Fatalf("writing the fake escalation: %v", err)
	}
	return path
}

// fakeAccountInstaller writes the fixture and returns it pinned, plus the path
// the fixture records what it did in.
func fakeAccountInstaller(t *testing.T) (SDKInstaller, string) {
	t.Helper()
	installer := pinned(t, fakeInstallerAccount)
	report := filepath.Join(t.TempDir(), "report.txt")
	t.Setenv("FAKE_REPORT", report)
	return installer, report
}

func readReport(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("reading the fixture report: %v", err)
	}
	return string(raw)
}

// -- clause 1: the argv carries the account pkexec cannot supply -------------

func TestInstallerArgvNamesTheAccountPkexecCannotSupply(t *testing.T) {
	script := "#!/bin/sh\nexit 0\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "install.sh")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(script))
	recorder := &recordingExec{}
	installer := SDKInstaller{Path: path, SHA256: hex.EncodeToString(digest[:]), Exec: recorder}
	escalation := "fake-escalation"

	if err := installer.RunInstaller(context.Background(), Privilege{Prefix: []string{escalation}}); err != nil {
		t.Fatalf("the privileged step refused: %v", err)
	}
	argv, _ := recorder.last()

	// The argv is the fix: the escalation, the installer, and the account the
	// installer would otherwise take from SUDO_USER.
	if len(argv) < 2 || argv[0] != escalation || argv[1] != path {
		t.Fatalf("argv = %q, want the escalation then the installer", argv)
	}
	account := ""
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "--run-as" {
			account = argv[i+1]
		}
	}
	if account == "" {
		t.Fatalf("argv = %q: no --run-as; under pkexec SUDO_USER is unset and install.sh's choose_account dies", argv)
	}
	if account == "root" {
		t.Fatalf("argv = %q: --run-as root is the one account upstream refuses", argv)
	}
	if want := Operator(); want != "" && account != want {
		t.Fatalf("argv = %q: --run-as %q, want the account Operator() resolved, %q", argv, account, want)
	}
}

// -- clause 2: the account step survives euid 0 with SUDO_USER unset --------

func TestChooseAccountSurvivesEuidZeroWithSudoUserUnset(t *testing.T) {
	installer, report := fakeAccountInstaller(t)
	escalation := fakeEscalationPrefix(t)
	if err := installer.RunInstaller(context.Background(), Privilege{Prefix: []string{escalation}}); err != nil {
		// Not fatal: the report is the evidence, and it says WHY.
		t.Logf("installer returned: %v", err)
	}
	got := readReport(t, report)

	if strings.Contains(got, "DIED: choose the account") {
		t.Fatalf("the installer died in choose_account with pkexec's account unset:\n%s\nargv must carry --run-as <operator>", got)
	}
	if !strings.Contains(got, "ACCOUNT: ") {
		t.Fatalf("choose_account never completed (fixture report):\n%s", got)
	}
}

// -- clause 3: where the account comes from when the app is escalated -------

func TestOperatorResolvesTheAccountPkexecHides(t *testing.T) {
	self, err := user.Current()
	if err != nil {
		t.Fatalf("CANNOT MEASURE: current user: %v", err)
	}

	// A sudo launch: SUDO_USER is the account whose permissions Muse's commands
	// should get, and it wins over whoever the process runs as.
	t.Setenv("SUDO_USER", "muse-operator")
	t.Setenv("PKEXEC_UID", "")
	if got := Operator(); got != "muse-operator" {
		t.Fatalf("with SUDO_USER set, Operator() = %q, want muse-operator", got)
	}

	// pkexec sets PKEXEC_UID and no SUDO_USER. The uid is looked up, so the
	// answer is a name the installer's id accepts.
	t.Setenv("SUDO_USER", "")
	t.Setenv("PKEXEC_UID", self.Uid)
	if got := Operator(); got != self.Username {
		t.Fatalf("with PKEXEC_UID=%s, Operator() = %q, want %q", self.Uid, got, self.Username)
	}

	// Neither: the app's own account, which is the normal desktop launch.
	t.Setenv("PKEXEC_UID", "")
	if got := Operator(); got != self.Username {
		t.Fatalf("with no escalation variables, Operator() = %q, want %q", got, self.Username)
	}
}
