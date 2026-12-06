#!/usr/bin/env bash
# Builds the S5 (Drive) base database for the s5-*.json scenarios: a fresh Rust dev seed, the instance bucket on a
# local RustFS (Admin → Storage, path style), and live sessions with known tokens. Scenarios send them as
# `Authorization: Bearer ${tok_<user>}`.
#
#   S5_RUST=/tmp/s5/rust-orbit s5-drive-prep.sh     # /tmp/s5/base.sqlite; prints the replay env and --var flags
#
# Needs a RustFS on 127.0.0.1:4779 with bucket s5drive (keys s5access / s5secretkey123):
#   docker run -d --name s5-rustfs -p 127.0.0.1:4779:9000 -e RUSTFS_ACCESS_KEY=s5access \
#     -e RUSTFS_SECRET_KEY=s5secretkey123 rustfs/rustfs:latest
#   curl --aws-sigv4 aws:amz:us-east-1:s3 --user s5access:s5secretkey123 -X PUT http://127.0.0.1:4779/s5drive
# Users: owner (test@example.com, owner), member (member@example.com, member), guest (guest5@example.com, guest),
# outsider (outsider5@example.com, no membership).
set -euo pipefail
rust=${S5_RUST:-/tmp/s5/rust-orbit}
dir=/tmp/s5/prep
port=4775
key_file=/tmp/s5/appkey
[ -f "$key_file" ] || head -c32 /dev/urandom | base64 >"$key_file"
export ORBIT_APP_KEY=$(cat "$key_file") ORBIT_ENV=development
rm -rf "$dir" && mkdir -p "$dir"
"$rust" --database "$dir/orbit.sqlite" --attachments "$dir/att" --backups "$dir/bk" migrate run --seed >"$dir/seed.log" 2>&1
db=$dir/orbit.sqlite
ws=$(sqlite3 "$db" "SELECT id FROM workspaces ORDER BY created_at LIMIT 1")
now=1764800000000 far=4102444800000
{
  echo "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) VALUES ('01a23dc1-0000-7000-8000-00000000d5a1', 'guest5@example.com', 'guest5@example.com', 'guest five', '!', $now, $now);"
  echo "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) VALUES ('01a23dc1-0000-7000-8000-00000000d5a2', 'outsider5@example.com', 'outsider5@example.com', 'outsider five', '!', $now, $now);"
  echo "INSERT INTO memberships (id, workspace_id, user_id, role, created_at, updated_at) VALUES ('01a23dc1-0000-7000-8000-00000000d5b1', '$ws', '01a23dc1-0000-7000-8000-00000000d5a1', 'guest', $now, $now);"
  n=0
  for pair in owner:test@example.com member:member@example.com guest:guest5@example.com outsider:outsider5@example.com; do
    user=${pair%%:*} email=${pair#*:}
    hash=$(printf 's5-%s-session-token-000000000000000000000000000000000000000' "$user" | sha256sum | cut -d' ' -f1)
    echo "INSERT INTO sessions (id, token_hash, user_id, created_at, last_activity_at, idle_expires_at, absolute_expires_at) SELECT '01a23dc1-0000-7000-8000-00000000d5c$n', X'$hash', id, $now, $far, $far, $far FROM users WHERE email = '$email';"
    n=$((n + 1))
  done
  # A Drive file (the blob row only; no object) for page and chat references.
  echo "INSERT INTO drive_blobs (id, workspace_id, r2_key, size, mime, status, created_by, created_at, updated_at) SELECT '01a23dc1-0000-7000-8000-00000000d5e1', '$ws', 'drive/$ws/01a23dc1-0000-7000-8000-00000000d5e1', 5, 'text/plain', 'ready', id, $now, $now FROM users WHERE email = 'test@example.com';"
  echo "INSERT INTO drive_nodes (id, workspace_id, kind, name, name_lower, blob_id, size, mime, created_by, created_at, updated_by, updated_at) SELECT '01a23dc1-0000-7000-8000-00000000d5e2', '$ws', 'file', 'Seed.txt', 'seed.txt', '01a23dc1-0000-7000-8000-00000000d5e1', 5, 'text/plain', id, $now, id, $now FROM users WHERE email = 'test@example.com';"
} | sqlite3 "$db"
"$rust" --database "$dir/orbit.sqlite" --attachments "$dir/att" --backups "$dir/bk" serve --listen 127.0.0.1:$port \
  >"$dir/serve.log" 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT
for _ in $(seq 60); do curl -sf http://127.0.0.1:$port/health/ready >/dev/null && break; sleep 0.5; done
token=s5-owner-session-token-000000000000000000000000000000000000000
curl -sf -o /dev/null -X PUT -H "authorization: Bearer $token" -H 'content-type: application/json' \
  -d '{"endpoint":"http://127.0.0.1:4779","bucket":"s5drive","access_key_id":"s5access","secret_access_key":"s5secretkey123","path_style":true,"prefix":"s5"}' \
  http://127.0.0.1:$port/api/v1/admin/settings/s3
kill $pid && wait $pid 2>/dev/null || true
trap - EXIT

rm -f /tmp/s5/base.sqlite
sqlite3 -readonly "$db" ".backup /tmp/s5/base.sqlite"
echo "snapshot: /tmp/s5/base.sqlite" >&2
echo "env: ORBIT_APP_KEY=\$(cat $key_file) ORBIT_ENV=development" >&2
printf -- '--var ws=%s' "$ws"
for pair in public:general private:leadership; do
  printf -- ' --var conv_%s=%s' "${pair%%:*}" "$(sqlite3 /tmp/s5/base.sqlite "SELECT id FROM chat_conversations WHERE name = '${pair#*:}'")"
done
printf -- ' --var conv_dm=%s' "$(sqlite3 /tmp/s5/base.sqlite "SELECT id FROM chat_conversations WHERE kind = 'dm' LIMIT 1")"
for user in owner member guest outsider; do
  printf -- ' --var tok_%s=s5-%s-session-token-000000000000000000000000000000000000000' "$user" "$user"
done
echo
