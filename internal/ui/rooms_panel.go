package ui

// The Devices panel's pi-rooms rows (swarm-lf4g).
//
// Both rows answer a question the bridge's own results depend on, so the panel is
// where a reader can check them without running anything:
//
//   - the IDENTITY a process resolves to. A lane's name comes from its tab label
//     at spawn; a process launched outside that gets a derived cwd+pid name. The
//     row says which of those happened rather than showing an empty value that
//     could mean either.
//   - the STORE the bridge reads, and whether it is there. The store root is a
//     deployment choice (shared versus per-space), so the row names the root and
//     marks an override.
//
// Nothing is shelled out here. dropinField reads a directory synchronously for the
// same reason: a panel row must not block on a subprocess to draw itself.

import (
	"os"
	"path/filepath"
	"strings"
)

const roomsNameEnv = "PI_ROOMS_NAME"
const roomsDirEnv = "PI_ROOMS_DIR"
const defaultRoomsStore = ".pi/agent/rooms"

// identityField reports the rooms identity this process resolves to.
func identityField() panelLine {
	name := strings.TrimSpace(os.Getenv(roomsNameEnv))
	if name == "" {
		// Kept short on purpose. The value column is narrow: a sentence here is
		// clipped by the frame, and a clipped row reads as a truncated fact rather than
		// as a full one (the goldens showed exactly that).
		return fieldLine("rooms identity", "- unset: derived from cwd+pid")
	}
	return fieldLine("rooms identity", name)
}

// storeField reports which store the bridge reads, whether it exists, and whether
// the root was overridden. An absent store and an unreadable one are different
// statements and are not merged into one line.
func storeField() panelLine {
	store := strings.TrimSpace(os.Getenv(roomsDirEnv))
	overridden := store != ""
	if !overridden {
		home, err := os.UserHomeDir()
		if err != nil {
			return fieldLine("rooms store", "not read: "+shortReason(err.Error()))
		}
		store = filepath.Join(home, filepath.FromSlash(defaultRoomsStore))
		// Abbreviated for the same reason the row text is: a full home path pushes
		// the tail of the value past the frame.
		if strings.HasPrefix(store, home) {
			store = "~" + strings.TrimPrefix(store, home)
		}
	}
	info, err := os.Stat(store)
	if err != nil {
		return fieldLine("rooms store", store+" - absent")
	}
	if !info.IsDir() {
		return fieldLine("rooms store", store+" - present but not a directory")
	}
	if overridden {
		return fieldLine("rooms store", store+" (override)")
	}
	return fieldLine("rooms store", store)
}
