// Package chats is the app-owned index of the Muse chats muse-tui knows about.
//
// The Link/ACP channel cannot list historical chats: a live Muse side chat has
// no backlog a client can read, so session/load can only resume a chat whose id
// the client already has. The index is where the client keeps what it needs to
// show a chat list at all — id, title, timestamps, main-or-side, archived and
// pinned — in the user's state directory.
//
// # The honesty rule
//
// The index must never claim a chat exists that this app has not recorded. Two
// things may enter it:
//
//   - an id session/new minted (SourceMinted), recorded at the moment it is
//     minted; or
//   - an id the agent's session/list actually reported (SourceListed).
//
// Nothing else creates an entry. There is no placeholder chat, no title-only
// row, no entry derived from the index itself: an id that was never minted and
// never listed is not in the index, and Has reports false for it. Mock sessions
// come from session/list; a live chat is recorded as it is minted, because a
// live Muse has no list to ask.
package chats

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Apothic-AI/muse-tui/internal/session"
)

// envStateDir overrides the state directory, matching the session store's
// variable so a scripted run or test uses one throwaway directory for both.
const envStateDir = "MUSE_TUI_STATE_DIR"

// IndexFile is the index inside the state directory.
const IndexFile = "chats.json"

// Source says how an entry came to be recorded. It is not decoration: it is
// the record of why the app believes the chat exists.
type Source string

const (
	// SourceMinted means session/new minted this id in this app.
	SourceMinted Source = "minted"
	// SourceListed means the agent's session/list reported this id.
	SourceListed Source = "listed"
)

// Entry is one chat the app has recorded.
type Entry struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// Source is how the entry was recorded. An empty source is treated as
	// minted on load, because that is the only way this app used to create
	// entries; it is never invented for an id that was not recorded.
	Source   Source `json:"source,omitempty"`
	Main     bool   `json:"main,omitempty"`
	Archived bool   `json:"archived,omitempty"`
	Pinned   bool   `json:"pinned,omitempty"`
}

// DisplayTitle is the title a chat row shows. A chat that has never been
// named reads "New chat" — the design's blank-session label — rather than
// showing an empty row that looks like a rendering failure.
func (e Entry) DisplayTitle() string {
	if t := strings.TrimSpace(e.Title); t != "" {
		return t
	}
	return "New chat"
}

// Index is the recorded chat list, newest-updated first within each group.
type Index struct {
	Entries []Entry `json:"entries"`
}

// Record adds or updates one entry. An empty id is refused: an entry without an
// id could never be resumed, so recording it would be a claim the app cannot
// keep. Recording an existing id updates its fields, keeps the original
// creation time, and refreshes Updated.
func (ix *Index) Record(e Entry) error {
	id := strings.TrimSpace(e.ID)
	if id == "" {
		return fmt.Errorf("chats: refusing to record a chat with an empty id")
	}
	e.ID = id
	if e.Source == "" {
		e.Source = SourceMinted
	}
	if e.Updated.IsZero() {
		e.Updated = time.Now()
	}
	if existing, ok := ix.Find(id); ok {
		e.Created = existing.Created
		return ix.replace(e)
	}
	if e.Created.IsZero() {
		e.Created = e.Updated
	}
	ix.Entries = append(ix.Entries, e)
	return nil
}

// Adopt records the ids an agent's session/list reported, returning how many
// were new. It is the only path for a chat this app did not mint, and it is
// deliberately the only one: an id that was not listed is not adopted, and an
// empty or blank id is skipped rather than becoming a phantom row.
func (ix *Index) Adopt(listed []string, now time.Time) int {
	added := 0
	for _, id := range listed {
		id = strings.TrimSpace(id)
		if id == "" || ix.Has(id) {
			continue
		}
		_ = ix.Record(Entry{ID: id, Source: SourceListed, Created: now, Updated: now})
		added++
	}
	return added
}

// Has reports whether id is recorded.
func (ix Index) Has(id string) bool {
	_, ok := ix.Find(id)
	return ok
}

// Find returns the entry for id.
func (ix Index) Find(id string) (Entry, bool) {
	for _, e := range ix.Entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// Update applies fn to the entry for id, if it is recorded, and saves nothing
// itself. It reports whether the chat existed.
func (ix *Index) Update(id string, fn func(*Entry)) bool {
	for i := range ix.Entries {
		if ix.Entries[i].ID == id {
			fn(&ix.Entries[i])
			ix.Entries[i].Updated = time.Now()
			return true
		}
	}
	return false
}

// replace overwrites the entry with the same id.
func (ix *Index) replace(e Entry) error {
	for i := range ix.Entries {
		if ix.Entries[i].ID == e.ID {
			ix.Entries[i] = e
			return nil
		}
	}
	return fmt.Errorf("chats: no entry %q to replace", e.ID)
}

// Visible returns the chats that are not archived, rated: main chat first, then
// pinned, then most recently updated.
func (ix Index) Visible() []Entry {
	var out []Entry
	for _, e := range ix.Entries {
		if !e.Archived {
			out = append(out, e)
		}
	}
	sortEntries(out)
	return out
}

// Archived returns the archived chats, newest updated first.
func (ix Index) Archived() []Entry {
	var out []Entry
	for _, e := range ix.Entries {
		if e.Archived {
			out = append(out, e)
		}
	}
	sortEntries(out)
	return out
}

// sortEntries puts the main chat first, then pinned chats, then the most
// recently updated. Ties fall back to id so a render is deterministic.
func sortEntries(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i], es[j]
		if a.Main != b.Main {
			return a.Main
		}
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		if !a.Updated.Equal(b.Updated) {
			return a.Updated.After(b.Updated)
		}
		return a.ID < b.ID
	})
}

// SetMain makes id the main chat, clearing the flag from every other entry. A
// main chat is pinned by definition and cannot be archived.
func (ix *Index) SetMain(id string) bool {
	if !ix.Has(id) {
		return false
	}
	for i := range ix.Entries {
		ix.Entries[i].Main = ix.Entries[i].ID == id
		if ix.Entries[i].Main {
			ix.Entries[i].Archived = false
		}
	}
	return true
}

// Store is the on-disk index. An empty Path means "resolve it with StatePath".
type Store struct {
	Path string
}

// StatePath is where the index is kept:
//
//	$MUSE_TUI_STATE_DIR/chats.json, else
//	<state root>/chats.json
//
// where <state root> is $XDG_STATE_HOME/muse-for-linux, or
// ~/.local/state/muse-for-linux when XDG_STATE_HOME is unset (see
// session.Roots). The same directory as the last-session file: both are this
// user's record of their chats, neither belongs in the repository, and losing
// them costs no more than a chat list that has to be rebuilt.
func StatePath() (string, error) {
	if dir := os.Getenv(envStateDir); dir != "" {
		return filepath.Join(dir, IndexFile), nil
	}
	roots, err := session.ResolveRoots("")
	if err != nil {
		return "", fmt.Errorf("chats: cannot find a state directory: %w", err)
	}
	return roots.StateFile(IndexFile), nil
}

func (s Store) path() (string, error) {
	if s.Path != "" {
		return s.Path, nil
	}
	return StatePath()
}

// Load reads the index. A missing file is not an error: it means the app has
// recorded no chats yet, so the list is empty and no chat is claimed.
func (s Store) Load() (Index, error) {
	path, err := s.path()
	if err != nil {
		return Index{}, err
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Index{}, nil
	}
	if err != nil {
		return Index{}, err
	}
	var ix Index
	if err := json.Unmarshal(raw, &ix); err != nil {
		return Index{}, fmt.Errorf("chats: %s is not a chat index: %w", path, err)
	}
	// A record with no id cannot be resumed or listed, so it is not a chat:
	// drop it rather than render a row that claims otherwise.
	kept := ix.Entries[:0]
	for _, e := range ix.Entries {
		if strings.TrimSpace(e.ID) == "" {
			continue
		}
		kept = append(kept, e)
	}
	ix.Entries = kept
	return ix, nil
}

// Save writes the index atomically with 0600, so a killed process cannot leave
// a half-written chat list behind.
func (s Store) Save(ix Index) error {
	path, err := s.path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".chats-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
