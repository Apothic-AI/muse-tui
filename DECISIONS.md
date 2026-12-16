# Decisions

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
