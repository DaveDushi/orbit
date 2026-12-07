#!/usr/bin/env python3
"""fork-s8b-sessions.py DB: on the S8 base (fork-s8-prep.sh), add session tokens for the owner (test@example.com) and
the member (member@example.com), and an API token with only an upstream-only scope (workspace:export). Prints the
--var flags: tok_owner, tok_member, tok_export."""
import hashlib, sqlite3, sys
con = sqlite3.connect(sys.argv[1])
far, now = 4102444800000, 1764800000000
tokens = {"tok_owner": ("test@example.com", "s8b-owner-session-token-0000000000000000000000000000000000000"),
          "tok_member": ("member@example.com", "s8b-member-session-token-000000000000000000000000000000000000")}
for n, (email, token) in enumerate(tokens.values()):
    con.execute("INSERT INTO sessions (id, token_hash, user_id, created_at, last_activity_at, idle_expires_at, "
                "absolute_expires_at) SELECT ?, ?, id, ?, ?, ?, ? FROM users WHERE email = ?",
                ("01a23dc1-0000-7000-8000-0000000d8b%02d" % n, hashlib.sha256(token.encode()).digest(), now, now, far,
                 far, email))
ws = con.execute("SELECT workspace_id FROM projects ORDER BY created_at LIMIT 1").fetchone()[0]
owner = con.execute("SELECT user_id FROM memberships WHERE workspace_id = ? AND role = 'owner'", (ws,)).fetchone()[0]
export = "orb_s8b_export_only"
con.execute("INSERT INTO api_tokens (id, workspace_id, name, token_hash, token_prefix, scopes, created_by, created_at, "
            "all_projects) VALUES ('01a23dc1-0000-7000-8000-0000000d8b80', ?, 's8b export', ?, ?, 'workspace:export', ?, "
            "?, 1)", (ws, hashlib.sha256(export.encode()).digest(), export[:12], owner, now))
con.commit()
print(" ".join(f"--var {k}={v[1]}" for k, v in tokens.items()) + f" --var tok_export={export}")
