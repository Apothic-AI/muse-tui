package ui

// The core's diagnostics, on demand.
//
// muse-core explains its failures on stderr — a Python traceback, a
// LinkUnavailable reason, "unknown transport service". ACP runs on stdout, so
// those lines never reach the conversation as messages and must not be dressed up
// to look like something Muse said. They are kept by the ACP client in a bounded
// ring and shown here under an explicit diagnostics label, both as a /logs
// command in the transcript and as a section of the hamburger's Settings panel.

import (
	"fmt"
	"strings"
)

// stderrReport is the /logs body: the last lines the core wrote to stderr, the
// buffer's size, and what it had to drop. It never returns an empty string — an
// empty capture is stated, not rendered as nothing.
func (m Model) stderrReport() string {
	if m.client == nil {
		return "no core is attached to this client, so there is no stderr to read"
	}
	bound := humanBytes(m.client.StderrLimit())
	if m.client.StderrEmpty() {
		return fmt.Sprintf("nothing captured on stderr — the core has not written to it "+
			"(the buffer keeps the last %s)", bound)
	}

	lines := m.client.StderrTail(12)
	var b strings.Builder
	fmt.Fprintf(&b, "last %d line(s) of muse-core stderr · the buffer keeps the last %s",
		len(lines), bound)
	for _, line := range lines {
		b.WriteString("\n  " + line)
	}
	if note := m.client.StderrNote(); note != "" {
		b.WriteString("\n" + note)
	}
	return b.String()
}

// diagnosticsLines is the Settings panel's section: the same truth as /logs,
// laid out as panel lines. A nil reader means no core is wired, which is said
// rather than drawn as an empty section.
func diagnosticsLines(read func() ([]string, string)) []panelLine {
	lines := []panelLine{
		{text: "", style: muted},
		{text: "Diagnostics · core stderr (not Muse)", style: sectionStyle},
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
