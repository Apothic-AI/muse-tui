package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fixtures here mirror the REAL manifest Muse's first sync wrote: per-file
// hashes under files{}, surfaces.feed null, no dump block. A fixture built to
// the contract's prose instead would test a document nobody ships.

type fixture struct {
	t   *testing.T
	dir string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{t: t, dir: t.TempDir()}
}

func (f *fixture) writeSpace(slug string, files map[string][]byte) SpaceEntry {
	f.t.Helper()
	dir := filepath.Join(f.dir, SpacesDir, slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatalf("mkdir %s: %v", dir, err)
	}
	entry := SpaceEntry{Slug: slug, Title: strings.ToUpper(slug), UpdatedAt: "2026-11-29T01:50:46Z", Files: map[string]FileEntry{}}
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, body, 0o644); err != nil {
			f.t.Fatalf("write %s: %v", path, err)
		}
		sum := sha256.Sum256(body)
		entry.Files[name] = FileEntry{Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
		entry.Bytes += int64(len(body))
	}
	return entry
}

func (f *fixture) writeManifest(generatedAt string, spaces []SpaceEntry, feed *FeedEntry) {
	f.t.Helper()
	m := Manifest{GeneratedAt: generatedAt, Surfaces: Surfaces{Spaces: spaces, Feed: feed}}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		f.t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, ManifestName), raw, 0o644); err != nil {
		f.t.Fatalf("write manifest: %v", err)
	}
}

func standardSpace() map[string][]byte {
	return map[string][]byte{
		IndexFile: []byte("<!doctype html><title>Affiliate</title><p>hello</p>"),
		SpaceFile: []byte("{\"slug\":\"affiliate\",\"runtime\":\"static\"}"),
		IconFile:  []byte("RIFFxxxxWEBP"),
	}
}

// ARM 1: no relay directory at all is a named state, not an empty feed.
func TestNoRelayDirectoryIsNeverSynced(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	snap, err := Load(dir, time.Now())
	if err != ErrNoManifest {
		t.Fatalf("Load(absent) error = %v, want ErrNoManifest", err)
	}
	if snap != nil {
		t.Fatalf("Load(absent) returned a snapshot: %+v", snap)
	}
	age := DescribeAge(dir, false, time.Time{}, time.Now())
	if age.State != AgeNever {
		t.Fatalf("state = %q, want never", age.State)
	}
	if !strings.Contains(age.Line, "never synced") || !strings.Contains(age.Line, dir) {
		t.Fatalf("never-synced line = %q, want it to name the state and the path", age.Line)
	}
}

// ARM 2: THE COMMIT POINT. Files changing without a manifest update change
// nothing: Refresh reports no change, the snapshot's digests stay put, and the
// server refuses the new bytes.
func TestFilesWithoutManifestUpdateRenderNothingNew(t *testing.T) {
	f := newFixture(t)
	entry := f.writeSpace("affiliate", standardSpace())
	f.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{entry}, nil)

	store := NewStore(f.dir)
	now := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	first, changed, err := store.Refresh(now)
	if err != nil || !changed {
		t.Fatalf("first Refresh: changed=%v err=%v", changed, err)
	}
	if len(first.Spaces) != 1 {
		t.Fatalf("verified spaces = %d, want 1", len(first.Spaces))
	}
	committed := first.Spaces[0].Files[IndexFile]

	// A new index.html lands, the manifest does NOT.
	newBody := []byte("<!doctype html><title>Affiliate</title><p>CHANGED WITHOUT A MANIFEST</p>")
	if err := os.WriteFile(filepath.Join(f.dir, SpacesDir, "affiliate", IndexFile), newBody, 0o644); err != nil {
		t.Fatalf("rewrite index.html: %v", err)
	}

	second, changed, err := store.Refresh(now.Add(time.Minute))
	if err != nil {
		t.Fatalf("second Refresh: %v", err)
	}
	if changed {
		t.Fatal("Refresh reported a change on an unchanged manifest: the commit point is broken")
	}
	if second != first {
		t.Fatal("Refresh rebuilt the snapshot on an unchanged manifest")
	}
	if got := second.Spaces[0].Files[IndexFile]; got.SHA256 != committed.SHA256 {
		t.Fatalf("committed digest moved from %s to %s without a manifest update", committed.SHA256, got.SHA256)
	}

	// The render boundary refuses the uncommitted bytes too.
	if _, _, err := second.Verify("affiliate", IndexFile); err == nil {
		t.Fatal("the server would serve bytes the manifest never committed")
	} else if !strings.Contains(err.Error(), "not rendered") {
		t.Fatalf("refusal = %q, want it to say not rendered", err)
	}

	// Commit it properly: the manifest moves, and the new bytes become renderable.
	entry2 := f.writeSpace("affiliate", map[string][]byte{IndexFile: newBody, SpaceFile: standardSpace()[SpaceFile]})
	f.writeManifest("2026-12-09T09:05:00Z", []SpaceEntry{entry2}, nil)
	third, changed, err := store.Refresh(now.Add(2 * time.Minute))
	if err != nil || !changed {
		t.Fatalf("third Refresh: changed=%v err=%v", changed, err)
	}
	if got := third.Spaces[0].Files[IndexFile].SHA256; got == committed.SHA256 {
		t.Fatal("manifest update did not move the committed digest")
	}
	if _, _, err := third.Verify("affiliate", IndexFile); err != nil {
		t.Fatalf("committed bytes were refused: %v", err)
	}
}

// ARM 3: a manifest whose hash disagrees with the file renders NOTHING for that
// space, and says which file and why.
func TestManifestWithBadHashRendersNothing(t *testing.T) {
	f := newFixture(t)
	entry := f.writeSpace("affiliate", standardSpace())
	entry.Files[IndexFile] = FileEntry{Bytes: entry.Files[IndexFile].Bytes, SHA256: strings.Repeat("ab", 32)}
	f.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{entry}, nil)

	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Spaces) != 0 {
		t.Fatalf("verified spaces = %d, want 0: a bad hash must render nothing", len(snap.Spaces))
	}
	if len(snap.Dropped) == 0 {
		t.Fatal("the dropped space was not reported")
	}
	if !strings.Contains(snap.Dropped[0].Reason, "sha256") {
		t.Fatalf("drop reason = %q, want it to name the hash", snap.Dropped[0].Reason)
	}

	// The manifest may still list a space the tree does not fully carry: a
	// half-written space is unrenderable, and the reason says which file.
	f2 := newFixture(t)
	e2 := f2.writeSpace("half", standardSpace())
	if err := os.Remove(filepath.Join(f2.dir, SpacesDir, "half", IndexFile)); err != nil {
		t.Fatalf("remove index.html: %v", err)
	}
	f2.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{e2}, nil)
	snap2, err := Load(f2.dir, time.Now())
	if err != nil {
		t.Fatalf("Load half-written: %v", err)
	}
	if len(snap2.Spaces) != 0 {
		t.Fatalf("half-written space rendered: %+v", snap2.Spaces)
	}
	if !strings.Contains(snap2.Dropped[0].Reason, "missing on disk") {
		t.Fatalf("half-written reason = %q", snap2.Dropped[0].Reason)
	}
}

// ARM 4: a space directory the manifest does not name is invisible, and an icon
// is optional while index.html/space.json are not.
func TestManifestIsTheOnlyListOfSpaces(t *testing.T) {
	f := newFixture(t)
	named := f.writeSpace("named", standardSpace())
	// A directory with perfectly good files that the manifest never names.
	f.writeSpace("unlisted", standardSpace())
	// A space that carries its page and metadata but no icon.
	noIcon := f.writeSpace("no-icon", map[string][]byte{
		IndexFile: []byte("<p>no icon here</p>"),
		SpaceFile: []byte("{}"),
	})
	f.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{named, noIcon}, nil)

	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Spaces) != 2 {
		t.Fatalf("spaces = %d, want 2", len(snap.Spaces))
	}
	for _, sp := range snap.Spaces {
		if sp.Slug == "unlisted" {
			t.Fatal("a directory the manifest does not name was rendered")
		}
	}
	if _, ok := snap.Space("no-icon"); ok {
		if sp, _ := snap.Space("no-icon"); sp.HasIcon() {
			t.Fatal("space reported an icon it does not carry")
		}
	}
}

// ARM 5: the sync-age line, in each of its four states, said honestly.
func TestSyncAgeStates(t *testing.T) {
	dir := "/home/bitnom/.local/state/muse-for-linux/relay"
	at := time.Date(2026, 12, 9, 8, 19, 43, 0, time.UTC)
	cases := []struct {
		name  string
		now   time.Time
		want  AgeState
		parts []string
	}{
		{"fresh", at.Add(12 * time.Minute), AgeFresh, []string{"synced 12m ago", "2026-12-09 08:19Z"}},
		{"fresh-under-a-minute", at.Add(30 * time.Second), AgeFresh, []string{"synced just now ago", "08:19Z"}},
		{"aging", at.Add(9 * time.Hour), AgeAging, []string{"synced 9h ago", "last sync 2026-12-09 08:19Z"}},
		{"stale", at.Add(3*24*time.Hour + 2*time.Hour), AgeStale, []string{"last sync 3d ago", "stale", "2026-12-09 08:19Z"}},
	}
	for _, tc := range cases {
		got := DescribeAge(dir, true, at, tc.now)
		if got.State != tc.want {
			t.Errorf("%s: state = %q, want %q (line %q)", tc.name, got.State, tc.want, got.Line)
		}
		for _, part := range tc.parts {
			if !strings.Contains(got.Line, part) {
				t.Errorf("%s: line = %q, want it to contain %q", tc.name, got.Line, part)
			}
		}
	}
	// A clock behind the writer is not staleness, and it never prints a negative age.
	behind := DescribeAge(dir, true, at, at.Add(-5*time.Minute))
	// A date contains hyphens, so the check is for a NEGATIVE AGE, not for the
	// character: "synced -5m ago" is the shape that must never be printed.
	if behind.State != AgeFresh || strings.Contains(behind.Line, "-5m") || !strings.Contains(behind.Line, "ahead of this machine's clock") {
		t.Errorf("clock-behind case = %q (%s), want fresh and no negative age", behind.Line, behind.State)
	}
}

// ARM 6: the refresh request file: path, exact content, read back, and the
// "has Muse synced since" answer.
func TestRefreshRequestFile(t *testing.T) {
	state := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)
	req, err := WriteRefreshRequest(state, now)
	if err != nil {
		t.Fatalf("WriteRefreshRequest: %v", err)
	}
	if want := filepath.Join(state, RefreshRequestName); req.Path != want {
		t.Fatalf("path = %q, want %q", req.Path, want)
	}
	raw, err := os.ReadFile(req.Path)
	if err != nil {
		t.Fatalf("read request: %v", err)
	}
	if want := "requested 2026-12-09T10:30:00Z by muse-tui\n"; string(raw) != want {
		t.Fatalf("content = %q, want %q", string(raw), want)
	}
	back, ok, err := ReadRefreshRequest(state)
	if err != nil || !ok {
		t.Fatalf("ReadRefreshRequest: ok=%v err=%v", ok, err)
	}
	if !back.RequestedAt.Equal(now) {
		t.Fatalf("requested at = %s, want %s", back.RequestedAt, now)
	}
	// No manifest yet: not answered.
	if Answered(nil, back) {
		t.Fatal("an absent snapshot answered a request")
	}
	f := newFixture(t)
	entry := f.writeSpace("a", standardSpace())
	f.writeManifest("2026-12-09T10:00:00Z", []SpaceEntry{entry}, nil)
	before, _ := Load(f.dir, now)
	if Answered(before, back) {
		t.Fatal("a manifest older than the request read as answered")
	}
	f.writeManifest("2026-12-09T10:31:00Z", []SpaceEntry{entry}, nil)
	after, _ := Load(f.dir, now)
	if !Answered(after, back) {
		t.Fatal("a manifest newer than the request did not read as answered")
	}
}

// ARM 7: the feed degrades honestly when no feed.json is carried, and renders
// when one is - verified against the manifest.
func TestFeedAbsentAndPresent(t *testing.T) {
	f := newFixture(t)
	entry := f.writeSpace("a", standardSpace())
	f.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{entry}, nil)
	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if snap.Feed != nil {
		t.Fatal("a feed was reported with no feed.json on disk")
	}
	if !strings.Contains(snap.FeedProblem, "not synced yet") {
		t.Fatalf("feed problem = %q, want it to say not synced yet", snap.FeedProblem)
	}
	if !snap.FeedPresent {
		t.Fatal("writeManifest with a nil Feed marshals an explicit null: FeedPresent must be true")
	}
	if !strings.Contains(snap.FeedProblem, "surfaces.feed is null") {
		t.Fatalf("feed problem = %q, want it to name the explicit null", snap.FeedProblem)
	}
	if !strings.Contains(snap.NoDump, "no dump record") {
		t.Fatalf("no-dump line = %q", snap.NoDump)
	}

	// Now a verified feed lands.
	f2 := newFixture(t)
	e2 := f2.writeSpace("a", standardSpace())
	feedBody := []byte("{\"items\":[{\"title\":\"First idea\",\"body\":\"A thing worth doing\",\"created_at\":\"2026-12-09T08:00:00Z\"},{\"title\":\"Second\",\"summary\":\"Another\"}]}")
	if err := os.WriteFile(filepath.Join(f2.dir, FeedName), feedBody, 0o644); err != nil {
		t.Fatalf("write feed: %v", err)
	}
	sum := sha256.Sum256(feedBody)
	f2.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{e2}, &FeedEntry{Count: 2, SHA256: hex.EncodeToString(sum[:])})
	snap2, err := Load(f2.dir, time.Now())
	if err != nil {
		t.Fatalf("Load feed: %v", err)
	}
	if snap2.FeedProblem != "" || snap2.Feed == nil {
		t.Fatalf("verified feed not read: problem=%q", snap2.FeedProblem)
	}
	if len(snap2.Feed.Items) != 2 || snap2.Feed.Items[0].Title != "First idea" || snap2.Feed.Items[1].Body != "Another" {
		t.Fatalf("feed items = %+v", snap2.Feed.Items)
	}

	// A feed whose hash disagrees with the manifest renders nothing new.
	f3 := newFixture(t)
	e3 := f3.writeSpace("a", standardSpace())
	if err := os.WriteFile(filepath.Join(f3.dir, FeedName), []byte("[]"), 0o644); err != nil {
		t.Fatalf("write feed: %v", err)
	}
	f3.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{e3}, &FeedEntry{Count: 0, SHA256: strings.Repeat("cd", 32)})
	snap3, err := Load(f3.dir, time.Now())
	if err != nil {
		t.Fatalf("Load bad feed: %v", err)
	}
	if snap3.Feed != nil {
		t.Fatal("a feed with a bad hash was loaded")
	}
	if !strings.Contains(snap3.FeedProblem, "does not match the manifest") {
		t.Fatalf("bad-feed problem = %q", snap3.FeedProblem)
	}

	// Key absent (what the current sync writes) is a different statement
	// from an explicit null, and degrades with its own sentence.
	fa := newFixture(t)
	ea := fa.writeSpace("a", standardSpace())
	fa.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{ea}, nil)
	rawA, err := os.ReadFile(filepath.Join(fa.dir, ManifestName))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rawA, &doc); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	delete(doc["surfaces"].(map[string]any), "feed")
	rawA, err = json.Marshal(doc)
	if err != nil {
		t.Fatalf("remarshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fa.dir, ManifestName), rawA, 0o644); err != nil {
		t.Fatalf("write manifest without feed key: %v", err)
	}
	snapA, err := Load(fa.dir, time.Now())
	if err != nil {
		t.Fatalf("Load absent-key feed: %v", err)
	}
	if snapA.FeedPresent {
		t.Fatal("manifest without a feed key reported FeedPresent")
	}
	if !strings.Contains(snapA.FeedProblem, "has no feed key") {
		t.Fatalf("absent-key feed problem = %q, want it to name the missing key", snapA.FeedProblem)
	}

	// A verified feed.json in an unknown shape: count reported, no rows.
	f4 := newFixture(t)
	e4 := f4.writeSpace("a", standardSpace())
	feedBody4 := []byte("{\"wat\":[1,2,3]}")
	if err := os.WriteFile(filepath.Join(f4.dir, FeedName), feedBody4, 0o644); err != nil {
		t.Fatalf("write feed: %v", err)
	}
	sum4 := sha256.Sum256(feedBody4)
	f4.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{e4}, &FeedEntry{Count: 3, SHA256: hex.EncodeToString(sum4[:])})
	snap4, err := Load(f4.dir, time.Now())
	if err != nil {
		t.Fatalf("Load unshaped feed: %v", err)
	}
	if snap4.Feed == nil || !snap4.Feed.Unshaped || snap4.FeedProblem != "" || len(snap4.Feed.Items) != 0 {
		t.Fatalf("unshaped feed = %+v problem %q, want verified-unshaped with no rows", snap4.Feed, snap4.FeedProblem)
	}
}

// ARM 8: the local server serves only verified pages, on loopback, and refuses
// a page that changed under the running snapshot.
func TestServerServesOnlyWhatTheManifestCommitted(t *testing.T) {
	f := newFixture(t)
	entry := f.writeSpace("affiliate", standardSpace())
	f.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{entry}, nil)
	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	srv, err := NewServer(snap)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()
	if !strings.HasPrefix(srv.URL("affiliate"), "http://127.0.0.1:") {
		t.Fatalf("URL = %q, want loopback", srv.URL("affiliate"))
	}

	resp, err := http.Get(srv.URL("affiliate"))
	if err != nil {
		t.Fatalf("GET page: %v", err)
	}
	body := make([]byte, 4096)
	n, _ := resp.Body.Read(body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(string(body[:n]), "hello") {
		t.Fatalf("served body = %q", string(body[:n]))
	}
	if got := resp.Header.Get("X-Relay-Sha256"); got != entry.Files[IndexFile].SHA256 {
		t.Fatalf("X-Relay-Sha256 = %q, want the manifest's digest", got)
	}

	// A path outside the space's declared files is never served.
	for _, path := range []string{"/", "/s/affiliate/../../manifest.json", "/s/affiliate/secret.txt"} {
		r, err := http.Get(srv.Base() + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		r.Body.Close()
		if r.StatusCode == http.StatusOK {
			t.Fatalf("GET %s served %d, want a refusal", path, r.StatusCode)
		}
	}

	// The page changes under the snapshot: refused, not rendered.
	if err := os.WriteFile(filepath.Join(f.dir, SpacesDir, "affiliate", IndexFile), []byte("<p>uncommitted</p>"), 0o644); err != nil {
		t.Fatalf("rewrite page: %v", err)
	}
	r, err := http.Get(srv.URL("affiliate"))
	if err != nil {
		t.Fatalf("GET changed page: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusConflict {
		t.Fatalf("changed page status = %d, want 409", r.StatusCode)
	}
}

// ARM 9: pixel resolution follows unblock's order and absent is the default.
func TestPixelResolution(t *testing.T) {
	none := func(string) (string, error) { return "", fmt.Errorf("not found") }
	env := func(vals map[string]string) func(string) string {
		return func(k string) string { return vals[k] }
	}
	// An explicit empty root list, not nil: nil means "search the real roots",
	// which on a machine with an unblock checkout legitimately finds pixel.
	if _, err := ResolvePixel(env(nil), none, []string{}); err != ErrNoPixel {
		t.Fatalf("absent pixel error = %v, want ErrNoPixel", err)
	}
	// An explicit but broken MUSE_PIXEL is reported, never silently skipped.
	if _, err := ResolvePixel(env(map[string]string{"MUSE_PIXEL": "/nonexistent/pixel"}), none, nil); err == nil || !strings.Contains(err.Error(), "MUSE_PIXEL") {
		t.Fatalf("broken MUSE_PIXEL error = %v, want it to name MUSE_PIXEL", err)
	}
	// A plugin-root install is found without any environment.
	root := t.TempDir()
	binDir := filepath.Join(root, "node_modules", ".bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(binDir, "pixel")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "plugin", "pixel-app.cjs")
	if err := os.WriteFile(app, []byte("// app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	modDir := filepath.Join(root, "node_modules", "@zenbu-labs", "pixel", "dist")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(modDir, "index.js")
	if err := os.WriteFile(mod, []byte("// mod\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ResolvePixel(env(nil), none, []string{root})
	if err != nil {
		t.Fatalf("plugin-root pixel: %v", err)
	}
	if got.Path != bin || !strings.Contains(got.How, root) {
		t.Fatalf("resolved %+v, want %s via its root", got, bin)
	}
	if got.Root != root || got.App != app || got.Module != mod {
		t.Fatalf("resolved %+v, want root %s app %s module %s", got, root, app, mod)
	}
}

// ARM 10: opening a space never claims a pane it did not open, and a pane it
// opened is torn down by pane id.
func TestOpenSpacePaneAndFallbacks(t *testing.T) {
	f := newFixture(t)
	entry := f.writeSpace("affiliate", standardSpace())
	f.writeManifest("2026-12-09T08:19:43Z", []SpaceEntry{entry}, nil)
	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	srv, err := NewServer(snap)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	// No renderer: URL fallback with an honest note.
	// Roots is an explicit empty list: nil would search this machine's real
	// plugin roots, and a hermetic arm must not measure the host.
	noPixel := &Opener{Server: srv, Getenv: func(string) string { return "" }, LookPath: func(string) (string, error) { return "", fmt.Errorf("no") }, Roots: []string{}}
	res, err := noPixel.Open("affiliate")
	if err != nil {
		t.Fatalf("Open without pixel: %v", err)
	}
	if res.How != "url" || !strings.Contains(res.Note, "pixel is not installed") || !strings.Contains(res.Note, srv.URL("affiliate")) {
		t.Fatalf("no-pixel result = %+v", res)
	}

	// Renderer present, no pane: still the URL, and the note says why.
	pixelDir := t.TempDir()
	pixel := filepath.Join(pixelDir, "pixel")
	if err := os.WriteFile(pixel, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	noPane := &Opener{
		Server: srv,
		Getenv: func(k string) string {
			if k == "MUSE_PIXEL" {
				return pixel
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "", fmt.Errorf("no") },
		Roots:    []string{},
	}
	res, err = noPane.Open("affiliate")
	if err != nil {
		t.Fatalf("Open without pane: %v", err)
	}
	if res.How != "url" || !strings.Contains(res.Note, "no herdr pane") {
		t.Fatalf("no-pane result = %+v", res)
	}

	// Both present in the plugin layout pixel actually ships in: a bare
	// binary with no app entry beside it is the honest URL fallback above,
	// because pixel's bin takes an entry app, not a URL.
	pluginRoot := t.TempDir()
	pluginBinDir := filepath.Join(pluginRoot, "node_modules", ".bin")
	pluginModDir := filepath.Join(pluginRoot, "node_modules", "@zenbu-labs", "pixel", "dist")
	for _, d := range []string{pluginBinDir, pluginModDir, filepath.Join(pluginRoot, "plugin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pluginPixel := filepath.Join(pluginBinDir, "pixel")
	pluginApp := filepath.Join(pluginRoot, "plugin", "pixel-app.cjs")
	pluginMod := filepath.Join(pluginModDir, "index.js")
	for path, body := range map[string]string{pluginPixel: "#!/bin/sh\n", pluginApp: "// app\n", pluginMod: "// mod\n"} {
		mode := os.FileMode(0o644)
		if path == pluginPixel {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	reportPath := filepath.Join(t.TempDir(), "pixel-report.jsonl")
	var calls []string
	opener := &Opener{
		Server:     srv,
		Roots:      []string{},
		Node:       "/fake/node",
		ReportPath: reportPath,
		ReportWait: time.Second,
		Getenv: func(k string) string {
			switch k {
			case "MUSE_PIXEL":
				return pluginPixel
			case "DISPLAY":
				return ":99"
			case "HERDR_PANE_ID":
				return "w29:p1"
			case "HERDR_BIN_PATH":
				return "/usr/bin/herdr"
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "", fmt.Errorf("no") },
		Run: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			switch args[1] {
			case "split":
				return "{\"result\":{\"pane\":\"w29:p9\"}}", nil
			case "run":
				_ = os.WriteFile(reportPath, []byte("info {\"renderer\":\"kitty\"}\n"), 0o644)
			}
			return "", nil
		},
	}
	res, err = opener.Open("affiliate")
	if err != nil {
		t.Fatalf("Open in pane: %v", err)
	}
	if res.How != "pane" || res.PaneID != "w29:p9" {
		t.Fatalf("pane result = %+v", res)
	}
	if len(calls) < 2 || !strings.Contains(calls[0], "split") || !strings.Contains(calls[1], "run w29:p9") {
		t.Fatalf("herdr calls = %v", calls)
	}
	wantRun := "/fake/node " + pluginPixel + " " + pluginApp + " -- " + srv.URL("affiliate")
	if !strings.Contains(calls[1], wantRun) {
		t.Fatalf("pane run = %q, want the unblock invocation %q", calls[1], wantRun)
	}
	for _, want := range []string{"UNBLOCK_PIXEL_REPORT=" + reportPath, "UNBLOCK_PIXEL_MODULE=" + pluginMod, "DISPLAY=:99"} {
		if !strings.Contains(calls[1], want) {
			t.Fatalf("pane run %q missing %q", calls[1], want)
		}
	}
	if !strings.Contains(res.Note, "kitty") {
		t.Fatalf("pane note does not name the reported renderer: %+v", res)
	}
	if err := opener.Close(res.PaneID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !strings.Contains(calls[len(calls)-1], "close w29:p9") {
		t.Fatalf("close call = %q", calls[len(calls)-1])
	}

	// Degraded renderer (cells): the pane is closed and the URL kept.
	reportPath2 := filepath.Join(t.TempDir(), "pixel-report-cells.jsonl")
	var calls2 []string
	degraded := &Opener{
		Server:     srv,
		Roots:      []string{},
		Node:       "/fake/node",
		ReportPath: reportPath2,
		ReportWait: time.Second,
		Getenv: func(k string) string {
			switch k {
			case "MUSE_PIXEL":
				return pluginPixel
			case "HERDR_PANE_ID":
				return "w29:p1"
			case "HERDR_BIN_PATH":
				return "/usr/bin/herdr"
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "", fmt.Errorf("no") },
		Run: func(name string, args ...string) (string, error) {
			calls2 = append(calls2, name+" "+strings.Join(args, " "))
			switch args[1] {
			case "split":
				return "{\"result\":{\"pane\":\"w29:p10\"}}", nil
			case "run":
				_ = os.WriteFile(reportPath2, []byte("info {\"renderer\":\"cells\"}\n"), 0o644)
			}
			return "", nil
		},
	}
	res2, err := degraded.Open("affiliate")
	if err != nil {
		t.Fatalf("Open degraded: %v", err)
	}
	if res2.How != "url" || res2.PaneID != "" || !strings.Contains(res2.Note, "pixel did not render") {
		t.Fatalf("degraded result = %+v", res2)
	}
	closedCells := false
	for _, c := range calls2 {
		if strings.Contains(c, "close w29:p10") {
			closedCells = true
		}
	}
	if !closedCells {
		t.Fatalf("degraded pane was not closed: %v", calls2)
	}

	// Pixel present but no node to run it: honest URL fallback, no split.
	noNode := &Opener{
		Server: srv,
		Roots:  []string{},
		Getenv: func(k string) string {
			switch k {
			case "MUSE_PIXEL":
				return pluginPixel
			case "HERDR_PANE_ID":
				return "w29:p1"
			case "HERDR_BIN_PATH":
				return "/usr/bin/herdr"
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "", fmt.Errorf("no") },
		Run: func(name string, args ...string) (string, error) {
			t.Fatalf("no-node open must not run herdr: %s %v", name, args)
			return "", nil
		},
	}
	res3, err := noNode.Open("affiliate")
	if err != nil {
		t.Fatalf("Open without node: %v", err)
	}
	if res3.How != "url" || !strings.Contains(res3.Note, "no node binary") {
		t.Fatalf("no-node result = %+v", res3)
	}
}

// writeFeedDocument writes a feed.json into the fixture tree and returns
// the manifest entry that verifies it.
func writeFeedDocument(t *testing.T, f *fixture, doc []byte, count int) *FeedEntry {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, FeedName), doc, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(doc)
	return &FeedEntry{Count: count, SHA256: hex.EncodeToString(sum[:])}
}

func feedDayFixtureBytes() []byte {
	return []byte(`{"generated_at":"2026-12-12T09:18:17Z","days":[` +
		`{"date":"2026-12-11","label":"Friday","units":[` +
		`{"unit_id":"older-2","position":2,"kicker":"Second kicker","title":"Older second","category":"Guides","why_shown":"you asked for guides","body_md":"Older second body.","attachment":null,"stats":[{"label":"Views","value":"12"}]},` +
		`{"unit_id":"older-1","position":1,"kicker":"First kicker","title":"Older first","category":"AI","why_shown":"morning habits","body_md":"Older first body.","attachment":"hero_image","stats":null}]},` +
		`{"date":"2026-12-12","label":"Saturday morning","units":[` +
		`{"unit_id":"newest-1","position":1,"kicker":"Top story","title":"Newest first","category":"AI","why_shown":"it is Saturday","body_md":"Newest body.","attachment":null,"stats":[]}]}]}`)
}

// Contract shape (swarm-2bom6): days newest-first, units by position,
// attachment badge data only when non-empty, stats as recorded.
func TestFeedDayDocumentRendersOrdered(t *testing.T) {
	f := newFixture(t)
	e := f.writeSpace("alpha", standardSpace())
	f.writeManifest("2026-12-12T09:18:18Z", []SpaceEntry{e}, writeFeedDocument(t, f, feedDayFixtureBytes(), 3))
	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if snap.FeedProblem != "" {
		t.Fatalf("FeedProblem = %q, want empty for a verified day document", snap.FeedProblem)
	}
	feed := snap.Feed
	if feed == nil || feed.Unshaped {
		t.Fatalf("feed = %+v, want a shaped verified feed", feed)
	}
	if feed.GeneratedAt != "2026-12-12T09:18:17Z" {
		t.Errorf("GeneratedAt = %q", feed.GeneratedAt)
	}
	if len(feed.Days) != 2 || len(feed.Items) != 3 || feed.Count != 3 {
		t.Fatalf("days=%d items=%d count=%d, want 2/3/3", len(feed.Days), len(feed.Items), feed.Count)
	}
	if got := feed.Days[0].Heading(); got != "2026-12-12 — Saturday morning" {
		t.Errorf("newest heading = %q", got)
	}
	if len(feed.Days[0].Units) != 1 || feed.Days[0].Units[0].Title != "Newest first" {
		t.Fatalf("newest units = %+v", feed.Days[0].Units)
	}
	older := feed.Days[1].Units
	if len(older) != 2 || older[0].Title != "Older first" || older[1].Title != "Older second" {
		t.Fatalf("older units not in position order: %+v", older)
	}
	if !older[0].HasAttachment || older[0].Attachment != "hero_image" {
		t.Errorf("older[0] attachment = %q has=%v, want hero_image/true", older[0].Attachment, older[0].HasAttachment)
	}
	if older[1].HasAttachment {
		t.Errorf("a null attachment was read as present: %+v", older[1])
	}
	if len(older[1].Stats) != 1 || older[1].Stats[0].Label != "Views" || older[1].Stats[0].Value != "12" {
		t.Errorf("older[1] stats = %+v", older[1].Stats)
	}
	if feed.Items[0].Title != "Newest first" || feed.Items[0].Meta != "2026-12-12 — Saturday morning" {
		t.Errorf("flattened first item = %+v", feed.Items[0])
	}
}

func TestFeedDayDocumentCapsAtNewestThreeDays(t *testing.T) {
	f := newFixture(t)
	e := f.writeSpace("alpha", standardSpace())
	doc := []byte(`{"generated_at":"2026-12-12T09:18:17Z","days":[` +
		`{"date":"2026-12-09","label":"Wednesday","units":[{"unit_id":"d4","position":1,"title":"Day four","body_md":"oldest"}]},` +
		`{"date":"2026-12-12","label":"Saturday morning","units":[{"unit_id":"d1","position":1,"title":"Day one","body_md":"newest"}]},` +
		`{"date":"2026-12-10","label":"Thursday","units":[{"unit_id":"d3","position":1,"title":"Day three","body_md":"third"}]},` +
		`{"date":"2026-12-11","label":"Friday","units":[{"unit_id":"d2","position":1,"title":"Day two","body_md":"second"}]}]}`)
	f.writeManifest("2026-12-12T09:18:18Z", []SpaceEntry{e}, writeFeedDocument(t, f, doc, 4))
	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Feed.Days) != 3 {
		t.Fatalf("rendered days = %d, want the newest 3", len(snap.Feed.Days))
	}
	if snap.Feed.Days[0].Date != "2026-12-12" || snap.Feed.Days[2].Date != "2026-12-10" {
		t.Errorf("rendered window = %s..%s", snap.Feed.Days[0].Date, snap.Feed.Days[2].Date)
	}
	if len(snap.Feed.Items) != 3 || snap.Feed.Count != 4 {
		t.Errorf("items=%d count=%d, want 3 rendered of 4 recorded", len(snap.Feed.Items), snap.Feed.Count)
	}
}

func TestFeedVerificationFailuresRenderNothing(t *testing.T) {
	now := time.Now()
	// Hash mismatch: the manifest is the commit point, so nothing renders.
	f1 := newFixture(t)
	e1 := f1.writeSpace("alpha", standardSpace())
	entry1 := writeFeedDocument(t, f1, feedDayFixtureBytes(), 3)
	entry1.SHA256 = strings.Repeat("cd", 32)
	f1.writeManifest("2026-12-12T09:18:18Z", []SpaceEntry{e1}, entry1)
	snap1, err := Load(f1.dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if snap1.Feed != nil || !strings.Contains(snap1.FeedProblem, "does not match the manifest's sha256") {
		t.Errorf("mismatch: feed=%+v problem=%q", snap1.Feed, snap1.FeedProblem)
	}
	// No sha256 in the manifest: unverifiable, so nothing renders.
	f2 := newFixture(t)
	e2 := f2.writeSpace("alpha", standardSpace())
	entry2 := writeFeedDocument(t, f2, feedDayFixtureBytes(), 3)
	entry2.SHA256 = ""
	f2.writeManifest("2026-12-12T09:18:18Z", []SpaceEntry{e2}, entry2)
	snap2, err := Load(f2.dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Feed != nil || !strings.Contains(snap2.FeedProblem, "carries no sha256") {
		t.Errorf("no-sha: feed=%+v problem=%q", snap2.Feed, snap2.FeedProblem)
	}
	// Manifest lists a feed that has not arrived.
	f3 := newFixture(t)
	e3 := f3.writeSpace("alpha", standardSpace())
	sum := sha256.Sum256(feedDayFixtureBytes())
	f3.writeManifest("2026-12-12T09:18:18Z", []SpaceEntry{e3}, &FeedEntry{Count: 3, SHA256: hex.EncodeToString(sum[:])})
	snap3, err := Load(f3.dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if snap3.Feed != nil || !strings.Contains(snap3.FeedProblem, "has not arrived") {
		t.Errorf("missing: feed=%+v problem=%q", snap3.Feed, snap3.FeedProblem)
	}
}

// writeManifestWithFailures writes a manifest carrying a raw failures value
// (any JSON shape), so tests can state malformed writer output the typed
// fixture builder cannot.
func writeManifestWithFailures(t *testing.T, f *fixture, spaces []SpaceEntry, feed *FeedEntry, failures any) {
	t.Helper()
	m := Manifest{GeneratedAt: "2026-12-12T09:18:18Z", Surfaces: Surfaces{Spaces: spaces, Feed: feed}}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if failures != nil {
		doc["failures"] = failures
	}
	raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, ManifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// swarm-k0sll: a committed manifest's failures list decodes typed, trimmed,
// and rides the verified snapshot — never a side channel.
func TestManifestFailuresDecodeTyped(t *testing.T) {
	f := newFixture(t)
	e := f.writeSpace("alpha", standardSpace())
	writeManifestWithFailures(t, f, []SpaceEntry{e}, nil, []any{
		map[string]any{"leg": " feed ", "error": " parse blew up "},
		map[string]any{"leg": "spaces", "error": "rsync exited 23"},
	})
	snap, err := Load(f.dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Manifest.Failures) != 2 {
		t.Fatalf("manifest failures = %+v, want 2 typed entries", snap.Manifest.Failures)
	}
	if got := snap.Manifest.Failures[0]; got.Leg != "feed" || got.Error != "parse blew up" {
		t.Errorf("failures[0] = %+v, want trimmed feed/parse blew up", got)
	}
	if len(snap.Failures) != 2 || snap.Failures[1].Leg != "spaces" || snap.Failures[1].Error != "rsync exited 23" {
		t.Errorf("snapshot failures = %+v, want the manifest list threaded through", snap.Failures)
	}
	if s := snap.Manifest.Failures[0].String(); !strings.Contains(s, "feed") || !strings.Contains(s, "parse blew up") {
		t.Errorf("failure String() = %q, want leg and error named", s)
	}
}

// swarm-k0sll strictness, pinned: absent/empty/null failures are none;
// malformed ENTRIES are skipped (one bad leg must not hide the honest ones
// or sink a verified snapshot); a malformed failures VALUE (not a list) is
// a manifest type error, exactly like any other field's wrong type.
func TestManifestFailuresAbsentEmptyAndMalformed(t *testing.T) {
	now := time.Now()
	// Absent key.
	f1 := newFixture(t)
	e1 := f1.writeSpace("alpha", standardSpace())
	writeManifestWithFailures(t, f1, []SpaceEntry{e1}, nil, nil)
	snap1, err := Load(f1.dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap1.Failures) != 0 {
		t.Errorf("absent failures decoded as %+v, want none", snap1.Failures)
	}
	// Empty list.
	f2 := newFixture(t)
	e2 := f2.writeSpace("alpha", standardSpace())
	writeManifestWithFailures(t, f2, []SpaceEntry{e2}, nil, []any{})
	snap2, err := Load(f2.dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap2.Failures) != 0 {
		t.Errorf("empty failures decoded as %+v, want none", snap2.Failures)
	}
	// Malformed entries are skipped; the one honest entry survives.
	f3 := newFixture(t)
	e3 := f3.writeSpace("alpha", standardSpace())
	writeManifestWithFailures(t, f3, []SpaceEntry{e3}, nil, []any{
		map[string]any{"leg": 123, "error": "bad type"},
		map[string]any{"error": "no leg at all"},
		nil,
		map[string]any{"leg": "push", "error": "ssh died"},
	})
	snap3, err := Load(f3.dir, now)
	if err != nil {
		t.Fatalf("malformed entries sank the load: %v", err)
	}
	if len(snap3.Failures) != 1 || snap3.Failures[0].Leg != "push" || snap3.Failures[0].Error != "ssh died" {
		t.Errorf("failures = %+v, want exactly the one well-formed push entry", snap3.Failures)
	}
	if len(snap3.Spaces) != 1 {
		t.Errorf("verified spaces = %d, want 1: malformed failure entries must not cost the snapshot", len(snap3.Spaces))
	}
	// A failures value that is not a list is a manifest type error: no
	// snapshot is produced from it at all.
	f4 := newFixture(t)
	e4 := f4.writeSpace("alpha", standardSpace())
	writeManifestWithFailures(t, f4, []SpaceEntry{e4}, nil, "oops")
	snap4, err := Load(f4.dir, now)
	if err == nil || snap4 != nil {
		t.Errorf("string failures: snap=%+v err=%v, want nil snapshot and a named error", snap4, err)
	}
}

// swarm-k0sll: a writer error string is unbounded third-party text; the
// rendered form is bounded with an ellipsis, never the whole string.
func TestManifestFailureStringIsBounded(t *testing.T) {
	f := ManifestFailure{Leg: "spaces", Error: strings.Repeat("x", 300)}
	s := f.String()
	if n := len([]rune(s)); n > 220 {
		t.Errorf("String() is %d runes, want bounded (<=220): %.40q...", n, s)
	}
	if !strings.HasSuffix(s, "…") {
		t.Errorf("truncated String() = %q..., want an ellipsis tail", s[:40])
	}
	if !strings.Contains(s, "spaces") {
		t.Errorf("String() = %q, want the leg named", s[:40])
	}
}
