package ui

import (
	"os"
	"path/filepath"
	"strings"
)

// The pi-rooms CLI, resolved on the Go side with the SAME precedence the Python
// bridge uses (muse-core/src/muse_core/dropins/rooms.py resolve_cli):
//
//	MUSE_PI_ROOMS_CLI, then PI_ROOMS_CLI, then the yellowstone checkout.
//
// Two resolvers of one question is the risk this file accepts, and the mitigation is
// a test rather than shared code: TestBothResolversAgree runs the Python resolver
// and the Go one over the same environment and requires the same answer. A copy is
// only safe while nothing changes it, and this is exactly the kind of constant that
// does.
//
// The reason a session needs this at all: the stream is started by the session
// (open decision 3), so the session must be able to name the command without asking
// the Python bridge to name it first.

// piRoomsCLIEnv names the overrides in the order they are tried.
var piRoomsCLIEnv = []string{"MUSE_PI_ROOMS_CLI", "PI_ROOMS_CLI"}

// piRoomsCLICandidates returns the defaults, home first.
func piRoomsCLICandidates() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, "Code", "yellowstone",
			"src", "pi-extensions", "pi-rooms", "cli.ts"))
	}
	out = append(out, "/usr/local/share/pi-rooms/cli.ts")
	return out
}

// expandUser resolves a leading ~ the way Path.expanduser does.
func expandUser(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(value, "~"))
		}
	}
	return value
}

// resolvePiRoomsCLI returns the path and how it was reached. A set-but-missing
// override is reported as such rather than falling through, so a wrong override is
// not silently answered by a different route.
func resolvePiRoomsCLI() (path string, how string) {
	for _, env := range piRoomsCLIEnv {
		value := strings.TrimSpace(os.Getenv(env))
		if value == "" {
			continue
		}
		candidate := expandUser(value)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, env
		}
		return "", env + " is set but is not a file: " + candidate
	}
	for _, candidate := range piRoomsCLICandidates() {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, "default " + candidate
		}
	}
	return "", "no pi-rooms CLI found; set MUSE_PI_ROOMS_CLI or PI_ROOMS_CLI"
}
