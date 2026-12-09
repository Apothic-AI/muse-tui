// Package session decides how a launch opens its ACP session.
//
// One ACP session is one Muse side chat. The contract in this project is that
// session/new mints that chat and session/load resumes it, so a relaunch can
// continue the previous conversation instead of starting a new one. This
// package holds the two pieces a launch needs for that: the small state file
// that remembers the id an earlier run minted, and the decision about whether
// to load it or mint a new one.
//
// Resuming is a mock-Link capability, and nothing here claims otherwise. The
// mock transport keeps a chat's identity and event history on disk
// (muse-core/swarm-erj.20), so a restarted muse-core can replay a chat back.
// A live Muse side chat has no backlog a client can read, so against a real
// gadget session/load has nothing to restore — which is why this package
// always reports what actually happened rather than assuming a resume worked.
package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Apothic-AI/muse-tui/internal/acp"
)

// envStateDir overrides the state directory. It exists so tests and scripted
// runs (the pty transcript in particular) can use a throwaway directory
// instead of the user's real one.
const envStateDir = "MUSE_TUI_STATE_DIR"

// LastSessionFile is the file inside the state directory that holds the id.
const LastSessionFile = "last-session"

// Agent is the slice of the ACP client this package needs. *acp.Client
// satisfies it; tests use a fake.
type Agent interface {
	NewSession(cwd string) (string, error)
	// LoadSession resumes sessionID and returns the history the agent
	// replayed for it, in arrival order.
	LoadSession(sessionID, cwd string) ([]acp.Update, error)
}

// Store is the on-disk record of the last session id. An empty Path means
// "resolve it with StatePath" and is the usual construction.
type Store struct {
	Path string
}

// StatePath is where the last session id is kept:
//
//	$MUSE_TUI_STATE_DIR/last-session, else
//	<state root>/last-session
//
// where <state root> is $XDG_STATE_HOME/muse-for-linux, or
// ~/.local/state/muse-for-linux when XDG_STATE_HOME is unset (see Roots).
//
// A user state directory, not the repo: the id belongs to this machine's
// user, it must not become a committable file, and losing it costs nothing
// worse than a fresh chat. muse-core's mock store lives under the same state
// root for the same reason, and the launch passes it there explicitly instead
// of letting the child re-derive XDG from a different environment.
func StatePath() (string, error) {
	if dir := os.Getenv(envStateDir); dir != "" {
		return filepath.Join(dir, LastSessionFile), nil
	}
	roots, err := ResolveRoots("")
	if err != nil {
		return "", fmt.Errorf("session: cannot find a state directory: %w", err)
	}
	return roots.StateFile(LastSessionFile), nil
}

// path is the store's resolved file.
func (s Store) path() (string, error) {
	if s.Path != "" {
		return s.Path, nil
	}
	return StatePath()
}

// Read returns the stored session id. A missing file is not an error: it
// means no earlier run recorded one, so the launch starts fresh.
func (s Store) Read() (string, error) {
	path, err := s.path()
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

// Clear removes the stored id. A chat Muse no longer has will never load, and
// leaving the id behind would make every later launch repeat a resume that
// cannot succeed (swarm-c8b4). A missing file is not an error: there is nothing
// to clear.
func (s Store) Clear() error {
	path, err := s.path()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Write records id as the session to resume next launch, atomically, so a
// killed process cannot leave a half-written id behind.
func (s Store) Write(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("session: refusing to store an empty session id")
	}
	path, err := s.path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".last-session-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(strings.TrimSpace(id) + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Outcome is what a launch should do with its session.
type Outcome struct {
	// SessionID is the ACP session this launch will use.
	SessionID string
	// Resumed is true when SessionID came from an earlier run and
	// session/load accepted it.
	Resumed bool
	// Recorded is true when SessionID is already on disk as the next launch's
	// chat. A MINted id is deliberately not recorded: session/new mints a UUID
	// that a live Muse does not know until the first send, so storing it at
	// mint time makes the next launch ask to resume a chat that was never
	// created - the resume error Tom saw on every relaunch (swarm-c8b4). The
	// caller records it once a turn in this chat has been answered.
	Recorded bool
	// Pending is true when SessionID is a stored chat that has NOT been loaded
	// yet. The caller draws its first frame and asks ResumeStored to do the
	// read, so a slow history read is an animated wait rather than a blank
	// startup (swarm-okq9).
	Pending bool
	// History is what session/load replayed for the resumed chat, in arrival
	// order. It is restored history, not output produced in this run.
	History []acp.Update
	// Notes are honest statements about anything that did not go as asked —
	// a stored id that could not be read or resumed, an id that could not be
	// recorded for next time. Empty when the launch is exactly what was
	// intended.
	Notes []string
}

// Resolve decides how this launch opens its session: resume the chat an
// earlier run minted when that chat can be loaded, otherwise mint a new one.
//
// A failed resume is never silent. An unreadable state file and a load the agent
// refuses both come back in Notes, so the caller can say so in the transcript
// instead of presenting a clean start over lost history.
//
// Resolve writes nothing. A minted id is recorded by the caller once the chat is
// usable (the first answered prompt), and an id Muse no longer has is dropped
// here so later launches stop retrying it (swarm-c8b4).
//
// Resolve returns an error only when no session could be opened at all, i.e.
// session/new itself failed.
func Resolve(agent Agent, store Store) (Outcome, error) {
	out, err := Prepare(agent, store)
	if err != nil || !out.Pending {
		return out, err
	}
	return ResumeStored(agent, store, out.SessionID)
}

// Prepare decides what a launch should open WITHOUT loading a stored chat.
//
// A fresh id is minted immediately (fast: no history exists yet). A stored id
// is returned Pending, so the caller can draw its first frame and animate the
// read. ResumeStored finishes the job and keeps Resolve's failure rules.
func Prepare(agent Agent, store Store) (Outcome, error) {
	stored, err := store.Read()
	if err != nil {
		out, merr := mint(agent)
		out.Notes = append([]string{fmt.Sprintf(
			"could not read the stored session id (%v) — starting a new chat", err)}, out.Notes...)
		return out, merr
	}
	if stored == "" {
		return mint(agent)
	}
	return Outcome{SessionID: stored, Resumed: true, Recorded: true,
		Pending: true}, nil
}

// ResumeStored loads a stored chat and re-applies Resolve's failure rules: a
// chat Muse no longer has is forgotten; a load that failed for any other
// reason leaves the id alone; either way a fresh chat is minted with the note
// that says what happened.
func ResumeStored(agent Agent, store Store, stored string) (Outcome, error) {
	history, err := agent.LoadSession(stored, "")
	if err != nil {
		notes := []string{}
		if acp.IsMissingSession(err) {
			// The chat this id names is gone, and a gone chat never loads.
			// Dropping the id is what stops every later launch repeating a
			// resume that cannot succeed; a load that failed for any OTHER
			// reason (the link is down, the core restarted) leaves the id
			// alone, because that chat may still be there.
			note := fmt.Sprintf(
				"session %s… no longer exists in Muse — starting a new chat instead", short(stored))
			if cerr := store.Clear(); cerr != nil {
				note += fmt.Sprintf(" (the old id could not be cleared: %v)", cerr)
			}
			notes = append(notes, note)
		} else {
			notes = append(notes, fmt.Sprintf(
				"session %s… could not be resumed (%v) — starting a new chat instead",
				short(stored), err))
		}
		out, merr := mint(agent)
		out.Notes = append(notes, out.Notes...)
		return out, merr
	}
	return Outcome{SessionID: stored, Resumed: true, Recorded: true,
		History: inOrder(history, stored)}, nil
}

// mint opens a fresh chat. It does not record the id: the chat exists on a live
// Muse only after the first send, so an id stored now would be a resume the next
// launch cannot honour (swarm-c8b4).
func mint(agent Agent) (Outcome, error) {
	id, err := agent.NewSession("")
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{SessionID: id}, nil
}

// inOrder keeps the replayed history in arrival order, dropping only updates
// that belong to some other chat: a resumed transcript must not show another
// session's events.
func inOrder(history []acp.Update, sessionID string) []acp.Update {
	out := make([]acp.Update, 0, len(history))
	for _, u := range history {
		if u.SessionID != "" && u.SessionID != sessionID {
			continue
		}
		out = append(out, u)
	}
	return out
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
