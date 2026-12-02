package wizard

// The store: <state root>/wizard.json, 0600, atomic write (wizard.md section 7).
//
// Two properties are load-bearing here:
//
//   - Atomic. The document goes to a temp file in the same directory, is
//     fsynced, then renamed over the old one. A kill at any instant leaves either
//     the previous document or the new one, never half of either - which is what
//     makes "kill between steps" resume at all.
//
//   - Never secret-bearing. Save validates before it opens a file, and Validate
//     calls Evidence.Check, which refuses anything shaped like a token. A caller
//     cannot write a secret even by mistake, because the write fails first.
//
// A missing file, a corrupt file and a file from a newer version each produce a
// usable Document and a sentence instead of an error: none of them may block
// startup. An unreadable file (permission, IO) does return an error, because that
// is not "no progress" and pretending otherwise would hide a real problem.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Apothic-AI/muse-tui/internal/session"
)

// FileName is the document's name under the state root.
const FileName = "wizard.json"

// The bucket the app's state root lives in, and the one the tests use.
const (
	modeFile = 0o600
	modeDir  = 0o700
)

// Discard sentences. A newer file and a corrupt file say different things about
// their cause, because telling someone a truncated file is "from a newer version"
// is false. Both end the same way: the check starts again and nothing was changed.
const (
	sentenceNewer   = "Saved progress is from a newer version"
	sentenceCorrupt = "Saved progress could not be read"
	sentenceMissing = "No saved progress"
	discardTail     = "starting the check again  nothing was changed"
)

// Load is the result of reading the store.
type Load struct {
	Doc Document
	// Sentence is what the person should be told, when there is something to tell.
	// Empty on an ordinary resume with a valid document.
	Sentence string
	// Fresh reports that there was no usable document: missing, discarded, or
	// unreadable-as-json.
	Fresh bool
}

// Store reads and writes one document. Path is empty in the app, where the
// document lives at <state root>/wizard.json; tests set it.
type Store struct {
	Path string
}

func (s Store) path() (string, error) {
	if s.Path != "" {
		return s.Path, nil
	}
	roots, err := session.ResolveRoots("")
	if err != nil {
		return "", fmt.Errorf("wizard: cannot find a state directory: %w", err)
	}
	return roots.StateFile(FileName), nil
}

// Read loads the document without writing anything.
func (s Store) Read() (Load, error) {
	path, err := s.path()
	if err != nil {
		return Load{}, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Load{Doc: NewDocument(), Fresh: true, Sentence: sentenceMissing}, nil
	}
	if err != nil {
		return Load{}, err
	}
	var doc Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Load{Doc: NewDocument(), Fresh: true, Sentence: sentenceCorrupt + " " + discardTail}, nil
	}
	if doc.Version > Version {
		return Load{Doc: NewDocument(), Fresh: true, Sentence: sentenceNewer + " " + discardTail}, nil
	}
	if err := doc.Validate(); err != nil {
		if errors.Is(err, ErrNewerVersion) {
			return Load{Doc: NewDocument(), Fresh: true, Sentence: sentenceNewer + " " + discardTail}, nil
		}
		return Load{Doc: NewDocument(), Fresh: true, Sentence: sentenceCorrupt + " " + discardTail}, nil
	}
	return Load{Doc: doc, Fresh: false}, nil
}

// Save writes the document atomically. It validates first, so a document that
// carries a secret, an unknown step or a bad version never reaches the disk.
func (s Store) Save(doc Document) error {
	if err := doc.Validate(); err != nil {
		return err
	}
	path, err := s.path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, modeDir); err != nil {
		return fmt.Errorf("wizard: cannot create %s: %w", dir, err)
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, 0x0a)

	tmp, err := os.CreateTemp(dir, ".wizard-*.json")
	if err != nil {
		return fmt.Errorf("wizard: cannot stage progress in %s: %w", dir, err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("wizard: cannot write staged progress: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("wizard: cannot flush staged progress: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("wizard: cannot close staged progress: %w", err)
	}
	if err := os.Chmod(name, modeFile); err != nil {
		return fmt.Errorf("wizard: cannot set 0600 on staged progress: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("wizard: cannot commit %s: %w", path, err)
	}
	// The rename is the durable step; syncing the directory is what makes it
	// survive a power loss rather than only a killed process. Best effort, because
	// some filesystems refuse to open a directory for writing.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// NewDocument is the state a first run and a discard both start from.
func NewDocument() Document {
	return Document{Version: Version, Step: Readiness, Mode: "mock"}
}
