package ui

// The decoders (swarm-erj.54): no reply reaches the transcript as a payload.
//
// Every fixture here is a real shape, not an invented one: the link/status
// payload is muse-core/link.py's LinkStatus, the health payload is
// device.py's _local_device_health, and the info/doctor text is what
// `musegadget info` and `musegadget doctor` actually print (captured on this
// machine, with the token and identity replaced by fake values).

import (
	"fmt"
	"strings"
	"testing"
)

// statusPayload is link/status as muse-core answers it.
func statusPayload(fields map[string]any) map[string]any {
	payload := map[string]any{"detail": ""}
	for k, v := range fields {
		payload[k] = v
	}
	return map[string]any{"ok": true, "method": "link.status", "error": nil, "payload": payload}
}

// healthPayload is device.health as the local fallback reports it.
func healthPayload(fields map[string]any) map[string]any {
	return map[string]any{"ok": true, "method": "device.health", "error": nil, "payload": fields}
}

// infoText is what `musegadget info` prints, with a fake identity.
const infoText = "version:   0.1.0\n" +
	"node id:   node-abc (when paired)\n" +
	"BLE name:  MuseGadgetA1B2C3\n" +
	"SDK token: 48 chars, sha256 1a2b3c4d\n" +
	"paired:    no\n"

// doctorText is what `musegadget doctor` prints, captured on this machine. It
// has one failed check, one warned check and three that pass.
const doctorText = "Muse Gadget doctor (version 0.1.0)\n" +
	"[FAIL] Pairing: Cannot read saved pairing.\n" +
	"  Run sudo musegadget doctor to read the root-owned state directory.\n" +
	"[OK] Service: musegadget.service is active.\n" +
	"  An active process does not confirm a connected Muse session.\n" +
	"[OK] Bluetooth: Default controller is powered on.\n" +
	"[WARN] Root CAs: The system trust store still trusts a retired root.\n" +
	"  Deselect it in the system trust store.\n"

// badJSON reports the three things a decoded reply may never contain.
func badJSON(t *testing.T, name, body string) {
	t.Helper()
	for _, bad := range []string{"map[", `{"`, `"payload"`, `"ok":`, `"error":`} {
		if strings.Contains(body, bad) {
			t.Fatalf("%s rendered raw payload material %q:\n%s", name, bad, body)
		}
	}
}

// A mock status says the mock sentence and never claims a pairing, whatever the
// payload's flags say.
func TestStatusMockCannotClaimAPairing(t *testing.T) {
	out := statusPayload(map[string]any{
		"transport": "mock",
		"paired":    true, // a payload that lies must still not put "yes" on screen
		"detail":    "mock transport: no pairing, no live Muse",
	})
	body, err := statusReply(out)
	if err != nil {
		t.Fatalf("statusReply: %v", err)
	}
	badJSON(t, "status", body)
	if !strings.Contains(body, "mock transport: no pairing, no live Muse") {
		t.Fatalf("a mock status must print the transport's own sentence verbatim:\n%s", body)
	}
	if strings.Contains(body, "paired: yes") || strings.Contains(body, " yes") {
		t.Fatalf("a mock status claimed a pairing:\n%s", body)
	}
	if !strings.Contains(body, "not available in mock") {
		t.Fatalf("a mock status must say pairing is not observable in mock:\n%s", body)
	}
}

// A real status shows the four live facts and the name when Muse reports one.
func TestStatusRealShowsFourFacts(t *testing.T) {
	out := statusPayload(map[string]any{
		"transport":  "real",
		"paired":     true,
		"registered": true,
		"node_id":    "a1b2c3",
		"muse_name":  "Spark",
	})
	body, err := statusReply(out)
	if err != nil {
		t.Fatalf("statusReply: %v", err)
	}
	badJSON(t, "status", body)
	for _, want := range []string{"transport", "real", "paired", "yes", "registered", "node", "a1b2c3", "Spark"} {
		if !strings.Contains(body, want) {
			t.Fatalf("real status is missing %q:\n%s", want, body)
		}
	}
}

// A status that carries none of the four facts says so in words and does not
// panic on the absent maps.
func TestStatusMissingFactsSayUnknown(t *testing.T) {
	body, err := statusReply(map[string]any{"ok": true})
	if err != nil {
		t.Fatalf("statusReply: %v", err)
	}
	badJSON(t, "status", body)
	if n := strings.Count(body, unknownValue); n < 3 {
		t.Fatalf("three absent facts must each say %q, got %d in:\n%s", unknownValue, n, body)
	}
}

// Health renders numbers with units, never a dict.
func TestHealthShowsUnits(t *testing.T) {
	out := healthPayload(map[string]any{
		"hostname":      "vici",
		"version":       "muse-core/0.1.0",
		"uptime_s":      float64(3*86400 + 4*3600),
		"load":          []any{float64(0.42), float64(0.51), float64(0.6)},
		"memory_mb":     map[string]any{"total": float64(15974), "available": float64(5324)},
		"disk_gb":       map[string]any{"total": float64(460), "free": float64(120.4)},
		"temperature_c": float64(42),
	})
	body, err := healthReply(out)
	if err != nil {
		t.Fatalf("healthReply: %v", err)
	}
	badJSON(t, "health", body)
	for _, want := range []string{"vici", "muse-core/0.1.0", "3d 4h", "0.42", "GiB", "GB", "42.0 C"} {
		if !strings.Contains(body, want) {
			t.Fatalf("health is missing %q:\n%s", want, body)
		}
	}
}

// Every field of health is optional: a missing one is a word, never a zero the
// reply did not measure, and never a panic.
func TestHealthMissingFieldsSayUnknown(t *testing.T) {
	body, err := healthReply(map[string]any{"ok": true})
	if err != nil {
		t.Fatalf("healthReply: %v", err)
	}
	badJSON(t, "health", body)
	if !strings.Contains(body, unknownValue) {
		t.Fatalf("an empty health reply must say %q:\n%s", unknownValue, body)
	}
	if strings.Contains(body, "0.0 ") || strings.Contains(body, "0m") {
		t.Fatalf("an absent measurement must not be drawn as zero:\n%s", body)
	}
}

// info decodes the CLI's label/value output into rows.
func TestInfoDecodesCLIRows(t *testing.T) {
	body, err := infoReply(map[string]any{"ok": true, "stdout": infoText, "stderr": ""})
	if err != nil {
		t.Fatalf("infoReply: %v", err)
	}
	badJSON(t, "info", body)
	for _, want := range []string{"0.1.0", "node-abc (when paired)", "MuseGadgetA1B2C3", "48 chars, sha256 1a2b3c4d"} {
		if !strings.Contains(body, want) {
			t.Fatalf("info is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "SDK token:") {
		t.Fatalf("info kept the CLI's own label punctuation:\n%s", body)
	}
}

// A token the CLI printed in full is reduced to the fingerprint shape before it
// can reach the screen.
func TestInfoRedactsATokenTheCLIPrinted(t *testing.T) {
	token := "mgst_" + strings.Repeat("A1b2C3d4", 5) + "AEIM"
	body, err := infoReply(map[string]any{
		"ok":     true,
		"stdout": "version: 0.1.0\nSDK token: " + token + "\npaired: yes\n",
	})
	if err != nil {
		t.Fatalf("infoReply: %v", err)
	}
	if strings.Contains(body, token) || strings.Contains(body, "mgst_") {
		t.Fatalf("the token reached the screen:\n%s", body)
	}
	want := tokenFingerprint(token)
	if !strings.Contains(body, want) {
		t.Fatalf("info must show the fingerprint %q:\n%s", want, body)
	}
	wantShape := fmt.Sprintf("%d chars, sha256 ", len(token))
	if !strings.HasPrefix(want, wantShape) {
		t.Fatalf("fingerprint %q is not the documented shape %q", want, wantShape)
	}
}

// The CLI's refusal becomes the failure anatomy: what, why, what to do, what was
// not changed.
func TestInfoUnreadableIsAFailureAnatomy(t *testing.T) {
	body, err := infoReply(map[string]any{
		"ok":     true,
		"stdout": "Can't access /var/lib/musegadget/identity.json; run this with sudo.\n",
	})
	if err != nil {
		t.Fatalf("infoReply: %v", err)
	}
	badJSON(t, "info", body)
	for _, want := range []string{
		"cannot read its identity",
		"/var/lib/musegadget/identity.json",
		"sudo musegadget info",
		"nothing was changed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the refusal anatomy is missing %q:\n%s", want, body)
		}
	}
}

// A shape this build does not know falls back to the CLI's own words - never to
// JSON, and never to invented rows.
func TestInfoUnknownShapeFallsBackToCLIText(t *testing.T) {
	body, err := infoReply(map[string]any{"ok": true, "stdout": "bluetooth: ok\nlink: ok\n"})
	if err != nil {
		t.Fatalf("infoReply: %v", err)
	}
	badJSON(t, "info", body)
	if !strings.Contains(body, "link: ok") {
		t.Fatalf("the fallback dropped the CLI's own output:\n%s", body)
	}
}

// doctor decodes one line per check with a word for its outcome, and names the
// remedy the first failure carried. No brackets, no exit code.
func TestDoctorDecodesChecksAndRemedy(t *testing.T) {
	body, err := doctorReply(map[string]any{"ok": true, "stdout": doctorText, "stderr": ""})
	if err != nil {
		t.Fatalf("doctorReply: %v", err)
	}
	badJSON(t, "doctor", body)
	for _, want := range []string{
		"musegadget 0.1.0",
		"fail", "Pairing", "Cannot read saved pairing.",
		"ok", "Service",
		"warn", "Root CAs",
		"2 of 4 checks pass - 1 warned - 1 failed",
		"remedy: Run sudo musegadget doctor to read the root-owned state directory.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("doctor is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "[FAIL]") || strings.Contains(body, "exit") {
		t.Fatalf("doctor kept the CLI's brackets or an exit code:\n%s", body)
	}
}

// One failure earns one remedy line, and it is the failing check's own note.
func TestDoctorRemedyIsTheFirstFailure(t *testing.T) {
	text := "Muse Gadget doctor (version 0.1.0)\n" +
		"[OK] Service: active.\n" +
		"[FAIL] Pairing: Cannot read saved pairing.\n" +
		"  Run sudo musegadget doctor to read the state directory.\n" +
		"[FAIL] Bluetooth: No adapter.\n" +
		"  Attach a dongle.\n"
	body, err := doctorReply(map[string]any{"ok": true, "stdout": text})
	if err != nil {
		t.Fatalf("doctorReply: %v", err)
	}
	if n := strings.Count(body, "remedy:"); n != 1 {
		t.Fatalf("want exactly one remedy line, got %d:\n%s", n, body)
	}
	if !strings.Contains(body, "state directory") || strings.Contains(body, "Attach a dongle") {
		t.Fatalf("the remedy is not the first failure's note:\n%s", body)
	}
}

// A report this build cannot parse falls back to the CLI's own words, which is
// what keeps a changed format readable instead of blank.
func TestDoctorUnknownShapeFallsBackToCLIText(t *testing.T) {
	body, err := doctorReply(map[string]any{"ok": true, "stdout": "bluetooth: ok\nlink: ok\n"})
	if err != nil {
		t.Fatalf("doctorReply: %v", err)
	}
	badJSON(t, "doctor", body)
	if !strings.Contains(body, "link: ok") {
		t.Fatalf("the fallback dropped the CLI's own output:\n%s", body)
	}
}

// history answers with a count and the events' own words, not a JSON list.
func TestHistoryDecodesEvents(t *testing.T) {
	out := map[string]any{
		"session_id": "s1",
		"events": []any{
			map[string]any{"role": "user", "text": "hello Muse"},
			map[string]any{"role": "muse", "text": "Hello back"},
			map[string]any{"role": "muse", "event": "delta.message_start"},
			map[string]any{"nonsense": true},
		},
	}
	body, err := historyReply(out)
	if err != nil {
		t.Fatalf("historyReply: %v", err)
	}
	badJSON(t, "history", body)
	for _, want := range []string{"4 events in this chat", "hello Muse", "Hello back", "delta.message_start", "1 event carried no text"} {
		if !strings.Contains(body, want) {
			t.Fatalf("history is missing %q:\n%s", want, body)
		}
	}
}

// history with no events says so instead of printing an empty list.
func TestHistoryEmptyIsStated(t *testing.T) {
	body, err := historyReply(map[string]any{"events": []any{}})
	if err != nil {
		t.Fatalf("historyReply: %v", err)
	}
	if !strings.Contains(body, "0 events in this chat") {
		t.Fatalf("an empty history must say so:\n%s", body)
	}
}

// The default reply is a counted sentence that names the escape hatch.
func TestUnknownReplyCountsFieldsAndNamesRaw(t *testing.T) {
	out := map[string]any{
		"ok": true, "method": "x",
		"payload": map[string]any{"a": 1, "b": 2, "c": 3},
	}
	body, err := unknownReply("_ai.apothic/muse/thing")(out)
	if err != nil {
		t.Fatalf("unknownReply: %v", err)
	}
	badJSON(t, "unknown", body)
	if !strings.Contains(body, "3 fields") {
		t.Fatalf("the count is missing:\n%s", body)
	}
	if !strings.Contains(body, "/raw _ai.apothic/muse/thing") {
		t.Fatalf("the escape hatch is not named:\n%s", body)
	}
}

// /raw accepts the four names and any method in the Muse namespace, and refuses
// everything else: it is an escape hatch, not an arbitrary call surface.
func TestRawMethodTable(t *testing.T) {
	ok := map[string]string{
		"health":                 deviceHealthMethod,
		"STATUS":                 linkStatusMethod,
		"info":                   deviceInfoMethod,
		"doctor":                 deviceDoctorMethod,
		"_ai.apothic/muse/thing": "_ai.apothic/muse/thing",
	}
	for arg, want := range ok {
		got, accepted := rawMethod(arg)
		if !accepted || got != want {
			t.Fatalf("rawMethod(%q) = %q, %t; want %q, true", arg, got, accepted, want)
		}
	}
	for _, arg := range []string{"", "session/prompt", "_ai/other/x", "_ai.apothic/muse/a b"} {
		if got, accepted := rawMethod(arg); accepted {
			t.Fatalf("rawMethod(%q) accepted as %q; it must refuse", arg, got)
		}
	}
}

// A failed reply carries the four-field anatomy, not the reason on its own.
func TestFailureBodyHasTheAnatomy(t *testing.T) {
	body := failureBody("_ai.apothic/muse/device/info", "info", "musegadget CLI not installed")
	if body == "musegadget CLI not installed" {
		t.Fatalf("a failure body may not be the bare reason: %q", body)
	}
	for _, want := range []string{
		"info did not complete",
		"musegadget CLI not installed",
		"ask again",
		"/raw _ai.apothic/muse/device/info",
		"nothing was changed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the anatomy is missing %q: %q", want, body)
		}
	}
	if n := strings.Count(body, "\n"); n != 0 {
		t.Fatalf("a failure is one sentence, got %d newlines", n)
	}
}
