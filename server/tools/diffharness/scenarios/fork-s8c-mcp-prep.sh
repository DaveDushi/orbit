#!/bin/bash
# fork-s8c-mcp-prep.sh RUST_BIN [DIR]: the base of the fork's d8b-mcp-tools.json (SQLite). Steps: fork-s8-prep.sh
# (Rust dev seed, agent cards probe/reader/chatter, orb_s8_<scope> tokens), d8b-mcp-prep.sh fork (more users, a
# second workspace, sessions, orb_d8b_<key> tokens, a doc with a stored version), then the instance bucket for Drive
# (Admin → Storage) through the Rust fork. Writes DIR/orbit.sqlite, DIR/att and DIR/vars (all --var flags).
# Needs a RustFS on 127.0.0.1:4793 with the bucket s8cdrive (keys s8caccess / s8csecretkey123):
#   docker run -d --name s8c-rustfs -p 127.0.0.1:4793:9000 -e RUSTFS_ACCESS_KEY=s8caccess \
#     -e RUSTFS_SECRET_KEY=s8csecretkey123 rustfs/rustfs:latest
#   curl --aws-sigv4 aws:amz:us-east-1:s3 --user s8caccess:s8csecretkey123 -X PUT http://127.0.0.1:4793/s8cdrive
# Replay as fork-s8 (env ORBIT_ENV, ORBIT_APP_KEY from DIR/../appkey, agent URL/secret) with $(cat DIR/vars) and
# --config fork-s8c-mcp-config.json.
set -euo pipefail
bin=$1; dir=${2:-/tmp/s8c/base}; here=$(cd "$(dirname "$0")" && pwd)
"$here/fork-s8-prep.sh" "$bin" "$dir" >/dev/null
d8b=$("$here/d8b-mcp-prep.sh" fork "$dir/orbit.sqlite")
# Both var lists name ws and project: they must agree.
for v in ws project; do
  a=$(grep -oP -- "--var $v=\K\S+" "$dir/vars"); b=$(grep -oP -- "--var $v=\K\S+" <<<"$d8b")
  [ "$a" = "$b" ] || { echo "$v differs: $a vs $b" >&2; exit 1; }
done
echo "$(cat "$dir/vars") $(sed -E 's/--var (ws|project)=\S+ ?//g' <<<"$d8b")" > "$dir/vars"
export ORBIT_ENV=development ORBIT_APP_KEY_FILE=$dir/../appkey ORBIT_DATABASE_PATH=$dir/orbit.sqlite \
  ORBIT_ATTACHMENTS_PATH=$dir/att ORBIT_BACKUPS_PATH=$dir/bk
"$bin" serve --listen 127.0.0.1:4792 --origin http://127.0.0.1:4792 > "$dir/s3-server.log" 2>&1 &
pid=$!
trap "kill $pid 2>/dev/null || true" EXIT
for i in $(seq 100); do curl -sf http://127.0.0.1:4792/health/ready >/dev/null && break; sleep 0.2; done
curl -sf -o /dev/null -X PUT -H "authorization: Bearer d8b-mcp-owner-session-token-00000000000000000000000000000000000" \
  -H 'content-type: application/json' \
  -d '{"endpoint":"http://127.0.0.1:4793","bucket":"s8cdrive","access_key_id":"s8caccess","secret_access_key":"s8csecretkey123","path_style":true,"prefix":"s8c"}' \
  http://127.0.0.1:4792/api/v1/admin/settings/s3
kill $pid; wait $pid 2>/dev/null || true
trap - EXIT
sqlite3 "$dir/orbit.sqlite" "PRAGMA wal_checkpoint(TRUNCATE);" >/dev/null
cat "$dir/vars"
