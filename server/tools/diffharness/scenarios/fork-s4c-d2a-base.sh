#!/usr/bin/env bash
# Fork version of d2a-base.sh (S4c): the base database of the d2a-* scenarios (attachments, project icons, workspace
# storage) for the fork. Same users, sessions, projects and tasks as d2a-base.sh, but it runs a given server binary
# (the Rust fork) with the ORBIT_* environment of this shell (ORBIT_APP_KEY, ORBIT_ENV=development), takes the seed
# database as an argument, and calls only routes of our contract. Its exit trap stops only its own server.
#
#   ORBIT_APP_KEY=… ORBIT_ENV=development fork-s4c-d2a-base.sh SEED.sqlite RUST_BIN OUT.sqlite [headroom_bytes]
#
# Writes OUT and OUT.vars (the --var flags of the scenarios). headroom_bytes sets the instance's workspace storage
# quota to what the seed workspace stores now plus headroom_bytes (0: the default quota).
# Run the replay with: diffh replay --env-port 0 --snapshot OUT $(cat OUT.vars) <scenario>
set -euo pipefail
seed=${1:?usage: fork-s4c-d2a-base.sh SEED.sqlite RUST_BIN OUT.sqlite [headroom_bytes]}
bin=${2:?rust binary}
out=${3:?out}
headroom=${4:-0}
port=${D2A_BASE_PORT:-24124}
work=$(mktemp -d)
trap '[ -n "${pid:-}" ] && kill "$pid" 2>/dev/null; rm -rf "$work"' EXIT

rm -f "$out" "$out.vars"
sqlite3 -readonly "$seed" ".backup $out"
python3 -I - "$out" "$headroom" <<'EOF'
import hashlib, sqlite3, sys, time, uuid, os
db = sqlite3.connect(sys.argv[1])
now = int(time.time() * 1000)
def uuid7():
    raw = bytearray(now.to_bytes(6, "big") + os.urandom(10))
    raw[6] = (raw[6] & 0x0F) | 0x70
    raw[8] = (raw[8] & 0x3F) | 0x80
    return str(uuid.UUID(bytes=bytes(raw)))
owner, ws, password = db.execute(
    "SELECT u.id, m.workspace_id, u.password_hash FROM users u JOIN memberships m ON m.user_id = u.id "
    "WHERE m.role = 'owner' ORDER BY m.created_at LIMIT 1").fetchone()
member = db.execute("SELECT user_id FROM memberships WHERE workspace_id = ? AND role = 'member' LIMIT 1", (ws,)).fetchone()[0]
users = {"owner": owner, "member": member}
for role in ("admin", "guest", "outsider"):
    user = uuid7()
    email = f"d2a-{role}@orbit.test"
    db.execute("INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) "
               "VALUES (?, ?, ?, ?, ?, ?, ?)", (user, email, email, f"D2a {role}", password, now, now))
    if role != "outsider":
        db.execute("INSERT INTO memberships (id, workspace_id, user_id, role, created_at, updated_at) "
                   "VALUES (?, ?, ?, ?, ?, ?)", (uuid7(), ws, user, role, now, now))
    users[role] = user
day = 24 * 60 * 60 * 1000
for role, user in users.items():
    token = f"d2a-{role}-token"
    db.execute("INSERT INTO sessions (id, user_id, token_hash, created_at, last_activity_at, idle_expires_at, "
               "absolute_expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
               (uuid7(), user, hashlib.sha256(token.encode()).digest(), now, now, now + 300 * day, now + 300 * day))
headroom = int(sys.argv[2])
if headroom:
    used = db.execute("SELECT COALESCE(SUM(byte_size), 0) FROM attachment_blobs WHERE workspace_id = ? "
                      "AND deleted_at IS NULL", (ws,)).fetchone()[0]
    db.execute("UPDATE instance_settings SET workspace_storage_quota_bytes = ? WHERE id = 1", (used + headroom,))
db.commit()
EOF

# The Rust server, with this shell's ORBIT_* environment.
mkdir -p "$work/attachments" "$work/backups"
"$bin" --database "$out" --attachments "$work/attachments" --backups "$work/backups" \
  serve --listen "127.0.0.1:$port" --origin "http://127.0.0.1:$port" >"$work/server.log" 2>&1 &
pid=$!
for _ in $(seq 100); do curl -sf "http://127.0.0.1:$port/health/live" >/dev/null && break; sleep 0.2; done

api() { # api TOKEN METHOD PATH [JSON] -> body
  curl -sf -X "$2" "http://127.0.0.1:$port$3" -H "authorization: Bearer $1" -H 'content-type: application/json' \
    ${4:+--data "$4"}
}
json() { python3 -I -c 'import json,sys; v=json.load(sys.stdin)
for k in sys.argv[1].split("."): v=v[int(k)] if k.isdigit() else v[k]
print(v)' "$1"; }

ws=$(api d2a-owner-token GET /api/v1/workspaces | json 0.id)
project=$(api d2a-owner-token GET "/api/v1/workspaces/$ws/projects?limit=100" | json items.0.id)
task=$(api d2a-owner-token GET "/api/v1/workspaces/$ws/tasks?project_id=$project&limit=1" | json items.0.id)
private=$(api d2a-owner-token POST "/api/v1/workspaces/$ws/projects" \
  '{"name":"D2a private","key":"DTWOP","color":"#112233","private":true}' | json id)
status=$(api d2a-owner-token GET "/api/v1/workspaces/$ws/projects/$private/statuses" | json items.0.id)
private_task=$(api d2a-owner-token POST "/api/v1/workspaces/$ws/tasks" \
  "{\"title\":\"Private task\",\"project_id\":\"$private\",\"status_id\":\"$status\",\"priority\":\"none\"}" | json id)
other_ws=$(api d2a-outsider-token POST /api/v1/workspaces '{"name":"D2a outsider"}' | json id)
other_project=$(api d2a-outsider-token GET "/api/v1/workspaces/$other_ws/projects?limit=100" | json items.0.id)
other_status=$(api d2a-outsider-token GET "/api/v1/workspaces/$other_ws/projects/$other_project/statuses" | json items.0.id)
other_task=$(api d2a-outsider-token POST "/api/v1/workspaces/$other_ws/tasks" \
  "{\"title\":\"Outsider task\",\"project_id\":\"$other_project\",\"status_id\":\"$other_status\",\"priority\":\"none\"}" | json id)
kill "$pid"; wait "$pid" 2>/dev/null || true

printf -- '--var %s=%s ' ws "$ws" project "$project" task "$task" private_project "$private" \
  private_task "$private_task" other_ws "$other_ws" other_task "$other_task" >"$out.vars"
echo "$out: $(cat "$out.vars")"
