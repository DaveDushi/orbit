#!/bin/bash
# fork-s2-cli-ops.sh: the operations commands of the fork's CLI (S2), run with the Rust fork and with Go, each on
# its own copy of one database that the Rust fork seeded (development), comparing stdout, stderr, the exit code,
# the newest audit row, the user count and the attachment directory.
# Usage: RUST_BIN=/tmp/s2/rust/orbit GO_BIN=/tmp/s2/go/orbit WORK=/tmp/s2/ops fork-s2-cli-ops.sh
# Both binaries must be named `orbit` (clap prints the file name in usage lines). RUST_BIN=GO_BIN = self check.
R=${RUST_BIN:?}; G=${GO_BIN:?}; W=${WORK:-/tmp/s2/ops}
KEY=AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=
mkdir -p $W; base=$W/base/orbit.sqlite
if [ ! -f $base ]; then
  mkdir -p $W/base
  env -i PATH=$PATH HOME=/tmp ORBIT_ENV=development ORBIT_APP_KEY=$KEY ORBIT_DATABASE_PATH=$base \
    ORBIT_ATTACHMENTS_PATH=$W/base/att ORBIT_BACKUPS_PATH=$W/base/bak $R migrate run --seed >/dev/null 2>&1 || exit 1
fi
fails=0; n=0
run_case() { # name, env overrides (space separated), sql to plant before, args…
  local name=$1 extra=$2 sql=$3; shift 3; n=$((n+1))
  for side in rust go; do
    dir=$W/ops-$side; rm -rf $dir; mkdir -p $dir/att/photos; sqlite3 $base ".backup $dir/orbit.sqlite"
    [ -n "$sql" ] && sqlite3 $dir/orbit.sqlite "$sql"
    bin=$R; [ $side = go ] && bin=$G
    holder=""; if [[ "$extra" == *HOLD_LOCK=1* ]]; then flock $dir/orbit.sqlite.lock sleep 10 & holder=$!; sleep 0.3; fi
    (cd $dir && env -i PATH=$PATH HOME=/tmp ORBIT_ENV=development ORBIT_APP_KEY=$KEY ORBIT_DATABASE_PATH=$dir/orbit.sqlite \
      ORBIT_ATTACHMENTS_PATH=$dir/att ORBIT_BACKUPS_PATH=$dir/bak $extra $bin "$@" </dev/null >$dir/out 2>$dir/err; echo "exit $?" >>$dir/out)
    [ -n "$holder" ] && { kill $holder; wait $holder 2>/dev/null; }
    sed -i -E "s#$W/ops-$side#<dir>#g; s#[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}#<id>#g; s#(token|setup)[=/#][A-Za-z0-9_-]{20,}#\1=<secret>#g; s#[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z#<time>#g; s#\b1[0-9]{12}\b#<ms>#g" $dir/out $dir/err
    sqlite3 $dir/orbit.sqlite "select action, outcome, metadata_json from audit_events order by rowid desc limit 1; select count(*) from users; select email from users where is_root = 1" >$dir/db 2>&1
    (cd $dir && ls att; ls bak 2>/dev/null | wc -l) >$dir/files 2>&1
  done
  if cmp -s $W/ops-rust/out $W/ops-go/out && cmp -s $W/ops-rust/err $W/ops-go/err &&
     cmp -s $W/ops-rust/db $W/ops-go/db && cmp -s $W/ops-rust/files $W/ops-go/files; then
    echo "same: $name"
  else
    fails=$((fails+1)); echo "### DIFF: $name"
    for f in out err db files; do diff $W/ops-rust/$f $W/ops-go/$f | head -8; done
  fi
}
run_case "config check" "" "" config check
run_case "config check warnings" "ORBIT_TRUSTED_PROXIES=0.0.0.0/0" "" config check
run_case "config show" "ORBIT_METRICS_LISTEN=127.0.0.1:9100 ORBIT_PUBLIC_HOOKS_URL=https://hooks.example ORBIT_PUBLIC_MCP_URL=https://mcp.example" "" config show
run_case "config show minimal" "" "" config show
run_case "config bad env" "ORBIT_PORT=x" "" config check
run_case "config unknown env" "ORBIT_BOGUS=1" "" config check
run_case "migrate status" "" "" migrate status
run_case "migrate run" "" "" migrate run
run_case "seed again" "" "" seed
run_case "seed production" "ORBIT_ENV=production ORBIT_PUBLIC_ORIGIN=https://o.example" "" seed
run_case "db-reset without yes" "" "" db-reset
run_case "db-reset" "" "" db-reset --yes
run_case "migrate run --reset without yes" "" "" migrate run --reset
run_case "migrate run --reset --yes" "" "" migrate run --reset --yes
run_case "migrate run --reset --seed --yes" "" "" migrate run --reset --seed --yes
run_case "db-reset unsafe attachments" "ORBIT_ATTACHMENTS_PATH=." "" db-reset --yes
run_case "compress dry run" "" "" attachments compress --dry-run
run_case "compress" "" "" attachments compress
run_case "db shell" "" "" db
run_case "db shell no sqlite3" "PATH=/nonexistent" "" db
run_case "root show" "" "" root show
run_case "root set unknown" "" "" root set --email nobody@example.com
run_case "recovery-link unknown" "" "" recovery-link --email nobody@example.com
run_case "setup-token init (set up)" "" "" setup-token init
run_case "setup-token rotate (set up)" "" "" setup-token rotate
run_case "backup list empty" "" "" backup list
run_case "backup verify missing" "" "" backup verify nope
run_case "healthcheck down" "ORBIT_PORT=4764" "" healthcheck
run_case "compress while running" "HOLD_LOCK=1" "" attachments compress
run_case "db-reset while running" "HOLD_LOCK=1" "" db-reset --yes
run_case "seed while running" "HOLD_LOCK=1" "" seed
run_case "migrate while running" "HOLD_LOCK=1" "" migrate run
echo "$n cases, $fails differ"
