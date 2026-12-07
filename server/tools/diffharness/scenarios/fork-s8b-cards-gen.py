#!/usr/bin/env python3
"""fork-s8b-cards-gen.py: writes fork-s8b-cards.json (external agent card routes, sidecar health, MCP error texts,
upstream-only scope). Run in this folder."""
import json
B = "/api/v1/workspaces/${ws}/agents"
own = {"authorization": "Bearer ${tok_owner}"}
mem = {"authorization": "Bearer ${tok_member}"}
side = {"authorization": "Bearer s8-test-secret-0123456789abcdef0123456789"}
mcp = lambda tok: {"authorization": "Bearer " + tok, "accept": "application/json, text/event-stream",
                   "content-type": "application/json"}
steps = []
def h(method, path, header=None, body=None, capture=None):
    s = {"kind": "http", "method": method, "path": path, "header": header or {}}
    if body is not None: s["json"] = body
    if capture: s["capture"] = capture
    steps.append(s)
card = {"name": "Card S8b", "scopes": ["chat:read", "docs:read"], "channel_ids": ["${chan}"],
        "project_ids": ["${project}"], "push_url": "http://127.0.0.1:4793/s8b", "user_ids": ["${member}"],
        "selected_users_only": True}
# create: auth, role, checks
h("POST", B + "/external", {}, card)
h("POST", B + "/external", mem, card)
h("POST", B + "/external", own, {**card, "name": " x"})
h("POST", B + "/external", own, {**card, "name": "Bad  Name"})
h("POST", B + "/external", own, {**card, "scopes": ["tasks:read", "webhooks:manage"]})
h("POST", B + "/external", own, {**card, "push_url": "ftp://example.com/x"})
h("POST", B + "/external", own, {**card, "push_format": "slack"})
h("POST", B + "/external", own, {**card, "push_format": "logicpair"})
h("POST", B + "/external", own, {**card, "push_secret": "short"})
h("POST", B + "/external", own, {**card, "surprise": 1})
h("POST", B + "/external", own, {**card, "channel_ids": ["${other}", "01a23dc1-0000-7000-8000-00000000dead"]})
h("POST", B + "/external", own, {**card, "project_ids": ["01a23dc1-0000-7000-8000-00000000dead"]})
h("POST", B + "/external", own, {**card, "user_ids": ["${probe_user}"]})
h("POST", B + "/external", own, {**card, "user_ids": []})
h("POST", B + "/external", own, {**card, "name": "Probe"})
h("POST", "/api/v1/workspaces/01a23dc1-0000-7000-8000-00000000dead/agents/external", own, card)
h("POST", B + "/external", own, card, {"card": "/id", "card_user": "/user_id"})
h("POST", B + "/external", own, {"name": "Minimal S8b"}, {"minimal": "/id"})
h("POST", B + "/external", own, {"name": "Lp S8b", "push_url": "http://127.0.0.1:4793/lp", "push_format": "logicpair",
                                 "push_secret": "lp-secret-abcdefghijklmnop"})
# update
h("PATCH", B + "/${card}/external", own, {"name": "Card S8b Two", "scopes": ["tasks:write", "chat:write"],
                                         "allow_dms": False, "channel_ids": [], "push_url": ""})
h("PATCH", B + "/${card}/external", own, {"selected_users_only": False, "push_format": "orbit"})
h("PATCH", B + "/${card}/external", own, {"name": "Reader"})
h("PATCH", B + "/${card}/external", mem, {"allow_dms": True})
h("PATCH", B + "/01a23dc1-0000-7000-8000-00000000dead/external", own, {"allow_dms": True})
h("PATCH", B + "/not-an-id/external", own, {"allow_dms": True})
h("PATCH", B + "/${minimal}/external", own, {"project_ids": ["${project}"], "channel_ids": ["${chan}", "${private}"]})
# tokens
h("POST", B + "/${card}/tokens", own, {"expires_in_days": 7})
h("POST", B + "/${card}/tokens", own, {})
h("POST", B + "/${card}/tokens", mem, {"expires_in_days": 30})
h("POST", B + "/01a23dc1-0000-7000-8000-00000000dead/tokens", own, {"expires_in_days": 30})
h("POST", B + "/${card}/tokens", own, {"expires_in_days": 90}, {"card_token_id": "/id", "card_token": "/token"})
h("POST", "/mcp", mcp("${card_token}"), {"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
h("DELETE", B + "/${card}/tokens/${card_token_id}", own)
h("DELETE", B + "/${card}/tokens/${card_token_id}", own)
h("POST", "/mcp", mcp("${card_token}"), {"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
h("DELETE", B + "/${card}/connections/01a23dc1-0000-7000-8000-00000000dead", own)
h("DELETE", B + "/${card}/tokens/nope", own)
# push secret
h("GET", B + "/${card}/push-secret", mem)
h("GET", B + "/${card}/push-secret", own)
h("POST", B + "/${card}/push-secret/rotate", own)
h("GET", B + "/${card}/push-secret", own)
h("GET", B + "/01a23dc1-0000-7000-8000-00000000dead/push-secret", own)
# health (sidecar)
h("POST", "/api/internal/agent/health", {}, {"error": None})
h("POST", "/api/internal/agent/health", side, {"agent_user_id": "${probe_user}", "error": "You have hit your ChatGPT usage limit. Try again in ~42 min."})
h("POST", "/api/internal/agent/health", side, {"agent_user_id": "${probe_user}", "error": "fetch failed"})
h("POST", "/api/internal/agent/health", side, {"agent_user_id": "${probe_user}", "error": None})
h("POST", "/api/internal/agent/health", side, {"error": "insufficient_quota"})
h("POST", "/api/internal/agent/health", side, {"error": None})
h("POST", "/api/internal/agent/health", side, {"error": None})
# MCP error texts and the upstream-only scope
h("GET", "/api/public/v1/me", {"authorization": "Bearer ${tok_export}"})
h("POST", "/mcp", mcp("${tok_export}"), {"jsonrpc": "2.0", "id": 3, "method": "tools/list"})
h("GET", "/api/public/v1/workspaces/${ws}/tasks?limit=1", {"authorization": "Bearer orb_s8_all"},
  capture={"task": "/items/0/id"})
h("POST", "/mcp", mcp("orb_s8_tasks_write"), {"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": {
  "name": "delete_task", "arguments": {"task_id": "${task}", "expected_version": 1, "permanent": True}}})
h("POST", "/mcp", mcp("orb_s8_tasks_write"), {"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": {
  "name": "update_task", "arguments": {"task_id": "${task}", "expected_version": 999, "title": "Stale"}}})
json.dump({"version": 1, "name": "fork-s8b-cards", "origin": "http://127.0.0.1:8888", "vars": {}, "steps": steps},
          open("fork-s8b-cards.json", "w"), indent=1)
print(len(steps))
