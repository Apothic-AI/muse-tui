package session

// The app's root directories.
//
// The app keeps one name, muse-for-linux, under each XDG base, because the XDG
// split is what makes "reset the app" and "uninstall the app" different
// operations: state is expendable, data is the install, cache can be thrown
// away, config is the user's, runtime is the OS's. Before this file there were
// four roots with three conventions (the TUI's state, muse-core's mock store,
// the venv under $HOME, and no log root at all), and the TUI's own resolver
// failed outright when HOME was empty — so a clean-environment run could not
// even open a session.
//
// Two rules hold here:
//
//   - XDG_* variables are honoured and never required. With every one of them
//     unset the roots resolve under the documented defaults.
//   - HOME may be unset. os.UserHomeDir fails when HOME is empty, so the home
//     directory is resolved through the passwd entry (getpwuid) instead.
//
// ResolveRoots only computes paths. Ensure creates them, every one 0700, which
// is the single correct precedent the code already had.

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
)

// AppName is the one name the app uses under every XDG base.
const AppName = "muse-for-linux"

// Roots are the five directories this app owns, one per XDG category.
//
// Data holds installable things (the core artifact), State holds what the app
// mutates (last-session, the chat list, mock chats, logs, the provisioning
// journal), Cache holds re-downloadable files, Config holds the user's
// preferences, and Runtime holds locks and pid files. Removing State is the
// documented reset; it never touches Data.
type Roots struct {
	// Home is the home directory this launch resolved, whether or not HOME was
	// set. The child is given it, because muse-core's launcher needs one.
	Home    string
	Data    string
	State   string
	Cache   string
	Config  string
	Runtime string
}

// ResolveRoots computes the app's roots. stateOverride, when not empty, replaces
// the state root only (the --state-dir flag and tests use it); the other four
// still follow the environment.
//
// It returns an error only when no home directory can be found at all — with
// HOME unset that means the passwd entry has no home either.
func ResolveRoots(stateOverride string) (Roots, error) {
	home, err := homeDir()
	if err != nil {
		return Roots{}, err
	}
	roots := Roots{
		Home:   home,
		Data:   filepath.Join(xdgBase("XDG_DATA_HOME", home, ".local", "share"), AppName),
		State:  filepath.Join(xdgBase("XDG_STATE_HOME", home, ".local", "state"), AppName),
		Cache:  filepath.Join(xdgBase("XDG_CACHE_HOME", home, ".cache"), AppName),
		Config: filepath.Join(xdgBase("XDG_CONFIG_HOME", home, ".config"), AppName),
	}
	if override := filepath.Clean(stateOverride); stateOverride != "" {
		if !filepath.IsAbs(override) {
			return Roots{}, fmt.Errorf("state directory %q must be an absolute path", stateOverride)
		}
		roots.State = override
	}
	// XDG_RUNTIME_DIR is set by the OS on a normal login and absent under env -i
	// or a bare service. The fallback is a state subdirectory: weaker (the OS will
	// not clean it on logout), which is why a stale pid is validated before it is
	// signalled rather than trusted.
	if runtime := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(runtime) {
		roots.Runtime = filepath.Join(runtime, AppName)
	} else {
		roots.Runtime = filepath.Join(roots.State, "runtime")
	}
	return roots, nil
}

// homeDir resolves the home directory without requiring HOME.
//
// os.UserHomeDir reads HOME and fails when it is empty, which is exactly the
// clean-environment case; the passwd entry (getpwuid) is what the shell itself
// falls back to, so a launch with no environment still finds the same home.
func homeDir() (string, error) {
	if home := os.Getenv("HOME"); filepath.IsAbs(home) {
		return home, nil
	}
	if u, err := user.Current(); err == nil && filepath.IsAbs(u.HomeDir) {
		return u.HomeDir, nil
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return home, nil
	}
	return "", fmt.Errorf("cannot find a home directory: HOME is unset and the passwd entry has none")
}

// xdgBase resolves one XDG base directory. A relative value is ignored, as the
// XDG basedir spec requires; the default is composed from home and elems.
func xdgBase(env, home string, elems ...string) string {
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(append([]string{home}, elems...)...)
}

// StateFile is a file inside the state root.
func (r Roots) StateFile(name string) string { return filepath.Join(r.State, name) }

// MockState is the state directory handed to muse-core for its mock chat store,
// so the child never re-derives XDG from a different environment than this one.
func (r Roots) MockState() string { return filepath.Join(r.State, "mock") }

// DataFile is a file inside the data root.
func (r Roots) DataFile(name string) string { return filepath.Join(r.Data, name) }

// Ensure creates every root the app owns, each 0700.
//
// MkdirAll is given 0700, but a directory that already exists keeps whatever
// mode it had, so each leaf is chmodded explicitly: an app directory another
// process created 0755 is corrected rather than inherited.
func (r Roots) Ensure() error {
	dirs := []string{r.Data, r.State, r.Cache, r.Config, r.Runtime, r.MockState()}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("cannot create %s: %w", dir, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("cannot set 0700 on %s: %w", dir, err)
		}
	}
	return nil
}
