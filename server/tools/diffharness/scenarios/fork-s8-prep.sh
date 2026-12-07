#!/bin/bash
# fork-s8-prep.sh RUST_BIN [DIR]: the S8 base (SQLite): the Rust fork's dev seed, then fork-s8-seed.py through the
# Rust fork on port 4792 (agents, channel, inputs, files) and fork-s8-tokens.py (one API token per scope).
# Writes DIR/orbit.sqlite, DIR/att and DIR/vars (the --var flags). DIR defaults to /tmp/s8/s8base.
set -euo pipefail
bin=$1; dir=${2:-/tmp/s8/s8base}; here=$(cd "$(dirname "$0")" && pwd)
rm -rf "$dir"; mkdir -p "$dir"; chmod 700 "$dir"
[ -f "$dir/../appkey" ] || head -c 32 /dev/urandom | base64 > "$dir/../appkey"
export ORBIT_ENV=development ORBIT_APP_KEY_FILE=$dir/../appkey ORBIT_DATABASE_PATH=$dir/orbit.sqlite \
  ORBIT_ATTACHMENTS_PATH=$dir/att ORBIT_BACKUPS_PATH=$dir/bk ORBIT_AGENT_URL=http://127.0.0.1:4794 \
  ORBIT_AGENT_SECRET=s8-test-secret-0123456789abcdef0123456789 ORBIT_AGENT_PUSH_ALLOW_LOCAL=1
"$bin" seed >/dev/null
"$bin" serve --listen 127.0.0.1:4792 --origin http://127.0.0.1:4792 > "$dir/seed-server.log" 2>&1 &
pid=$!
trap "kill $pid 2>/dev/null || true" EXIT
for i in $(seq 100); do curl -sf http://127.0.0.1:4792/health/ready >/dev/null && break; sleep 0.2; done
python3 -I "$here/fork-s8-seed.py" http://127.0.0.1:4792 "$dir/vars" >/dev/null
kill $pid; wait $pid 2>/dev/null || true
sqlite3 "$dir/orbit.sqlite" "PRAGMA wal_checkpoint(TRUNCATE);" >/dev/null
# The seed server's push loop may have tried the push inputs (no receiver then): start them fresh.
sqlite3 "$dir/orbit.sqlite" "UPDATE agent_inputs SET push_attempts = 0, push_next_at = NULL, delivered_at = NULL;
  DELETE FROM agent_push_deliveries;"
python3 -I "$here/fork-s8-tokens.py" "$dir/orbit.sqlite" >/dev/null
cat "$dir/vars"
