// Command fakecore is a scripted muse-core for swarm-erj.40's acceptance wall.
// Test double only: no Link, no pairing, no token, no Muse.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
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
//
// swarm-01i2 (2026-12-11): overridable through MUSE_FAKE_SLOW_DELAY (e.g. "5s"),
// so a clause can shorten the REAL wall time while keeping its own injected clock
// advance larger than the delay. The default keeps the original shape for any
// caller that does not set the variable.
var slowDelay = 62 * time.Second

// slowDelayFor resolves the delay: the environment override wins when it parses
// to a positive duration, otherwise the default stands.
func slowDelayFor() time.Duration {
	if v := os.Getenv("MUSE_FAKE_SLOW_DELAY"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return slowDelay
}

// The slow_stream fault answers in pieces so a cancel has something to interrupt.
// Nothing here is a stub: the turn really is in flight when session/cancel arrives,
// and the stop reason it reports is decided by whether the cancel was seen.
const streamChunks = 40

var (
	streamPiece = "abcdefgh" // 8 runes, so a count from the message length cannot match
	streamGap   = 60 * time.Millisecond
	// cancelled is set by the session/cancel handler and read by the streaming
	// turn, which is the only reason the prompt goroutine can stop early.
	cancelled atomic.Bool
	// streamSent is how many runes have gone on the wire so far. The cancel handler
	// records it, so a clause can hold the core to stopping near the moment it was
	// told, rather than merely stopping eventually.
	streamSent atomic.Int64
)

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
	case "ignore_term":
		// A core that refuses to die on SIGTERM. The app must escalate, or quitting
		// leaves a core holding the service socket - the orphan swarm-njji exists for.
		signal.Ignore(syscall.SIGTERM)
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
		case "session/cancel":
			// A notification, not a request: there is no id to answer. Recorded on
			// disk because a clause that asserts "the cancel took effect" must be
			// able to see that the core was told at all, and how much had been sent
			// by then - a core that keeps writing past this cannot be trusted about
			// what it sent.
			cancelled.Store(true)
			note(dir, "fake-core-cancel.log", "cancel-received sent="+fmt.Sprint(streamSent.Load()))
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
			if fault == "slow_stream" {
				// Stream in the background so this loop keeps reading stdin: a cancel
				// that only arrives after the turn ends is not a cancel.
				go func(id json.RawMessage) {
					sent := 0
					for i := 0; i < streamChunks; i++ {
						time.Sleep(streamGap)
						if cancelled.Load() {
							break
						}
						// Count what is about to go on the wire, BEFORE writing it. A counter
						// incremented after the write can lag what the reader already holds -
						// the determinism gate caught exactly that, one run in four: the model
						// had 16 runes while the cancel was recorded at 8, and the clause
						// failed on a race in the instrument rather than in the product.
						sent += len([]rune(streamPiece))
						streamSent.Store(int64(sent))
						update("agent_message_chunk", streamPiece)
						note(dir, "fake-core-chunks.log", fmt.Sprint(sent))
					}
					stop := "end_turn"
					if cancelled.Load() {
						stop = "cancelled"
					}
					// The final line is the total the core ever put on the wire, which
					// is the bound a dropped count must not exceed.
					note(dir, "fake-core-chunks.log", "stopped "+fmt.Sprint(sent))
					result(id, map[string]any{"stopReason": stop})
				}(r.ID)
				continue
			}
			if fault == "slow_success" {
				// A core that answers well, but only after the app has stopped waiting
				// for it: the case a slow gadget produces on a real link.
				time.Sleep(slowDelayFor())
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
	// ignore_term is an OBSTRUCTION, not just a signal handler: a core that only
	// ignored SIGTERM would still die on stdin EOF when the app exits, and a clause
	// written against it would pass without ever exercising a teardown. So it outlives
	// its input too: only a signal it cannot ignore removes it.
	if fault == "ignore_term" {
		for {
			time.Sleep(time.Minute)
		}
	}
}
