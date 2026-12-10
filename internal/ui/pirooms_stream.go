package ui

import (
	"os"
	"os/exec"
	"strings"
)

// piRoomsStreamFactory builds the factory that opens the session's stream, or
// returns the reason it cannot.
//
// A REASON is returned alongside the factory rather than an error, because the two
// missing things have different remedies and neither is a failure of the session:
// a missing CLI points at MUSE_PI_ROOMS_CLI, and a missing interpreter points at
// MUSE_NODE. A session with no stream simply has no wake path, which is a state.
//
// The interpreter is resolved the same way the Python bridge resolves it
// (muse-core dropins/rooms.py node): MUSE_NODE wins over a PATH lookup. That is
// load-bearing on this machine, where node is NOT on PATH.
func piRoomsStreamFactory() (func() (streamSource, func(), error), string) {
	cliPath, cliHow := resolvePiRoomsCLI()
	if cliPath == "" {
		return nil, cliHow
	}
	nodeBin, nodeHow := nodeInterpreter()
	if nodeBin == "" {
		return nil, nodeHow
	}
	name := piRoomsIdentity()
	return func() (streamSource, func(), error) {
		return streamFromCommand([]string{nodeBin, cliPath, "watch", "--inbox", name})
	}, cliHow + " via " + nodeHow
}

// nodeInterpreter returns the node to run the CLI with, and how it was found.
func nodeInterpreter() (path string, how string) {
	if value := strings.TrimSpace(os.Getenv("MUSE_NODE")); value != "" {
		return value, "MUSE_NODE" // an explicit value beats a PATH lookup
	}
	if found, err := exec.LookPath("node"); err == nil {
		return found, "PATH" // the override is a convenience, not the only route
	}
	return "", "no node found; set MUSE_NODE" // stated, not guessed at
}

// piRoomsIdentity names the inbox this session reads. PI_ROOMS_NAME is set at spawn
// from the tab label; absent it, the name is derived and is said to be.
func piRoomsIdentity() string {
	if name := strings.TrimSpace(os.Getenv("PI_ROOMS_NAME")); name != "" {
		return name
	}
	return "muse" // a default, named here so a reader can find where it came from
}
