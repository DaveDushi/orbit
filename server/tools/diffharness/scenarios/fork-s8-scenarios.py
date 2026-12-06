#!/usr/bin/env python3
"""fork-s8-scenarios.py DIR: writes fork-s8-agents.json, the external agents on /mcp (S8): tools/list per card,
the 5 agent tools with valid and invalid input, /mcp/files up and down, the shared tools on a card, and refusals.

Base: fork-s8-prep.sh (dev seed + fork-s8-seed.py through the Rust fork). Replay:
  /tmp/diffh replay --a-bin RUST --b-bin GO --snapshot /tmp/s8/s8base/orbit.sqlite \
    --attachments /tmp/s8/s8base/att $(cat /tmp/s8/s8base/vars) fork-s8-agents.json
"""
import base64, json, sys

out_dir = sys.argv[1]
steps = []
rpc_id = [0]


def mcp(token, method, params=None, capture=None, path="/mcp"):
    rpc_id[0] += 1
    body = {"jsonrpc": "2.0", "id": rpc_id[0], "method": method}
    if params is not None:
        body["params"] = params
    step = {"kind": "http", "method": "POST", "path": path,
            "header": {"authorization": f"Bearer {token}", "accept": "application/json, text/event-stream",
                       "content-type": "application/json"},
            "json": body}
    if capture:
        step["capture"] = capture
    steps.append(step)


def call(token, name, arguments=None, capture=None):
    params = {"name": name}
    if arguments is not None:
        params["arguments"] = arguments
    mcp(token, "tools/call", params, capture)


def http(method, path, token=None, header=None, **rest):
    h = dict(header or {})
    if token:
        h["authorization"] = f"Bearer {token}"
    steps.append({"kind": "http", "method": method, "path": path, "header": h, **rest})


P, R, C = "${probe_token}", "${reader_token}", "${chatter_token}"
API = "orb_s8_all"  # an API token planted by fork-s8-prep.sh (all scopes)

# Lists and info: each scope's token (fork-s8-tokens.py), all scopes, and each agent card.
SCOPES = ["tasks_read", "tasks_write", "tasks_manage", "docs_read", "docs_write", "docs_manage", "chat_read",
          "drive_read", "drive_write", "webhooks_manage", "all", "tw_manage"]
for token in ["orb_s8_" + scope for scope in SCOPES] + [P, R, C]:
    mcp(token, "tools/list")
mcp(P, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "s8", "version": "1"}})
call(P, "get_me", {})

# wait_for_messages: argument errors, then the inbox (3 events: 2 mentions, 1 DM), again (attempts + 1), ack.
call(P, "wait_for_messages", {"timeout_seconds": 51})
call(P, "wait_for_messages", {"ack": ["nope"]})
call(P, "wait_for_messages", {"ack": ["Ev" + "x" * 3] * 101})
call(P, "wait_for_messages", {"unknown": 1})
call(P, "wait_for_messages", {"timeout_seconds": 0},
     capture={"ev0": "/result/structuredContent/events/0/event_id",
              "ev1": "/result/structuredContent/events/1/event_id",
              "ev2": "/result/structuredContent/events/2/event_id",
              "thread1": "/result/structuredContent/events/1/conversation_id"})
call(P, "wait_for_messages", {"timeout_seconds": 0})
call(P, "wait_for_messages", {"timeout_seconds": 0, "ack": ["${ev0}"]})
# Another agent's token cannot ack probe's inputs; unknown ids change nothing.
call(C, "wait_for_messages", {"timeout_seconds": 0, "ack": ["${ev1}", "01a24d5a-0000-7000-8000-000000000000"]})
call(P, "wait_for_messages", {"timeout_seconds": 0, "ack": ["${ev1}", "${ev2}"]})
call(P, "wait_for_messages", {"timeout_seconds": 1})
call(R, "wait_for_messages", {"timeout_seconds": 0})

# get_message_file: text (pretty JSON in <orbit-data>, the closing tag escaped), image, refusals.
call(P, "get_message_file", {"file_id": "${text_file}"})
call(P, "get_message_file", {"file_id": "${text_file}", "offset": 5})
call(P, "get_message_file", {"file_id": "${png_file}"})
call(P, "get_message_file", {"file_id": "${hidden_file}"})
call(P, "get_message_file", {"file_id": "01a24d5a-0000-7000-8000-000000000000"})
call(P, "get_message_file", {"file_id": "bad"})
call(P, "get_message_file", {"file_id": "${text_file}", "extra": True})
call(R, "get_message_file", {"file_id": "${text_file}"})
call(C, "get_message_file", {"file_id": "${text_file}"})

# GET /mcp/files/{id}: bytes, ranges, refusals.
http("GET", "/mcp/files/${text_file}", P)
http("GET", "/mcp/files/${text_file}", P, {"range": "bytes=0-3"})
http("GET", "/mcp/files/${text_file}", P, {"range": "bytes=-4"})
http("GET", "/mcp/files/${text_file}", P, {"range": "bytes=2-"})
http("GET", "/mcp/files/${text_file}", P, {"range": "bytes=0-1,3-4"})
http("GET", "/mcp/files/${text_file}", P, {"range": "bytes=900-"})
http("GET", "/mcp/files/${png_file}", P)
http("GET", "/mcp/files/${hidden_file}", P)
http("GET", "/mcp/files/bad", P)
http("GET", "/mcp/files/${text_file}", R)
http("GET", "/mcp/files/${text_file}", API)
http("GET", "/mcp/files/${text_file}")
http("GET", "/mcp/files/${text_file}", "orb_agent_unknown")

# upload_file and POST /mcp/files.
small = base64.b64encode(b"hello from the agent\n").decode()
call(P, "upload_file", {"name": "answer.txt", "content_base64": small}, capture={"up1": "/result/structuredContent/file_id"})
call(P, "upload_file", {"name": "bad.txt", "content_base64": "%%%"})
call(P, "upload_file", {"name": "", "content_base64": small})
call(P, "upload_file", {"name": "big.bin", "content_base64": "A" * 1_400_000})
call(R, "upload_file", {"name": "answer.txt", "content_base64": small})
multipart = [{"name": "file", "filename": "report.csv", "content_type": "text/csv", "text": "a,b\n1,2\n"}]
http("POST", "/mcp/files", P, multipart=multipart, capture={"up2": "/file_id"})
http("POST", "/mcp/files", R, multipart=multipart)
http("POST", "/mcp/files", API, multipart=multipart)
http("POST", "/mcp/files", P, multipart=[{"name": "other", "filename": "x.txt", "text": "x"}])

# send_message.
card = {"type": "ui", "version": 1, "title": "Week",
        "spec": {"root": "card", "elements": {
            "card": {"type": "Card", "props": {"title": "Summary"}, "children": ["t", "tbl"]},
            "t": {"type": "Text", "props": {"text": "All **good**"}},
            "tbl": {"type": "Table", "props": {"columns": [{"key": "a", "label": "A"}], "rows": [{"a": 1}]}}}}}
call(P, "send_message", {"conversation_id": "${chan}", "text": "Here is the summary", "blocks": [card],
                         "file_ids": ["${up1}", "${up2}"]},
     capture={"sent": "/result/structuredContent/message_id"})
call(P, "send_message", {"conversation_id": "${chan}", "text": "In the thread", "thread_ts": "${sent}"})
call(P, "send_message", {"conversation_id": "${dm}", "text": "Hello owner"})
call(P, "send_message", {"conversation_id": "${chan}", "text": "reuse", "file_ids": ["${up1}"]})
call(P, "send_message", {"conversation_id": "${chan}", "text": "button", "blocks": [
    {"type": "ui", "version": 1, "title": "B", "spec": {"root": "b", "elements": {
        "b": {"type": "Button", "props": {"label": "Go", "action": "reply"}}}}}]})
call(P, "send_message", {"conversation_id": "${chan}", "text": "two", "blocks": [card, card]})
call(P, "send_message", {"conversation_id": "${chan}", "text": "section", "blocks": [{"type": "section"}]})
call(P, "send_message", {"conversation_id": "${chan}", "text": "loop", "blocks": [
    {"type": "ui", "version": 1, "title": "L", "spec": {"root": "a", "elements": {
        "a": {"type": "Card", "children": ["b"]}, "b": {"type": "Card", "children": ["a"]}}}}]})
call(P, "send_message", {"conversation_id": "${chan}", "text": "live", "blocks": [dict(card, live=True)]})
call(P, "send_message", {"conversation_id": "${chan}", "text": "hey <!channel>"})
call(P, "send_message", {"conversation_id": "${chan}", "text": ""})
call(P, "send_message", {"conversation_id": "${chan}", "text": "x" * 20_001})
call(P, "send_message", {"conversation_id": "${other}", "text": "not on card"})
call(P, "send_message", {"conversation_id": "${private}", "text": "private, not a member"})
call(P, "send_message", {"conversation_id": "${chan}", "text": "bad file", "file_ids": ["01a24d5a-0000-7000-8000-000000000000"]})
call(P, "send_message", {"conversation_id": "${chan}", "text": "too many", "file_ids": ["${up1}"] * 11})
call(P, "send_message", {"conversation_id": "bad", "text": "x"})
call(P, "send_message", {"conversation_id": "${chan}", "text": "x", "thread_ts": "bad"})
call(C, "send_message", {"conversation_id": "${dm}", "text": "no dms on this card"})
call(R, "send_message", {"conversation_id": "${chan}", "text": "no chat:write"})

# set_status.
call(P, "set_status", {"conversation_id": "${chan}", "state": "working"})
call(P, "set_status", {"conversation_id": "${chan}", "thread_ts": "${sent}", "state": "idle"})
call(P, "set_status", {"conversation_id": "${chan}", "state": "busy"})
call(P, "set_status", {"conversation_id": "${other}", "state": "working"})
call(R, "set_status", {"conversation_id": "${chan}", "state": "working"})

# Shared tools on a card: allowed, refused by the card's scopes, and not for agents.
call(P, "list_projects", {})
call(P, "list_tasks", {"limit": 5})
call(P, "list_conversations", {})
call(P, "list_messages", {"conversation_id": "${chan}", "limit": 3})
call(P, "list_messages", {"conversation_id": "${other}"})
call(P, "list_messages", {"conversation_id": "${other}", "limit": 1000})
call(P, "get_thread", {"message_id": "${sent}"})
call(P, "search_messages", {"query": "summary", "conversation_id": "${other}"})
call(P, "search_messages", {"query": "x" * 501, "conversation_id": "${other}"})
call(P, "search_messages", {"query": "two", "conversation_id": "${chan}"})
call(P, "create_task", {"project_id": "${project}", "title": "From the agent", "status_id": "bad"})
call(R, "list_conversations", {})
call(R, "create_task", {"project_id": "${project}", "title": "x", "status_id": "x"})
call(P, "delete_task", {"task_id": "x", "expected_version": 1})
call(P, "create_project", {"name": "x"})
call(P, "no_such_tool", {})
# A person's token cannot call the agent tools.
call(API, "wait_for_messages", {})
call(API, "send_message", {"conversation_id": "${chan}", "text": "x"})

with open(f"{out_dir}/fork-s8-agents.json", "w") as f:
    json.dump({"version": 1, "name": "fork-s8-agents", "origin": "http://127.0.0.1:8888", "vars": {},
               "steps": steps}, f, indent=1)
print(len(steps), "steps")
