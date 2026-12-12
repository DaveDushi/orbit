#!/usr/bin/env bash
# Fixed production deploy of main HEAD (Go server) on this VM, in about 6-8 minutes. Installed as
# /root/ops/deploy/fast-deploy.sh with fast-deploy-lib.sh and fast-deploy-secrets.py next to it.
# DEPLOYMENT.local.md "Deploy steps" explains it.
#
# Usage (root):
#   fast-deploy.sh [--no-push] [--allow-migrations] [--browser-smoke <script>]
#   fast-deploy.sh --dry-run [--allow-migrations] [--base <rev>]   steps 1-5 only, production untouched
#   fast-deploy.sh --rollback <old sha7>                           back to /usr/local/bin/orbit-<old sha7>
#
# Steps: 1 preconditions + lock, 2 checks of what changed (parallel with 3), 3 image + smoke + sidecar dir,
# 4 online copy of the database, 5 migration dry run on that copy (unshare -n), 6 switch (snapshot, plain copy,
# sidecar swap, migrate, start), 7 automatic smoke (automatic rollback when no migration ran), 8 record, commit,
# secret scan, push. Stops at the first failure. Exit 0 ok, 10 failed before any production change (lock
# released), 20 failed after the switch began (lock kept), 30 live and verified but the record or push failed.
set -euo pipefail

SELF=$(readlink -f "$0")
HERE=$(dirname "$SELF")
source "$HERE/fast-deploy-lib.sh"

readonly R=/home/exedev/orbit OPS=/root/ops/deploy
readonly HOST=orbit.easytomanage.com LOCAL=http://127.0.0.1:8000
readonly APP=https://orbit-app.easytomanage.com HOOKS=https://orbit-hooks.easytomanage.com
readonly DB=/var/lib/orbit/orbit.sqlite PRE=/var/backups/orbit/pre-migration
readonly BIN=/usr/local/bin PROXY_BIN=/usr/local/lib/orbit-sandbox/orbit AGENT=/opt/orbit-agent
readonly VMH=/root/ops/vm-health.conf
readonly JS_PATH=/root/.local/node/bin:/root/.bun/bin
readonly MIN_DISK_KB=$((8 * 1024 * 1024)) MAX_GO_PKGS=40
readonly EXIT_SAFE=10 EXIT_PROD=20 EXIT_RECORD=30

usage() { sed -n '6,10p' "$SELF" | sed 's/^# \{0,1\}//' >&2; exit 64; }

PUSH=1 ALLOW_MIG=0 DRY=0 BASE_OVERRIDE= BROWSER= ROLLBACK_TO= INNER=
ARGS=("$@")
while (($#)); do
    case "$1" in
        --no-push) PUSH=0 ;;
        --allow-migrations) ALLOW_MIG=1 ;;
        --dry-run) DRY=1 ;;
        --base) BASE_OVERRIDE=${2:?}; shift ;;
        --browser-smoke) BROWSER=${2:?}; shift ;;
        --rollback) ROLLBACK_TO=${2:?}; shift ;;
        --inner) INNER=${2:?}; shift ;;
        --_dryrun) shift; MODE_DRYRUN=1; break ;;
        *) usage ;;
    esac
    shift
done
[[ -z "$BASE_OVERRIDE" || $DRY == 1 ]] || { echo '--base works only with --dry-run' >&2; exit 64; }

# ---------- helpers ----------
T0=$(date +%s) TIMES=() PHASE=safe MIGRATED=0 SIDECAR_SWAPPED=0 OLD= NEW=
say() { printf '%s\n' "$@"; }
step() { STEP_NAME=$1 STEP_T=$(date +%s); say "" "=== step $1 ($(date -u +%T) UTC)"; }
step_done() { local d=$(($(date +%s) - STEP_T)); TIMES+=("$STEP_NAME|$d"); say "--- $STEP_NAME: ${d}s"; }
timings() {
    say "" "Timings:"
    local t; for t in "${TIMES[@]}"; do printf '  %-34s %4ss\n' "${t%%|*}" "${t##*|}"; done
    printf '  %-34s %4ss\n' total $(($(date +%s) - T0))
}
code() { curl -s -m 10 -o /dev/null -w '%{http_code}' "$@" || true; }
local_get() { curl -fsS -m 10 -H "Host: $HOST" -H 'X-Forwarded-Proto: https' "$LOCAL$1"; }
revision() { local_get /orbit-build.json | python3 -c 'import json,sys; print(json.load(sys.stdin)["revision"])'; }
wait_ready() { for _ in $(seq 1 60); do local_get /health/ready >/dev/null 2>&1 && return 0; sleep 0.5; done; return 1; }
envrun() { sudo -u orbit bash -c 'cd /; set -a; source /etc/orbit/orbit.env; set +a; exec "$@"' _ "$@"; }
schema_of() { sudo -u orbit sqlite3 -cmd '.timeout 5000' "file:$1?mode=ro" 'select max(version) || "|" || count(*) from schema_migrations'; }
# Light build work in the build slice (CPU weight 20, memory cap) without the orbit-build flock, so it runs
# while `orbit-deploy image` holds that lock.
slice() {
    systemd-run --scope --quiet --slice=orbit-builds.slice --expand-environment=no --working-directory="$PWD" -- \
        nice -n 5 env -u ORBIT_TEST_POSTGRES_URL "PATH=$JS_PATH:$PATH" "$@"
}
rollback_files() { # $1 base, $2 head: rollback files of the migrations between them, newest first
    git -C "$R" diff --name-status --no-renames "$1" "$2" | fd_migrations | sed -n 's/^new //p' | sort -r |
        sed "s|^|$R/scripts/rollback/|; s|\$|.sqlite.sql|"
}

# Puts back the sidecar's data from before release $1 (sha7), only when that release changed the durable store's
# schema: Pi migrates it one way (pi-durable 1.8: SqliteStorage v2 -> v3, which 1.7 refuses to open). Otherwise the
# data stays, with the runs since the deploy. The replaced data is kept as /var/lib/orbit-agent.failed-$1.
restore_agent_data() {
    local new=$1 tgz=/var/backups/orbit-agent/orbit-agent-before-$1.tgz t before now
    [[ -f $tgz ]] || return 0
    t=$(mktemp -d /var/lib/orbit-agent-restore.XXXXXX) || return 1
    tar -C "$t" -xzf "$tgz" || { rm -rf "$t"; return 1; }
    before=$(sqlite3 "file:$t/orbit-agent/pi.sqlite?mode=ro" 'select version from durable_schema') || { rm -rf "$t"; return 1; }
    now=$(sqlite3 "file:/var/lib/orbit-agent/pi.sqlite?mode=ro" 'select version from durable_schema') || { rm -rf "$t"; return 1; }
    if [[ $before == "$now" ]]; then rm -rf "$t"; return 0; fi
    say "sidecar store schema $now -> $before: data from before $new back (now kept as /var/lib/orbit-agent.failed-$new)"
    rm -rf "/var/lib/orbit-agent.failed-$new"; mv /var/lib/orbit-agent "/var/lib/orbit-agent.failed-$new" || return 1
    mv "$t/orbit-agent" /var/lib/orbit-agent; rmdir "$t"
}

# Restores binary $1 (sha7) over the release $2 (sha7): optional rollback SQL files (newest first) in $4...,
# sidecar dir back when $3 = 1. Used by the automatic rollback and by --rollback.
restore_prod() {
    local old=$1 new=$2 sidecar=$3 f
    shift 3
    set +e; trap - ERR
    say "=== ROLLBACK to $old ($(date -u +%T) UTC)"
    systemctl stop orbit-agent orbit
    if (($#)); then
        sudo -u orbit sqlite3 "file:$DB?mode=ro" ".backup '$PRE/orbit-at-rollback-$new.sqlite'" || return 1
        for f in "$@"; do say "schema rollback: $f"; sudo -u orbit sqlite3 -bail "$DB" <"$f" || return 1; done
    fi
    install -m 755 "$BIN/orbit-$old" "$BIN/orbit" || return 1
    install -o root -g root -m 0755 "$BIN/orbit-$old" "$PROXY_BIN"
    if [[ $sidecar == 1 && -d $AGENT.before-$new ]]; then
        rm -rf "$AGENT.failed-$new"; mv "$AGENT" "$AGENT.failed-$new"; mv "$AGENT.before-$new" "$AGENT"
        restore_agent_data "$new" || { say "ROLLBACK: sidecar data of $new not restored"; return 1; }
    fi
    systemctl start orbit
    wait_ready || { say "ROLLBACK: $old is not ready"; return 1; }
    systemctl start orbit-agent
    systemctl restart orbit-sandbox-egress.service
    [[ -f $VMH.before-$new ]] && cp "$VMH.before-$new" "$VMH"
    say "rolled back: revision $(revision), schema $(schema_of "$DB")"
}

FAILING=0 FINISHED=0
fail() {
    trap - ERR
    FAILING=1
    say "" "FAILED: $*"
    case $PHASE in
        safe)
            # The copies hold production data; the binary and the sidecar dir are 100+ MB each.
            [[ -n ${W:-} ]] && rm -rf "$W/dry" "$W/hot.sqlite" "$W/orbit-$NEW" "$AGENT.new-$NEW"
            say "Production is unchanged."; timings; exit "$EXIT_SAFE" ;;
        record) say "Production runs $NEW and passed the smoke. Finish the record/push by hand ($W)."; timings; exit "$EXIT_RECORD" ;;
    esac
    if ((MIGRATED)); then
        say "Migrations ran: no automatic rollback. Check production, then roll back with:" \
            "  sudo $OPS/fast-deploy.sh --rollback $OLD    # applies the rollback SQL files, binary $OLD, sidecar back"
    elif [[ -n $OLD ]]; then
        if restore_prod "$OLD" "$NEW" "$SIDECAR_SWAPPED" && [[ $(revision) == "$RUNNING" ]]; then
            say "Automatic rollback done and verified (revision $RUNNING)."
        else
            say "AUTOMATIC ROLLBACK DID NOT VERIFY. By hand: sudo $OPS/fast-deploy.sh --rollback $OLD"
        fi
    fi
    say "The deploy lock stays held; release it after you check production: orbit-deploy end $INNER"
    timings; exit "$EXIT_PROD"
}

# ---------- migration dry run, runs inside `unshare -n` (no network: nothing reaches R2/S3) ----------
if [[ -n ${MODE_DRYRUN:-} ]]; then
    B=$1 D=$2 NEXP=$3; shift 3
    schema() { sqlite3 "$1" "select type, name, tbl_name, replace(sql, char(10), ' ') from sqlite_master order by type, name; select version, checksum from schema_migrations order by version"; }
    schema "$D/orbit.sqlite" >"$D/schema-before"
    fk_before=$(sqlite3 "$D/orbit.sqlite" 'pragma foreign_key_check' | wc -l)
    set -a; source /etc/orbit/orbit.env; set +a
    export ORBIT_DATABASE_PATH=$D/orbit.sqlite ORBIT_ATTACHMENTS_PATH=$D/att ORBIT_BACKUPS_PATH=$D/bk
    "$B" config check | tail -1
    s=$(date +%s%N); out=$("$B" migrate run 2>&1 | tail -3 || true); e=$(date +%s%N)
    applied=$(sed -nE 's/^applied ([0-9]+) migration\(s\)$/\1/p' <<<"$out")
    say "dry run: applied ${applied:-?} migration(s) in $(((e - s) / 1000000)) ms (expected $NEXP), schema now $(sqlite3 "$D/orbit.sqlite" 'select max(version) || "|" || count(*) from schema_migrations')"
    [[ "$applied" == "$NEXP" ]] || { say "$out"; exit 1; }
    [[ $(sqlite3 "$D/orbit.sqlite" 'pragma quick_check') == ok ]] || { say "quick_check failed"; exit 1; }
    (($(sqlite3 "$D/orbit.sqlite" 'pragma foreign_key_check' | wc -l) <= fk_before)) || { say "new foreign key violations"; exit 1; }
    if ((NEXP == 0)); then
        diff -q "$D/schema-before" <(schema "$D/orbit.sqlite") >/dev/null || { say "SCHEMA CHANGED with 0 migrations"; exit 1; }
        say "schema unchanged, quick_check ok"
    else
        s=$(date +%s%N)
        for f in "$@"; do sqlite3 -bail "$D/orbit.sqlite" <"$f" >/dev/null; done
        diff "$D/schema-before" <(schema "$D/orbit.sqlite") >/dev/null || { say "rollback files do not restore the schema"; exit 1; }
        say "rollback files rehearsed in $((($(date +%s%N) - s) / 1000000)) ms: schema equal to the source, quick_check ok"
    fi
    exit 0
fi

[[ $EUID == 0 ]] || { echo 'run as root' >&2; exit 64; }

# ---------- outer: take the lock, run the deploy as one `orbit-deploy run` step (it renews the lease) ----------
if [[ -z $INNER ]]; then
    what="$(git -C "$R" rev-parse --short=7 main): fast-deploy"
    ((DRY)) && what+=" --dry-run"
    [[ -n $ROLLBACK_TO ]] && what="fast-deploy --rollback $ROLLBACK_TO"
    id=$(orbit-deploy begin "$what") || exit "$EXIT_SAFE"
    status=0
    orbit-deploy run "$id" -- "$SELF" --inner "$id" "${ARGS[@]}" || status=$?
    if ((status == 0 || status == EXIT_SAFE || status == EXIT_RECORD)); then
        orbit-deploy end "$id" && echo "deploy lock released"
    else
        echo "deploy lock $id kept: check production, then orbit-deploy end $id"
    fi
    exit "$status"
fi

cd "$R"
RUNNING=$(revision) || { echo 'cannot read /orbit-build.json' >&2; exit "$EXIT_SAFE"; }

# ---------- --rollback ----------
if [[ -n $ROLLBACK_TO ]]; then
    OLD=$ROLLBACK_TO CUR=${RUNNING:0:7}
    old_full=$(git rev-parse --verify -q "$OLD^{commit}") || { echo "unknown commit $OLD" >&2; exit "$EXIT_SAFE"; }
    [[ -x $BIN/orbit-$OLD ]] || { echo "missing $BIN/orbit-$OLD" >&2; exit "$EXIT_SAFE"; }
    mapfile -t files < <(rollback_files "$old_full" "$RUNNING")
    for f in "${files[@]}"; do [[ -f $f ]] || { echo "missing rollback file $f" >&2; exit "$EXIT_SAFE"; }; done
    say "rollback $CUR -> $OLD, ${#files[@]} schema rollback file(s)"
    restore_prod "$OLD" "$CUR" 1 "${files[@]}" || exit "$EXIT_PROD"
    [[ $(revision) == "$old_full" ]] || { say "revision is not $old_full"; exit "$EXIT_PROD"; }
    exit 0
fi

# ERR covers top-level commands; EXIT covers a set -e exit inside a function. Neither reaches subshells.
trap 'fail "line $LINENO: $BASH_COMMAND"' ERR
on_exit() { local rc=$?; ((rc == 0 || FAILING || FINISHED)) || fail "unexpected exit $rc"; }
trap on_exit EXIT

# ---------- 1. preconditions ----------
step "1 preconditions"
[[ $(git symbolic-ref --short HEAD) == main ]] || fail "check out main in $R"
[[ -z $(git status --porcelain --untracked-files=no) ]] || fail "main has uncommitted changes"
NEW_FULL=$(git rev-parse HEAD) NEW=$(git rev-parse --short=7 HEAD)
[[ $(git rev-parse main) == "$NEW_FULL" ]] || fail "main is not HEAD"
avail=$(df --output=avail -k / | tail -1)
((avail >= MIN_DISK_KB)) || fail "only $((avail / 1048576)) GB free, need 8 GB (orbit-deploy cleanup)"
W=$OPS/runs/$(date -u +%Y%m%dT%H%M%SZ)-$NEW
mkdir -p "$W"; chmod 700 "$OPS" "$OPS/runs" "$W"
exec > >(tee -a "$W/deploy.log") 2>&1
OLD=${RUNNING:0:7}
BASE=${BASE_OVERRIDE:-$RUNNING}
git cat-file -e "$BASE^{commit}" || fail "running revision $BASE is not in this repo"
git merge-base --is-ancestor "$BASE" "$NEW_FULL" || fail "$BASE is not an ancestor of main"
say "deploy id $INNER; main $NEW; production $OLD; base $(git rev-parse --short=7 "$BASE"); log $W"
if [[ $BASE == "$NEW_FULL" ]] && ((!DRY)); then OLD=; say "production already runs main: nothing to deploy"; exit 0; fi
unmerged=$(git branch --no-merged main --format='%(refname:short)' | paste -sd' ')
[[ -z $unmerged ]] || say "note: local branches not in main: $unmerged"

git diff --name-only "$BASE" "$NEW_FULL" >"$W/changed"
AREAS=$(fd_areas <"$W/changed" | paste -sd' ')
git diff --name-status --no-renames "$BASE" "$NEW_FULL" | fd_migrations >"$W/migrations"
! grep -q '^changed ' "$W/migrations" || fail "applied migrations were edited: $(sed -n 's/^changed //p' "$W/migrations" | paste -sd' ')"
mapfile -t NEW_MIGS < <(sed -n 's/^new //p' "$W/migrations")
NMIG=${#NEW_MIGS[@]}
if ((NMIG)); then
    ((ALLOW_MIG)) || fail "$NMIG new migration(s) (${NEW_MIGS[*]}): rerun with --allow-migrations"
    missing=$(printf '%s\n' "${NEW_MIGS[@]}" | fd_missing_rollbacks "$R" | paste -sd' ')
    [[ -z $missing ]] || fail "missing rollback SQL: $missing"
fi
mapfile -t ROLLBACK_FILES < <(rollback_files "$BASE" "$NEW_FULL")

fd_go_packages "$R" <"$W/changed" >"$W/go-changed"
GO_NOTE=
if grep -qx ALL "$W/go-changed"; then
    GO_PKGS=(./...) GO_NOTE="all (go.mod/go.sum changed)"
elif [[ -s $W/go-changed ]]; then
    go list -f '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' ./... >"$W/go-list"
    fd_dependents "$W/go-changed" <"$W/go-list" >"$W/go-dependents"
    if (($(cat "$W/go-changed" "$W/go-dependents" | wc -l) <= MAX_GO_PKGS)); then
        mapfile -t GO_PKGS < <(sort -u "$W/go-changed" "$W/go-dependents")
        GO_NOTE="$(wc -l <"$W/go-changed") changed + $(wc -l <"$W/go-dependents") direct dependents"
    else
        mapfile -t GO_PKGS <"$W/go-changed"
        GO_NOTE="$(wc -l <"$W/go-changed") changed (the $(wc -l <"$W/go-dependents") dependents are over the cap)"
    fi
else
    GO_PKGS=() GO_NOTE="none changed"
fi
sidecar_differs() {
    local f
    for f in package.json package-lock.json tsconfig.json; do cmp -s "$R/apps/agent/$f" "$AGENT/$f" || return 0; done
    ! diff -rq "$R/apps/agent/src" "$AGENT/src" >/dev/null
}
SIDECAR=0; sidecar_differs && SIDECAR=1
has() { [[ " $AREAS " == *" $1 "* ]]; }
WEB=0 MOBILE=0 AGENT_TESTS=0
{ has web || has packages || has js-deps; } && WEB=1
{ has mobile || has packages || has js-deps; } && MOBILE=1
has agent && AGENT_TESTS=1
say "changed: $(wc -l <"$W/changed") files; areas: ${AREAS:-none}; migrations: $NMIG $( ((NMIG)) && echo "(${NEW_MIGS[*]})")"
say "go packages to test: $GO_NOTE; web tsc $WEB, mobile tsc $MOBILE, agent tests $AGENT_TESTS; sidecar code differs: $SIDECAR"
step_done

# ---------- 2 + 3 in parallel: checks, image ----------
run_checks() {
    trap - ERR; set +e
    local t=$(date +%s) rc=0 gofiles
    (
        set -e
        slice go build ./server/...
        if ((${#GO_PKGS[@]})); then slice go vet "${GO_PKGS[@]}"; slice go test -count=1 -p 4 "${GO_PKGS[@]}"; fi
        gofiles=$(grep '\.go$' "$W/changed" | while read -r f; do [[ -f $f ]] && echo "$f"; done || true)
        if [[ -n $gofiles ]]; then bad=$(gofmt -l $gofiles); [[ -z $bad ]] || { echo "gofmt: $bad"; exit 1; }; fi
        echo "GO CHECKS OK"
    ) >"$W/checks-go.log" 2>&1 &
    local pids=($!) p
    export PATH=$JS_PATH:$PATH
    if ((WEB || MOBILE)); then bun install --frozen-lockfile >"$W/checks-bun.log" 2>&1 || rc=1; fi
    if ((WEB)); then (cd apps/web && slice bunx tsc -b && echo "web tsc ok") >"$W/checks-web.log" 2>&1 & pids+=($!); fi
    if ((MOBILE)); then (cd apps/mobile && slice bunx tsc --noEmit -p . && echo "mobile tsc ok") >"$W/checks-mobile.log" 2>&1 & pids+=($!); fi
    if ((AGENT_TESTS)); then
        (cd apps/agent && npm ci --no-audit --no-fund && slice npm run typecheck && slice npm test && echo "agent ok") >"$W/checks-agent.log" 2>&1 &
        pids+=($!)
    fi
    for p in "${pids[@]}"; do wait "$p" || rc=1; done
    echo $(($(date +%s) - t)) >"$W/checks.secs"
    return $rc
}
run_image() {
    trap - ERR; set +e
    local t=$(date +%s)
    (
        set -e
        orbit-deploy image "$INNER" main
        [[ $(docker image inspect --format '{{ index .Config.Labels "org.orbit.clean-revision" }}' "orbit:$NEW") == "$NEW_FULL" ]]
        echo "image $(($(date +%s) - t))s" >"$W/image.secs.build"
        "$R/deploy/smoke.sh" "orbit:$NEW"
        cid=$(docker create "orbit:$NEW")
        docker cp "$cid:/orbit" "$W/orbit-$NEW"; docker rm "$cid" >/dev/null
        "$W/orbit-$NEW" egress-proxy --help >/dev/null
        if ((SIDECAR)); then
            n=$AGENT.new-$NEW; rm -rf "$n"; mkdir -p "$n"
            cp "$R"/apps/agent/{package.json,package-lock.json,tsconfig.json} "$n/"; cp -r "$R/apps/agent/src" "$n/src"
            (cd "$n" && PATH=/opt/orbit-node/bin:$PATH npm ci --omit=dev --no-audit --no-fund)
            chown -R root:root "$n"; diff -r "$R/apps/agent/src" "$n/src"
            echo "sidecar dir $n ready"
        fi
        echo "IMAGE OK"
    ) >"$W/image.log" 2>&1
    local rc=$?
    echo $(($(date +%s) - t)) >"$W/image.secs"
    return $rc
}
step "2+3 wall time (parallel)"
run_checks & cpid=$!
run_image & ipid=$!
crc=0 irc=0
wait "$cpid" || crc=$?
wait "$ipid" || irc=$?
TIMES+=("2 checks|$(cat "$W/checks.secs")" "3 image+smoke+sidecar dir|$(cat "$W/image.secs")")
say "step 2 checks: $(cat "$W/checks.secs")s ($(for f in "$W"/checks-{go,web,mobile,agent}.log; do [[ -f $f ]] && printf '%s: %s; ' "$(basename "$f" .log)" "$(tail -1 "$f")"; done))"
say "step 3 image: $(cat "$W/image.secs")s ($(cat "$W/image.secs.build" 2>/dev/null || echo 'build failed'), $(grep -c '^PASS' "$W/image.log") smoke PASS)"
((crc == 0)) || fail "checks failed: see $W/checks-*.log"
((irc == 0)) || fail "image, smoke or sidecar dir failed: see $W/image.log"
step_done

# ---------- 4. online copy ----------
step "4 online database copy"
hot=$PRE/orbit-hot-$NEW.sqlite
rm -f "$hot" "$hot-wal" "$hot-shm"
sudo -u orbit sqlite3 -cmd '.timeout 5000' "file:$DB?mode=ro" ".backup '$hot'"
mv "$hot" "$W/hot.sqlite"; rm -f "$hot-wal" "$hot-shm"
[[ $(sqlite3 "$W/hot.sqlite" 'pragma quick_check') == ok ]] || fail "quick_check of the online copy"
SCHEMA_BEFORE=$(sqlite3 "$W/hot.sqlite" 'select max(version) || "|" || count(*) from schema_migrations')
say "online copy $(du -h "$W/hot.sqlite" | cut -f1), schema $SCHEMA_BEFORE, quick_check ok"
step_done

# ---------- 5. migration dry run ----------
step "5 migration dry run"
D=$W/dry; rm -rf "$D"; mkdir -p "$D/att" "$D/bk"; cp "$W/hot.sqlite" "$D/orbit.sqlite"
DRY_OUT=$(unshare -n "$SELF" --_dryrun "$W/orbit-$NEW" "$D" "$NMIG" "${ROLLBACK_FILES[@]}") || { say "$DRY_OUT"; fail "dry run"; }
say "$DRY_OUT"
rm -rf "$D" "$W/hot.sqlite"
step_done

if ((DRY)); then
    rm -rf "$AGENT.new-$NEW" "$W/orbit-$NEW"
    say "" "DRY RUN COMPLETE: production untouched (image orbit:$NEW kept for the real deploy)."
    timings
    exit 0
fi

# ---------- 6. switch ----------
step "6 switch"
pid=$(systemctl show -p MainPID --value orbit)
if [[ -f $BIN/orbit-$OLD ]]; then
    cmp -s "$BIN/orbit" "$BIN/orbit-$OLD" || fail "$BIN/orbit differs from $BIN/orbit-$OLD"
else
    cmp -s "$BIN/orbit" "/proc/$pid/exe" || fail "$BIN/orbit is not the running binary"
    install -m 755 "$BIN/orbit" "$BIN/orbit-$OLD"
fi
cmp -s "$PROXY_BIN" "$BIN/orbit-$OLD" || say "note: the sandbox proxy copy differs from orbit-$OLD"
install -m 755 "$W/orbit-$NEW" "$BIN/orbit-$NEW"
STOP=$(date +%s); PHASE=prod
systemctl stop orbit-agent orbit
say "stopped $(date -u +%T)"
BID=$(envrun "$BIN/orbit-$OLD" backup create | grep -oE '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' | head -1)
[[ -n $BID ]] || fail "backup create gave no id"
envrun "$BIN/orbit-$OLD" backup verify "$BID" >/dev/null
install -d -m 700 -o orbit -g orbit "$PRE"
PLAIN=$PRE/orbit-before-$NEW.sqlite
sudo -u orbit sqlite3 "file:$DB?mode=ro" ".backup '$PLAIN'"
chmod 600 "$PLAIN"
[[ $(sudo -u orbit sqlite3 "file:$PLAIN?mode=ro" 'pragma quick_check') == ok ]] || fail "quick_check of $PLAIN"
say "snapshot $BID verified; plain copy $PLAIN ($(date -u +%T))"
if ((NMIG)); then
    cp "$R/deploy/backup-rehearsal.sh" "/tmp/backup-rehearsal-$NEW.sh"; chmod 755 "/tmp/backup-rehearsal-$NEW.sh"
    scratch=$(sudo -u orbit mktemp -d "/tmp/rehearsal-$NEW-XXXXXX")
    envrun env "ORBIT_BIN=$BIN/orbit-$OLD" "/tmp/backup-rehearsal-$NEW.sh" "$BID" "$scratch" >"$W/rehearsal.log" 2>&1
    rm -rf "$scratch" "/tmp/backup-rehearsal-$NEW.sh"
    say "backup rehearsal passed ($(date -u +%T))"
fi
if ((SIDECAR)); then
    mkdir -p /var/backups/orbit-agent
    tar -C /var/lib -czf "/var/backups/orbit-agent/orbit-agent-before-$NEW.tgz" orbit-agent
    rm -rf "$AGENT.before-$NEW"; mv "$AGENT" "$AGENT.before-$NEW"; SIDECAR_SWAPPED=1
    mv "$AGENT.new-$NEW" "$AGENT"
fi
install -m 755 "$BIN/orbit-$NEW" "$BIN/orbit"
if ((NMIG)); then
    MIGRATED=1
    envrun "$BIN/orbit" migrate run
fi
START=$(date +%s)
systemctl start orbit
wait_ready || fail "orbit $NEW is not ready after 30 s"
READY=$(date +%s) DOWN=$((READY - STOP))
say "ready $(date -u +%T): down ${DOWN}s"
systemctl start orbit-agent
install -o root -g root -m 0755 "$BIN/orbit-$NEW" "$PROXY_BIN"
systemctl restart orbit-sandbox-egress.service; sleep 2
if ! systemctl is-active -q orbit-sandbox-egress.service; then
    say "EGRESS: new copy failed, $OLD copy back"
    install -o root -g root -m 0755 "$BIN/orbit-$OLD" "$PROXY_BIN"; systemctl restart orbit-sandbox-egress.service
fi
cp "$VMH" "$VMH.before-$NEW"
printf '# Overrides for vm-health and orbit-backup-prune. Update after each deploy (memory: latest deploy record).\nPROD_TAG=%s\nROLLBACK_TAG=%s\nROLLBACK_BACKUP=%s\n' "$NEW" "$OLD" "$BID" >"$VMH"
step_done

# ---------- 7. smoke ----------
step "7 smoke"
sleep 5
BAD=()
check() { local name=$1; shift; if "$@"; then OK+=("$name"); else BAD+=("$name"); fi; }
OK=()
check "web host ready" test "$(code -H "Host: $HOST" -H 'X-Forwarded-Proto: https' "$LOCAL/health/ready")" = 200
check "app host ready" test "$(code "$APP/health/ready")" = 200
check "revision = main" test "$(revision)" = "$NEW_FULL"
want_schema="$(ls "$R/$FD_MIGRATIONS"/*.sql | sed -E 's|.*/([0-9]+)_.*|\1|' | sort -n | tail -1)|$(ls "$R/$FD_MIGRATIONS"/*.sql | wc -l)"
SCHEMA_AFTER=$(schema_of "$DB")
check "schema $want_schema" test "$SCHEMA_AFTER" = "$want_schema"
check "orbit journal 0 ERROR" test "$(journalctl -u orbit --since "@$START" -o cat --no-pager | grep -c '"level":"ERROR"')" = 0
sidecar_ok() { for _ in $(seq 1 30); do [[ $(code http://127.0.0.1:8790/health) == 200 ]] && return 0; sleep 1; done; return 1; }
check "sidecar /health" sidecar_ok
check "jean-bridge no new failures" test "$(journalctl -u jean-bridge --since "@$((READY + 1))" -o cat --no-pager | grep -ci failed)" = 0
issuer() { curl -fsS -m 10 "$APP/.well-known/openid-configuration" | python3 -c 'import json,sys; print(json.load(sys.stdin)["issuer"])'; }
check "OIDC discovery (app host)" test "$(issuer)" = "https://$HOST"
check "orbit-hooks OAuth metadata" test "$(code "$HOOKS/.well-known/oauth-authorization-server")" = 200
check "push/badge 401 (app host)" test "$(code "$APP/api/v1/push/badge")" = 401
check "push/badge 401 (local)" test "$(code -H "Host: $HOST" -H 'X-Forwarded-Proto: https' "$LOCAL/api/v1/push/badge")" = 401
check "services active" systemctl is-active -q orbit orbit-agent orbit-sandbox-egress jean-bridge
check "orbit 0 restarts" test "$(systemctl show -p NRestarts --value orbit)" = 0
say "passed: ${OK[*]}"
((${#BAD[@]} == 0)) || fail "smoke: ${BAD[*]}"
if [[ -n $BROWSER ]]; then
    "$BROWSER" >"$W/browser-smoke.log" 2>&1 || { MIGRATED=1; fail "browser smoke ($W/browser-smoke.log); no automatic rollback for it"; }
    say "browser smoke passed"
fi
step_done

# ---------- 8. record, commit, secret scan, push ----------
step "8 record + push"
PHASE=record
{
    printf '### %s fast deploy: %s, %s (%s)\n\n' "$(date -u '+%B %-d, %Y')" "$NEW" "$(git log -1 --format=%s "$NEW_FULL")" \
        "$( ((NMIG)) && echo "$NMIG migration(s): ${NEW_MIGS[*]}" || echo 'no migration')"
    printf '`deploy/fast-deploy.sh`, deploy id `%s`, log `%s/deploy.log`. `main` %s → %s (%s files; areas: %s).\n' \
        "$INNER" "$W" "$OLD" "$NEW" "$(wc -l <"$W/changed")" "${AREAS:-none}"
    printf 'Checks: go build; go vet + go test (SQLite) on %s; web tsc %s, mobile tsc %s, agent tests %s. Image `orbit:%s` + `deploy/smoke.sh` PASS.\n' \
        "$GO_NOTE" "$WEB" "$MOBILE" "$AGENT_TESTS" "$NEW"
    printf 'Dry run on an online copy (unshare -n): %s\n' "$(grep '^dry run:' <<<"$DRY_OUT" | sed 's/^dry run: //')"
    printf 'Switch: snapshot `%s` verified, plain copy `%s`; schema %s → %s; sidecar code %s; down **%ss**.\n' \
        "$BID" "$PLAIN" "$SCHEMA_BEFORE" "$SCHEMA_AFTER" "$( ((SIDECAR)) && echo "swapped (old: \`$AGENT.before-$NEW\`)" || echo unchanged)" "$DOWN"
    printf 'Smoke: %s. Step times: %s; total %ss.\n\n' "$(IFS=,; echo "${OK[*]}" | sed 's/,/, /g')" \
        "$(for t in "${TIMES[@]}"; do printf '%s %ss; ' "${t%%|*}" "${t##*|}"; done | sed 's/; $//')" $(($(date +%s) - T0))
    printf 'Rollback%s:\n\n```sh\nsudo %s/fast-deploy.sh --rollback %s\n' "$( ((NMIG)) && echo ' (the rollback SQL files drop the new tables and columns: their data is lost)')" "$OPS" "$OLD"
    printf '# = stop orbit-agent orbit;%s install the %s binary and its proxy copy;%s start; vm-health.conf.before-%s back. The binary line alone:\n' \
        "$( ((NMIG)) && echo " plain copy, ${ROLLBACK_FILES[*]#$R/} newest first;")" "$OLD" "$( ((SIDECAR)) && echo " $AGENT.before-$NEW back;")" "$NEW"
    printf 'install -m 755 /usr/local/bin/orbit-%s /usr/local/bin/orbit\n' "$OLD"
    printf '# Only for a data problem (work after %s UTC is lost), Orbit stopped: copy %s over %s (owner orbit, mode 600; remove -wal and -shm).\n```\n\n' \
        "$(date -u -d "@$STOP" +%H:%M)" "$PLAIN" "$DB"
} >"$W/record.md"
python3 - "$R/DEPLOYMENT.local.md" "$W/record.md" <<'PY'
import sys
path, rec = sys.argv[1], open(sys.argv[2]).read()
text = open(path).read()
marker = "## Verification performed\n\n"
assert marker in text, "no '## Verification performed' section"
open(path, "w").write(text.replace(marker, marker + rec, 1))
PY
git add DEPLOYMENT.local.md
git commit -q -m "docs: record fast deploy $NEW (production $NEW)"
git diff origin/main..main >"$W/outgoing.diff"
python3 "$HERE/fast-deploy-secrets.py" "$W/outgoing.diff" || fail "a secret value is in the outgoing diff: not pushed"
/root/.cargo/bin/gitleaks git --no-banner --redact --log-opts="origin/main..main" "$R" >"$W/gitleaks.log" 2>&1 || fail "gitleaks found leaks ($W/gitleaks.log): not pushed"
if ((PUSH)); then git push -q origin main; say "pushed origin main"; else say "push skipped (--no-push)"; fi
# Last: every git command above can rewrite files under .git as root (vm-health git-owner check).
find "$R/.git" "$R/DEPLOYMENT.local.md" -user root -exec chown exedev:exedev {} + 2>/dev/null || true
step_done

say "" "DEPLOYED $NEW: down ${DOWN}s. Rollback: sudo $OPS/fast-deploy.sh --rollback $OLD"
timings
