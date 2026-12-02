// Command fakecore is a scripted muse-core for swarm-erj.40's acceptance wall.
// Test double only: no Link, no pairing, no token, no Muse.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var fault = "mock_ok"

const sessionID = "0a0a0a0a-0000-4000-8000-000000000000"

// wallHost is the hostname this double reports for device.health.
const wallHost = "wall-core-host"

const reply = "[mock core] heard you: test double, no gadget, no Muse"

type req struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

func emit(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	b = append(b, '\n')
	_, _ = os.Stdout.Write(b)
}

func result(id json.RawMessage, value any) {
	emit(map[string]any{"jsonrpc": "2.0", "id": id, "result": value})
}

func update(kind, text string) {
	emit(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": sessionID,
			"update": map[string]any{
				"sessionUpdate": kind,
				"content":       map[string]any{"type": "text", "text": text},
			},
		},
	})
}

func flagValue(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// versionOverride, set at link time with -X, makes this double report a
// different version. A clause that needs a real previous release (rollback, an
// upgrade) needs a core whose --version agrees with its manifest, and a copied
// binary cannot say anything but the version it was built with.
var versionOverride string

// slowDelay is how long the slow_success fault takes to answer: past the app's
// 60-second verification bound, by enough that a loaded machine cannot race it.
var slowDelay = 62 * time.Second

// stamp is what --version claims.
func stamp() (string, int) {
	if versionOverride != "" {
		return versionOverride, 1
	}
	switch fault {
	case "protocol_too_old":
		return "0.0.9", 0
	case "protocol_too_new":
		return "0.2.0", 2
	}
	return "0.1.0", 1
}

// handshakeProtocol is what initialize _meta advertises. version_lies claims 1
// on its version line and 2 here, so trusting the claim over the handshake is
// observable.
func handshakeProtocol() int {
	switch fault {
	case "protocol_too_old":
		return 0
	case "protocol_too_new", "version_lies":
		return 2
	}
	return 1
}

// note appends one line to dir/file, if a state dir was given.
func note(dir, file, line string) {
	if dir == "" {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, file), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintln(f, line)
}

func main() {
	args := os.Args[1:]
	for _, a := range args {
		if a == "--version" {
			version, protocol := stamp()
			fmt.Printf("muse-core %s protocol %d%c", version, protocol, 10)
			return
		}
	}

	dir := flagValue(args, "--state-dir")
	note(dir, "fake-core-spawns.log", fmt.Sprintf("%d %s", os.Getpid(), fault))
	if dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "fake-core.pid"), []byte(fmt.Sprint(os.Getpid())), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "fake-core-environ"), []byte(strings.Join(os.Environ(), "|")), 0o600)
		// The kernel's copy, not os.Args: a secret smuggled into the spawn would
		// be here and nowhere else.
		if cmdline, err := os.ReadFile("/proc/self/cmdline"); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "fake-core-cmdline"), cmdline, 0o600)
		}
	}

	switch fault {
	case "exit_immediately":
		os.Exit(1)
	case "never_exits", "handshake_silent":
		time.Sleep(10 * time.Minute)
		return
	case "handshake_garbage":
		fmt.Println("this is not a JSON-RPC message")
		fmt.Println("{{{ truncated")
		time.Sleep(10 * time.Minute)
		return
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var r req
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			continue
		}
		// Every method the app actually asked for, in order: a wall clause that
		// says "no session/new was reached" needs the receipt, not an inference
		// from the exit status.
		note(dir, "fake-core-methods.log", r.Method)
		switch r.Method {
		case "initialize":
			result(r.ID, map[string]any{
				"protocolVersion": 1,
				"agentCapabilities": map[string]any{
					"_meta": map[string]any{
						"ai.apothic/muse": map[string]any{
							"transport":    "mock",
							"protocol":     handshakeProtocol(),
							"core_version": "0.1.0",
							"extensions":   []any{},
						},
					},
				},
				"agentInfo": map[string]any{"name": "muse-core", "version": "0.1.0"},
			})
		case "session/new":
			result(r.ID, map[string]any{"sessionId": sessionID})
		case "session/load":
			result(r.ID, map[string]any{})
			if fault == "crash_after_new" {
				// Let the reply cross the pipe first: this models a core that
				// crashed, not one that refused the handshake.
				time.Sleep(50 * time.Millisecond)
				os.Stderr.WriteString("fake core: dying after the handshake now" + string([]byte{10}))
				os.Exit(17)
			}
		case "session/prompt":
			if fault == "die_mid_turn" || fault == "exit_17" {
				update("agent_message_chunk", "partial before the fall: ")
				os.Stderr.WriteString("fake core: dying mid-turn now")
				os.Stderr.WriteString(string([]byte{10}))
			}
			if fault == "die_mid_turn" {
				_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
				time.Sleep(time.Minute)
			}
			if fault == "exit_17" {
				os.Exit(17)
			}
			if fault == "slow_success" {
				// A core that answers well, but only after the app has stopped waiting
				// for it: the case a slow gadget produces on a real link.
				time.Sleep(slowDelay)
			}
			if fault == "says_not_paired" {
				// A core that answers the hello by saying the link is not paired: the turn
				// still ends cleanly, which is exactly the case .61 must not call verified.
				update("agent_message_chunk", "mock link - not paired, so there is nothing to verify")
				result(r.ID, map[string]any{"stopReason": "end_turn"})
				continue
			}
			update("agent_message_chunk", reply)
			result(r.ID, map[string]any{"stopReason": "end_turn"})
		default:
			if strings.HasPrefix(r.Method, "_") {
				if strings.HasSuffix(r.Method, "device/health") {
					// A name no machine has: the wall proves the value crossed the wire.
					result(r.ID, map[string]any{"ok": true, "method": "device.health",
						"payload": map[string]any{"hostname": wallHost}})
					continue
				}
				result(r.ID, map[string]any{"ok": true})
				continue
			}
			emit(map[string]any{"jsonrpc": "2.0", "id": r.ID,
				"error": map[string]any{"code": -32601, "message": "fake core does not implement " + r.Method}})
		}
	}
}
