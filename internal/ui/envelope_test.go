package ui

// Tests against the normalised device.* envelope
// {"ok", "method", "payload", "error"} — the shape muse-core keeps. Every reply
// fed through a render path here is payload-only: it carries no flat
// compatibility keys at all, so these are the tests that let swarm-q9v delete
// that flat layer from the core without breaking this client.

import (
	"encoding/base64"
	"strings"
	"testing"
)

// A file.read reply carrying only the envelope payload still pages and decodes:
// the metadata header comes from the payload, and has_more is derived from eof.
func TestReadRendersPayloadOnlyReply(t *testing.T) {
	text := "payload-only\nsecond line\n"
	var gotMethod string
	send := func(method string, params map[string]any) (map[string]any, error) {
		gotMethod = method
		return map[string]any{
			"ok":     true,
			"method": "device.file_read",
			"error":  nil,
			"payload": map[string]any{
				"path":        "/tmp/payload.txt",
				"size":        float64(4096),
				"offset":      float64(1024),
				"next_offset": float64(2048),
				"eof":         false,
				"data_b64":    base64.StdEncoding.EncodeToString([]byte(text)),
			},
		}, nil
	}

	msg := Model{send: send}.runSlash("/read /tmp/payload.txt 1024")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	if res.failed {
		t.Fatalf("a successful read must not be marked failed: %q", res.body)
	}
	if gotMethod != fileReadMethod {
		t.Fatalf("method = %q, want %q", gotMethod, fileReadMethod)
	}
	header, body, ok := strings.Cut(res.body, "\n")
	if !ok {
		t.Fatalf("rendered read has no header line: %q", res.body)
	}
	if body != text {
		t.Fatalf("decoded body = %q, want %q", body, text)
	}
	for _, want := range []string{
		"/tmp/payload.txt", "size 4.0 KiB", "offset 1024", "next 2048",
		"eof false", "has_more true",
	} {
		if !strings.Contains(header, want) {
			t.Fatalf("header %q is missing %q", header, want)
		}
	}
	if strings.Contains(res.body, `"payload"`) || strings.Contains(res.body, "data_b64") {
		t.Fatalf("rendered read must not be raw JSON, got %q", res.body)
	}
}

// A file.write reply carrying only the envelope payload still reports the write,
// the byte count and the digest it verified.
func TestWriteRendersPayloadOnlyReply(t *testing.T) {
	path := writeTemp(t, "payload.txt", []byte("old contents\n"))
	plan, err := planWrite([]string{path, "hello", "muse"})
	if err != nil {
		t.Fatalf("planWrite: %v", err)
	}
	want := digest("hello muse")

	send := func(method string, params map[string]any) (map[string]any, error) {
		return map[string]any{
			"ok":     true,
			"method": "device.file_write",
			"error":  nil,
			"payload": map[string]any{
				"path":     path,
				"size":     float64(10),
				"sha256":   want,
				"complete": true,
			},
		}, nil
	}

	msg := confirmWriteCmd(send, plan, "yes")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	if res.failed {
		t.Fatalf("a successful write must not be marked failed: %q", res.body)
	}
	for _, wantPart := range []string{"wrote", "10 B", path, "sha256 " + want} {
		if !strings.Contains(res.body, wantPart) {
			t.Fatalf("write body %q is missing %q", res.body, wantPart)
		}
	}
	if strings.Contains(res.body, `"payload"`) || strings.Contains(res.body, "{") {
		t.Fatalf("rendered write must not be raw JSON, got %q", res.body)
	}
}

// A system.run reply carrying only the envelope payload still shows stdout and
// the exit code, with stderr marked.
func TestRunRendersPayloadOnlyReply(t *testing.T) {
	var gotMethod string
	send := func(method string, params map[string]any) (map[string]any, error) {
		gotMethod = method
		return map[string]any{
			"ok":     true,
			"method": "device.system_run",
			"error":  nil,
			"payload": map[string]any{
				"stdout":    "6.16.3\n",
				"stderr":    "warning: legacy gadget\n",
				"exit_code": float64(0),
				"timed_out": false,
				"truncated": false,
			},
		}, nil
	}

	msg := Model{send: send}.runSlash("/run uname -r")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	if res.failed {
		t.Fatalf("a successful run must not be marked failed: %q", res.body)
	}
	if gotMethod != "_ai.apothic/muse/device/system_run" {
		t.Fatalf("method = %q, want the system.run extension", gotMethod)
	}
	for _, want := range []string{
		"exit status 0", "  6.16.3", "  ! warning: legacy gadget",
	} {
		if !strings.Contains(res.body, want) {
			t.Fatalf("run body %q is missing %q", res.body, want)
		}
	}
	if strings.Contains(res.body, `"stdout"`) || strings.Contains(res.body, "{") {
		t.Fatalf("rendered run must not be raw JSON, got %q", res.body)
	}
}

// DeviceField reads the payload first and consults the flat layer only when the
// reply has no payload at all. A payload that omits a field is authoritative: it
// must not be filled in from the deprecated flat copy.
func TestDeviceFieldPrefersPayloadThenFlatFallback(t *testing.T) {
	both := map[string]any{
		"payload": map[string]any{"size": float64(2)},
		"size":    float64(99),
	}
	if got, ok := deviceNumber(both, "size"); !ok || got != 2 {
		t.Fatalf("payload must win over the flat copy: size = %d, ok = %t", got, ok)
	}

	payloadOnly := map[string]any{
		"payload": map[string]any{"path": "/tmp/x"},
		"size":    float64(99),
	}
	if got, ok := deviceNumber(payloadOnly, "size"); ok {
		t.Fatalf("a field the payload omits must not come from the flat layer: size = %d", got)
	}

	flatOnly := map[string]any{"size": float64(99)}
	if got, ok := deviceNumber(flatOnly, "size"); !ok || got != 99 {
		t.Fatalf("a reply without a payload must fall back to the flat key: size = %d, ok = %t", got, ok)
	}
}

// The CLI passthroughs (/info, /doctor) share the same envelope and therefore
// the same resolver: a payload-only reply renders without raw JSON.
func TestCLIRendersPayloadOnlyReply(t *testing.T) {
	send := func(method string, params map[string]any) (map[string]any, error) {
		return map[string]any{
			"ok":     true,
			"method": deviceInfoMethod,
			"error":  nil,
			"payload": map[string]any{
				"exit_code": float64(0),
				"stdout":    "node_id: node-abc\n",
				"stderr":    "",
			},
		}, nil
	}

	msg := Model{send: send}.runSlash("/info")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	// The reply is decoded now (swarm-erj.54): the payload's field becomes a row,
	// and the envelope's own keys never reach the screen.
	for _, want := range []string{"node", "node-abc"} {
		if !strings.Contains(res.body, want) {
			t.Fatalf("info body %q is missing %q", res.body, want)
		}
	}
	if strings.Contains(res.body, `"stdout"`) || strings.Contains(res.body, "{") {
		t.Fatalf("rendered info must not be raw JSON, got %q", res.body)
	}
}
