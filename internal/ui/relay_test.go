package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/relay"
)

// uiRelayFixture writes a tree in the SHIPPED manifest shape: per-file hashes
// under files{}, surfaces.feed null, no dump block. A fixture built to the
// contract's prose would exercise a document Muse does not write.
func uiRelayFixture(t *testing.T, spaces map[string]map[string][]byte, generatedAt string, feedJSON []byte) (dir string, feedEntry *relay.FeedEntry) {
	t.Helper()
	dir = t.TempDir()
	var entries []relay.SpaceEntry
	for slug, files := range spaces {
		spaceDir := filepath.Join(dir, relay.SpacesDir, slug)
		if err := os.MkdirAll(spaceDir, 0o755); err != nil {
			t.Fatal(err)
		}
		entry := relay.SpaceEntry{Slug: slug, Title: strings.ToUpper(slug[:1]) + slug[1:], UpdatedAt: "2026-11-29T01:50:46Z", Files: map[string]relay.FileEntry{}}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(spaceDir, name), body, 0o644); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(body)
			entry.Files[name] = relay.FileEntry{Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
			entry.Bytes += int64(len(body))
		}
		entries = append(entries, entry)
	}
	for i := 1; i < len(entries); i++ {
		for j := i; j > 0 && entries[j].Slug < entries[j-1].Slug; j-- {
			entries[j], entries[j-1] = entries[j-1], entries[j]
		}
	}
	if feedJSON != nil {
		if err := os.WriteFile(filepath.Join(dir, relay.FeedName), feedJSON, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(feedJSON)
		feedEntry = &relay.FeedEntry{Count: 2, SHA256: hex.EncodeToString(sum[:])}
	}
	m := relay.Manifest{GeneratedAt: generatedAt, Surfaces: relay.Surfaces{Spaces: entries, Feed: feedEntry}}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, relay.ManifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, feedEntry
}

func standardUISpace() map[string][]byte {
	return map[string][]byte{
		relay.IndexFile: []byte("<!doctype html><p>hello</p>"),
		relay.SpaceFile: []byte("{}"),
		relay.IconFile:  []byte("RIFF"),
	}
}

func relayText(lines []panelLine) string {
	var b strings.Builder
	for _, ln := range lines {
		b.WriteString(ln.text)
		b.WriteString("\n")
	}
	return b.String()
}

// The Spaces panel: age line, verified count, rows, and the selector.
func TestSpacesPanelFromSyncedTree(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{
		"affiliate-marketing-gaps": standardUISpace(),
		"agent-hub":                standardUISpace(),
	}, "2026-12-09T08:19:43Z", nil)

	state := t.TempDir()
	host := NewRelayHost(state, dir)
	now := time.Date(2026, 12, 9, 8, 31, 43, 0, time.UTC)
	src := host.Refresh(now)
	if src.Snapshot == nil {
		t.Fatalf("no snapshot: %v", src.Err)
	}

	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	s.SetRelay(src)
	body := relayText(s.relayLines(surfaceByID(SurfaceSpaces)))

	for _, want := range []string{
		"synced 12m ago · 2026-12-09 08:19Z",
		"2 space(s) verified",
		"Affiliate-marketing-gaps",
		"Agent-hub",
		"from " + dir,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("spaces panel missing %q in:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "› ") {
		t.Errorf("no row selector drawn:\n%s", body)
	}
	if !strings.Contains(body, "no dump record") {
		t.Errorf("spaces panel does not state the missing dump block:\n%s", body)
	}
}

// The Feed panel degrades honestly: no feed.json means "not synced yet", never
// an empty list of items.
func TestFeedPanelDegradesHonestly(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"a": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	s.SetRelay(src)

	if !src.Snapshot.FeedPresent {
		t.Error("fixture manifest marshals an explicit null feed: FeedPresent must be true")
	}
	body := relayText(s.relayLines(surfaceByID(SurfaceFeed)))
	for _, want := range []string{"⚠ not synced yet", "Muse's feed read leg is deferred", "an empty feed panel would look like a feed with no items"} {
		if !strings.Contains(body, want) {
			t.Errorf("feed panel missing %q in:\n%s", want, body)
		}
	}
	if s.State(SurfaceFeed) == PanelReady {
		t.Error("feed panel reports ready with no feed source")
	}
}

// The Feed panel renders once a verified feed.json lands.
func TestFeedPanelFromSyncedJSON(t *testing.T) {
	feed := []byte("{\"items\":[{\"title\":\"First idea\",\"body\":\"A thing worth doing\",\"created_at\":\"2026-12-09T08:00:00Z\"},{\"title\":\"Second\",\"summary\":\"Another\"}]}")
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"a": standardUISpace()}, "2026-12-09T08:19:43Z", feed)
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	s.SetRelay(src)

	body := relayText(s.relayLines(surfaceByID(SurfaceFeed)))
	for _, want := range []string{"2 item(s)", "First idea", "A thing worth doing", "Second", "Another"} {
		if !strings.Contains(body, want) {
			t.Errorf("feed panel missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "not synced yet") {
		t.Errorf("a verified feed still reads as not synced:\n%s", body)
	}
}

// Never synced, and stale, are different sentences and both are honest.
func TestSyncAgePanelStates(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "relay")
	host := NewRelayHost(state, dir)

	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	if src.Age.State != relay.AgeNever {
		t.Fatalf("state = %q, want never", src.Age.State)
	}
	if !strings.Contains(src.Age.Line, "never synced — no relay tree at "+dir) {
		t.Fatalf("never line = %q", src.Age.Line)
	}
	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	s.SetRelay(src)
	if body := relayText(s.relayLines(surfaceByID(SurfaceSpaces))); !strings.Contains(body, "never synced") || !strings.Contains(body, "no manifest has landed") {
		t.Fatalf("never panel = %q", body)
	}

	fixture, _ := uiRelayFixture(t, map[string]map[string][]byte{"a": standardUISpace()}, "2026-12-06T08:19:43Z", nil)
	staleHost := NewRelayHost(t.TempDir(), fixture)
	stale := staleHost.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	if stale.Age.State != relay.AgeStale {
		t.Fatalf("state = %q, want stale", stale.Age.State)
	}
	for _, want := range []string{"last sync 3d ago", "stale", "2026-12-06 08:19Z"} {
		if !strings.Contains(stale.Age.Line, want) {
			t.Errorf("stale line missing %q: %q", want, stale.Age.Line)
		}
	}
}

// The refresh request: written, shown with its time, and never claimed as a
// sync in progress.
func TestRefreshRequestIsWrittenAndShown(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"a": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	state := t.TempDir()
	host := NewRelayHost(state, dir)
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)
	src, err := host.Request(now)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(state, relay.RefreshRequestName))
	if err != nil {
		t.Fatalf("request file: %v", err)
	}
	if want := "requested 2026-12-09T10:30:00Z by muse-tui"; strings.TrimSpace(string(raw)) != want {
		t.Fatalf("request content = %q, want %q", strings.TrimSpace(string(raw)), want)
	}
	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	s.SetRelay(src)
	body := relayText(s.relayLines(surfaceByID(SurfaceSpaces)))
	if !strings.Contains(body, "refresh requested 2026-12-09 10:30Z — Muse has not synced since") {
		t.Errorf("request line wrong:\n%s", body)
	}
	for _, forbidden := range []string{"syncing", "in progress", "queued", "soon"} {
		if strings.Contains(strings.ToLower(body), forbidden) {
			t.Errorf("panel claims %q about a sync it does not control:\n%s", forbidden, body)
		}
	}
}

// A space whose file disagrees with the manifest is named as not rendered, and
// the row is not drawn.
func TestDroppedSpaceIsNamedNotDrawn(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"bad": standardUISpace(), "good": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	// Same length, different bytes: the drop must come from the HASH arm, not
	// from a size arm that would pass for the wrong reason.
	if err := os.WriteFile(filepath.Join(dir, relay.SpacesDir, "bad", relay.IndexFile), []byte("<!doctype html><p>HELLO</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	if len(src.Snapshot.Spaces) != 1 {
		t.Fatalf("verified spaces = %d, want 1", len(src.Snapshot.Spaces))
	}
	s := NewSurfaces(96, 40, SessionFacts{}, nil)
	s.SetRelay(src)
	body := relayText(s.relayLines(surfaceByID(SurfaceSpaces)))
	if !strings.Contains(body, "1 file(s) in 1 space(s) disagree with the manifest and are not rendered") {
		t.Errorf("drop not stated:\n%s", body)
	}
	if !strings.Contains(body, "bad/index.html") || !strings.Contains(body, "sha256") {
		t.Errorf("drop reason not named:\n%s", body)
	}
	if slug, ok := s.RelaySelection(); !ok || slug != "good" {
		t.Errorf("selection = %q,%v, want only the verified space", slug, ok)
	}
}

// With no relay configured, the panels keep their pre-relay sentences exactly:
// a build without a relay must not silently gain an empty source.
func TestNoRelayKeepsTheGapSentences(t *testing.T) {
	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	if got := s.State(SurfaceSpaces); got != PanelUnavailable {
		t.Fatalf("spaces state without relay = %v, want unavailable", got)
	}
	if !strings.Contains(s.gapLineTextForTest(SurfaceSpaces), "Link has no spaces method") {
		t.Fatalf("spaces gap sentence changed: %q", s.gapLineTextForTest(SurfaceSpaces))
	}
}

// gapLineTextForTest renders a surface's gap lines through the same path the
// panel uses, so the assertion is about the drawn sentence.
func (s *Surfaces) gapLineTextForTest(id SurfaceID) string {
	sf := surfaceByID(id)
	return relayText(s.gapLines(sf))
}

// relayPatchManifest rewrites a fixture manifest in place through a map, so a
// test can state a manifest fact the fixture builder cannot (a missing feed
// key, a populated kind) without widening the builder for every caller.
func relayPatchManifest(t *testing.T, dir string, mutate func(map[string]any)) {
	t.Helper()
	path := filepath.Join(dir, relay.ManifestName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	mutate(doc)
	raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Feed absent-key arm: the current sync omits surfaces.feed entirely. The
// panel must say that, not the older explicit-null sentence.
func TestFeedPanelAbsentKeyDegradesHonestly(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"a": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	relayPatchManifest(t, dir, func(doc map[string]any) {
		delete(doc["surfaces"].(map[string]any), "feed")
	})
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	if src.Snapshot == nil {
		t.Fatalf("no snapshot: %v", src.Err)
	}
	if src.Snapshot.FeedPresent {
		t.Error("manifest without a feed key reported FeedPresent")
	}
	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	s.SetRelay(src)
	body := relayText(s.relayLines(surfaceByID(SurfaceFeed)))
	for _, want := range []string{"⚠ not synced yet", "has no feed key", "an empty feed panel would look like a feed with no items"} {
		if !strings.Contains(body, want) {
			t.Errorf("absent-key feed panel missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "surfaces.feed is null") {
		t.Errorf("absent-key manifest still reads as an explicit null:\n%s", body)
	}
	if s.State(SurfaceFeed) == PanelReady {
		t.Error("feed panel reports ready with no feed key")
	}
}

// Manifest kind arm (B): the live sync carries kind null on every space, so
// the marking is proved from a fixture manifest carrying kind, and the null
// case is proved to mark nothing. The real tree is never written.
func TestSpacesPanelWebFullstackMarking(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{
		"a-fullstack": standardUISpace(),
		"b-static":    standardUISpace(),
	}, "2026-12-09T08:19:43Z", nil)
	relayPatchManifest(t, dir, func(doc map[string]any) {
		for _, sp := range doc["surfaces"].(map[string]any)["spaces"].([]any) {
			m := sp.(map[string]any)
			if m["slug"] == "a-fullstack" {
				m["kind"] = "web_fullstack"
			}
		}
	})
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	if src.Snapshot == nil {
		t.Fatalf("no snapshot: %v", src.Err)
	}
	kinds := map[string]string{}
	for _, sp := range src.Snapshot.Spaces {
		kinds[sp.Slug] = sp.Kind
	}
	if kinds["a-fullstack"] != "web_fullstack" || kinds["b-static"] != "" {
		t.Fatalf("snapshot kinds = %v, want a-fullstack marked and b-static unmarked", kinds)
	}
	s := NewSurfaces(96, 40, SessionFacts{}, nil)
	s.SetRelay(src)
	body := relayText(s.relayLines(surfaceByID(SurfaceSpaces)))
	if n := strings.Count(body, "static shell only"); n != 1 {
		t.Errorf("static-shell sentence appears %d times, want exactly 1:\n%s", n, body)
	}
	for _, want := range []string{"actions/app.db", "A-fullstack", "B-static"} {
		if !strings.Contains(body, want) {
			t.Errorf("kind panel missing %q in:\n%s", want, body)
		}
	}

	// Null kind degrades honestly: no marking is invented.
	plainDir, _ := uiRelayFixture(t, map[string]map[string][]byte{"b-static": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	plainHost := NewRelayHost(t.TempDir(), plainDir)
	plain := plainHost.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	ps := NewSurfaces(96, 40, SessionFacts{}, nil)
	ps.SetRelay(plain)
	plainBody := relayText(ps.relayLines(surfaceByID(SurfaceSpaces)))
	if strings.Contains(plainBody, "static shell only") {
		t.Errorf("a null kind was marked as a static shell:\n%s", plainBody)
	}
}

// Pinned arm: with a relay snapshot the sidebar block lists the verified
// snapshot's titles; without one it keeps the gap sentence (covered by
// TestPinnedSpacesIsHonest in surfaces_test.go).
func TestPinnedSpacesFromRelaySnapshot(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{
		"alpha": standardUISpace(),
		"beta":  standardUISpace(),
	}, "2026-12-09T08:19:43Z", nil)
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	s := NewSurfaces(96, 30, SessionFacts{}, nil)
	s.SetRelay(src)
	flat := flatten(strings.Join(s.PinnedSpaces(30), "\n"))
	for _, want := range []string{"Alpha", "Beta"} {
		if !strings.Contains(flat, want) {
			t.Errorf("pinned block missing %q: %q", want, flat)
		}
	}
	if strings.Contains(flat, "none pinned") {
		t.Errorf("relay-backed pinned block still claims nothing is pinned: %q", flat)
	}
}

func feedDayJSON() []byte {
	return []byte(`{"generated_at":"2026-12-12T09:18:17Z","days":[` +
		`{"date":"2026-12-11","label":"Friday","units":[` +
		`{"unit_id":"older-2","position":2,"kicker":"Second kicker","title":"Older second","category":"Guides","why_shown":"you asked for guides","body_md":"Older second body.","attachment":null,"stats":[{"label":"Views","value":"12"}]},` +
		`{"unit_id":"older-1","position":1,"kicker":"First kicker","title":"Older first","category":"AI","why_shown":"morning habits","body_md":"Older first body.","attachment":"hero_image","stats":null}]},` +
		`{"date":"2026-12-12","label":"Saturday morning","units":[` +
		`{"unit_id":"newest-1","position":1,"kicker":"Top story","title":"Newest first","category":"AI","why_shown":"it is Saturday","body_md":"Newest body.","attachment":null,"stats":[]}]}]}`)
}

// The shipped day document renders end to end: day headings newest-first,
// units in position order, badge only for the one attachment present.
func TestFeedPanelRendersDayDocument(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"alpha": standardUISpace()}, "2026-12-12T09:18:18Z", feedDayJSON())
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC))
	ps := NewSurfaces(110, 44, SessionFacts{}, nil)
	ps.SetRelay(src)
	if st := ps.State(SurfaceFeed); st != PanelReady {
		t.Fatalf("Feed state = %d, want PanelReady", st)
	}
	body := relayText(ps.relayLines(surfaceByID(SurfaceFeed)))
	for _, want := range []string{
		"2026-12-12 — Saturday morning", "Top story", "Newest first", "Newest body.",
		"why shown: it is Saturday",
		"2026-12-11 — Friday", "hero_image", "Older first", "Older first body.",
		"Older second", "Older second body.", "why shown: you asked for guides", "Views: 12",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("feed panel missing %q in:\n%s", want, body)
		}
	}
	if n := strings.Count(body, "[attachment:"); n != 1 {
		t.Errorf("attachment badges = %d, want exactly 1 (the hero_image unit):\n%s", n, body)
	}
	iNew := strings.Index(body, "Newest first")
	iOld := strings.Index(body, "Older first")
	iOld2 := strings.Index(body, "Older second")
	if !(0 <= iNew && iNew < iOld && iOld < iOld2) {
		t.Errorf("render order wrong (newest=%d older1=%d older2=%d):\n%s", iNew, iOld, iOld2, body)
	}
}

// A hash mismatch is its own sentence, distinct from absent/null, and
// draws zero rows: the manifest is the commit point for the feed too.
func TestFeedPanelHashMismatchDegradesHonestly(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"alpha": standardUISpace()}, "2026-12-12T09:18:18Z", feedDayJSON())
	relayPatchManifest(t, dir, func(doc map[string]any) {
		doc["surfaces"].(map[string]any)["feed"].(map[string]any)["sha256"] = strings.Repeat("cd", 32)
	})
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC))
	ps := NewSurfaces(110, 44, SessionFacts{}, nil)
	ps.SetRelay(src)
	body := relayText(ps.relayLines(surfaceByID(SurfaceFeed)))
	for _, want := range []string{"not synced yet", "does not match the manifest's sha256"} {
		if !strings.Contains(body, want) {
			t.Errorf("mismatch panel missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Newest first") || strings.Contains(body, "• ") {
		t.Errorf("mismatch panel drew rows it must not draw:\n%s", body)
	}
}

// relayPatchFailures stamps a raw failures value onto a fixture manifest.
func relayPatchFailures(t *testing.T, dir string, failures any) {
	t.Helper()
	relayPatchManifest(t, dir, func(doc map[string]any) { doc["failures"] = failures })
}

// swarm-k0sll: a committed manifest's partial failures render as a named
// line on the panel for the leg that failed (spaces -> Spaces, feed ->
// Feed); an unknown leg (push) names itself on both relay panels. The
// feed line renders even while the feed itself is in its honest
// not-synced arm, because the staleness is that arm's explanation.
func TestPanelsShowManifestFailuresByLeg(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"alpha": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	relayPatchFailures(t, dir, []any{
		map[string]any{"leg": "spaces", "error": "rsync exited 23 while staging spaces"},
		map[string]any{"leg": "feed", "error": "feed source missing"},
		map[string]any{"leg": "push", "error": "ssh reset by peer"},
	})
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	if src.Snapshot == nil {
		t.Fatalf("no snapshot: %v", src.Err)
	}
	if len(src.Snapshot.Failures) != 3 {
		t.Fatalf("snapshot failures = %+v, want all 3 committed entries", src.Snapshot.Failures)
	}
	s := NewSurfaces(110, 44, SessionFacts{}, nil)
	s.SetRelay(src)

	spacesBody := relayText(s.relayLines(surfaceByID(SurfaceSpaces)))
	for _, want := range []string{"partial sync", "spaces: rsync exited 23 while staging spaces", "push: ssh reset by peer", "Alpha"} {
		if !strings.Contains(spacesBody, want) {
			t.Errorf("spaces panel missing %q:\n%s", want, spacesBody)
		}
	}
	if strings.Contains(spacesBody, "feed source missing") {
		t.Errorf("spaces panel carries the feed leg's failure:\n%s", spacesBody)
	}

	feedBody := relayText(s.relayLines(surfaceByID(SurfaceFeed)))
	for _, want := range []string{"partial sync", "feed: feed source missing", "push: ssh reset by peer", "not synced yet"} {
		if !strings.Contains(feedBody, want) {
			t.Errorf("feed panel missing %q:\n%s", want, feedBody)
		}
	}
	if strings.Contains(feedBody, "rsync exited 23") {
		t.Errorf("feed panel carries the spaces leg's failure:\n%s", feedBody)
	}
}

// swarm-k0sll: absent and empty failures render byte-identical panels.
// The only permitted differences between the two bodies are the temp
// dir path in the "from" line and the short manifest digest (the two
// manifests legitimately hash differently), both normalised away here.
func TestPanelsUnchangedWithoutManifestFailures(t *testing.T) {
	render := func(patch bool) (string, string) {
		dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"alpha": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
		if patch {
			relayPatchFailures(t, dir, []any{})
		}
		host := NewRelayHost(t.TempDir(), dir)
		src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
		if src.Snapshot == nil {
			t.Fatalf("no snapshot: %v", src.Err)
		}
		s := NewSurfaces(96, 30, SessionFacts{}, nil)
		s.SetRelay(src)
		norm := func(body string) string {
			body = strings.ReplaceAll(body, dir, "DIR")
			if len(src.Snapshot.Digest) >= 12 {
				body = strings.ReplaceAll(body, src.Snapshot.Digest[:12], "DIGEST")
			}
			return body
		}
		return norm(relayText(s.relayLines(surfaceByID(SurfaceSpaces)))), norm(relayText(s.relayLines(surfaceByID(SurfaceFeed))))
	}
	absentSpaces, absentFeed := render(false)
	emptySpaces, emptyFeed := render(true)
	if absentSpaces != emptySpaces {
		t.Errorf("spaces panel differs absent vs empty failures:\n--- absent\n%s\n--- empty\n%s", absentSpaces, emptySpaces)
	}
	if absentFeed != emptyFeed {
		t.Errorf("feed panel differs absent vs empty failures:\n--- absent\n%s\n--- empty\n%s", absentFeed, emptyFeed)
	}
	for _, body := range []string{absentSpaces, absentFeed} {
		if strings.Contains(body, "partial sync") {
			t.Errorf("a failure line rendered with no failures:\n%s", body)
		}
	}
}

// swarm-k0sll: the failure line is bounded. A 300-rune writer error
// renders as one truncated line naming the leg, never verbatim.
func TestPanelFailureLineIsBounded(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"alpha": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	relayPatchFailures(t, dir, []any{map[string]any{"leg": "spaces", "error": strings.Repeat("x", 300)}})
	host := NewRelayHost(t.TempDir(), dir)
	src := host.Refresh(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))
	s := NewSurfaces(110, 44, SessionFacts{}, nil)
	s.SetRelay(src)
	body := relayText(s.relayLines(surfaceByID(SurfaceSpaces)))
	line := ""
	for _, ln := range strings.Split(body, "\n") {
		if strings.Contains(ln, "spaces:") {
			line = ln
		}
	}
	if line == "" {
		t.Fatalf("no spaces failure line rendered:\n%s", body)
	}
	if n := len([]rune(line)); n > 220 {
		t.Errorf("failure line is %d runes, want bounded (<=220)", n)
	}
	if !strings.Contains(line, "…") {
		t.Errorf("failure line %q... carries no truncation mark", line[:40])
	}
	if strings.Contains(body, strings.Repeat("x", 250)) {
		t.Errorf("the full 300-rune writer error rendered verbatim")
	}
}

// swarm-k0sll: failures render only from the committed manifest. Bytes
// rewritten under an unchanged manifest change nothing (the digest gate),
// and on a fresh load the disagreeing space is dropped and named — its
// uncommitted bytes never reach the panel — while the committed failure
// line still renders.
func TestUncommittedBytesNeverRenderWithFailures(t *testing.T) {
	dir, _ := uiRelayFixture(t, map[string]map[string][]byte{"badspace": standardUISpace()}, "2026-12-09T08:19:43Z", nil)
	relayPatchFailures(t, dir, []any{map[string]any{"leg": "spaces", "error": "staging exploded"}})

	store := relay.NewStore(dir)
	now := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	first, changed, err := store.Refresh(now)
	if err != nil || !changed || len(first.Spaces) != 1 {
		t.Fatalf("first Refresh: changed=%v err=%v spaces=%d", changed, err, len(first.Spaces))
	}
	if err := os.WriteFile(filepath.Join(dir, relay.SpacesDir, "badspace", relay.IndexFile), []byte("<!doctype html><p>UNCOMMITTED-MARKER</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, changed, err := store.Refresh(now.Add(time.Minute))
	if err != nil || changed || second != first {
		t.Fatalf("unchanged manifest must return the same snapshot: changed=%v err=%v same=%v", changed, err, second == first)
	}

	// Fresh load against the corrupted bytes: the space is dropped, the
	// committed failure line still renders, the marker never does.
	fresh := relay.NewStore(dir)
	snap, _, err := fresh.Refresh(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Spaces) != 0 || len(snap.Dropped) == 0 {
		t.Fatalf("fresh load spaces=%d dropped=%d, want the disagreeing space dropped", len(snap.Spaces), len(snap.Dropped))
	}
	s := NewSurfaces(110, 44, SessionFacts{}, nil)
	s.SetRelay(&RelaySource{Dir: dir, Snapshot: snap, Now: now})
	body := relayText(s.relayLines(surfaceByID(SurfaceSpaces)))
	for _, want := range []string{"partial sync", "spaces: staging exploded", "disagree with the manifest"} {
		if !strings.Contains(body, want) {
			t.Errorf("panel missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "UNCOMMITTED-MARKER") {
		t.Errorf("uncommitted bytes reached the panel:\n%s", body)
	}
	if strings.Contains(body, "› Badspace") {
		t.Errorf("the dropped space rendered as a row:\n%s", body)
	}
}
