package ui

// Extension reply decoders: the layer between an envelope and the transcript.
//
// design-system.md 1.5 and 10: no payload reaches the screen. Every method this
// shell calls has a decoder here that turns the envelope's payload into labels,
// sentences and numbers with units. A method without one gets a counted
// sentence naming /raw - never a JSON dump - and jsonBody is reachable only from
// /raw, which is the deliberate developer escape hatch.
//
// The decoders are pure: a map in, lines out. That is what lets a golden pin
// them without a terminal, and what keeps the copy in one place instead of in a
// closure at each call site.

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/Apothic-AI/muse-tui/internal/wizard"
)

// unknownValue is the word a row shows when the reply did not carry the field.
// A word, not an empty cell and not a zero: a zero is a measurement this reply
// did not make, and printing one would invent a reading.
const unknownValue = "unknown"

// replyIndent keeps a decoded block under its title rather than flush with the
// transcript's left edge.
const replyIndent = "  "

// replyRow is one label/value row with the label padded to a fixed column, so a
// set of facts lines up and can be scanned instead of read.
func replyRow(label, value string) string {
	const labelWidth = 14
	return replyIndent + label + strings.Repeat(" ", max(labelWidth-len(label), 1)) + value
}

// orUnknown is the one place an absent string becomes a word.
func orUnknown(v string) string {
	if strings.TrimSpace(v) == "" {
		return unknownValue
	}
	return v
}

// orEmpty turns a panel helper's absence word back into absence. The panel says
// "not reported" and a transcript row says "unknown"; without this the same
// missing field would be spelled two ways in one app.
func orEmpty(v string) string {
	if v == "not reported" {
		return ""
	}
	return v
}

// maybeRow is a row that is either its value or the absence word.
func maybeRow(label, value string) string {
	return replyRow(label, orUnknown(value))
}

// flagWord says yes or no, and unknown when the reply carried no flag at all.
func flagWord(v, present bool) string {
	if !present {
		return unknownValue
	}
	return yesNo(v)
}

// -- link status ------------------------------------------------------------

// statusReport is the four live facts /status renders, plus the name Muse
// reports when it reports one.
type statusReport struct {
	Transport      string
	Paired         bool
	HavePaired     bool
	Registered     bool
	HaveRegistered bool
	NodeID         string
	MuseName       string
	Detail         string
}

// decodeStatus reads a link/status payload. A field the payload omits stays
// absent, which the rows then say in words rather than guessing.
func decodeStatus(out map[string]any) statusReport {
	r := statusReport{
		Transport: deviceString(out, "transport"),
		NodeID:    deviceString(out, "node_id"),
		MuseName:  deviceString(out, "muse_name"),
		Detail:    deviceString(out, "detail"),
	}
	r.Paired, r.HavePaired = deviceBool(out, "paired")
	r.Registered, r.HaveRegistered = deviceBool(out, "registered")
	return r
}

// Mock reports whether this status came from the mock transport.
func (r statusReport) Mock() bool { return strings.EqualFold(r.Transport, "mock") }

// Lines decodes the report into rows.
//
// In mock the pairing and registration rows say "not available in mock" rather
// than "no": mock status reports paired:false by construction (link.py), so
// "no" would read as a fact about a device instead of a fact about the world
// this build is in. The transport's own sentence is printed verbatim beneath.
func (r statusReport) Lines() []string {
	lines := []string{maybeRow("transport", r.Transport)}
	if r.Mock() {
		lines = append(lines,
			replyRow("pairing", "not available in mock"),
			replyRow("registered", "not available in mock"),
			replyRow("node", "not reported"),
		)
		lines = append(lines, mockSentence(r.Detail))
		return lines
	}
	lines = append(lines,
		replyRow("paired", flagWord(r.Paired, r.HavePaired)),
		replyRow("registered", flagWord(r.Registered, r.HaveRegistered)),
		maybeRow("node", r.NodeID),
	)
	if r.MuseName != "" {
		lines = append(lines, replyRow("muse", r.MuseName))
	}
	if r.Detail != "" {
		lines = append(lines, r.Detail)
	}
	return lines
}

// mockSentence is the mock transport's own description. The documented sentence
// is the fallback for a reply that carried no detail: it is the one line that
// stops a mock run from being read as a device result.
func mockSentence(detail string) string {
	if strings.TrimSpace(detail) != "" {
		return detail
	}
	return "mock transport: no pairing, no live Muse"
}

// -- device health ----------------------------------------------------------

// healthReply decodes device.health into rows with units. Every field is
// optional: the local fallback omits whichever /proc read failed, so a missing
// field is said in words rather than drawn as zero.
func healthReply(out map[string]any) (string, error) {
	lines := []string{
		maybeRow("hostname", deviceString(out, "hostname")),
		maybeRow("version", deviceString(out, "version")),
	}
	if secs, ok := deviceNumber(out, "uptime_s"); ok {
		lines = append(lines, replyRow("uptime", humanUptime(secs)))
	} else {
		lines = append(lines, replyRow("uptime", unknownValue))
	}
	load := ""
	if v, ok := DeviceField(out, "load"); ok {
		load = orEmpty(floatList(v))
	}
	lines = append(lines, maybeRow("load 1/5/15", load))
	lines = append(lines, maybeRow("memory", orEmpty(memoryPair(out))))
	lines = append(lines, maybeRow("disk", orEmpty(sizePair(out, "disk_gb", "GB"))))
	temp := ""
	if c, ok := numberFloat(mustField(out, "temperature_c")); ok {
		temp = fmt.Sprintf("%.1f C", c)
	}
	lines = append(lines, maybeRow("temperature", temp))
	return strings.Join(lines, "\n"), nil
}

// -- failures ---------------------------------------------------------------

// failureSentence renders a failure in the design system's anatomy: what failed,
// why, what to do, what was not changed. Validate gates it, so half an anatomy
// is an error rather than a rendered line.
func failureSentence(n Notice) (string, error) {
	if err := n.Validate(); err != nil {
		return "", err
	}
	parts := []string{strings.TrimSpace(n.What)}
	for _, s := range []string{n.Why, n.Do, n.Kept} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " - "), nil
}

// oneLine folds a reply's reason onto one row: a failure is a sentence, not a
// block, and a newline in the middle of one turns the transcript into a mess.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// failureBody is how an ok:false reply reaches the transcript. The shell's title
// supplies the subject, the core supplies the reason, and the last two parts are
// constant because they are true of every failed extension call: the person can
// ask again, and nothing was written.
func failureBody(method, title, reason string) string {
	n := Notice{
		Class: NoticeFailure,
		What:  oneLine(title) + " did not complete",
		Why:   oneLine(reason),
		Do:    "ask again, or /raw " + method + " to see the reply as it arrived",
		Kept:  "nothing was changed",
	}
	body, err := failureSentence(n)
	if err != nil {
		// Unreachable with the constants above, but a failure path may not be the
		// one that renders nothing: say the safe thing instead.
		return "the request did not complete - " + oneLine(reason) + " - nothing was changed"
	}
	return body
}

// -- musegadget info --------------------------------------------------------

// infoKeys maps the CLI's own labels onto the rows this app shows. A label that
// is not here is dropped: an unknown field is not printed (design-system 10).
var infoKeys = map[string]string{
	"version":    "version",
	"nodeid":     "node",
	"node":       "node",
	"blename":    "bluetooth name",
	"name":       "bluetooth name",
	"devicename": "bluetooth name",
	"sdktoken":   "sdk token",
	"token":      "sdk token",
	"paired":     "paired",
	"pairing":    "paired",
	"transport":  "transport",
}

// infoOrder is the order rows appear in, so the same reply always reads the same
// way regardless of the order the CLI happens to print its own labels in.
var infoOrder = []string{
	"version", "node", "bluetooth name", "transport", "paired", "sdk token",
}

// tokenFingerprint is the only form of a token that may be printed: its length
// and a SHA-256 prefix, exactly as musegadget/config.py renders it. The CLI
// already prints this shape; recomputing it here means a CLI version that
// printed the token itself could not put one on the screen through us.
func tokenFingerprint(v string) string {
	t := strings.TrimSpace(v)
	if t == "" {
		return unknownValue
	}
	if !looksLikeToken(t) {
		return t
	}
	sum := sha256.Sum256([]byte(t))
	return fmt.Sprintf("%d chars, sha256 %x", len(t), sum[:4])
}

// looksLikeToken reports whether a value is token material rather than a
// description of it.
func looksLikeToken(v string) bool {
	if strings.HasPrefix(v, wizard.TokenPrefix) {
		return true
	}
	return len(v) >= 32 && !strings.ContainsAny(v, " ,;:")
}

// normaliseLabel folds a CLI label to a lookup key: case, spaces, underscores
// and hyphens all vary between versions of the same tool.
func normaliseLabel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, "-", "")
	return strings.Join(strings.Fields(s), "")
}

// parseInfo reads `musegadget info`'s label/value output into rows. It reports
// false when nothing recognisable was found, which is the caller's signal to
// show the CLI's own words rather than invent rows.
func parseInfo(text string) (map[string]string, bool) {
	rows := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		label, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		key, ok := infoKeys[normaliseLabel(label)]
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if key == "sdk token" {
			value = tokenFingerprint(value)
		}
		if value != "" {
			rows[key] = value
		}
	}
	return rows, len(rows) > 0
}

// infoUnreadable recognises the CLI's one-sentence refusal and turns it into the
// failure anatomy: the sentence names a path and a remedy, and the person
// deserves both as fields rather than as a line of chatter.
func infoUnreadable(text string) string {
	line := oneLine(text)
	if !strings.Contains(strings.ToLower(line), "can't access") &&
		!strings.Contains(strings.ToLower(line), "cannot access") {
		return ""
	}
	path := ""
	for _, field := range strings.Fields(line) {
		f := strings.TrimRight(field, ";,.")
		if strings.HasPrefix(f, "/") {
			path = f
			break
		}
	}
	why := "its state directory is root-owned"
	if path != "" {
		why = path + " is root-owned"
	}
	body, err := failureSentence(Notice{
		Class: NoticeFailure,
		What:  "musegadget cannot read its identity",
		Why:   why,
		Do:    "run sudo musegadget info in a terminal, then ask again",
		Kept:  "nothing was changed",
	})
	if err != nil {
		return ""
	}
	return body
}

// infoReply decodes device.info: the CLI's label/value output as rows, its
// refusal as a failure sentence, and its own words when the shape is one this
// build does not know.
func infoReply(out map[string]any) (string, error) {
	text := deviceString(out, "stdout")
	if s := infoUnreadable(text); s != "" {
		return s, nil
	}
	rows, ok := parseInfo(text)
	if !ok {
		return cliRender("info")(out)
	}
	lines := make([]string, 0, len(rows))
	for _, label := range infoOrder {
		if v, ok := rows[label]; ok {
			lines = append(lines, replyRow(label, v))
		}
	}
	return strings.Join(lines, "\n"), nil
}

// -- musegadget doctor ------------------------------------------------------

// checkLevel is one check's outcome. There are three, and they are words before
// they are colours.
type checkLevel int

const (
	checkPass checkLevel = iota
	checkWarn
	checkFail
)

// word is the check's outcome as text, which is what carries it in mono.
func (l checkLevel) word() string {
	switch l {
	case checkFail:
		return "fail"
	case checkWarn:
		return "warn"
	}
	return "ok"
}

// doctorCheck is one line of `musegadget doctor`.
type doctorCheck struct {
	Level  checkLevel
	Area   string
	Detail string
	Note   string
}

// parseDoctor reads doctor's bracketed report:
//
//	[FAIL] Pairing: Cannot read saved pairing.
//	  Run sudo musegadget doctor to read the root-owned state directory.
//
// A line that is neither a check, an indented note, the header nor a blank makes
// the whole parse fail: half a decoded report is worse than the CLI's own words.
func parseDoctor(text string) (version string, checks []doctorCheck, ok bool) {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			tag, rest, found := strings.Cut(strings.TrimPrefix(trimmed, "["), "]")
			if !found {
				return "", nil, false
			}
			level, known := doctorLevel(tag)
			if !known {
				return "", nil, false
			}
			area, detail, hasDetail := strings.Cut(strings.TrimSpace(rest), ":")
			check := doctorCheck{Level: level, Area: strings.TrimSpace(area)}
			if hasDetail {
				check.Detail = strings.TrimSpace(detail)
			}
			checks = append(checks, check)
			continue
		}
		if line != trimmed && len(checks) > 0 {
			note := strings.TrimSpace(line)
			if checks[len(checks)-1].Note == "" {
				checks[len(checks)-1].Note = note
			}
			continue
		}
		if version == "" && strings.Contains(strings.ToLower(trimmed), "version") {
			version = parenVersion(trimmed)
			continue
		}
		return "", nil, false
	}
	if len(checks) == 0 {
		return "", nil, false
	}
	return version, checks, true
}

// doctorLevel maps a bracketed tag onto a level.
func doctorLevel(tag string) (checkLevel, bool) {
	switch strings.ToUpper(strings.TrimSpace(tag)) {
	case "OK", "PASS":
		return checkPass, true
	case "WARN", "WARNING":
		return checkWarn, true
	case "FAIL", "FAILED", "ERROR":
		return checkFail, true
	}
	return checkPass, false
}

// parenVersion is the text inside the last "(...)" on a line, without the word
// "version": "Muse Gadget doctor (version 0.1.0)" answers "0.1.0".
func parenVersion(line string) string {
	open := strings.LastIndex(line, "(")
	closeAt := strings.LastIndex(line, ")")
	if open < 0 || closeAt <= open {
		return ""
	}
	inner := strings.TrimSpace(line[open+1 : closeAt])
	inner = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(inner), "version"))
	return inner
}

// doctorReply decodes device.doctor: one row per check, a count, and the remedy
// the first failure carried. The CLI's exit code is deliberately not printed: a
// check list is the answer, and a code is not (design-system 10).
func doctorReply(out map[string]any) (string, error) {
	version, checks, ok := parseDoctor(deviceString(out, "stdout"))
	if !ok {
		return cliRender("doctor")(out)
	}
	areaWidth := 0
	for _, c := range checks {
		areaWidth = max(areaWidth, len(c.Area))
	}
	areaWidth = min(areaWidth, 18)

	lines := make([]string, 0, len(checks)+2)
	if version != "" {
		lines = append(lines, "musegadget "+version)
	}
	pass, warn, fail := 0, 0, 0
	for _, c := range checks {
		switch c.Level {
		case checkFail:
			fail++
		case checkWarn:
			warn++
		default:
			pass++
		}
		word := c.Level.word()
		lines = append(lines, replyIndent+word+strings.Repeat(" ", max(6-len(word), 1))+
			c.Area+strings.Repeat(" ", max(areaWidth-len(c.Area), 1))+c.Detail)
	}
	summary := fmt.Sprintf("%d of %d checks pass", pass, len(checks))
	if warn > 0 {
		summary += fmt.Sprintf(" - %d warned", warn)
	}
	if fail > 0 {
		summary += fmt.Sprintf(" - %d failed", fail)
	}
	lines = append(lines, summary)
	if remedy := firstRemedy(checks); remedy != "" {
		lines = append(lines, "remedy: "+remedy)
	}
	return strings.Join(lines, "\n"), nil
}

// firstRemedy is the note under the first failing check: the person gets one
// next action, not a list of everything that is wrong.
func firstRemedy(checks []doctorCheck) string {
	for _, c := range checks {
		if c.Level == checkFail && c.Note != "" {
			return c.Note
		}
	}
	return ""
}

// -- link history -----------------------------------------------------------

// historyReply decodes link/history: how many events arrived and what they said.
// An event with no text is named by its kind; an event with neither is counted
// rather than dropped silently.
func historyReply(out map[string]any) (string, error) {
	list, _ := out["events"].([]any)
	lines := []string{fmt.Sprintf("%d %s in this chat", len(list), plural(len(list), "event"))}
	other := 0
	for _, item := range list {
		event, ok := item.(map[string]any)
		if !ok {
			other++
			continue
		}
		role := orUnknown(firstString(event, "role"))
		text := oneLine(firstString(event, "text"))
		if text == "" {
			if kind := firstString(event, "event", "type"); kind != "" {
				lines = append(lines, replyIndent+padLabel(role, 5)+kind)
				continue
			}
			other++
			continue
		}
		lines = append(lines, replyIndent+padLabel(role, 5)+snippet(text, 72))
	}
	if other > 0 {
		lines = append(lines, fmt.Sprintf("%d %s carried no text", other, plural(other, "event")))
	}
	return strings.Join(lines, "\n"), nil
}

// firstString is the first non-empty string among keys.
func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// padLabel pads to width, never truncating: a label that does not fit is shown
// whole and pushes its value rather than losing a word.
func padLabel(s string, width int) string {
	return s + strings.Repeat(" ", max(width-len(s), 0))
}

// snippet shortens one line of chat text for a list row.
func snippet(s string, width int) string {
	if len(s) <= width {
		return s
	}
	cut := width - 3
	if cut < 0 {
		cut = 0
	}
	return strings.TrimSpace(s[:cut]) + "..."
}

// plural is "s" for anything but one.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// -- the unknown method and the escape hatch --------------------------------

// envelopeKeys are the envelope's own fields; a reply that is not the normalised
// envelope is counted whole.
var envelopeKeys = map[string]bool{"ok": true, "method": true, "error": true, "payload": true}

// replyFieldCount is how many fields a reply carried: the payload's own fields
// when there is a payload, otherwise the fields that are not the envelope's.
func replyFieldCount(out map[string]any) int {
	if payload, ok := out["payload"].(map[string]any); ok {
		return len(payload)
	}
	n := 0
	for k := range out {
		if !envelopeKeys[k] {
			n++
		}
	}
	return n
}

// unknownReply is the default for an extension method this build has no decoder
// for: a reply arrived, here is how big it is, here is how to read it. It is a
// sentence rather than a dump, which is the whole rule (design-system 1.5).
func unknownReply(method string) renderFunc {
	return func(out map[string]any) (string, error) {
		n := replyFieldCount(out)
		return fmt.Sprintf("reply received (%d %s) - /raw %s to view it", n, plural(n, "field"), method), nil
	}
}

// rawMethods are the methods /raw may call. It is a fixed table rather than
// string assembly: an escape hatch for reading a reply, not a way to call an
// arbitrary ACP method.
var rawMethods = map[string]string{
	"health": deviceHealthMethod,
	"status": linkStatusMethod,
	"info":   deviceInfoMethod,
	"doctor": deviceDoctorMethod,
}

// rawMethod resolves /raw's argument: a name from the table, or a method under
// the Muse extension namespace. Anything else is refused.
func rawMethod(arg string) (string, bool) {
	arg = strings.TrimSpace(arg)
	if m, ok := rawMethods[strings.ToLower(arg)]; ok {
		return m, true
	}
	if strings.HasPrefix(arg, "_ai.apothic/muse/") && !strings.ContainsAny(arg, " \t") {
		return arg, true
	}
	return "", false
}

// statusReply decodes link/status into the four live facts.
func statusReply(out map[string]any) (string, error) {
	return strings.Join(decodeStatus(out).Lines(), "\n"), nil
}
