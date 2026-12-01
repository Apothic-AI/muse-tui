package ui

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// digest is the sha256 muse-core would publish for text.
func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// A target that does not exist needs no confirmation.
func TestPlanWriteNewTargetNeedsNoConfirmation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.txt")

	plan, err := planWrite([]string{path, "hello", "muse"})
	if err != nil {
		t.Fatalf("planWrite: %v", err)
	}
	if plan.exists {
		t.Fatalf("a new target must not be marked existing: %#v", plan)
	}
	if plan.size != 0 {
		t.Fatalf("a new target has nothing to replace, size = %d", plan.size)
	}
	if plan.text != "hello muse" {
		t.Fatalf("text = %q, want %q", plan.text, "hello muse")
	}
}

// An existing target is recorded as existing, with the size that a write would
// replace, and the confirmation names that size.
func TestPlanWriteExistingTargetRecordsSize(t *testing.T) {
	path := writeTemp(t, "keep.txt", []byte("original content\n"))

	plan, err := planWrite([]string{path, "replacement"})
	if err != nil {
		t.Fatalf("planWrite: %v", err)
	}
	if !plan.exists {
		t.Fatal("an existing target must be marked existing")
	}
	if plan.size != 17 {
		t.Fatalf("size = %d, want 17 (the bytes that would be replaced)", plan.size)
	}
	question := overwriteQuestion(plan)
	for _, want := range []string{path, "17 B", "replace", "type yes", "untouched"} {
		if !strings.Contains(question, want) {
			t.Fatalf("confirmation %q is missing %q", question, want)
		}
	}
}

// A payload over one 64 KiB chunk is refused outright: /write never splits
// user text, and nothing reaches the extension.
func TestPlanWriteRefusesPayloadOverOneChunk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "too-big.txt")

	_, err := planWrite([]string{path, strings.Repeat("x", maxWriteChunk+1)})
	if err == nil {
		t.Fatal("a payload over one chunk must be refused")
	}
	text := err.Error()
	for _, want := range []string{"64.0 KiB", "single-chunk limit", "nothing was written", "never splits"} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal %q is missing %q", text, want)
		}
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Fatal("a refused write must not create the file")
	}

	// Exactly one chunk is still allowed.
	if _, err := planWrite([]string{path, strings.Repeat("x", maxWriteChunk)}); err != nil {
		t.Fatalf("a one-chunk payload must be accepted: %v", err)
	}
}

// A directory is never a write target.
func TestPlanWriteRefusesDirectory(t *testing.T) {
	dir := t.TempDir()

	if _, err := planWrite([]string{dir, "text"}); err == nil {
		t.Fatal("a directory target must be refused")
	}
}

// Declining the confirmation makes no extension call at all, and says plainly
// that the file was left alone.
func TestWriteDeclinedMakesNoCall(t *testing.T) {
	path := writeTemp(t, "keep.txt", []byte("keep me\n"))
	plan, err := planWrite([]string{path, "replacement"})
	if err != nil {
		t.Fatalf("planWrite: %v", err)
	}

	calls := 0
	send := func(method string, params map[string]any) (map[string]any, error) {
		calls++
		return map[string]any{"ok": true}, nil
	}

	msg := confirmWriteCmd(send, plan, "no")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg for a declined write, got %T: %#v", msg, msg)
	}
	if calls != 0 {
		t.Fatalf("declining must make no call, got %d", calls)
	}
	if res.failed {
		t.Fatal("a declined write is a cancellation, not a failure")
	}
	if !res.warn {
		t.Fatal("a declined write should render with the warning style")
	}
	if !strings.Contains(res.body, "was not modified") {
		t.Fatalf("cancellation must say the file was untouched, got %q", res.body)
	}
	if !strings.Contains(res.body, "8 B") {
		t.Fatalf("cancellation must name the size left in place, got %q", res.body)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != "keep me\n" {
		t.Fatalf("declined write changed the file: %q", got)
	}
}

// Accepting the confirmation performs exactly one write, states that it
// happened, and reports the byte count and sha256 muse-core returned.
func TestWriteConfirmedMakesOneCallAndShowsSha256(t *testing.T) {
	path := writeTemp(t, "note.txt", []byte("old contents\n"))
	plan, err := planWrite([]string{path, "hello", "muse"})
	if err != nil {
		t.Fatalf("planWrite: %v", err)
	}
	want := digest("hello muse")

	var (
		calls     int
		gotMethod string
		gotParams map[string]any
	)
	send := func(method string, params map[string]any) (map[string]any, error) {
		calls++
		gotMethod, gotParams = method, params
		return map[string]any{
			"ok": true, "path": path, "size": float64(10),
			"sha256": want, "complete": true,
		}, nil
	}

	msg := confirmWriteCmd(send, plan, "yes")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg for a confirmed write, got %T: %#v", msg, msg)
	}
	if calls != 1 {
		t.Fatalf("a confirmed write must make exactly one call, got %d", calls)
	}
	if res.failed {
		t.Fatalf("a successful write must not be marked failed: %q", res.body)
	}
	if gotMethod != fileWriteMethod {
		t.Fatalf("method = %q, want %q", gotMethod, fileWriteMethod)
	}
	if gotParams["overwrite"] != true {
		t.Fatalf("a confirmed overwrite must say overwrite:true, got %#v", gotParams["overwrite"])
	}
	if gotParams["final"] != true || gotParams["offset"] != 0 {
		t.Fatalf("a write must be one final chunk at offset 0, got %#v", gotParams)
	}
	if gotParams["sha256"] != want {
		t.Fatalf("request sha256 = %v, want %s", gotParams["sha256"], want)
	}
	encoded, _ := gotParams["data_b64"].(string)
	payload, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("data_b64 is not valid base64: %v", err)
	}
	if string(payload) != "hello muse" {
		t.Fatalf("data_b64 decoded to %q, want %q", payload, "hello muse")
	}
	for _, wantPart := range []string{"wrote", "10 B", path, "sha256 " + want} {
		if !strings.Contains(res.body, wantPart) {
			t.Fatalf("success line %q is missing %q", res.body, wantPart)
		}
	}
	if strings.Contains(res.body, "{") {
		t.Fatalf("success must be a sentence, not raw JSON: %q", res.body)
	}
}

// A brand-new target is sent with overwrite:false so a file that appeared
// between planning and writing is refused rather than clobbered.
func TestWriteNewTargetSendsOverwriteFalse(t *testing.T) {
	plan := writePlan{path: "/tmp/brand-new.txt", text: "hi"}

	var gotParams map[string]any
	send := func(method string, params map[string]any) (map[string]any, error) {
		gotParams = params
		return map[string]any{"ok": true, "path": plan.path, "size": float64(2), "sha256": digest("hi")}, nil
	}

	msg := confirmWriteCmd(send, plan, "yes")()
	if _, ok := msg.(extResultMsg); !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	if gotParams["overwrite"] != false {
		t.Fatalf("a new target must send overwrite:false, got %#v", gotParams["overwrite"])
	}
}

// Only an explicit yes confirms; a typo or the next prompt cancels.
func TestWriteAcceptedOnlyExplicitYes(t *testing.T) {
	cases := map[string]bool{
		"yes":        true,
		"/yes":       true,
		"  YES  ":    true,
		"Yes":        true,
		"y":          false,
		"no":         false,
		"":           false,
		"yes please": false,
		"yse":        false,
		"ok":         false,
	}
	for answer, want := range cases {
		if got := writeAccepted(answer); got != want {
			t.Errorf("writeAccepted(%q) = %t, want %t", answer, got, want)
		}
	}
}

// A reply whose sha256 is not the payload's digest is never reported as a
// successful write.
func TestWriteBodyRejectsMismatchedDigest(t *testing.T) {
	plan := writePlan{path: "/tmp/x.txt", text: "hello"}
	out := map[string]any{"ok": true, "path": plan.path, "size": float64(5), "sha256": digest("something else")}

	body, err := writeBody(out, plan)
	if err == nil {
		t.Fatalf("want an error for a mismatched digest, got body %q", body)
	}
	if !strings.Contains(err.Error(), "not what was asked for") {
		t.Fatalf("error must say the file differs, got %q", err)
	}
}

// /write against an existing target stops at the confirmation and sends
// nothing; the same path with no file writes immediately.
func TestWriteSlashAsksOnceForExistingTarget(t *testing.T) {
	existing := writeTemp(t, "keep.txt", []byte("keep\n"))

	m := Model{} // no send: reaching the extension here would be a bug
	msg := m.runSlash("/write " + existing + " replacement")()
	confirm, ok := msg.(writeConfirmMsg)
	if !ok {
		t.Fatalf("want writeConfirmMsg for an existing target, got %T: %#v", msg, msg)
	}
	if !confirm.plan.exists || confirm.plan.size != 5 {
		t.Fatalf("confirmation plan = %#v, want exists with 5 B", confirm.plan)
	}

	fresh := filepath.Join(t.TempDir(), "fresh.txt")
	msg = m.runSlash("/write " + fresh + " hello")()
	if _, ok := msg.(errMsg); !ok {
		t.Fatalf("a new target with no client must fail at the send, got %T: %#v", msg, msg)
	}
}
