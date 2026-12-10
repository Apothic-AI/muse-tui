package ui

// The Devices panel's drop-in tools row (swarm-e4cl).
//
// The SDK reads its commands directory once, when the service starts, so what
// this lists is what the service would pick up on its next start. It is not a
// claim that the agent can already call them, and the row says which directory
// it read so the two cannot be confused.

import (
	"os"
	"sort"
	"strings"

	"github.com/Apothic-AI/muse-tui/internal/provision"
)

// dropinNames lists the drop-in tool names in a commands directory, without
// writing anything. It returns the names and the reason the read failed, so a
// caller can tell "none installed" from "could not look".
func dropinNames(dir string) ([]string, string) {
	if dir == "" {
		dir = provision.CommandsDir()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err.Error()
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		// Only command definitions count: a directory and any other file in the
		// tree are not tools the agent can call.
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(entry.Name(), ".json"))
	}
	sort.Strings(names)
	return names, ""
}

// shortReason keeps an os error to the part that explains it. os.ReadDir's
// error repeats the path, and the path is already the row's subject.
func shortReason(why string) string {
	if idx := strings.LastIndex(why, ": "); idx >= 0 && idx+2 < len(why) {
		return why[idx+2:]
	}
	return why
}

// dropinField renders the row. Every outcome is stated: the names, the fact that
// none are installed, or the directory it could not read.
func dropinField(dir string) panelLine {
	names, why := dropinNames(dir)
	switch {
	case why != "":
		// The value column is narrow: the reason is shortened so the row stays
		// on one line and does not displace the health rows below it.
		return fieldLine("drop-in tools", "not read: "+shortReason(why))
	case len(names) == 0:
		return fieldLine("drop-in tools", "— none installed")
	}
	return fieldLine("drop-in tools", strings.Join(names, ", "))
}
