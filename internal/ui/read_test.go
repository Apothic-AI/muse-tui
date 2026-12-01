package ui

import (
	"encoding/base64"
	"strings"
	"testing"
)

// A UTF-8 chunk decodes to the exact bytes, behind a one-line metadata header
// instead of raw JSON.
func TestReadRenderDecodesUTF8Text(t *testing.T) {
	text := "héllo → ✓\nsecond line\n"
	out := map[string]any{
		"path":        "/tmp/notes.txt",
		"size":        float64(4096),
		"offset":      float64(0),
		"next_offset": float64(1024),
		"eof":         false,
		"data_b64":    base64.StdEncoding.EncodeToString([]byte(text)),
	}

	rendered, err := readRender(out)
	if err != nil {
		t.Fatalf("readRender: %v", err)
	}
	header, body, ok := strings.Cut(rendered, "\n")
	if !ok {
		t.Fatalf("rendered text has no header line: %q", rendered)
	}
	if body != text {
		t.Fatalf("decoded body = %q, want %q", body, text)
	}
	for _, want := range []string{"/tmp/notes.txt", "size 4.0 KiB", "offset 0", "next 1024", "eof false"} {
		if !strings.Contains(header, want) {
			t.Fatalf("header %q is missing %q", header, want)
		}
	}
	if strings.Contains(header, "data_b64") {
		t.Fatalf("header must not be raw JSON, got %q", header)
	}
}

// Invalid base64 is an error, never a panic.
func TestReadRenderInvalidBase64(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("readRender panicked on invalid base64: %v", r)
		}
	}()
	out := map[string]any{"path": "/tmp/x.txt", "data_b64": "!!!not base64!!!"}
	if _, err := readRender(out); err == nil {
		t.Fatal("want an error for invalid base64, got nil")
	}
}

// A non-text chunk is reported as binary with its size and the paging hint.
func TestReadRenderBinary(t *testing.T) {
	blob := []byte{0xff, 0xfe, 0x00, 0x01, 0x02}
	out := map[string]any{
		"path":     "/tmp/x.bin",
		"size":     float64(5),
		"data_b64": base64.StdEncoding.EncodeToString(blob),
	}

	rendered, err := readRender(out)
	if err != nil {
		t.Fatalf("readRender: %v", err)
	}
	if !strings.Contains(rendered, "binary payload") {
		t.Fatalf("binary chunk must be announced as binary, got %q", rendered)
	}
	if !strings.Contains(rendered, "5 B") {
		t.Fatalf("binary notice must name the size, got %q", rendered)
	}
	if !strings.Contains(rendered, "offset and limit") {
		t.Fatalf("binary notice must offer the paging hint, got %q", rendered)
	}
}

// offset and limit are passed when given, and omitted when not.
func TestReadParamsOffsetLimit(t *testing.T) {
	params, err := readParams([]string{"/tmp/big.txt", "65536", "2048"})
	if err != nil {
		t.Fatalf("readParams: %v", err)
	}
	if params["path"] != "/tmp/big.txt" {
		t.Fatalf("path = %v", params["path"])
	}
	if params["offset"] != 65536 || params["limit"] != 2048 {
		t.Fatalf("offset/limit = %v/%v, want 65536/2048", params["offset"], params["limit"])
	}

	bare, err := readParams([]string{"/tmp/big.txt"})
	if err != nil {
		t.Fatalf("readParams: %v", err)
	}
	if _, ok := bare["offset"]; ok {
		t.Fatalf("offset must be omitted when not given: %#v", bare)
	}
	if _, ok := bare["limit"]; ok {
		t.Fatalf("limit must be omitted when not given: %#v", bare)
	}

	if _, err := readParams([]string{"/tmp/x", "-1"}); err == nil {
		t.Fatal("a negative offset must be rejected")
	}
	if _, err := readParams([]string{"/tmp/x", "0", "0"}); err == nil {
		t.Fatal("a zero limit must be rejected")
	}
}
