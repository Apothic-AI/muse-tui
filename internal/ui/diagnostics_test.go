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

// /logs says where the log is on disk: a path is what makes a crash report
// possible, and "kept on disk" without a location is not a location.
func TestLogsSaysWhereTheLogIs(t *testing.T) {
	where := "on disk: /state/muse-for-linux/logs/core-20261201T043000Z-42.log · " +
		"keeping the last 5 runs · 1.5 KiB retained"
	m := Model{diagWhere: where}
	res, ok := m.runSlash("/logs")().(extResultMsg)
	if !ok {
		t.Fatal("/logs did not render")
	}
	for _, want := range []string{"core-20261201T043000Z-42.log", "keeping the last 5 runs", "1.5 KiB"} {
		if !strings.Contains(res.body, want) {
			t.Fatalf("/logs body is missing %q:\n%s", want, res.body)
		}
	}
}

// A launch with no log configured says so rather than implying there is one.
func TestLogsStatesAMissingLog(t *testing.T) {
	m := Model{}
	res, ok := m.runSlash("/logs")().(extResultMsg)
	if !ok {
		t.Fatal("/logs did not render")
	}
	if !strings.Contains(res.body, "in memory only") {
		t.Fatalf("/logs body must say there is no file:\n%s", res.body)
	}
}

// The Settings panel carries the location sentence too, so a user who never types
// /logs can still find the file.
func TestSettingsShowsTheDiagnosticsLocation(t *testing.T) {
	s := testSurfaces(mockFacts())
	s.SetDiagnostics(func() ([]string, string) { return nil, "" })
	s.SetDiagnosticsWhere(func() string {
		return "on disk: /state/muse-for-linux/logs/core-20261201T043000Z-42.log · keeping the last 5 runs"
	})
	s.Open(SurfaceSettings)

	flat := flatten(s.View())
	for _, want := range []string{"Diagnostics · core stderr (not Muse)", "core-20261201T043000Z-42.log", "keeping the last 5 runs"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("Settings is missing %q:\n%s", want, s.View())
		}
	}

	// A log that cannot be written is stated as unavailable, not as empty.
	unavailable := testSurfaces(mockFacts())
	unavailable.SetDiagnostics(func() ([]string, string) { return nil, "" })
	unavailable.SetDiagnosticsWhere(func() string {
		return "diagnostics unavailable: cannot open the core log /state/logs/core-x.log: permission denied"
	})
	unavailable.Open(SurfaceSettings)
	if flat := flatten(unavailable.View()); !strings.Contains(flat, "diagnostics unavailable") {
		t.Fatalf("an unwritable log must be stated:\n%s", unavailable.View())
	}
}
