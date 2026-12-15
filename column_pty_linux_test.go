//go:build linux

package main

// The single left column in the REAL program, in a REAL terminal (swarm-pkutq).
//
// Model tests in internal/ui assert the frames the model draws; they cannot
// see the launched binary. Tom's report was that spaces were not visible at
// launch, so this drives the built binary on a pty in mock Link (scripted
// core double, no gadget paired, nothing touches Muse - MOCK every time, not
// a live-Link result) against a verified relay snapshot fixture supplied via
// MUSE_RELAY_DIR, and reads the settled screen (settledScreen in
// search_column_pty_test.go): a first-frame read proves nothing, so the
// spaces rows are judged only once the screen has stopped changing, at an
// age (>= launchAge) a person actually reads it.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeVerifiedRelay writes a manifest whose per-file hashes match the bytes
// on disk, so relay.Load verifies every space instead of dropping it. The
// shape mirrors the shipped manifest (files{}, surfaces.feed null).
func writeVerifiedRelay(t *testing.T, titles ...string) string {
	t.Helper()
	dir := t.TempDir()
	type fileEntry struct {
		Bytes  int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
	}
	spaces := make([]map[string]any, 0, len(titles))
	for i, title := range titles {
		slug := fmt.Sprintf("pty-space-%d", i+1)
		spaceDir := filepath.Join(dir, "spaces", slug)
		if err := os.MkdirAll(spaceDir, 0o755); err != nil {
			t.Fatal(err)
		}
		files := map[string]fileEntry{}
		var total int64
		for name, body := range map[string][]byte{
			"index.html": []byte("<!doctype html><title>" + title + "</title>"),
			"space.json": []byte(`{"slug":"` + slug + `","runtime":"static"}`),
		} {
			if err := os.WriteFile(filepath.Join(spaceDir, name), body, 0o644); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(body)
			files[name] = fileEntry{Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
			total += int64(len(body))
		}
		spaces = append(spaces, map[string]any{
			"slug": slug, "title": title, "kind": nil,
			"updated_at": "2026-12-15T19:59:26Z", "bytes": total, "files": files,
		})
	}
	manifest := map[string]any{
		"generated_at": "2026-12-15T19:59:26Z",
		"surfaces":     map[string]any{"spaces": spaces, "feed": nil},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTerminalSingleColumnShowsSpaces(t *testing.T) {
	program := buildProgram(t)
	core := buildCoreDouble(t, "mock_ok")
	state := t.TempDir()
	relayDir := writeVerifiedRelay(t, "Alpha Space", "Beta Space")
	env := append(terminalEnv(state), "MUSE_RELAY_DIR="+relayDir)
	start := time.Now()
	tm := startTerminal(t, []string{program, "--mock", "--tier", "mono", "--state-dir", state, "--core", core},
		env, terminalCols, terminalRows)

	// The snapshot must actually load in the launched program.
	tm.waitForScreen("Alpha Space", terminalBound)
	// Judge the screen at the age a person reads it, settled.
	waitUntilAge(start, launchAge)
	screen := tm.settledScreen()

	// Positive controls first: without these, the order assertions below
	// would be satisfiable by a blank or half-drawn screen.
	for _, want := range []string{"Devices", "SPACES", "Alpha Space", "Beta Space", "MAIN CHAT", "SIDE CHATS", "Message Muse"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("settled launch screen is missing %q:\n%s", want, screen)
		}
	}
	// One column, in order: nav (Devices) < spaces section < main chat,
	// and the static foot (Settings, New chat) pinned below the chats.
	nav := strings.Index(screen, "Devices")
	spacesHead := strings.Index(screen, "SPACES")
	alpha := strings.Index(screen, "Alpha Space")
	mainChat := strings.Index(screen, "MAIN CHAT")
	sideChats := strings.Index(screen, "SIDE CHATS")
	footText := screen[sideChats:]
	settings := strings.Index(footText, "Settings")
	newChat := strings.Index(footText, "New chat")
	if !(nav < spacesHead && spacesHead < alpha && alpha < mainChat && mainChat < sideChats && settings > 0 && newChat > settings) {
		t.Fatalf("single-column order not held (nav@%d spaces@%d alpha@%d main@%d side@%d settings+%d new+%d):\n%s",
			nav, spacesHead, alpha, mainChat, sideChats, settings, newChat, screen)
	}
	// Mock honesty: the transcript must say mock.
	if !strings.Contains(strings.ToLower(tm.visible()), "mock") {
		t.Fatalf("the terminal transcript never says mock:\n%s", tm.tail())
	}

	tm.send("\x03") // ctrl+C quits
	if code := tm.waitExit(terminalBound); code != 0 {
		t.Fatalf("the program exited %d after ctrl+C", code)
	}
}
