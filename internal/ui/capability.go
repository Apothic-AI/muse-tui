package ui

// Which Muse-app surfaces the Link can actually read, as muse-core answers it
// over ACP instead of as this client remembers it (swarm-erj.75).
//
// The gap sentences the panels draw are a claim about the other half of the app:
// "the Link has no feed read". That claim is checkable at the other end, so it is
// checked there. At startup the client asks the core's capability method and
// draws the answer it gets.

import (
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// capabilityMethod is muse-core's answer to "which Muse-app surfaces can this
// channel read, and why not the rest". The core advertises it as an extension at
// initialize (muse-core/src/muse_core/extensions.py), so a core that cannot answer
// it is a core that does not know the method, and the client says so.
const capabilityMethod = "_ai.apothic/muse/core/surfaces"

// capabilityEntry is one surface's answer. An unsupported entry carries the
// reason, the evidence that was checked, and what would close it. A supported one
// carries the methods that supply it. Decoding only these fields is what keeps
// content off the screen through the map: an entry has no field to smuggle rows in.
type capabilityEntry struct {
	supported    bool
	via          []string
	reason       string
	evidence     string
	wouldCloseIt string
}

// capabilitiesMsg carries the map, the sentence saying when it was checked, and
// why a core that was asked did not answer.
type capabilitiesMsg struct {
	capabilities map[SurfaceID]capabilityEntry
	checked      string
	err          error
}

// Capability asks the core what the Link can read. It returns nil when there is no
// client to ask, so a model built by hand issues no request and states no failure
// it did not have.
func (s *Surfaces) Capability() tea.Cmd {
	if s.send == nil {
		return nil
	}
	send := s.send
	return func() tea.Msg {
		out, err := send(capabilityMethod, nil)
		if err != nil {
			return capabilitiesMsg{err: err}
		}
		if failed, reason := failureOf(out); failed {
			return capabilitiesMsg{err: errors.New(reason)}
		}
		caps, checked := decodeCapabilities(out)
		if len(caps) == 0 {
			return capabilitiesMsg{err: fmt.Errorf("%s answered no surfaces", capabilityMethod)}
		}
		return capabilitiesMsg{capabilities: caps, checked: checked}
	}
}

// decodeCapabilities reads the map's own shape and ignores everything else: the
// client never renders the wire, only what it understood from the wire.
func decodeCapabilities(out map[string]any) (map[SurfaceID]capabilityEntry, string) {
	checked, _ := out["checked"].(string)
	raw, ok := out["surfaces"].(map[string]any)
	if !ok {
		return nil, checked
	}
	caps := make(map[SurfaceID]capabilityEntry, len(raw))
	for name, value := range raw {
		entry, ok := value.(map[string]any)
		if !ok {
			continue
		}
		capability := capabilityEntry{}
		capability.supported, _ = entry["supported"].(bool)
		capability.reason, _ = entry["reason"].(string)
		capability.evidence, _ = entry["evidence"].(string)
		capability.wouldCloseIt, _ = entry["would_close_it"].(string)
		capability.via = stringList(entry["via"])
		caps[SurfaceID(name)] = capability
	}
	return caps, checked
}

// stringList reads a JSON array of strings as json.Unmarshal left it.
func stringList(value any) []string {
	switch items := value.(type) {
	case []string:
		return items
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// readMethodFor is the method this build will call to read id, when the map named
// one: the advertised method whose last segment is the surface's own name. That is
// a convention stated here once rather than re-guessed per surface - Feed is read by
// a method ending in "/feed". An advertised surface with no such method is a gap in
// this build, and the panel says that in those words instead of drawing empty rows.
func (entry capabilityEntry) readMethodFor(id SurfaceID) (string, bool) {
	for _, method := range entry.via {
		if i := strings.LastIndexByte(method, '/'); i >= 0 && method[i+1:] == string(id) {
			return method, true
		}
	}
	return "", false
}

// gapLines is the panel for a surface this channel cannot supply. Three answers
// are kept apart instead of merged into one sentence:
//
//   - no core answered the capability question: this build's own copy of the
//     discovery (staticGapLines), which is what every panel drew before .75 and
//     must stay byte-identical, because an unreachable core is not a new fact
//     about the Link;
//   - the core answered "unsupported": the core's reason, its evidence
//     and what would close it. The core is the half that can see the SDK, so its
//     sentence outranks ours;
//   - the core answered "supported": not a Link gap at all. The gap is in this
//     build, and the panel says which method would read it.
//
// The bead id is drawn in all three cases it applies to: it is this space's
// tracker for the ask, which the core map does not know about.
func (s *Surfaces) gapLines(sf surface) []panelLine {
	entry, known := s.capabilities[sf.id]
	if !known {
		return staticGapLines(sf)
	}
	if entry.supported {
		return buildGapLines(sf, entry)
	}
	reason := entry.reason
	if reason == "" {
		reason = sf.gap
	}
	lines := []panelLine{
		{text: "", style: muted},
		{text: "⚠  unavailable over Link", style: warnStyle},
		{text: reason, style: warnStyle},
	}
	closing := "Link read methods for these surfaces"
	if entry.wouldCloseIt != "" {
		closing = entry.wouldCloseIt
	}
	lines = append(lines, panelLine{
		text:  "closing it: " + sf.bead + " — " + closing,
		style: muted,
	})
	// The evidence is the longest sentence here and the least actionable, so it
	// comes last: a short pane clips the tail, never the bead.
	if entry.evidence != "" {
		lines = append(lines, panelLine{text: "checked: " + entry.evidence, style: muted})
	}
	return append(lines,
		panelLine{text: "", style: muted},
		panelLine{text: "No rows are drawn here: a placeholder would read as real content.", style: muted},
	)
}

// buildGapLines is the panel for a surface the core says the Link CAN read while
// this build still draws no reader for it. That is not a Link gap and must not be
// drawn as one: the sentence names the method that would read it and says where the
// gap is.
func buildGapLines(sf surface, entry capabilityEntry) []panelLine {
	lines := []panelLine{
		{text: "", style: muted},
		{text: "⚠  the Link can read this; this build cannot", style: warnStyle},
	}
	if method, ok := entry.readMethodFor(sf.id); ok {
		lines = append(lines, panelLine{
			text: "muse-core answers " + method + " for " + sf.title + ". No reader is wired " +
				"for it in this build: the gap is here, not at the other end.",
			style: warnStyle,
		})
	} else if len(entry.via) > 0 {
		lines = append(lines, panelLine{
			text: "muse-core advertises " + sf.title + " over " + strings.Join(entry.via, ", ") +
				", but no reader is wired for it in this build: the gap is here, not at the other end.",
			style: warnStyle,
		})
	}
	return append(lines,
		panelLine{text: "", style: muted},
		panelLine{text: "No rows are drawn here: a placeholder would read as real content.", style: muted},
	)
}

// readMethod reports the method to issue for id, when the core named one.
func (s *Surfaces) readMethod(id SurfaceID) (string, bool) {
	entry, known := s.capabilities[id]
	if !known || !entry.supported {
		return "", false
	}
	return entry.readMethodFor(id)
}

// surfaceAnswer is one reply to a read this build issued because the core
// advertised the method. Only the fact of the answer is kept: no field of it is
// guessed at, because a guessed field name is a fabricated row.
type surfaceAnswer struct {
	method string
	err    error
}

// surfaceReadMsg carries that reply.
type surfaceReadMsg struct {
	id     SurfaceID
	method string
	err    error
}

// readCmd issues the read the map named. It decodes no fields: this build has no
// row renderer for these surfaces yet, and stating what came back is honest while
// inventing rows from it would not be.
func readCmd(send sendFunc, id SurfaceID, method string) tea.Cmd {
	return func() tea.Msg {
		if send == nil {
			return surfaceReadMsg{id: id, method: method,
				err: errors.New("no ACP client: this client is not connected to muse-core")}
		}
		if _, err := send(method, nil); err != nil {
			return surfaceReadMsg{id: id, method: method, err: err}
		}
		return surfaceReadMsg{id: id, method: method}
	}
}

// answeredLines states what came back from a read of an advertised surface. The
// answer is one fact and "this build has no row renderer" is another; both are
// said, so a reader cannot mistake the second for the first and take an unparsed
// reply for an empty surface.
func (s *Surfaces) answeredLines(sf surface, answer surfaceAnswer) []panelLine {
	head := "answered · " + answer.method
	if answer.err != nil {
		head = "did not answer · " + answer.method
	}
	lines := []panelLine{
		{text: "", style: muted},
		{text: head, style: s.sectionStyle()},
	}
	if answer.err != nil {
		lines = append(lines, panelLine{text: answer.err.Error(), style: warnStyle})
	} else {
		lines = append(lines, panelLine{
			text: "muse-core answered this read. No row renderer for " + sf.title +
				" is wired in this build, so the answer is not drawn as rows.",
			style: muted,
		})
	}
	return append(lines,
		panelLine{text: "", style: muted},
		panelLine{text: "No rows are drawn here: a placeholder would read as real content.", style: muted},
	)
}
