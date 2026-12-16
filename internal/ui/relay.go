package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/relay"
)

// The relay panels read the tree Muse's sync writes to this machine (bead
// swarm-7zjr). They are a SOURCE for two surfaces that had none: Spaces and
// Feed. When no relay host is configured (every existing test, and a build
// without it) s.relay is nil and the panels draw exactly what they drew before,
// so the honest-gap sentences are not replaced by an empty relay.
//
// Three rules these panels keep:
//
//   - the sync-age line is always present and always says the age, because
//     "spaces: 46" with no age is a claim about right now that nobody checked;
//   - a file that disagrees with the manifest renders nothing new and says so;
//   - the refresh request states when this side asked and never promises a
//     timing: Muse owns when a sync runs.

// RelaySource is the shell's snapshot of the relay tree plus the two facts that
// are not in the snapshot: what this side last asked for, and what the last
// space-open actually did.
type RelaySource struct {
	// Dir is the receiving path, named in every never-synced sentence.
	Dir string
	// Snapshot is the verified commit, or nil before the first sync.
	Snapshot *relay.Snapshot
	// Err is why the tree could not be read, when it could not. It never
	// replaces Snapshot: a failed re-read keeps the last good view.
	Err error
	// Age is the one sync-age line.
	Age relay.SyncAge
	// Request is the last refresh request this side wrote, if any.
	Request *relay.RefreshRequest
	// RequestErr is a request file that exists but could not be read.
	RequestErr error
	// Answered is whether the snapshot was generated after the request.
	Answered bool
	// LastOpen is the most recent open attempt, for the footer's one line.
	LastOpen *relay.OpenResult
	// Now is the clock this source was built at.
	Now time.Time
}

// RelayHost is the machinery behind the panels: the store (which enforces the
// manifest commit point), the local server (which verifies at request time) and
// the opener (which splits the pane). It is built once by the shell.
type RelayHost struct {
	StateDir string
	Store    *relay.Store

	server   *relay.Server
	opener   *relay.Opener
	openErr  error
	lastPane string
}

// NewRelayHost builds the host for a state root. relayDir, when not empty,
// overrides the receiving path (MUSE_RELAY_DIR precedence is handled by
// relay.RelayDir).
func NewRelayHost(stateDir, relayDir string) *RelayHost {
	dir := relayDir
	if dir == "" {
		dir = relay.RelayDir(stateDir)
	}
	host := &RelayHost{StateDir: stateDir, Store: relay.NewStore(dir)}
	host.opener = &relay.Opener{}
	return host
}

// Dir is the receiving path this host reads.
func (h *RelayHost) Dir() string { return h.Store.Dir() }

// Refresh reads the current commit and folds it into a panel source. It is
// cheap when nothing changed: the store only opens space files when the
// manifest's digest moves.
func (h *RelayHost) Refresh(now time.Time) *RelaySource {
	snap, _, err := h.Store.Refresh(now)
	src := &RelaySource{
		Dir:      h.Dir(),
		Snapshot: snap,
		Err:      err,
		Now:      now,
	}
	src.Age = relay.DescribeAge(h.Dir(), snap != nil, generatedAt(snap), now)
	if req, ok, rerr := relay.ReadRefreshRequest(h.StateDir); ok {
		src.Request = &req
		src.RequestErr = rerr
		src.Answered = relay.Answered(snap, req)
	}
	if snap != nil {
		h.ensureServer(snap)
	} else if err != nil && err != relay.ErrNoManifest {
		h.openErr = err
	}
	return src
}

func generatedAt(snap *relay.Snapshot) time.Time {
	if snap == nil {
		return time.Time{}
	}
	return snap.GeneratedAt
}

// ensureServer starts the local server on the first verified snapshot and
// follows manifest swaps afterwards.
func (h *RelayHost) ensureServer(snap *relay.Snapshot) {
	if snap == nil {
		return
	}
	if h.server == nil {
		srv, err := relay.NewServer(snap)
		if err != nil {
			h.openErr = err
			return
		}
		h.server = srv
	} else {
		h.server.SetSnapshot(snap)
	}
	h.opener.Server = h.server
}

// ServerPort is the port the page server is on, or 0.
func (h *RelayHost) ServerPort() int {
	if h.server == nil {
		return 0
	}
	return h.server.Port()
}

// Close ends the last opened pane, if any, and stops the server. Closing
// the pane is the teardown: herdr owns its process tree, so this app never
// signals a pixel process by name.
func (h *RelayHost) Close() {
	if h.lastPane != "" {
		if h.opener != nil {
			_ = h.opener.Close(h.lastPane)
		}
		h.lastPane = ""
	}
	if h.server != nil {
		_ = h.server.Close()
	}
}

// Request writes the refresh request, then re-reads. It never reports that a
// sync is running: it reports that this side asked.
func (h *RelayHost) Request(now time.Time) (*RelaySource, error) {
	req, err := relay.WriteRefreshRequest(h.StateDir, now)
	if err != nil {
		return h.Refresh(now), err
	}
	src := h.Refresh(now)
	src.Request = &req
	src.Answered = relay.Answered(src.Snapshot, req)
	return src, nil
}

// Open opens a verified space. It returns the source too, so one message can
// update both the note and the age.
func (h *RelayHost) Open(slug string, now time.Time) (*RelaySource, error) {
	src := h.Refresh(now)
	if h.server == nil {
		if h.openErr != nil {
			return src, h.openErr
		}
		return src, fmt.Errorf("no verified snapshot to serve yet")
	}
	res, err := h.opener.Open(slug)
	if err == nil && res.PaneID != "" {
		if h.lastPane != "" && h.lastPane != res.PaneID && h.opener != nil {
			_ = h.opener.Close(h.lastPane)
		}
		h.lastPane = res.PaneID
	}
	src.LastOpen = &res
	return src, err
}

// SetRelayHost gives the shell the relay machinery and takes the first read, so
// the panels have an age line before anyone opens them.
func (m *Model) SetRelayHost(h *RelayHost) {
	m.relayHost = h
	if h == nil || m.surfaces == nil {
		return
	}
	m.relay = h.Refresh(m.now())
	m.surfaces.SetRelay(m.relay)
}

// RelayHost is exposed for the shell's close path.
func (m *Model) RelayHost() *RelayHost { return m.relayHost }

// SetRelay hands the panels the relay view. Passing nil restores the previous
// gap sentences exactly.
func (s *Surfaces) SetRelay(src *RelaySource) {
	s.relay = src
	if src == nil || src.Snapshot == nil {
		s.relaySel = 0
		return
	}
	n := len(src.Snapshot.Spaces)
	if n == 0 {
		s.relaySel = 0
		return
	}
	if s.relaySel >= n {
		s.relaySel = n - 1
	}
	if s.relaySel < 0 {
		s.relaySel = 0
	}
}

// RelaySelection is the slug the panels would open with 'o'.
func (s *Surfaces) RelaySelection() (string, bool) {
	if s.relay == nil || s.relay.Snapshot == nil || len(s.relay.Snapshot.Spaces) == 0 {
		return "", false
	}
	if s.relaySel < 0 || s.relaySel >= len(s.relay.Snapshot.Spaces) {
		return "", false
	}
	return s.relay.Snapshot.Spaces[s.relaySel].Slug, true
}

// MoveRelaySelection moves the row selector, wrapping at both ends so a stuck
// key never parks past the last space.
func (s *Surfaces) MoveRelaySelection(delta int) bool {
	if s.relay == nil || s.relay.Snapshot == nil || len(s.relay.Snapshot.Spaces) == 0 {
		return false
	}
	n := len(s.relay.Snapshot.Spaces)
	s.relaySel = (s.relaySel + delta + n) % n
	return true
}

// relaySurface reports whether id has a relay panel.
func relaySurface(id SurfaceID) bool { return id == SurfaceSpaces || id == SurfaceFeed }

// relayLines is the relay body for Spaces and Feed.
func (s *Surfaces) relayLines(sf surface) []panelLine {
	src := s.relay
	lines := []panelLine{{text: "", style: muted}}

	// The age line is unconditional: it is the one fact that decides whether
	// anything below it is current.
	style := muted
	if src.Age.State == relay.AgeStale || src.Age.State == relay.AgeNever {
		style = warnStyle
	}
	lines = append(lines, panelLine{text: src.Age.Line, style: style})
	if src.Err != nil && src.Err != relay.ErrNoManifest {
		lines = append(lines, panelLine{text: "the relay tree could not be read: " + src.Err.Error(), style: warnStyle})
	}
	// The partial-failure block sits with the other header facts, above
	// the rows and above the feed's own not-synced arm (drawn later by
	// relayFeedLines): when the feed leg failed, "not synced yet" is
	// only half the sentence — this names the leg and its error. It
	// renders only from a verified snapshot (relayFailureLines guards),
	// and appends nothing when the manifest lists no failures, so an
	// ordinary sync draws byte-identical panels (swarm-k0sll).
	lines = append(lines, s.relayFailureLines(sf)...)
	lines = append(lines, panelLine{text: "from " + src.Dir, style: muted})
	// The request line sits ABOVE the rows, not below them: 46 spaces push a
	// footer out of the frame, and "when did we last ask Muse" must not be the
	// one line a long list hides.
	if note := s.relayRequestLine(); note != "" {
		lines = append(lines, panelLine{text: note, style: muted})
	}
	// The open note also sits above the list: it names a pane or a URL the
	// reader just asked for, and a 46-row list must not push it out of frame.
	if src.LastOpen != nil && src.LastOpen.Note != "" {
		lines = append(lines, panelLine{text: src.LastOpen.Note, style: muted})
	}

	if sf.id == SurfaceSpaces {
		lines = append(lines, s.relaySpaceLines()...)
	} else {
		lines = append(lines, s.relayFeedLines()...)
	}
	return s.clampRelay(lines)
}

// relayFailureLines renders the committed manifest's partial failures
// for this panel (swarm-k0sll). Leg routing: "spaces" names itself on
// the Spaces panel, "feed" on Feed, and any other leg ("push", or one
// this build does not know) on both relay panels, because that leg's
// staleness is not confined to one surface. The block is empty when
// the snapshot lists no failures for this panel — including when there
// is no snapshot at all, so nothing here can render from unverified
// or uncommitted bytes. Failure text is bounded by
// ManifestFailure.String; long lines then wrap at panel width like
// every other panel line.
func (s *Surfaces) relayFailureLines(sf surface) []panelLine {
	src := s.relay
	if src == nil || src.Snapshot == nil || len(src.Snapshot.Failures) == 0 {
		return nil
	}
	var relevant []relay.ManifestFailure
	var legs []string
	seen := map[string]bool{}
	for _, f := range src.Snapshot.Failures {
		show := false
		switch {
		case f.Leg == "spaces":
			show = sf.id == SurfaceSpaces
		case f.Leg == "feed":
			show = sf.id == SurfaceFeed
		default:
			show = true
		}
		if !show {
			continue
		}
		relevant = append(relevant, f)
		if !seen[f.Leg] {
			seen[f.Leg] = true
			legs = append(legs, f.Leg)
		}
	}
	if len(relevant) == 0 {
		return nil
	}
	lines := []panelLine{{text: fmt.Sprintf("⚠ partial sync — the last sync reported failure(s) for: %s", strings.Join(legs, ", ")), style: warnStyle}}
	for _, f := range relevant {
		if line := f.String(); line != "" {
			lines = append(lines, panelLine{text: "  " + line, style: warnStyle})
		}
	}
	return lines
}

// clampRelay keeps a relay panel inside its frame without touching any other
// panel: the Devices and Settings panels have their own fitted layouts, and an
// earlier version of this clamp lived in View and clipped their golden frames.
// The footer is drawn separately by View, so clamping the body is what
// guarantees the way out and the panel's own keys survive a long list.
func (s *Surfaces) clampRelay(lines []panelLine) []panelLine {
	room := s.height - 10
	if room < 4 {
		room = 4
	}
	if len(lines) <= room {
		return lines
	}
	kept := append([]panelLine{}, lines[:room-1]...)
	return append(kept, panelLine{text: fmt.Sprintf("… %d more line(s) below · the panel is clamped to the frame", len(lines)-(room-1)), style: muted})
}

func (s *Surfaces) relaySpaceLines() []panelLine {
	src := s.relay
	snap := src.Snapshot
	if snap == nil {
		return []panelLine{
			{text: "", style: muted},
			{text: "Nothing is drawn here: no manifest has landed, so there is no list of spaces to draw.", style: muted},
			{text: "Muse's sync writes manifest.json last, and that file is the commit point.", style: muted},
		}
	}
	lines := []panelLine{{text: "", style: muted}}
	total := int64(0)
	for _, sp := range snap.Spaces {
		for _, f := range sp.Files {
			total += f.Bytes
		}
	}
	lines = append(lines, panelLine{
		text: fmt.Sprintf("%d space(s) verified · %s · manifest %s",
			len(snap.Spaces), relay.BytesLine(total), shortDigest(snap.Digest)),
		style: muted,
	})
	if len(snap.Dropped) > 0 {
		lines = append(lines, panelLine{
			text:  fmt.Sprintf("⚠ %d file(s) in %d space(s) disagree with the manifest and are not rendered", len(snap.Dropped), countSlugs(snap.Dropped)),
			style: warnStyle,
		})
		for i, p := range snap.Dropped {
			if i >= 3 {
				lines = append(lines, panelLine{text: fmt.Sprintf("  … and %d more", len(snap.Dropped)-3), style: muted})
				break
			}
			lines = append(lines, panelLine{text: "  " + p.String(), style: warnStyle})
		}
	}
	if snap.NoDump != "" {
		lines = append(lines, panelLine{text: snap.NoDump, style: muted})
	}
	lines = append(lines, panelLine{text: "", style: muted})
	// The list is windowed to the frame. A panel that draws all 46 rows is a
	// panel whose own counters, request line and key hints scroll away, and the
	// reader cannot tell a truncated list from a complete one. The window is
	// counted out loud at both ends.
	limit := s.relayRowLimit()
	start := 0
	if len(snap.Spaces) > limit {
		start = s.relaySel - limit/2
		if start < 0 {
			start = 0
		}
		if start+limit > len(snap.Spaces) {
			start = len(snap.Spaces) - limit
		}
	}
	if start > 0 {
		lines = append(lines, panelLine{text: fmt.Sprintf("  … %d above · j/k moves", start), style: muted})
	}
	for i := start; i < start+limit && i < len(snap.Spaces); i++ {
		sp := snap.Spaces[i]
		marker := "  "
		if i == s.relaySel {
			marker = "› "
		}
		meta := "updated " + shortDate(sp.UpdatedAt)
		if sp.Kind == "web_fullstack" {
			meta += " · static shell only: its server layer (actions/app.db) is not carried by the sync"
		}
		if !sp.HasIcon() {
			meta += " · no icon"
		}
		lines = append(lines, panelLine{text: marker + sp.Title, style: rowStyle})
		lines = append(lines, panelLine{text: "  " + meta, style: muted})
	}
	if rest := len(snap.Spaces) - (start + limit); rest > 0 {
		lines = append(lines, panelLine{text: fmt.Sprintf("  … %d more · j/k moves", rest), style: muted})
	}
	return lines
}

// relayRowLimit is how many space rows fit, leaving room for the header, the
// counters, the request line and the key hints.
//
// A space costs TWO drawn lines (title and its meta), which is the arithmetic
// that made the first version overflow a 45-row pane while claiming to window:
// counting rows as lines drew 62 lines into 38. The limit is therefore in
// spaces, computed from lines, and it never reports fewer than three.
func (s *Surfaces) relayRowLimit() int {
	available := s.height - 22 // header, counters, age, request, dump note, footer
	if available < 6 {
		available = 6
	}
	limit := available / 2
	if limit < 3 {
		limit = 3
	}
	return limit
}

func (s *Surfaces) relayFeedLines() []panelLine {
	src := s.relay
	snap := src.Snapshot
	if snap == nil {
		return []panelLine{
			{text: "", style: muted},
			{text: "Nothing is drawn here: no sync has landed, so there is no feed to draw.", style: muted},
		}
	}
	if snap.FeedProblem != "" {
		return []panelLine{
			{text: "", style: muted},
			{text: "⚠ not synced yet", style: warnStyle},
			{text: snap.FeedProblem, style: warnStyle},
			{text: "", style: muted},
			{text: "No rows are drawn: an empty feed panel would look like a feed with no items, which is a different claim.", style: muted},
		}
	}
	feed := snap.Feed
	if feed == nil {
		return []panelLine{{text: "", style: muted}, {text: "⚠ not synced yet", style: warnStyle}}
	}
	lines := []panelLine{{text: "", style: muted}}
	if feed.Unshaped {
		return append(lines,
			panelLine{text: fmt.Sprintf("feed.json verified (%d items recorded, %s) but its item shape is not one this build knows", feed.Count, relay.BytesLine(feed.Bytes)), style: warnStyle},
			panelLine{text: "Count reported, no rows invented: the item shape is not in the contract yet.", style: muted},
		)
	}
	lines = append(lines, panelLine{
		text:  fmt.Sprintf("%d item(s) · feed.json %s", len(feed.Items), relay.BytesLine(feed.Bytes)),
		style: muted,
	})
	lines = append(lines, panelLine{text: "", style: muted})
	if len(feed.Days) > 0 {
		for _, day := range feed.Days {
			if heading := day.Heading(); heading != "" {
				lines = append(lines, panelLine{text: heading, style: muted})
			}
			for _, u := range day.Units {
				var metaParts []string
				if u.Kicker != "" {
					metaParts = append(metaParts, u.Kicker)
				}
				if u.Category != "" {
					metaParts = append(metaParts, u.Category)
				}
				if u.HasAttachment {
					metaParts = append(metaParts, "[attachment: "+u.Attachment+"]")
				}
				if len(metaParts) > 0 {
					lines = append(lines, panelLine{text: "  " + strings.Join(metaParts, " · "), style: muted})
				}
				lines = append(lines, panelLine{text: "• " + u.Title, style: rowStyle})
				if u.Body != "" {
					lines = append(lines, panelLine{text: "  " + u.Body, style: muted})
				}
				if u.WhyShown != "" {
					lines = append(lines, panelLine{text: "  why shown: " + u.WhyShown, style: muted})
				}
				if len(u.Stats) > 0 {
					parts := make([]string, 0, len(u.Stats))
					for _, st := range u.Stats {
						parts = append(parts, st.Label+": "+st.Value)
					}
					lines = append(lines, panelLine{text: "  stats: " + strings.Join(parts, " · "), style: muted})
				}
			}
		}
		return lines
	}
	for _, it := range feed.Items {
		if it.Meta != "" {
			lines = append(lines, panelLine{text: it.Meta, style: muted})
		}
		lines = append(lines, panelLine{text: "• " + it.Title, style: rowStyle})
		if it.Body != "" {
			lines = append(lines, panelLine{text: "  " + it.Body, style: muted})
		}
	}
	return lines
}

// relayRequestLine states what this side asked for and nothing more. Whether
// Muse acts on demand or at its next run is Muse's decision and unconfirmed, so
// the line never says "syncing", "queued" or "soon".
func (s *Surfaces) relayRequestLine() string {
	src := s.relay
	if src.RequestErr != nil {
		return "refresh request is unreadable: " + src.RequestErr.Error()
	}
	if src.Request == nil {
		return ""
	}
	when := src.Request.RequestedAt.UTC().Format("2006-01-02 15:04Z")
	if src.Answered {
		return "refresh requested " + when + " — Muse has synced since"
	}
	return "refresh requested " + when + " — Muse has not synced since (a sync happens when Muse runs it, not when this is written)"
}

func (s *Surfaces) relayFooter(sf surface) string {
	if !relaySurface(sf.id) || s.relay == nil {
		return ""
	}
	switch sf.id {
	case SurfaceSpaces:
		return "j/k select · o opens the selected space · r requests a sync"
	case SurfaceFeed:
		return "r requests a sync"
	}
	return ""
}

// handleRelayKey is the shell's hook for the keys these panels own. It is
// checked before the rail keys so a bare letter works while a panel holds the
// pane, and it never runs while no relay panel is open.
func (m *Model) handleRelayKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.surfaces == nil || m.relayHost == nil || m.relay == nil {
		return false, nil
	}
	id := m.surfaces.Current()
	if !relaySurface(id) {
		return false, nil
	}
	if msg.Type != tea.KeyRunes || len(msg.Runes) != 1 || msg.Alt {
		return false, nil
	}
	switch msg.Runes[0] {
	case 'j':
		surfaces := m.surfaces
		surfaces.MoveRelaySelection(1)
		return true, nil
	case 'k':
		surfaces := m.surfaces
		surfaces.MoveRelaySelection(-1)
		return true, nil
	case 'p':
		// Pin the selected space (swarm-pkutq): spaces only, pinned first in
		// the column, persisted to favorites.json.
		if id == SurfaceSpaces {
			if slug, ok := m.surfaces.RelaySelection(); ok {
				m.toggleSpacePin(slug)
				m.render()
			}
			return true, nil
		}
		return false, nil
	case 'o':
		if id == SurfaceSpaces {
			// fallthrough to open below
		}
		slug, ok := m.surfaces.RelaySelection()
		if !ok {
			return true, nil
		}
		now := m.now()
		return true, func() tea.Msg {
			src, err := m.relayHost.Open(slug, now)
			return relayOpenedMsg{src: src, err: err, slug: slug}
		}
	case 'r':
		now := m.now()
		return true, func() tea.Msg {
			src, err := m.relayHost.Request(now)
			return relayReadyMsg{src: src, err: err}
		}
	}
	return false, nil
}

// openFailureNote is the one line a failed open leaves: the space, the reason,
// and never a pane it did not get.
func openFailureNote(slug string, err error) *relay.OpenResult {
	return &relay.OpenResult{How: "url", Note: slug + ": " + err.Error()}
}

// relayReadyMsg is a fresh read of the tree.
type relayReadyMsg struct {
	src *RelaySource
	err error
}

// relayOpenedMsg is the result of an open attempt.
type relayOpenedMsg struct {
	src  *RelaySource
	err  error
	slug string
}

func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

func shortDate(iso string) string {
	if len(iso) >= 10 {
		return iso[:10]
	}
	if iso == "" {
		return "unknown"
	}
	return iso
}

func countSlugs(problems []relay.Problem) int {
	seen := map[string]bool{}
	for _, p := range problems {
		seen[p.Slug] = true
	}
	return len(seen)
}

// relayTickMsg re-reads the tree while a relay panel is open, so a manifest
// swap is picked up without the reader doing anything. It is a separate slow
// tick from the motion engine's 100 ms one: reading a manifest is not an
// animation.
type relayTickMsg struct{}

const relayTickInterval = 5 * time.Second

func relayTick() tea.Cmd {
	return tea.Tick(relayTickInterval, func(time.Time) tea.Msg { return relayTickMsg{} })
}

// relayWanted reports whether a relay panel is open, which is when the slow
// tick is worth running.
func (m Model) relayWanted() bool {
	if m.relayHost == nil {
		return false
	}
	if m.surfaces != nil && relaySurface(m.surfaces.Current()) {
		return true
	}
	// The single column lists spaces at launch (swarm-pkutq), so the snapshot
	// behind it must stay fresh even with no panel open.
	return m.columnShowsSpaces()
}

// Strings is here so a caller can assert the key hints without reaching into
// the panel internals.
func relayKeyHints() string {
	return strings.Join([]string{"j/k select", "o open", "r request"}, " · ")
}
