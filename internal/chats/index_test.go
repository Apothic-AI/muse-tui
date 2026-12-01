package chats

// The chat index is the client's own record, not the server's. The properties
// pinned here are the ones the UI depends on: the list survives a round trip
// through the state dir, and nothing ever appears in it that the app did not
// mint or the agent did not list.

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func fixed(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC)
}

func TestIndexRoundTripsThroughStateDir(t *testing.T) {
	now := fixed(t)
	store := Store{Path: filepath.Join(t.TempDir(), "state", "chats.json")}

	var ix Index
	if err := ix.Record(Entry{
		ID: "main-1", Title: "Fix the build", Created: now, Updated: now.Add(time.Minute),
		Source: SourceMinted, Main: true, Pinned: true,
	}); err != nil {
		t.Fatalf("record main: %v", err)
	}
	if err := ix.Record(Entry{
		ID: "side-2", Title: "", Created: now, Updated: now.Add(2 * time.Minute),
		Source: SourceListed, Archived: true,
	}); err != nil {
		t.Fatalf("record side: %v", err)
	}
	if err := store.Save(ix); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(got.Entries) != 2 {
		t.Fatalf("loaded %d entries, want 2: %+v", len(got.Entries), got.Entries)
	}
	for _, want := range ix.Entries {
		have, ok := got.Find(want.ID)
		if !ok {
			t.Fatalf("entry %s did not survive the round trip: %+v", want.ID, got.Entries)
		}
		if have.Title != want.Title || have.Main != want.Main || have.Pinned != want.Pinned ||
			have.Archived != want.Archived || have.Source != want.Source {
			t.Fatalf("entry %s changed across the round trip: got %+v want %+v", want.ID, have, want)
		}
		if !have.Created.Equal(want.Created) || !have.Updated.Equal(want.Updated) {
			t.Fatalf("entry %s timestamps changed: got %v/%v want %v/%v",
				want.ID, have.Created, have.Updated, want.Created, want.Updated)
		}
	}
	// The blank title still reads as a chat, not an empty row.
	if title := got.Entries[1].DisplayTitle(); title != "New chat" {
		t.Fatalf("blank title renders %q, want %q", title, "New chat")
	}

	// The saved file is private to the user.
	info, err := os.Stat(store.Path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("chats.json mode = %o, want 600", perm)
	}
}

func TestIndexNeverInventsServerEntries(t *testing.T) {
	now := fixed(t)
	store := Store{Path: filepath.Join(t.TempDir(), "chats.json")}

	// No file: no chats. Not an error, and certainly not a placeholder.
	ix, err := store.Load()
	if err != nil {
		t.Fatalf("load missing index: %v", err)
	}
	if len(ix.Entries) != 0 {
		t.Fatalf("a missing index claimed %d chats: %+v", len(ix.Entries), ix.Entries)
	}
	if ix.Has("never-minted") {
		t.Fatal("an id the app never recorded reports as existing")
	}
	if got := ix.Visible(); len(got) != 0 {
		t.Fatalf("visible list invented entries: %+v", got)
	}

	// Adopting an empty listing adds nothing, and a blank id is skipped rather
	// than becoming a phantom chat.
	if n := ix.Adopt(nil, now); n != 0 {
		t.Fatalf("Adopt(nil) added %d entries", n)
	}
	if n := ix.Adopt([]string{"", "   "}, now); n != 0 {
		t.Fatalf("Adopt of blank ids added %d entries", n)
	}
	if len(ix.Entries) != 0 {
		t.Fatalf("blank ids became entries: %+v", ix.Entries)
	}

	// Only an id the agent actually listed is adopted, and only once.
	if n := ix.Adopt([]string{"listed-1"}, now); n != 1 {
		t.Fatalf("Adopt(listed-1) added %d, want 1", n)
	}
	if n := ix.Adopt([]string{"listed-1"}, now); n != 0 {
		t.Fatalf("Adopt(listed-1) again added %d, want 0", n)
	}
	if !ix.Has("listed-1") || ix.Has("listed-2") {
		t.Fatalf("adoption recorded the wrong ids: %+v", ix.Entries)
	}
	if e, _ := ix.Find("listed-1"); e.Source != SourceListed {
		t.Fatalf("adopted entry source = %q, want %q", e.Source, SourceListed)
	}

	// An entry with no id can never be resumed, so it is refused outright.
	if err := ix.Record(Entry{ID: "  "}); err == nil {
		t.Fatal("recorded a chat with an empty id")
	}

	// A hand-edited file with an id-less record is trimmed on load instead of
	// rendering a row that claims a chat exists.
	raw := []byte(`{"entries":[{"id":"","title":"ghost"},{"id":"real-1","title":"kept"}]}`)
	if err := os.WriteFile(store.Path, raw, 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("load hand-edited index: %v", err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].ID != "real-1" {
		t.Fatalf("id-less record survived load: %+v", loaded.Entries)
	}
}

func TestIndexOrderingAndMainChat(t *testing.T) {
	now := fixed(t)
	mk := func(id string, updated time.Time, main, pinned bool) Entry {
		return Entry{ID: id, Title: id, Created: now, Updated: updated, Main: main, Pinned: pinned}
	}
	ix := Index{Entries: []Entry{
		mk("old", now.Add(-3*time.Hour), false, false),
		mk("pinned", now.Add(-2*time.Hour), false, true),
		mk("main", now.Add(-5*time.Hour), true, false),
		mk("new", now.Add(-time.Hour), false, false),
		mk("archived", now, false, false),
	}}
	ix.Entries[4].Archived = true

	got := []string{}
	for _, e := range ix.Visible() {
		got = append(got, e.ID)
	}
	want := []string{"main", "pinned", "new", "old"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("visible order = %v, want %v", got, want)
	}
	if arch := ix.Archived(); len(arch) != 1 || arch[0].ID != "archived" {
		t.Fatalf("archived list = %+v, want [archived]", arch)
	}

	// Making a chat main is exclusive and reopens an archived chat: the main
	// chat is never hidden from the list it heads.
	if !ix.SetMain("archived") {
		t.Fatal("SetMain refused a recorded chat")
	}
	if !ix.Has("archived") {
		t.Fatal("archived chat vanished")
	}
	for _, e := range ix.Entries {
		if e.Main != (e.ID == "archived") {
			t.Fatalf("main flag wrong after SetMain: %+v", ix.Entries)
		}
	}
	if e, _ := ix.Find("archived"); e.Archived {
		t.Fatal("main chat is still archived")
	}
	if ix.SetMain("not-recorded") {
		t.Fatal("SetMain accepted an id the index has never recorded")
	}
}
