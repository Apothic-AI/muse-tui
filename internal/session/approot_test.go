package session

// The app's roots are the thing a clean-environment launch depends on, so these
// tests hold the three properties the design asks for: every root resolves with
// nothing in the environment, everything the app creates is 0700, and removing
// the state root is a reset rather than an uninstall.

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

// clearXDG empties the five XDG variables. The resolver treats an empty value as
// unset, which is what an `env -i` launch produces.
func clearXDG(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
		"XDG_CONFIG_HOME", "XDG_RUNTIME_DIR",
	} {
		t.Setenv(key, "")
	}
}

// With every XDG variable unset the roots resolve under the documented defaults,
// all five of them, and the runtime root falls back under state.
func TestRootsResolveToDefaultsWithoutAnyXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	clearXDG(t)

	roots, err := ResolveRoots("")
	if err != nil {
		t.Fatalf("ResolveRoots: %v", err)
	}
	want := map[string]struct{ got, want string }{
		"data":   {roots.Data, filepath.Join(home, ".local", "share", AppName)},
		"state":  {roots.State, filepath.Join(home, ".local", "state", AppName)},
		"cache":  {roots.Cache, filepath.Join(home, ".cache", AppName)},
		"config": {roots.Config, filepath.Join(home, ".config", AppName)},
	}
	for name, pair := range want {
		if pair.got != pair.want {
			t.Errorf("%s root = %q, want %q", name, pair.got, pair.want)
		}
	}
	if roots.Home != home {
		t.Errorf("home = %q, want %q", roots.Home, home)
	}
	if want := filepath.Join(roots.State, "runtime"); roots.Runtime != want {
		t.Errorf("runtime root = %q, want the state fallback %q", roots.Runtime, want)
	}
	if got, want := roots.MockState(), filepath.Join(roots.State, "mock"); got != want {
		t.Errorf("mock state = %q, want %q", got, want)
	}
}

// Every XDG base is honoured when set, including the runtime directory, which is
// not required to exist.
func TestRootsHonourEveryXDGBase(t *testing.T) {
	home := t.TempDir()
	base := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "run"))

	roots, err := ResolveRoots("")
	if err != nil {
		t.Fatalf("ResolveRoots: %v", err)
	}
	for name, pair := range map[string]struct{ got, want string }{
		"data":    {roots.Data, filepath.Join(base, "data", AppName)},
		"state":   {roots.State, filepath.Join(base, "state", AppName)},
		"cache":   {roots.Cache, filepath.Join(base, "cache", AppName)},
		"config":  {roots.Config, filepath.Join(base, "config", AppName)},
		"runtime": {roots.Runtime, filepath.Join(base, "run", AppName)},
	} {
		if pair.got != pair.want {
			t.Errorf("%s root = %q, want %q", name, pair.got, pair.want)
		}
	}
}

// A relative XDG value is invalid per the basedir spec and is ignored, rather
// than silently rooting the app under the current directory.
func TestRootsIgnoreRelativeXDGValues(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	clearXDG(t)
	t.Setenv("XDG_STATE_HOME", "relative/state")
	t.Setenv("XDG_RUNTIME_DIR", "relative/run")

	roots, err := ResolveRoots("")
	if err != nil {
		t.Fatalf("ResolveRoots: %v", err)
	}
	if want := filepath.Join(home, ".local", "state", AppName); roots.State != want {
		t.Errorf("state root = %q, want the default %q", roots.State, want)
	}
	if want := filepath.Join(roots.State, "runtime"); roots.Runtime != want {
		t.Errorf("runtime root = %q, want %q", roots.Runtime, want)
	}
}

// HOME may be unset: the home directory comes from the passwd entry, which is
// what makes `env -i` runs possible. This is the bug the bead exists for —
// os.UserHomeDir fails when HOME is empty.
func TestRootsResolveWithoutHOME(t *testing.T) {
	clearXDG(t)
	t.Setenv("HOME", "")
	if err := os.Unsetenv("HOME"); err != nil {
		t.Fatalf("unset HOME: %v", err)
	}
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("this platform's UserHomeDir does not fail without HOME; the fallback is untested here")
	}

	roots, err := ResolveRoots("")
	if err != nil {
		t.Fatalf("ResolveRoots with no HOME: %v", err)
	}
	u, err := user.Current()
	if err != nil || !filepath.IsAbs(u.HomeDir) {
		t.Skip("no passwd entry to fall back to")
	}
	if roots.Home != u.HomeDir {
		t.Fatalf("home = %q, want the passwd entry %q", roots.Home, u.HomeDir)
	}
	if want := filepath.Join(u.HomeDir, ".local", "state", AppName); roots.State != want {
		t.Fatalf("state root = %q, want %q", roots.State, want)
	}
	// The session store resolves too, which is the path a launch takes.
	path, err := StatePath()
	if err != nil {
		t.Fatalf("StatePath with no HOME: %v", err)
	}
	if filepath.Dir(path) != roots.State {
		t.Fatalf("StatePath = %q, want a file in %q", path, roots.State)
	}
}

// --state-dir replaces the state root only; the other four still follow the
// environment, so a test or scripted run can use a throwaway state tree.
func TestRootsStateOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	clearXDG(t)
	state := filepath.Join(t.TempDir(), "throwaway-state")

	roots, err := ResolveRoots(state)
	if err != nil {
		t.Fatalf("ResolveRoots: %v", err)
	}
	if roots.State != state {
		t.Fatalf("state root = %q, want the override %q", roots.State, state)
	}
	if want := filepath.Join(home, ".local", "share", AppName); roots.Data != want {
		t.Fatalf("data root = %q, want %q (the override is state only)", roots.Data, want)
	}
	if want := filepath.Join(state, "runtime"); roots.Runtime != want {
		t.Fatalf("runtime root = %q, want %q", roots.Runtime, want)
	}
	if want := filepath.Join(state, "mock"); roots.MockState() != want {
		t.Fatalf("mock state = %q, want %q", roots.MockState(), want)
	}

	if _, err := ResolveRoots("relative/state"); err == nil {
		t.Fatal("a relative --state-dir must be refused, not resolved against the cwd")
	}
}

// Every directory the app creates is 0700 — including one that existed 0755,
// which is corrected rather than inherited.
func TestEnsureCreatesEveryRoot0700(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	clearXDG(t)
	roots, err := ResolveRoots("")
	if err != nil {
		t.Fatalf("ResolveRoots: %v", err)
	}

	// A directory that already exists with a wider mode must be corrected.
	if err := os.MkdirAll(roots.Cache, 0o755); err != nil {
		t.Fatalf("seed cache root: %v", err)
	}
	if err := roots.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for _, dir := range []string{roots.Data, roots.State, roots.Cache, roots.Config, roots.Runtime, roots.MockState()} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat %s: %v", dir, err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", dir)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Errorf("%s is %04o, want 0700", dir, perm)
		}
	}
}

// Nothing the app writes is group- or world-readable: the roots, the session
// store's file and its temporary file all stay private.
func TestNothingTheAppCreatesIsGroupOrWorldReadable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	clearXDG(t)
	roots, err := ResolveRoots("")
	if err != nil {
		t.Fatalf("ResolveRoots: %v", err)
	}
	if err := roots.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	store := Store{Path: roots.StateFile(LastSessionFile)}
	if err := store.Write("3f2a1b7c-0000-4000-8000-000000000000"); err != nil {
		t.Fatalf("Store.Write: %v", err)
	}

	// Walk the app's own roots, not the test harness's temp home: the property is
	// about what this app creates.
	for _, root := range []string{roots.Data, roots.State, roots.Cache, roots.Config, roots.Runtime} {
		if err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if perm := info.Mode().Perm(); perm&0o077 != 0 {
				t.Errorf("%s is %04o — group or world accessible", path, perm)
			}
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	if info, err := os.Stat(store.Path); err != nil {
		t.Fatalf("stat session file: %v", err)
	} else if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("session file is %04o, want 0600", perm)
	}
}

// One reset point: removing the state root leaves the install (the data root)
// intact, and the next launch recreates state.
func TestRemovingTheStateRootIsAResetNotAnUninstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	clearXDG(t)
	roots, err := ResolveRoots("")
	if err != nil {
		t.Fatalf("ResolveRoots: %v", err)
	}
	if err := roots.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	install := roots.DataFile(filepath.Join("core", "manifest.json"))
	if err := os.MkdirAll(filepath.Dir(install), 0o700); err != nil {
		t.Fatalf("seed install: %v", err)
	}
	if err := os.WriteFile(install, []byte(`{"version":"0.1.0"}`), 0o600); err != nil {
		t.Fatalf("seed install file: %v", err)
	}
	store := Store{Path: roots.StateFile(LastSessionFile)}
	if err := store.Write("abc"); err != nil {
		t.Fatalf("Store.Write: %v", err)
	}

	if err := os.RemoveAll(roots.State); err != nil {
		t.Fatalf("reset state: %v", err)
	}
	if _, err := os.Stat(install); err != nil {
		t.Fatalf("the install did not survive a state reset: %v", err)
	}
	if _, err := os.Stat(store.Path); err == nil {
		t.Fatal("the state file survived a state reset")
	}
	if err := roots.Ensure(); err != nil {
		t.Fatalf("Ensure after reset: %v", err)
	}
	if info, err := os.Stat(roots.State); err != nil || !info.IsDir() {
		t.Fatalf("state root was not recreated: %v", err)
	}
}
