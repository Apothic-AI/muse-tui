// Command muse-tui: a Bubble Tea ACP client made for Muse.
//
// It spawns muse-core over stdio and speaks ACP JSON-RPC. By default it
// opens the full TUI; --headless runs one prompt and prints the transcript,
// which is how the end-to-end check works without a TTY.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Apothic-AI/muse-tui/internal/acp"
	"github.com/Apothic-AI/muse-tui/internal/chats"
	"github.com/Apothic-AI/muse-tui/internal/session"
	"github.com/Apothic-AI/muse-tui/internal/ui"
)

func main() {
	core := flag.String("core", "", "path to muse-core (default: ../muse-core/run.sh if present, else muse-core on PATH)")
	headless := flag.Bool("headless", false, "run one prompt and print the transcript, no TUI")
	prompt := flag.String("prompt", "hello Muse", "prompt for --headless")
	flag.Parse()

	argv, err := coreArgv(*core)
	if err != nil {
		fatal(err)
	}
	client, err := acp.Spawn(argv, os.Environ())
	if err != nil {
		fatal(err)
	}
	defer client.Close()

	init, err := client.Initialize()
	if err != nil {
		fatal(fmt.Errorf("ACP initialize failed: %w", err))
	}
	transport := parseTransport(init)
	paired, museName := linkStatus(client)

	// Headless is the canned end-to-end check: it always mints its own chat and
	// never reads or writes the stored session id, so a --headless run cannot
	// hijack (or be hijacked by) what the TUI will resume.
	if *headless {
		sessionID, err := client.NewSession("")
		if err != nil {
			fatal(fmt.Errorf("session/new failed: %w", err))
		}
		if err := runHeadless(client, sessionID, *prompt); err != nil {
			fatal(err)
		}
		return
	}

	// Interactive: resume the chat an earlier run minted when it can be loaded,
	// otherwise mint a new one. Resolve reports every fallback in Notes so the
	// transcript says what happened instead of presenting a clean start.
	store := session.Store{}
	opened, err := session.Resolve(client, store)
	if err != nil {
		fatal(fmt.Errorf("session/new failed: %w", err))
	}

	// The chat list is the app's own record: the Link/ACP channel cannot list
	// historical chats, so the shell can only show what this client recorded.
	// This launch is one of those records — session/new minted it or
	// session/load accepted it — so it is written before the first keystroke,
	// and a failure to write says so in the transcript instead of leaving the
	// list looking complete.
	chatStore := chats.Store{}
	index, err := chatStore.Load()
	if err != nil {
		index = chats.Index{}
		opened.Notes = append(opened.Notes, fmt.Sprintf(
			"the chat list could not be read (%v) — showing only this chat", err))
	}
	now := time.Now()
	if err := index.Record(chats.Entry{
		ID: opened.SessionID, Source: chats.SourceMinted, Created: now, Updated: now,
	}); err != nil {
		opened.Notes = append(opened.Notes, fmt.Sprintf(
			"this chat could not be added to the chat list (%v) — the list will not show it", err))
	} else {
		if !hasMainChat(index) {
			index.SetMain(opened.SessionID)
		}
		if err := chatStore.Save(index); err != nil {
			opened.Notes = append(opened.Notes, fmt.Sprintf(
				"the chat list could not be saved (%v) — this list is for this run only", err))
		}
	}

	p := tea.NewProgram(ui.New(client, ui.Start{
		SessionID: opened.SessionID,
		Transport: transport,
		Paired:    paired,
		MuseName:  museName,
		Resumed:   opened.Resumed,
		History:   opened.History,
		Notes:     opened.Notes,
		Save:      store.Write,
		Chats:     index,
		SaveChats: chatStore.Save,
		Theme:     os.Getenv("MUSE_TUI_THEME"),
	}), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fatal(err)
	}
}

// hasMainChat reports whether the index already has a chat pinned as main.
func hasMainChat(index chats.Index) bool {
	for _, e := range index.Entries {
		if e.Main {
			return true
		}
	}
	return false
}

func runHeadless(client *acp.Client, sessionID, prompt string) error {
	fmt.Println("session:", sessionID)
	fmt.Println("prompt:", prompt)
	var mu sync.Mutex
	var reply strings.Builder
	stopCh := make(chan struct{})
	go func() {
		for {
			select {
			case u := <-client.Updates():
				if u.Kind == "agent_message_chunk" {
					mu.Lock()
					reply.WriteString(u.Text)
					mu.Unlock()
				}
			case <-stopCh:
				return
			}
		}
	}()
	stop, err := client.Prompt(sessionID, prompt)
	close(stopCh)
	if err != nil {
		return fmt.Errorf("session/prompt failed: %w", err)
	}
	// Chunks are sent before the prompt response, but give the pump a
	// moment to drain the buffered channel.
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	text := reply.String()
	mu.Unlock()
	fmt.Println("stopReason:", stop)
	fmt.Println("reply:", text)
	health, err := client.Extension("_ai.apothic/muse/device/health", nil)
	if err != nil {
		return fmt.Errorf("device/health extension failed: %w", err)
	}
	fmt.Println(healthLine(health))
	return nil
}

// healthLine renders the headless health probe's line. The hostname comes from
// the payload-first resolver so a reply that carries only the normalised
// envelope still prints the host, not "<nil>".
func healthLine(health map[string]any) string {
	host, _ := ui.DeviceField(health, "hostname")
	return fmt.Sprintf("device.health hostname: %v", host)
}

// coreArgv resolves how to launch muse-core.
func coreArgv(flagValue string) ([]string, error) {
	if flagValue != "" {
		return splitCmd(flagValue), nil
	}
	here, _ := os.Executable()
	candidates := []string{
		filepath.Join(filepath.Dir(here), "..", "muse-core", "run.sh"),
		"../muse-core/run.sh",
		"muse-core/run.sh",
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			abs, _ := filepath.Abs(c)
			return []string{abs}, nil
		}
	}
	if path, err := exec.LookPath("muse-core"); err == nil {
		return []string{path}, nil
	}
	return nil, fmt.Errorf("cannot find muse-core: pass --core <path to muse-core/run.sh>")
}

func splitCmd(s string) []string {
	return strings.Fields(s)
}

// parseTransport pulls the Muse transport out of initialize's _meta.
func parseTransport(init map[string]any) string {
	caps, _ := init["agentCapabilities"].(map[string]any)
	meta, _ := caps["_meta"].(map[string]any)
	muse, _ := meta["ai.apothic/muse"].(map[string]any)
	if t, ok := muse["transport"].(string); ok {
		return t
	}
	return "unknown"
}

// linkStatus asks muse-core for its live Link state (best effort).
func linkStatus(client *acp.Client) (paired bool, museName string) {
	out, err := client.Extension("_ai.apothic/muse/link/status", nil)
	if err != nil {
		return false, ""
	}
	paired, _ = out["paired"].(bool)
	museName, _ = out["muse_name"].(string)
	return paired, museName
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "muse-tui:", err)
	os.Exit(1)
}
