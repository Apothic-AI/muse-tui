#!/usr/bin/env bash
# verify-temp-cleanup.sh — a test run must not leave a scratch directory behind.
#
# What this pins, in both directions:
#
#   1. each suite that builds its binaries into a scratch tree removes that tree when the
#      test process exits;
#   2. the check is the filesystem, not a receipt: it counts what is still in TMPDIR after
#      the run, and it also watches for the tree DURING the run, so a suite that never got
#      as far as creating one cannot pass for a clean one;
#   3. the CONTROL leaks too — the pre-fix shape is still here — so a green run proves
#      something rather than proving nothing.
#
# Why it exists. Three packages build their binaries ONCE per test process (a sync.Once)
# and share those binaries across many tests, so the tree that holds them cannot be a
# t.TempDir(): that is removed when the test that created it ends, and the next test would
# find the binaries gone. The tree has to live as long as the PROCESS, which is what
# TestMain owns.
#
# The shape it replaces was os.MkdirTemp("", "muse-wall-") inside the builder, and NOTHING
# removed it. Measured 2026-12-30 on vici: 2,458 directories named muse-* held
# 50,178,543,616 B (46.73 GiB) under the harness TMPDIR, the oldest from 2026-12-01. The
# filesystem said nothing about it, because a directory nobody names is a directory nobody
# can reclaim.
#
# Hermetic: the suites run with TMPDIR pointed at a directory this script owns and removes.
# The live TMPDIR is never touched.
set -uo pipefail

REPO="$(cd "$(dirname -- "$0")/.." && pwd)"
FAILED=0
PASSED=0

pass() { PASSED=$((PASSED + 1)); echo "ok   $1"; }
fail() { FAILED=$((FAILED + 1)); echo "FAIL $1"; shift; for line in "$@"; do printf '%s\n' "$line" | sed 's/^/     /'; done; }

T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT

# The suites that build binaries into a scratch tree. The `ui` suite needs the sibling
# muse-core/ directory for its resolver clauses, so it is run from inside the monorepo
# when there is one; a suite that fails for that reason is reported, not failed, because
# what this control asserts is the shape of the filesystem afterwards.
SUITES=(provision lifecycle ui)

for suite in "${SUITES[@]}"; do
  d="$T/$suite"
  mkdir -p "$d"
  # A watcher, because the tree is removed when the process exits: after the run there is
  # nothing left to look at, and a suite that never created one would look identical to a
  # suite that cleaned up.
  (
    while [ ! -e "$d/finished" ]; do
      if ls -d "$d"/muse-* >/dev/null 2>&1; then : > "$d/seen"; fi
      sleep 0.2
    done
  ) &
  watcher=$!
  (cd "$REPO" && TMPDIR="$d" timeout 900 go test -count=1 "./internal/$suite/..." \
      >"$d/out.log" 2>&1)
  rc=$?
  : > "$d/finished"
  wait "$watcher" 2>/dev/null
  left="$(find "$d" -maxdepth 1 -mindepth 1 -name 'muse-*' | wc -l)"
  if [ -e "$d/seen" ]; then
    pass "$suite created a scratch tree during the run"
  else
    fail "$suite created a scratch tree during the run" \
         "no muse-* directory ever appeared in its TMPDIR, so the leftover count below" \
         "would be zero for the wrong reason. Suite output:" "$(tail -5 "$d/out.log")"
  fi
  if [ "$left" = 0 ]; then
    pass "$suite leaves no scratch directory behind"
  else
    fail "$suite leaves no scratch directory behind" \
         "$left scratch director(ies) survived:" \
         "$(find "$d" -maxdepth 1 -mindepth 1 -name 'muse-*' -printf '    %f\n' | sort)" \
         "Suite output:" "$(tail -5 "$d/out.log")"
  fi
  if [ "$rc" = 0 ]; then
    pass "$suite passes"
  else
    echo "note: $suite exited $rc; this control asserts the shape of the filesystem, not" \
         "the suite's verdict:" "$(tail -5 "$d/out.log" | sed 's/^/     /')"
  fi
done

# --- the control, in the other direction ------------------------------------------------------
# The same probe against the PRE-FIX shape leaks, which is what makes the checks above mean
# something. A program that creates no scratch directory cannot leak one, so the control is
# the pre-fix shape itself: a bare os.MkdirTemp with nothing to remove it.
mkdir -p "$T/control"
cat > "$T/control/leaky.go" <<'LEAKY'
package main

import "os"

// The pre-fix shape, kept as the control: create the directory, never remove it.
func main() {
	_, _ = os.MkdirTemp("", "muse-wall-")
}
LEAKY
(cd "$REPO" && TMPDIR="$T/control" go run "$T/control/leaky.go") >/dev/null 2>&1
leaked="$(find "$T/control" -maxdepth 1 -mindepth 1 -name 'muse-*' | wc -l)"
if [ "$leaked" = 1 ]; then
  pass "the control leaks a scratch directory (the checks above are not vacuous)"
else
  fail "the control leaks a scratch directory (the checks above are not vacuous)" \
       "the pre-fix shape left $leaked entries behind, so a passing check proves nothing"
fi

echo
if [ "$FAILED" -eq 0 ]; then
  echo "temp cleanup: ${PASSED}/${PASSED} checks passed"
  exit 0
fi
echo "temp cleanup: $PASSED/$((PASSED + FAILED)) passed, $FAILED failed"
exit 1
