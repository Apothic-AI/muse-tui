# muse-tui — a Bubble Tea ACP client made for Muse

> **A beautiful terminal UI for talking to your Muse.**

Talk to your Muse over the Agent Client Protocol. It spawns `muse-core`
(the ACP server in `../muse-core`) over stdio and speaks raw ACP JSON-RPC
— it is a real ACP client, not a wrapper around muse.ai.

<p>
  <img alt="Go" src="https://img.shields.io/badge/go-1.25-blue">
  <img alt="Bubble Tea" src="https://img.shields.io/badge/TUI-Bubble%20Tea-purple">
  <a href="https://agentclientprotocol.com"><img alt="ACP" src="https://img.shields.io/badge/protocol-ACP%20v2-green"></a>
</p>

```
┌──────────────────────────────────────────────────────────────┐
│ muse-tui                                          ● mock     │
├──────────────────────────────────────────────────────────────┤
│                                                              │
│  You: hello Muse                                             │
│  Muse: [mock link] Muse heard: 'hello Muse'…                 │
│                                                              │
├──────────────────────────────────────────────────────────────┤
│ > Type a message…                       /help for commands   │
└──────────────────────────────────────────────────────────────┘
```

## 🚀 Run

```sh
go run .                       # TUI, mock Link transport (default)
MUSE_LINK_TRANSPORT=real go run .   # live Muse, needs a paired gadget
```

`muse-core` is found via `--core` (default: `../muse-core/run.sh` if it
exists, else `muse-core` on PATH).

## ✅ Headless end-to-end check (no TTY needed)

```sh
go run . --headless --prompt "hello Muse"
```

Runs initialize → session/new → session/prompt against muse-core in mock
mode and prints the transcript.

## ⌨️ In the TUI

- Type a message, `Enter` to send. Muse's reply streams in live.
- `Ctrl+N` new session (mints a fresh Muse side chat),
  `Ctrl+C` / `Esc` quit.

### Slash commands — type in the input box

| Command | What it does |
| --- | --- |
| `/help` | List commands |
| `/new` | New session |
| `/health` | `device.health` — uptime, load, memory, disk, temp |
| `/status` | Link transport / pairing / registration state |
| `/history` | Newest events for this chat (Link history, ≤ 50) |
| `/run <shell command>` | `system.run` on this machine |
| `/read <path>` | `file.read` (first 64 KiB chunk) |
| `/write <path> <text>` | `file.write` (one final chunk) |
| `/voice` | Link voice status (live voice needs a paired gadget + WAV) |
| `/quit` | Exit |

## 🏗️ Architecture

- **`internal/acp`** — minimal ACP client: NDJSON JSON-RPC 2.0 over the
  child process's stdio, request/response by id, `session/update`
  notifications streamed as chunks, plus `_ai.apothic/muse/*` extension
  calls.
- **`internal/ui`** — the Bubble Tea model: message viewport, input box,
  status bar, slash-command dispatch.
