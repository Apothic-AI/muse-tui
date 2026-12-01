package session

// The resume contract is small but it is the whole point of this half: one ACP
// session is one Muse side chat, and a relaunch must continue that chat rather
// than mint a new one. These tests pin the three decisions a launch can make —
// a known id is loaded, no id mints a new chat, and a load that fails mints a
// new chat AND says so — plus the rule that a resumed transcript only ever
// carries the resumed chat's own events.
//
// All of it is mock-Link territory: the mock transport is what keeps a chat's
// identity and backlog on disk. A live Muse chat has no backlog, so nothing
// here claims resume works against a real gadget.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// fakeAgent is the ACP surface Resolve needs, with the calls it made recorded
// so a test can assert which one the decision chose.
type fakeAgent struct {
	history   []acp.Update
	loadErr   error
	newErr    error
	loadCalls []string
	newCalls  int
	minted    string
}

func (f *fakeAgent) NewSession(string) (string, error) {
	f.newCalls++
	if f.newErr != nil {
		return "", f.newErr
	}
	if f.minted == "" {
		f.minted = "new-session-id"
	}
	return f.minted, nil
}

func (f *fakeAgent) LoadSession(sessionID, _ string) ([]acp.Update, error) {
	f.loadCalls = append(f.loadCalls, sessionID)
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	return f.history, nil
}

func storeAt(t *testing.T, id string) Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "last-session")
	if id != "" {
		if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
			t.Fatalf("seed state file: %v", err)
		}
	}
	return Store{Path: path}
}

// A stored id must be loaded, not replaced: this is the resume itself.
func TestResolveLoadsTheStoredSession(t *testing.T) {
	history := []acp.Update{
		{SessionID: "chat-1", Kind: "user_message_chunk", Text: "hello Muse"},
		{SessionID: "chat-1", Kind: "agent_message_chunk", Text: "Muse heard: hello Muse"},
	}
	agent := &fakeAgent{history: history}
	store := storeAt(t, "chat-1")

	out, err := Resolve(agent, store)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !out.Resumed {
		t.Fatal("a stored, loadable id must be reported as resumed")
	}
	if out.SessionID != "chat-1" {
		t.Fatalf("session id = %q, want the stored chat-1", out.SessionID)
	}
	if len(agent.loadCalls) != 1 || agent.loadCalls[0] != "chat-1" {
		t.Fatalf("load calls = %v, want exactly [chat-1]", agent.loadCalls)
	}
	if agent.newCalls != 0 {
		t.Fatalf("session/new was called %d time(s) for a loadable id; resuming must not mint", agent.newCalls)
	}
	if len(out.History) != len(history) {
		t.Fatalf("history = %d updates, want %d", len(out.History), len(history))
	}
	for i, want := range history {
		got := out.History[i]
		if got.SessionID != want.SessionID || got.Kind != want.Kind || got.Text != want.Text {
			t.Fatalf("history[%d] = %+v, want %+v (arrival order must be preserved)", i, got, want)
		}
	}
	if len(out.Notes) != 0 {
		t.Fatalf("a clean resume must carry no notes, got %v", out.Notes)
	}

	// The id is still the stored one afterwards: a resume does not rewrite it.
	if got, err := store.Read(); err != nil || got != "chat-1" {
		t.Fatalf("stored id after resume = %q (err %v), want chat-1", got, err)
	}
}

// No stored id is the ordinary first launch: mint, and record it for next time.
func TestResolveMintsWhenNoIDIsStored(t *testing.T) {
	agent := &fakeAgent{minted: "fresh-1"}
	store := storeAt(t, "")

	out, err := Resolve(agent, store)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if out.Resumed {
		t.Fatal("a launch with no stored id must not claim to be resumed")
	}
	if out.SessionID != "fresh-1" {
		t.Fatalf("session id = %q, want the minted fresh-1", out.SessionID)
	}
	if agent.newCalls != 1 {
		t.Fatalf("session/new calls = %d, want 1", agent.newCalls)
	}
	if len(agent.loadCalls) != 0 {
		t.Fatalf("session/load was called %v with no stored id", agent.loadCalls)
	}
	if len(out.Notes) != 0 {
		t.Fatalf("a first launch has nothing to report, got notes %v", out.Notes)
	}
	if got, err := store.Read(); err != nil || got != "fresh-1" {
		t.Fatalf("stored id after mint = %q (err %v), want fresh-1 recorded for next launch", got, err)
	}
}

// A load the agent refuses must fall back to a new session AND say so. A silent
// clean start here would hide that the user's history is gone.
func TestResolveFallsBackAndSaysSoWhenLoadFails(t *testing.T) {
	agent := &fakeAgent{loadErr: errors.New("no Muse side chat with id 'chat-gone'"), minted: "fresh-2"}
	store := storeAt(t, "chat-gone")

	out, err := Resolve(agent, store)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if out.Resumed {
		t.Fatal("a failed load must not be reported as resumed")
	}
	if out.SessionID != "fresh-2" {
		t.Fatalf("session id = %q, want the fallback fresh-2", out.SessionID)
	}
	if agent.newCalls != 1 {
		t.Fatalf("session/new calls = %d, want 1 after a failed load", agent.newCalls)
	}
	if len(out.Notes) == 0 {
		t.Fatal("a failed resume must be reported in Notes, not swallowed")
	}
	note := strings.Join(out.Notes, " ")
	if !strings.Contains(note, "chat-gon") {
		t.Fatalf("note %q must name the session that could not be resumed", note)
	}
	if !strings.Contains(note, "no Muse side chat") {
		t.Fatalf("note %q must carry the agent's reason", note)
	}
	// The fallback id is recorded, so the next launch resumes the chat that is
	// actually live rather than retrying the dead id forever.
	if got, err := store.Read(); err != nil || got != "fresh-2" {
		t.Fatalf("stored id after fallback = %q (err %v), want fresh-2", got, err)
	}
}

// An unreadable state file is also a fallback, and also must be said out loud.
func TestResolveSaysSoWhenTheStateFileCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "last-session")
	// A directory where the id file should be: readable path, unusable content.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("seed unreadable state: %v", err)
	}

	agent := &fakeAgent{minted: "fresh-3"}
	out, err := Resolve(agent, Store{Path: path})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if out.Resumed || out.SessionID != "fresh-3" {
		t.Fatalf("outcome = %+v, want a fresh session with Resumed=false", out)
	}
	if len(out.Notes) == 0 || !strings.Contains(strings.Join(out.Notes, " "), "could not read the stored session id") {
		t.Fatalf("notes = %v, want the unreadable state reported", out.Notes)
	}
}

// A mint that cannot be recorded is still a working session, but the launch must
// not promise a resume it cannot deliver.
func TestResolveNotesAnUnrecordableMint(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory\n"), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	agent := &fakeAgent{minted: "fresh-4"}

	out, err := Resolve(agent, Store{Path: filepath.Join(blocked, "last-session")})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if out.SessionID != "fresh-4" {
		t.Fatalf("session id = %q, want fresh-4", out.SessionID)
	}
	note := strings.Join(out.Notes, " ")
	if !strings.Contains(note, "could not be recorded") {
		t.Fatalf("notes = %q, want the recording failure reported", note)
	}
}

// The replayed history is the resumed chat's own transcript: another chat's
// events must never leak into it.
func TestResolveDropsForeignHistory(t *testing.T) {
	agent := &fakeAgent{history: []acp.Update{
		{SessionID: "chat-1", Kind: "user_message_chunk", Text: "mine"},
		{SessionID: "chat-2", Kind: "user_message_chunk", Text: "someone else's"},
		{SessionID: "chat-1", Kind: "agent_message_chunk", Text: "mine too"},
	}}
	out, err := Resolve(agent, storeAt(t, "chat-1"))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(out.History) != 2 {
		t.Fatalf("history = %+v, want only chat-1's 2 events", out.History)
	}
	for _, u := range out.History {
		if u.SessionID != "chat-1" {
			t.Fatalf("foreign event %+v survived the resume", u)
		}
	}
}

// The state file lives in the user's state directory, never in the repo, and
// MUSE_TUI_STATE_DIR is what scripted runs (and the pty transcript) point at a
// throwaway directory.
func TestStatePathHonoursTheStateDirOverride(t *testing.T) {
	t.Setenv(envStateDir, "/tmp/muse-tui-state-test")
	got, err := StatePath()
	if err != nil {
		t.Fatalf("StatePath: %v", err)
	}
	if want := "/tmp/muse-tui-state-test/last-session"; got != want {
		t.Fatalf("StatePath = %q, want %q", got, want)
	}
}

func TestStatePathDefaultsOutsideTheRepo(t *testing.T) {
	t.Setenv(envStateDir, "")
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-state-test")
	got, err := StatePath()
	if err != nil {
		t.Fatalf("StatePath: %v", err)
	}
	// One app name under each XDG base: the session file lives in the app's state
	// root, which is also where the chat list and the mock chat store live.
	if want := "/tmp/xdg-state-test/muse-for-linux/last-session"; got != want {
		t.Fatalf("StatePath = %q, want %q", got, want)
	}
}

// The store round trip, including the atomic write: a stored id comes back, and
// an empty id is refused rather than written.
func TestStoreRoundTrip(t *testing.T) {
	store := storeAt(t, "")
	if _, err := store.Read(); err != nil {
		t.Fatalf("reading an absent store must not be an error, got %v", err)
	}
	if err := store.Write("chat-9"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := store.Read()
	if err != nil || got != "chat-9" {
		t.Fatalf("Read = %q (err %v), want chat-9", got, err)
	}
	if err := store.Write("  "); err == nil {
		t.Fatal("writing an empty id must be refused")
	}
}
