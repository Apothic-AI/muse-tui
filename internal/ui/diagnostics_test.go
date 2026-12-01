package ui

// The core's stderr is diagnostics, not conversation. These tests hold the label:
// the /logs body and the Settings section say whose words they are, an empty
// capture is stated rather than rendered as nothing, and a dropped buffer says so.

import (
	"strings"
	"testing"
)

// /logs is the on-demand view, and it is labelled as diagnostics.
func TestLogsCommandIsLabelledDiagnostics(t *testing.T) {
	msg := Model{}.runSlash("/logs")()
	res, ok := msg.(extResultMsg)
	if !ok {
		t.Fatalf("want extResultMsg, got %T: %#v", msg, msg)
	}
	title := strings.ToLower(res.title)
	if !strings.Contains(title, "diagnostic") || !strings.Contains(title, "not muse") {
		t.Fatalf("title = %q, want it to say diagnostics and not Muse", res.title)
	}
	if res.failed {
		t.Fatalf("/logs is not a failure: %q", res.body)
	}
	if !strings.Contains(res.body, "no core is attached") {
		t.Fatalf("with no client the body must say so, got %q", res.body)
	}

	// It is a documented command, not a hidden one.
	help, ok := Model{}.runSlash("/help")().(extResultMsg)
	if !ok {
		t.Fatal("/help did not render")
	}
	if !strings.Contains(help.body, "/logs") {
		t.Fatalf("/help does not list /logs:\n%s", help.body)
	}
}

// The Settings panel shows what the core actually said, under its own heading.
func TestSettingsShowsTheCapturedStderr(t *testing.T) {
	s := testSurfaces(mockFacts())
	s.SetDiagnostics(func() ([]string, string) {
		return []string{"Traceback (most recent call last):", "ValueError: unknown transport service"},
			"3 earlier line(s) dropped — the buffer keeps the last 64 KiB"
	})
	s.Open(SurfaceSettings)

	flat := flatten(s.View())
	for _, want := range []string{
		"Diagnostics · core stderr (not Muse)",
		"ValueError: unknown transport service",
		"3 earlier line(s) dropped",
		"64 KiB",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("Settings is missing %q:\n%s", want, s.View())
		}
	}
}

// An empty capture is stated, and a nil reader says no core is attached; neither
// renders as a blank section.
func TestSettingsStatesAnEmptyDiagnosticsCapture(t *testing.T) {
	empty := testSurfaces(mockFacts())
	empty.SetDiagnostics(func() ([]string, string) { return nil, "" })
	empty.Open(SurfaceSettings)
	if flat := flatten(empty.View()); !strings.Contains(flat, "nothing captured") {
		t.Fatalf("an empty capture must be stated:\n%s", empty.View())
	}

	absent := testSurfaces(mockFacts())
	absent.Open(SurfaceSettings)
	if flat := flatten(absent.View()); !strings.Contains(flat, "no core is attached to read") {
		t.Fatalf("a nil reader must be stated:\n%s", absent.View())
	}
}
