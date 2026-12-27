package monitor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

const (
	stateFile    = "monitors.json"
	lockFile     = "monitors.lock"
	daemonLock   = "daemon.lock"
	logFileName  = "monitors.log"
	stateVersion = 1
)

// State is the whole of monitors.json.
type State struct {
	Version       int     `json:"version"`
	DedicatedChat string  `json:"dedicated_chat,omitempty"`
	Monitors      []*Spec `json:"monitors"`
}

// Store reads and writes monitors.json under a file lock, so the CLI and the
// daemon never overwrite each other's changes.
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore returns a store rooted at dir, the monitors directory of the state root.
func NewStore(dir string) *Store { return &Store{dir: dir} }

// Dir is the monitors directory.
func (s *Store) Dir() string { return s.dir }

// Update runs fn on the current state and saves the result atomically. When fn
// returns an error nothing is written.
func (s *Store) Update(fn func(st *State) error) error {
	return s.with(syscall.LOCK_EX, func(st *State) (bool, error) {
		if err := fn(st); err != nil {
			return false, err
		}
		return true, nil
	})
}

// Read returns a snapshot of the current state.
func (s *Store) Read() (*State, error) {
	var out *State
	err := s.with(syscall.LOCK_SH, func(st *State) (bool, error) {
		out = st
		return false, nil
	})
	return out, err
}

func (s *Store) with(how int, fn func(st *State) (bool, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	lk, err := os.OpenFile(filepath.Join(s.dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lk.Close()
	if err := syscall.Flock(int(lk.Fd()), how); err != nil {
		return err
	}
	defer syscall.Flock(int(lk.Fd()), syscall.LOCK_UN)
	st, err := s.load()
	if err != nil {
		return err
	}
	save, err := fn(st)
	if err != nil || !save {
		return err
	}
	return s.save(st)
}

func (s *Store) path() string { return filepath.Join(s.dir, stateFile) }

func (s *Store) load() (*State, error) {
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return &State{Version: stateVersion, Monitors: []*Spec{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("%s is not valid monitor state: %w", s.path(), err)
	}
	if st.Version > stateVersion {
		return nil, fmt.Errorf("%s was written by a newer version (state version %d)", s.path(), st.Version)
	}
	if st.Monitors == nil {
		st.Monitors = []*Spec{}
	}
	return &st, nil
}

func (s *Store) save(st *State) error {
	st.Version = stateVersion
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".monitors-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.path()); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// Find returns the monitor whose id is key, or else the only one named key.
func (st *State) Find(key string) (*Spec, error) {
	for _, m := range st.Monitors {
		if m.ID == key {
			return m, nil
		}
	}
	var hit *Spec
	for _, m := range st.Monitors {
		if m.Name == key {
			if hit != nil {
				return nil, fmt.Errorf("more than one monitor is named %q; use the id", key)
			}
			hit = m
		}
	}
	if hit == nil {
		return nil, fmt.Errorf("no monitor with id or name %q", key)
	}
	return hit, nil
}

// Remove deletes the monitor with the given id from the state.
func (st *State) Remove(id string) {
	kept := st.Monitors[:0]
	for _, m := range st.Monitors {
		if m.ID != id {
			kept = append(kept, m)
		}
	}
	st.Monitors = kept
}

// LockDaemon takes the exclusive daemon lock for as long as the returned file
// stays open. A second daemon fails here instead of running alongside the first.
func LockDaemon(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, daemonLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// DaemonRunning reports whether another process holds the daemon lock.
func DaemonRunning(dir string) (bool, error) {
	f, err := LockDaemon(dir)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	f.Close()
	return false, nil
}
