#!/usr/bin/env python3
"""fork-s8-tokens.py DB: add one API token per fork scope (+ one with all, one service account with tasks:write) to
the first workspace, as gen_fork_tools.py does. Tokens: orb_s8_<scope with _>, orb_s8_all, orb_s8_sa."""
import hashlib, sqlite3, sys
SCOPES = ["tasks:read", "tasks:write", "tasks:manage", "docs:read", "docs:write", "docs:manage", "chat:read",
          "drive:read", "drive:write", "webhooks:manage"]
con = sqlite3.connect(sys.argv[1])
ws = con.execute("SELECT workspace_id FROM projects ORDER BY created_at LIMIT 1").fetchone()[0]
owner = con.execute("SELECT user_id FROM memberships WHERE workspace_id = ? AND role = 'owner'", (ws,)).fetchone()[0]
rows = [(s, "orb_s8_" + s.replace(":", "_")) for s in SCOPES] + [(" ".join(SCOPES), "orb_s8_all"),
        ("tasks:read tasks:write tasks:manage", "orb_s8_tw_manage")]
for i, (scope, token) in enumerate(rows):
    con.execute("INSERT INTO api_tokens (id, workspace_id, name, token_hash, token_prefix, scopes, created_by, "
                "created_at, all_projects) VALUES (?, ?, ?, ?, ?, ?, ?, 1764800000000, 1)",
                ("01a23dc1-0000-7000-8000-0000000d8e%02d" % i, ws, "s8 %d" % i,
                 hashlib.sha256(token.encode()).digest(), token[:12], scope, owner))
con.commit()
print(ws)
