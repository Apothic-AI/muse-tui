#!/usr/bin/env python3
"""A scripted ACP agent for pty transcripts — a test double, not muse-core.

muse-core's mock transport streams message chunks and nothing else: it sends no
tool calls, plans or permission requests. This scripted agent speaks the same
ACP stdio protocol so the pty transcript can exercise the client paths that a
real core cannot yet drive — a streamed reply, a tool call, a file diff, and a
stop mid-turn returning stopReason "cancelled".

It is deterministic on purpose: fixed session id, fixed text, fixed timing. It
is never used outside the transcript script, and nothing about it is live.
"""

import json
import sys
import threading
import time

SESSION_ID = "00000000-0000-4000-8000-000000000001"
CANCEL = threading.Event()


def write(msg):
    sys.stdout.write(json.dumps(msg) + "\n")
    sys.stdout.flush()


def result(req_id, value):
    write({"jsonrpc": "2.0", "id": req_id, "result": value})


def error(req_id, code, message):
    write({"jsonrpc": "2.0", "id": req_id, "error": {"code": code, "message": message}})


def update(name, **fields):
    # name, not kind: a tool call carries its own "kind" field, and a keyword
    # collision here is exactly the sort of bug a scripted double must not have.
    body = {"sessionUpdate": name}
    body.update(fields)
    write({"jsonrpc": "2.0", "method": "session/update",
           "params": {"sessionId": SESSION_ID, "update": body}})


def text_chunk(kind, text):
    update(kind, content={"type": "text", "text": text})


def stream_then_answer(req_id):
    """Stream a reply, a tool call and a diff, then answer or cancel."""
    text_chunk("agent_thought_chunk", "Reading the plan first.")
    for part in ["Hello from the scripted agent. ",
                 "This reply streams in chunks ",
                 "so the transcript can show it arriving."]:
        if CANCEL.is_set():
            break
        text_chunk("agent_message_chunk", part)
        time.sleep(0.35)

    update("tool_call", toolCallId="call-1", title="read_file", kind="read",
           status="in_progress", rawInput={"path": "plan.md"},
           locations=[{"path": "plan.md", "line": 1}],
           content=[{"type": "content", "content": {"type": "text", "text": "# plan"}}])
    time.sleep(0.4)
    update("tool_call_update", toolCallId="call-1", status="completed",
           rawOutput="read 3 lines",
           content=[{"type": "diff", "path": "plan.md",
                     "oldText": "a\nb", "newText": "a\nb\nc"}])

    # Keep the turn open long enough for the transcript to stop it mid-turn.
    for _ in range(40):
        if CANCEL.is_set():
            break
        time.sleep(0.1)

    if CANCEL.is_set():
        result(req_id, {"stopReason": "cancelled"})
    else:
        text_chunk("agent_message_chunk", " Done.")
        result(req_id, {"stopReason": "end_turn"})


def version_line():
    # The reader's handshake, docs/design/managed-core-seam.md: a candidate is a
    # core only if its own entry point answers --version with this line and exits
    # 0. This double is not muse-core coping with a new probe; the probe is the
    # contract, and a double that cannot answer it is not a double of a core.
    print("muse-core 0.1.0 protocol 1")
    sys.exit(0)


def main():
    pending = None
    if "--version" in sys.argv[1:]:
        version_line()
    for line in sys.stdin:
        try:
            msg = json.loads(line)
        except json.JSONDecodeError:
            continue
        method = msg.get("method")
        req_id = msg.get("id")
        if method == "initialize":
            result(req_id, {
                "protocolVersion": 1,
                "agentCapabilities": {"_meta": {"ai.apothic/muse": {
                    "transport": "mock", "paired": False, "muse_name": ""}}},
            })
        elif method == "session/new":
            result(req_id, {"sessionId": SESSION_ID})
        elif method == "session/load":
            result(req_id, {})
        elif method == "session/prompt":
            pending = req_id
            threading.Thread(target=stream_then_answer, args=(req_id,), daemon=True).start()
        elif method == "session/cancel":
            CANCEL.set()
        elif method and method.startswith("_"):
            result(req_id, {"ok": True})
        elif req_id is not None:
            error(req_id, -32601, "scripted agent does not implement " + str(method))


if __name__ == "__main__":
    main()