// Package relay reads the tree Muse's sync writes to this machine.
//
// The contract (bead swarm-7zjr) is that manifest.json is the COMMIT POINT: a
// file arriving without a manifest update is not new data, however many bytes
// landed. This package is built around that one rule:
//
//   - Store.Refresh re-reads the manifest and nothing else while its digest is
//     unchanged, so a running TUI cannot pick up half a sync by ticking.
//   - A space is renderable only when the manifest names it AND every file it
//     needs exists with the manifest's bytes and sha256. A mismatch drops the
//     space and is reported; it is never rendered from whatever is on disk.
//   - The local HTTP server re-checks the digest on every request, so a file
//     rewritten underneath a running app is refused rather than shown.
//
// Muse owns the writer. Nothing here writes into the synced tree.
package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// ManifestName is the commit point.
	ManifestName = "manifest.json"
	// SpacesDir holds one directory per space, slug-named.
	SpacesDir = "spaces"
	// FeedName is the feed the contract carries once Muse's read leg exists.
	FeedName = "feed.json"
	// RefreshRequestName is the file this side writes and Muse's side checks.
	RefreshRequestName = "relay-refresh.request"
	// EnvDir overrides the relay directory (tests, and an operator whose sync
	// lands elsewhere).
	EnvDir = "MUSE_RELAY_DIR"

	// The three files a space needs. index.html and space.json are required;
	// icon.webp is optional at render time, because a row without an icon is
	// honest and a space that will not open is not.
	IndexFile = "index.html"
	SpaceFile = "space.json"
	IconFile  = "icon.webp"
)

// ErrNoManifest means no sync has landed at this path. It is a normal state.
var ErrNoManifest = errors.New("no manifest.json: no relay sync has landed here")

// FileEntry is one file's manifest record.
type FileEntry struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// SpaceEntry is one space as the manifest lists it. The shipped manifest
// carries per-file hashes under Files; the contract's flat sha256/bytes is not
// what Muse writes, so Files is the field this reader trusts.
type SpaceEntry struct {
	Slug      string               `json:"slug"`
	Title     string               `json:"title"`
	Kind      *string              `json:"kind"`
	UpdatedAt string               `json:"updated_at"`
	Bytes     int64                `json:"bytes"`
	Files     map[string]FileEntry `json:"files"`
}

// FeedEntry is the manifest's feed record. The shipped first sync has null
// here because Muse's feed read leg is deferred.
type FeedEntry struct {
	Count  int    `json:"count"`
	SHA256 string `json:"sha256"`
}

// DumpEntry is the manifest's dump record. The first real sync carries none:
// the read leg became a plain script, so there is no routine run and no token
// cost to report. The field is read when present and never invented.
type DumpEntry struct {
	RoutineRunID      string  `json:"routine_run_id"`
	TokenCostEstimate float64 `json:"token_cost_estimate"`
}

// Surfaces is the manifest's surfaces block.
type Surfaces struct {
	Spaces []SpaceEntry `json:"spaces"`
	Feed   *FeedEntry   `json:"feed"`
}

// Manifest is the parsed commit point.
type Manifest struct {
	GeneratedAt string     `json:"generated_at"`
	Surfaces    Surfaces   `json:"surfaces"`
	Dump        *DumpEntry `json:"dump"`
}

// Space is a space that passed verification and may be rendered.
type Space struct {
	Slug      string
	Title     string
	Kind      string // empty when the manifest's kind is null (as shipped)
	UpdatedAt string
	Files     map[string]FileEntry
}

// NeedsIcon reports whether the space carries a verified icon.
func (s Space) HasIcon() bool {
	_, ok := s.Files[IconFile]
	return ok
}

// Problem is one file that did not match the manifest, and why. A space with a
// problem is dropped rather than rendered.
type Problem struct {
	Slug   string
	File   string
	Reason string
	Want   FileEntry
	Got    int64
	GotSHA string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s/%s: %s", p.Slug, p.File, p.Reason)
}

const (
	reasonMissing = "missing on disk while the manifest names it (half-written, or the sync is still running)"
	reasonSize    = "size does not match the manifest"
	reasonSHA     = "sha256 does not match the manifest"
)

// Snapshot is one verified read of the synced tree, taken at a manifest digest.
//
// The digest is the snapshot's identity. Two reads with the same digest are the
// same commit even if the clock moved, which is what lets Refresh skip work.
type Snapshot struct {
	Dir             string
	Digest          string
	ManifestBytes   int64
	Manifest        Manifest
	GeneratedAt     time.Time
	GeneratedAtText string
	ReadAt          time.Time

	Spaces  []Space
	Dropped []Problem

	// Feed is nil until a feed.json that matches the manifest has been read.
	Feed *Feed
	// FeedPresent reports the manifest carried a surfaces.feed key at all
	// (an entry, or an explicit null). It separates "key absent", which is
	// what Muse's current sync writes, from "key present but null", which
	// earlier syncs wrote: both degrade honestly, but they are different
	// statements about the writer and the panel names which one it saw.
	FeedPresent bool
	FeedProblem string

	// NoDump is the honest sentence for a manifest that carries no dump block.
	NoDump string
}

// Feed is a verified feed. Items is empty when the file verified but its shape
// is not one this build knows: the panel then says so instead of drawing rows.
type Feed struct {
	Count    int
	SHA256   string
	Bytes    int64
	Items    []FeedItem
	Unshaped bool
}

// FeedItem is one feed row, from the shape this build recognises.
type FeedItem struct {
	Title string
	Body  string
	Meta  string
}

// RelayDir resolves the receiving path from the state root, honouring
// MUSE_RELAY_DIR.
func RelayDir(stateRoot string) string {
	if override := strings.TrimSpace(os.Getenv(EnvDir)); override != "" {
		return override
	}
	return filepath.Join(stateRoot, "relay")
}

// RefreshRequestPath is where this side asks Muse for a sync.
func RefreshRequestPath(stateRoot string) string {
	return filepath.Join(stateRoot, RefreshRequestName)
}

// ReadManifestDigest hashes the manifest and nothing else. It is the cheap
// question Refresh asks before deciding to read space files at all.
func ReadManifestDigest(dir string) (string, int64, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", 0, ErrNoManifest
		}
		return "", 0, err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), int64(len(raw)), nil
}

// Load reads and verifies the tree at dir.
func Load(dir string, now time.Time) (*Snapshot, error) {
	path := filepath.Join(dir, ManifestName)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoManifest
		}
		return nil, err
	}
	sum := sha256.Sum256(raw)
	snap := &Snapshot{
		Dir:             dir,
		Digest:          hex.EncodeToString(sum[:]),
		ManifestBytes:   int64(len(raw)),
		ReadAt:          now,
		GeneratedAtText: "",
	}
	if err := json.Unmarshal(raw, &snap.Manifest); err != nil {
		return nil, fmt.Errorf("manifest.json is not valid JSON: %w", err)
	}
	var feedProbe struct {
		Surfaces struct {
			Feed json.RawMessage `json:"feed"`
		} `json:"surfaces"`
	}
	_ = json.Unmarshal(raw, &feedProbe)
	snap.FeedPresent = len(feedProbe.Surfaces.Feed) > 0
	if text := strings.TrimSpace(snap.Manifest.GeneratedAt); text != "" {
		snap.GeneratedAtText = text
		if at, err := time.Parse(time.RFC3339Nano, text); err == nil {
			snap.GeneratedAt = at
		} else if at, err := time.Parse(time.RFC3339, text); err == nil {
			snap.GeneratedAt = at
		}
	}
	for _, entry := range snap.Manifest.Surfaces.Spaces {
		space, problems := verifySpace(dir, entry)
		if len(problems) > 0 {
			snap.Dropped = append(snap.Dropped, problems...)
			continue
		}
		snap.Spaces = append(snap.Spaces, space)
	}
	snap.Feed, snap.FeedProblem = readFeed(dir, snap.Manifest.Surfaces.Feed, snap.FeedPresent)
	if snap.Manifest.Dump == nil {
		// The shipped sync has no dump block: the read leg is a script, so there
		// is no routine run id and no token cost. Saying so is the honest line.
		snap.NoDump = "this sync carries no dump record — Muse's read leg is a script, so there is no routine run or token cost to report"
	}
	return snap, nil
}

// verifySpace checks every file the manifest names for this space. icon.webp is
// verified when listed but is not required; index.html and space.json are.
func verifySpace(dir string, entry SpaceEntry) (Space, []Problem) {
	space := Space{
		Slug:      entry.Slug,
		Title:     entry.Title,
		UpdatedAt: entry.UpdatedAt,
		Files:     map[string]FileEntry{},
	}
	if entry.Kind != nil {
		space.Kind = *entry.Kind
	}
	if space.Title == "" {
		space.Title = entry.Slug
	}
	if entry.Slug == "" {
		return space, []Problem{{File: "space", Reason: "manifest entry has no slug"}}
	}
	var problems []Problem
	// Deterministic order: the map is sorted, so a dropped space reports its
	// files in the same order on every run.
	names := make([]string, 0, len(entry.Files))
	for name := range entry.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		want := entry.Files[name]
		if name != IndexFile && name != SpaceFile && name != IconFile {
			// The manifest naming a file this build will not serve is not a
			// failure; the server only serves what a space declares.
			continue
		}
		got, reason, gotBytes, gotSHA := verifyFile(filepath.Join(dir, SpacesDir, entry.Slug, name), want)
		if reason != "" {
			problems = append(problems, Problem{
				Slug: entry.Slug, File: name, Reason: reason,
				Want: want, Got: gotBytes, GotSHA: gotSHA,
			})
			continue
		}
		space.Files[name] = got
	}
	if _, ok := space.Files[IndexFile]; !ok && !hasProblem(problems, IndexFile) {
		problems = append(problems, Problem{Slug: entry.Slug, File: IndexFile, Reason: "the manifest does not list index.html, so there is nothing to render"})
	}
	if _, ok := space.Files[SpaceFile]; !ok && !hasProblem(problems, SpaceFile) {
		problems = append(problems, Problem{Slug: entry.Slug, File: SpaceFile, Reason: "the manifest does not list space.json, so the space has no metadata"})
	}
	return space, problems
}

func hasProblem(problems []Problem, file string) bool {
	for _, p := range problems {
		if p.File == file {
			return true
		}
	}
	return false
}

// verifyFile reads one file and checks it against the manifest. It returns the
// manifest's entry on success, or a reason on failure.
func verifyFile(path string, want FileEntry) (FileEntry, string, int64, string) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return want, reasonMissing, 0, ""
		}
		return want, err.Error(), 0, ""
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return want, err.Error(), n, ""
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if want.Bytes >= 0 && want.Bytes != n {
		return want, reasonSize, n, gotSHA
	}
	if !strings.EqualFold(want.SHA256, gotSHA) {
		return want, reasonSHA, n, gotSHA
	}
	return want, "", n, gotSHA
}

// readFeed verifies feed.json when the manifest declares one.
//
// The feed's item shape is not in the contract — only count and sha256 are — so
// a verified feed whose items this build does not recognise is reported as
// verified-but-unshaped rather than turned into invented rows.
func readFeed(dir string, entry *FeedEntry, present bool) (*Feed, string) {
	if entry == nil {
		if present {
			return nil, "not synced yet — Muse's feed read leg is deferred, so this sync carries no feed.json (manifest surfaces.feed is null)"
		}
		return nil, "not synced yet — Muse's feed read leg is deferred, so this sync carries no feed.json (manifest surfaces has no feed key)"
	}
	path := filepath.Join(dir, FeedName)
	want := FileEntry{Bytes: -1}
	if entry.SHA256 != "" {
		want.SHA256 = entry.SHA256
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Sprintf("the manifest lists a feed but %s has not arrived (half-written, or the sync is still running)", FeedName)
		}
		return nil, err.Error()
	}
	if entry.SHA256 != "" {
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, entry.SHA256) {
			return nil, fmt.Sprintf("%s does not match the manifest's sha256 (got %s), so nothing new is rendered", FeedName, got[:12])
		}
	}
	feed := &Feed{Count: entry.Count, SHA256: entry.SHA256, Bytes: int64(len(raw))}
	items, ok := parseFeed(raw)
	if !ok {
		feed.Unshaped = true
		return feed, ""
	}
	feed.Items = items
	if feed.Count == 0 {
		feed.Count = len(items)
	}
	return feed, ""
}

// parseFeed accepts the two shapes a static dump plausibly carries: an array of
// items, or an object with an items array. Each item may name its title under
// title/name/headline and its body under body/summary/text.
func parseFeed(raw []byte) ([]FeedItem, bool) {
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err == nil {
		return feedItems(arr), true
	}
	var obj struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Items != nil {
		return feedItems(obj.Items), true
	}
	return nil, false
}

func feedItems(rows []map[string]any) []FeedItem {
	items := make([]FeedItem, 0, len(rows))
	for _, row := range rows {
		item := FeedItem{
			Title: firstString(row, "title", "name", "headline"),
			Body:  firstString(row, "body", "summary", "text", "description"),
			Meta:  firstString(row, "created_at", "updated_at", "published_at", "source", "meta"),
		}
		if item.Title == "" && item.Body == "" {
			continue
		}
		items = append(items, item)
	}
	return items
}

func firstString(row map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := row[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

// Space finds a verified space by slug.
func (s *Snapshot) Space(slug string) (Space, bool) {
	for _, sp := range s.Spaces {
		if sp.Slug == slug {
			return sp, true
		}
	}
	return Space{}, false
}

// Verify reads one file for serving and checks it against this snapshot. A
// file whose bytes disagree with the manifest is refused: that is the commit
// point holding at the request boundary, not only at read time.
func (s *Snapshot) Verify(slug, name string) ([]byte, string, error) {
	space, ok := s.Space(slug)
	if !ok {
		return nil, "", fmt.Errorf("no verified space %q in this snapshot", slug)
	}
	want, ok := space.Files[name]
	if !ok {
		return nil, "", fmt.Errorf("space %q does not declare %q", slug, name)
	}
	raw, err := os.ReadFile(filepath.Join(s.Dir, SpacesDir, slug, name))
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, want.SHA256) {
		return nil, "", fmt.Errorf("%s/%s changed on disk without a manifest update (sha256 %s, manifest %s) — not rendered", slug, name, short(got), short(want.SHA256))
	}
	if want.Bytes >= 0 && int64(len(raw)) != want.Bytes {
		return nil, "", fmt.Errorf("%s/%s changed size on disk without a manifest update (%d bytes, manifest %d) — not rendered", slug, name, len(raw), want.Bytes)
	}
	return raw, want.SHA256, nil
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// Store is the running app's view of the tree. It holds the last snapshot and
// only reads space files when the manifest digest moves.
type Store struct {
	dir string

	last       *Snapshot
	lastDigest string
	lastBytes  int64
	lastErr    error
}

// NewStore builds a store for one relay directory.
func NewStore(dir string) *Store { return &Store{dir: dir} }

// Dir is the directory this store reads.
func (s *Store) Dir() string { return s.dir }

// Refresh returns the current snapshot. changed reports whether the manifest
// digest moved since the last successful read; when it did not, the previous
// snapshot is returned untouched and no space file is opened.
func (s *Store) Refresh(now time.Time) (snap *Snapshot, changed bool, err error) {
	digest, bytes, derr := ReadManifestDigest(s.dir)
	if derr != nil {
		s.lastErr = derr
		return s.last, false, derr
	}
	if s.last != nil && digest == s.lastDigest {
		s.lastErr = nil
		return s.last, false, nil
	}
	snap, lerr := Load(s.dir, now)
	if lerr != nil {
		s.lastErr = lerr
		return s.last, false, lerr
	}
	s.last, s.lastDigest, s.lastBytes, s.lastErr = snap, digest, bytes, nil
	return snap, true, nil
}

// Last returns the most recent snapshot, or nil before the first successful
// refresh.
func (s *Store) Last() *Snapshot { return s.last }

// RefreshPath is where this store's refresh request goes: beside the relay
// directory, in the state root it lives under.
func (s *Store) RefreshPath() string {
	return filepath.Join(filepath.Dir(s.dir), RefreshRequestName)
}
