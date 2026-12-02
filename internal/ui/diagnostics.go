package ui

// The core's diagnostics, on demand.
//
// muse-core explains its failures on stderr — a Python traceback, a
// LinkUnavailable reason, "unknown transport service". ACP runs on stdout, so
// those lines never reach the conversation as messages and must not be dressed up
// to look like something Muse said. They are kept by the ACP client in a bounded
// ring and mirrored to a log file under the app's state root, and shown here under
// an explicit diagnostics label — both as a /logs command in the transcript and as
// a section of the hamburger's Settings panel.
//
// Both views say where the file is, because a path is what makes a crash report
// possible, and both say when there is no file (a read-only root, a full disk):
// diagnostics being unavailable is never allowed to look like diagnostics being
// empty.

import (
	"fmt"
	"strings"
)

// diagnosticsWhere is the location sentence for this launch: where the log is, or
// why there is none. A write that starts failing mid-session is folded in, so the
// panel never claims a file is current when it stopped being written.
func (m Model) diagnosticsWhere() string {
	where := m.diagWhere
	if where == "" {
		where = "not configured: this launch keeps the core's stderr in memory only"
	}
	if m.client != nil {
		if err := m.client.DiagnosticsErr(); err != nil {
			where += " · writing stopped: " + err.Error()
		}
	}
	return where
}

// stderrReport is the /logs body: where the log is, the last lines the core wrote,
// the buffer's size, and what it had to drop. It never returns an empty string —
// an empty capture is stated, not rendered as nothing.
func (m Model) stderrReport() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s", m.diagnosticsWhere())
	if m.client == nil {
		return b.String() + "\nno core is attached to this client, so there is no stderr to read"
	}

	bound := humanBytes(m.client.StderrLimit())
	if m.client.StderrEmpty() {
		fmt.Fprintf(&b, "\nnothing captured on stderr — the core has not written to it "+
			"(the buffer keeps the last %s)", bound)
		return b.String()
	}

	lines := m.client.StderrTail(12)
	fmt.Fprintf(&b, "\nlast %d line(s) of muse-core stderr · the buffer keeps the last %s",
		len(lines), bound)
	for _, line := range lines {
		b.WriteString("\n  " + line)
	}
	if note := m.client.StderrNote(); note != "" {
		b.WriteString("\n" + note)
	}
	return b.String()
}

// diagnosticsLines is the Settings panel's section: where the log is, then the
// same tail as /logs. A nil reader means no core is wired, which is said rather
// than drawn as an empty section.
func (s *Surfaces) diagnosticsLines(read func() ([]string, string), where func() string) []panelLine {
	lines := []panelLine{
		{text: "", style: muted},
		{text: "Diagnostics · core stderr (not Muse)", style: s.sectionStyle()},
	}
	if where != nil {
		lines = append(lines, panelLine{text: where(), style: muted})
	}
	if read == nil {
		return append(lines, fieldLine("stderr", "no core is attached to read"))
	}
	tail, note := read()
	if len(tail) == 0 {
		lines = append(lines, fieldLine("stderr", "nothing captured — the core has not written to it"))
	} else {
		for _, line := range tail {
			lines = append(lines, panelLine{text: "  " + line, style: muted})
		}
	}
	if note != "" {
		lines = append(lines, panelLine{text: note, style: warnStyle})
	}
	return lines
}
