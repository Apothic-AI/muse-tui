# Decisions

## swarm-zbpcs — the acceptance, provisioning and scripted tests leave their temp trees behind (2026-12-30)

### Problem

Three suites build their binaries ONCE per test process and share them across many
tests, so the tree that holds them cannot be a `t.TempDir()`: that is removed when the
test that created it ends, and the next test would find the binaries gone. The tree has
to live as long as the PROCESS.

The shape that gave it that lifetime was `os.MkdirTemp("", "muse-wall-")` inside the
builder, and NOTHING removed it. Measured 2026-12-30 on vici, with TMPDIR pointed at an
empty directory and the leftovers counted after the run: `internal/lifecycle` left one
`muse-wall-*` tree, `internal/provision` left one `muse-provision-*`, `internal/ui` left
one `muse-scripted-*`, and the three together held 74 MB. On disk under the harness
TMPDIR the family had become 2,458 directories holding 50,178,543,616 B (46.73 GiB), the
oldest from 2026-12-01: `muse-wall-` 771 directories (31.98 GiB), `muse-provision-` 777
(11.50 GiB), `muse-scripted-` 878 (3.25 GiB). The filesystem said nothing about it,
because a directory nobody names is a directory nobody can reclaim.

### Change

A new `internal/testscratch` package owns the lifetime. `Dir(prefix)` creates the tree
and remembers it; `Cleanup()` removes every tree it created. Each package's `TestMain`
calls `Cleanup` after `m.Run()`, so the tree lives exactly as long as the test binary
that needs it, and not a moment longer. `internal/ui` already had a `TestMain` (the
golden orphan guard), so the call goes there.

The three builders now call `testscratch.Dir(...)` instead of `os.MkdirTemp("", ...)`.
Nothing else in the module creates a temp directory: every other site is a
`t.TempDir()`, which removes itself.

### Verification

`scripts/verify-temp-cleanup.sh` is the control, and it pins both directions. It runs
each of the three suites with TMPDIR pointed at a directory it owns and counts what
survives. It watches for the tree DURING the run, because a suite that never created one
would look identical to a suite that cleaned up. And it carries the pre-fix shape - a
bare `os.MkdirTemp` with nothing removing it - as its own control, so a passing count
means something. 9 checks, about 45 s, temp dirs only.

Measured: before, the three suites left 3 scratch trees and 74 MB in the controlled
TMPDIR; after, they leave 0. `go test -count=1 ./...` over the whole module leaves 0
`muse-*` directories, in 97 s.

Two failures in the full suite are pre-existing and unrelated to this change:
`TestTheTUIReadsNoMuseVariable` in `internal/lifecycle` (the spawn path reads
MUSEGADGET_SOCKET - the failure this repository's own decisions log already records as
pre-existing) and `TestTerminalMouseRailClickOpensAndClosesAPanel` in the root package,
whose files this change does not touch.

### Revert cost

One commit on the muse-tui subrepo. Revert restores `os.MkdirTemp` in the three builders
and the leak returns: one directory per suite per run, and 46.73 GiB in 28 days is what
2,458 directories cost this machine. `internal/testscratch` and
`scripts/verify-temp-cleanup.sh` go with it. No state or schema changes exist to undo.

## swarm-2yq99 — queued steering notice wrapped past the pane (2026-12-28)

### Problem

A queued steering message rendered with its dash swallowed and its text running
into the queued notice tail; the sent text itself was clean. The wrapping was
overflowing: `x/ansi`'s `Wrap` sees an ASCII hyphen at a full line, commits the
pending space, then appends the hyphen to the pending word without wrapping it,
so the row grew past the width by the space plus the hyphen run. On a
60-column conversation pane the frame clipped the overflow and ate the dash.

### Change

`WrapBody` now calls a local `wrapANSI` (internal/ui/wrap.go): a copy of
`x/ansi`'s `Wrap` with the breakpoint rule fixed. A hyphen is tested before the
pending space is committed, and when it cannot fit it moves to the next line
with its word. Hyphen breakpoints are kept, so ordinary wrapping is unchanged.

### Verification

New tests in internal/ui/width_test.go:
`TestWrapBodyHyphenAtBoundaryNeverOverflows` (ANSI-styled text, standalone,
double and attached hyphens) and `TestQueuedNoticeKeepsItsDashOnScreen` (the
rendered queued notice at 91/92/93/100 columns). `go test ./internal/ui` passes,
including the long-reply and long-token goldens. `go test ./...` in muse-tui has
only the pre-existing `TestTheTUIReadsNoMuseVariable` failure in
internal/lifecycle.

### Revert cost

One commit in the muse-tui subrepo; delete internal/ui/wrap.go and restore the
`ansi.Wrap` call in `WrapBody`. No state or schema changes.

## swarm-8lvao — muse monitors: local CLI watches that post into a Muse chat (2026-12-27)

### Problem

Ding reports and task timers ran outside Muse and told nobody when a condition
changed. Tom asked for a local CLI that watches a command and posts the result
into a Muse chat, for herdr and beads pings and similar checks.

### Change

A new package muse-tui/internal/monitor, and a `monitor` subcommand dispatched
in main.go before flag parsing. `muse monitor add --when CMD --message TEXT`
stores a monitor in $XDG_STATE_HOME/muse-for-linux/monitors/monitors.json
(atomic write, flock, mode 0600). `muse monitor run` is the daemon. It takes an
exclusive lock, so one daemon runs at a time.

- One-shot (default): run CMD every --every (default 60s, minimum 5s). The first
  exit 0 posts the message and ends the monitor.
- --repeat: post when CMD changes from no match to a match.
- --stream: CMD runs long-lived. Each stdout line matching --match is a
  candidate. Lines within 200 ms form one alert. An identical line within 60 s
  is dropped. More than 5 alerts in a minute stops the monitor, with a note to
  tighten --match.
- Exit: a stream that ends posts its exit code. An expired monitor posts
  "expired after <ttl> with no match". A daemon stop during a stream posts an
  interrupted note. Pause and rm post nothing.
- Delivery: the musegadget service socket, one JSON request line and one reply
  line, the same request `musegadget send-user-msg` makes. A message retries at
  10 s, 30 s and 90 s only when it certainly did not leave the device: the
  connection was refused or the socket is missing, or the service says "not
  connected to the Muse". Any other failure after connect may have reached Muse,
  so it is logged and never resent. A resend could post a second Muse turn.
- Chat: `dedicated` (default) is a side chat whose UUID is minted on first use.
  The chat appears in Muse when the first alert lands. `main` posts to the main
  chat. A UUID posts to that side chat.
- Each alert is a Muse turn and gets an answer. The text is "[name] message",
  then the evidence (capped at 1500 characters). No reply-length instruction is
  appended.
- Commands run with sh -c in the directory where `add` ran. A poll run has a
  30 s limit and a 64 KiB output cap. A stream runs in its own process group. It
  stops with SIGTERM, then SIGKILL after 5 s.
- Only the local CLI creates or changes monitors. Muse has no route to them.
- `muse monitor install` prints a systemd user unit. `--yes` writes it to
  ~/.config/systemd/user. Neither enables nor starts it.

Not in v1: alerts queued in the daemon are lost if it restarts. A stream running
when the daemon crashes is marked interrupted and is not restarted on its own.

### Verification

Unit tests in internal/monitor cover the gadget client against a fake socket,
the sender's retry rules, one-shot and stream runs, batching, dedupe, the rate
limit, exit notes, pause and removal, recovery after a crash, and the daemon
lock. A mock-labelled run used a fake service socket, not Muse. No live alert
has been sent. The live steps need Tom's go.

## swarm-pkutq — single left column like the app (2026-12-15)

### Problem

The TUI drew three horizontal panes (rail | chats column | conversation),
while the Muse app has one left column: nav items at the top, spaces under
them, side chats under the spaces, and a static Search / Settings /
New chat block pinned to the column foot.

Tom also could not see his spaces at launch. The pre-change PTY evidence is
recorded on bead swarm-pkutq as comment PKUTQ-SPACES-ANSWER-20261215
(mock mode, settled screens, not a live-Link result): with a healthy relay
snapshot of 52 spaces the Spaces panel (alt+s) did list them, but nothing
at launch named spaces — railItems() had no Spaces entry, Spaces and
Settings hid behind the foot Menu, and PinnedSpaces() was never called in
the launch frame. A narrow terminal was ruled out at normal widths and an
empty panel was ruled out when a snapshot exists.

### Change

One left column pane (muse-tui/internal/ui/column.go, wired through
composeFrame in shell.go), conversation stays the right pane:

- Nav items on top, now including Spaces. Search left the nav for the foot.
- SPACES section directly under the nav, rendering the verified relay
  snapshot (slug/title) when one exists. With no snapshot it draws the
  honest gap sentence naming the relay dir, wrapped to the column width so
  the path is never truncated invisibly, and fabricates no rows.
- MAIN CHAT / SIDE CHATS under the spaces.
- A static foot pinned to the last three rows of the column — Search,
  Settings, New chat — which survives list overflow: overflow loses rows
  nearest the foot, never the foot itself.

Sections collapse after 5 spaces and 5 side chats (the suggested starting
point, kept: at column height a larger default hides the chats section
entirely, and the budgeting code already truncates at the column height
first). The marker row is both a pointer target (RegionSectionToggle) and
a keyboard shortcut — alt+e for spaces, alt+a for side chats — toggling
to show less.

Pins (favorites): pinned spaces and chats sort to the top of their lists.
Persisted to favorites.json in the state root (atomic temp-file + rename
write, mode 0600; a missing or corrupt file loads as empty favorites and
never crashes or wipes other state). A pinned space that vanishes from the
snapshot is skipped in render but kept in the file. Affordances: p in the
Spaces panel pins the selected space, ctrl+p pins the open chat, the
per-chat menu Pin flips the same record, and the pin glyphs at row ends are
pointer regions (RegionSpacePin, RegionChatPin).

Preserved semantics: search still replaces the column body while open and
is never open by default (swarm-dv5g); esc restores the column. ctrl+b
column collapse now downgrades the full column to the nav+foot mini column
instead of removing it outright (the single-column descendant of "chats
away, rail kept"), and never fights the section folds. Narrow terminals
keep a mini column below the full threshold and no column below the rail
threshold; the conversation is never zero-width at any width tested. The
relay tick also runs while the launch column shows spaces, so the snapshot
the column draws stays fresh without opening a panel.

One adjacent fix: wizardNotice wraps at pane width − 4, not − 2. The frame
prefixes slot rows twice; at the old width the re-wrap cascaded words past
the 3-row slot cap and dropped the notice tail (e.g. "closes by 09:04 UTC
on its own" was clipped). The wider single column widened the wizard pane
enough to expose it. A test that only passed because the sentence was
truncated now passes because the sentence survives.

### Why this shape

- One columnPane layout pass produces both the frame and its hit rows
  (the existing swarm-7x2p pattern), so a click can never point at a row
  the frame is not drawing.
- Favorites live in their own small JSON file rather than inside the chats
  index: spaces are not chats, and one record must track both.
- Pinned-first ordering is applied at render from the favorites record, so
  an unpin takes effect immediately and a missing pinned slug is harmless.

### Rejected alternatives

- A Spaces rail icon only — fixes discoverability but not the brief: Tom
  asked for the app's single column, and a rail icon still leaves the
  spaces list one keypress away instead of listed at launch.
- Folding favorites into the chats index file — couples two lifecycles;
  a corrupt index would then also cost every pin.
- Keep Search in the nav — the brief fixes Search in the static foot;
  the old nav row duplicated the foot row.

### Tested against

- go test ./internal/ui/ — green (new column_test.go: single-column order,
  gap sentence naming the relay dir, pinned-first for spaces and chats,
  persistence across models and corrupt-file tolerance, section
  collapse/expand, static foot under overflow, search-replaces-body and
  esc restore, narrow widths never zero-width conversation, pin keys,
  layout thresholds; deliberate updates in shell_test.go layout thresholds
  and mouse_test.go region geometry for the one-column hit map;
  surfaces_shell_test.go reads the Devices panel flattened).
- go test . -run TestTerminalSingleColumnShowsSpaces — green: the real
  binary on a pty in mock Link against a verified relay fixture
  (MUSE_RELAY_DIR, hashes matching the bytes on disk so relay.Load
  verifies, never drops), judged on the settled screen at launch age.
  Mock every time; this is not a live-Link or on-device result.
- go vet ./... in muse-tui — green.

Deliberate golden changes (all regenerated with UPDATE_GOLDEN=1 after
reviewing the drawn frames, plus the two inline goldens in shell_test.go
updated by hand): shell frames at all tiers and widths (main, resume,
search, collapsed, devices, feed-unavailable, voice — the three-pane shell
is gone), settings.golden (the four new key rows: ctrl+p, p, alt+e, alt+a),
and the wizard goldens whose notice rows now wrap at width − 4 and keep
their tail. No golden was changed to hide a failure: each differs only
where the single column, the Settings key list, or the notice wrap
legitimately redraws the frame.

### Revert cost

One commit on the muse-tui subrepo. Reverting it restores the three-pane
shell, the old rail hit map, and the old notice wrap; favorites.json
becomes an orphaned file in the state root (harmless, ignored by the old
build). No schema migrations, no muse-core changes, .gitrepo untouched.

## swarm-k0sll — surface manifest partial failures in relay panels (2026-12-16)

### Problem

Muse's relay sync (`tools/muse-relay-sync.py`, swarm-8rg89) commits each leg
independently and records a failed leg in the committed manifest as
`failures: [{leg, error}]`, carrying that surface's previous position
forward. The reader decoded only `generated_at`/`surfaces`/`dump` and
ignored unknown fields, so a stale surface looked exactly like a fresh one:
the honesty existed in the writer's record but never reached the person
reading the panel.

### Change

- `Manifest` gains a typed `Failures []ManifestFailure` (`leg` + `error`),
  normalised at load: entries trimmed, leg-less entries dropped.
  `Snapshot.Failures` carries the same list, so the panels read it only
  from a snapshot `Load` produced out of the committed manifest bytes.
- Strictness is split deliberately and pinned by test: absent/empty/null
  `failures` is none; malformed ENTRIES (wrong types, missing leg, null)
  are skipped so one bad entry neither hides the honest ones nor sinks a
  verified snapshot; a `failures` value that is not a list at all is a
  manifest type error like any other field's, and yields no snapshot.
- `ManifestFailure.String()` renders `leg: error` bounded to 200 runes
  with an ellipsis tail — a writer error string is unbounded third-party
  text and must never render verbatim.
- Rendering (`relayFailureLines`, shared `relayLines` header above the
  rows): a `⚠ partial sync — …` line naming the failed legs, then one
  `leg: error` line each. Routing is by leg: `spaces` on the Spaces
  panel, `feed` on Feed, any other leg (`push` today) on both, because
  its staleness is not confined to one surface. The block sits in the
  header rather than inside `relayFeedLines`, so the feed failure still
  renders alongside the feed's own not-synced arm — that staleness is
  the arm's explanation, not a competitor to it.

### Verification stance

Nothing here widens the trust path. Failures render only from a snapshot
the loader already accepted; there is no failures view of an unverified
or uncommitted manifest, the digest gate in `Store.Refresh` is untouched,
and spaces/feed verification is unchanged. Absent or empty failures
append no lines, so an ordinary sync draws byte-identical panels.

### Tested against

- New hermetic tests: 3 in `internal/relay` (typed trimmed decode,
  absent/empty/malformed strictness, bounded `String()`) and 4 in
  `internal/ui` (leg-routed rendering on both panels, byte-identical
  panels without failures, bounded panel line, uncommitted bytes never
  rendering while the committed failure line does).

### Revert cost

One commit on the muse-tui subrepo. Revert restores the reader that
ignores `failures`; manifests carrying the field keep working (unknown
fields were always ignored), and no state or schema changes exist to undo.
