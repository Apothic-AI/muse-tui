package lifecycle

// The child's environment and argv are built here, not inherited, because the
// inherited environment is where this project's worst seam bugs came from: an
// exported MUSE_LINK_TRANSPORT reached the child, a MUSE_* variable and a flag
// could disagree about the state root, and a stale .env could carry a token into
// a process that never needed one.
//
// Implements docs/design/lifecycle.md §6.3: the user sets no variable, the
// parent passes an OS-minimum ambient set, and every value the core needs
// arrives as an argument.

import (
	"path/filepath"
	"sort"
	"strings"
)

// FixedPATH is the PATH the child gets. It is for the tools the core itself runs
// (system.run), never for finding the core: resolution uses absolute paths.
const FixedPATH = "/usr/bin:/bin"

// HomeKey is the one inherited value the app resolves itself and passes on.
const HomeKey = "HOME"

// allowExact are the inherited keys that pass through unchanged. HOME and PATH
// are handled separately because their values are not inherited.
var allowExact = map[string]bool{"TMPDIR": true, "LANG": true}

// allowPrefix are the inherited key families that pass through unchanged:
// locale categories, and herdr's pane identity (a no-op outside a pane, and the
// one optional ambient the core reads on purpose).
var allowPrefix = []string{"LC_", "HERDR_"}

// ChildEnv builds the environment the core is spawned with, from an explicit
// allowlist. parent is the parent's environment (os.Environ at the call site, a
// fixed slice in a test); a key nobody names here cannot reach the child even
// when the parent has it. HOME is passed in because the app resolves it itself —
// possibly from the passwd entry, when HOME was unset. PATH is fixed, not
// inherited: resolution never consults PATH, and the child gets a known one for
// the tools it runs.
func ChildEnv(home string, parent []string) []string {
	set := map[string]string{HomeKey: home, "PATH": FixedPATH}
	for _, entry := range parent {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" || value == "" {
			continue
		}
		if _, taken := set[key]; taken {
			continue
		}
		if allowExact[key] {
			set[key] = value
			continue
		}
		for _, prefix := range allowPrefix {
			if strings.HasPrefix(key, prefix) {
				set[key] = value
				break
			}
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+set[k])
	}
	return out
}

// Allowed reports whether key may reach the child. It is the allowlist itself,
// exported so a test can assert the spawned process against the same list rather
// than a copy of it.
func Allowed(key string) bool {
	if key == HomeKey || key == "PATH" {
		return true
	}
	if allowExact[key] {
		return true
	}
	for _, prefix := range allowPrefix {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// Spawn is the fact set the argv is built from: exactly the four muse-core
// flags, with the two optional ones omitted when they were not given.
type Spawn struct {
	// Transport is "mock", "service" or "real". It is always passed, and an
	// empty value here means SERVICE: the ordinary live path is the musegadget
	// service socket, and "real" is the direct-Link fallback a person asks for
	// explicitly (swarm-q9h5). The previous comment claimed an absent flag meant
	// "real" on the core side; that stopped being true when swarm-erj.45 made the
	// core's own default "service", and a comment stating the opposite of the code
	// is how this app went on spawning the fallback.
	Transport string
	// StateDir is where the mock transport keeps chats.
	StateDir string
	// SDKSource is --sdk-src; empty means the artifact's bundled SDK subset.
	SDKSource string
	// Endpoint is --endpoint; empty means the SDK's own default socket.
	Endpoint string
}

// Argv is the command to spawn: the entry point, any override arguments, then
// the flags. Nothing here comes from a variable.
func (c Core) Argv(s Spawn) []string {
	argv := append([]string{c.Path}, c.Args...)
	transport := s.Transport
	if transport == "" {
		// The service socket, matching muse-core's DEFAULT_TRANSPORT. Never "real":
		// the direct Link needs the full SDK and is the documented fallback.
		transport = "service"
	}
	argv = append(argv, "--transport", transport)
	if s.StateDir != "" {
		argv = append(argv, "--state-dir", filepath.Clean(s.StateDir))
	}
	if s.SDKSource != "" {
		argv = append(argv, "--sdk-src", filepath.Clean(s.SDKSource))
	}
	if s.Endpoint != "" {
		argv = append(argv, "--endpoint", filepath.Clean(s.Endpoint))
	}
	return argv
}
