#!/usr/bin/env bash
# Unit tests of deploy/fast-deploy-lib.sh. Run: bash deploy/fast-deploy-test.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
source "$here/fast-deploy-lib.sh"
failed=0
check() {
    local name=$1 want=$2 got=$3
    if [[ "$got" == "$want" ]]; then
        printf 'ok   %s\n' "$name"
    else
        printf 'FAIL %s\n--- want\n%s\n--- got\n%s\n' "$name" "$want" "$got"
        failed=1
    fi
}

root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
mkdir -p "$root"/server/internal/tasks/testdata/parse "$root"/server/internal/chat "$root"/server/cmd/orbit \
    "$root"/apps/server/migrations/postgres "$root"/apps/web/src "$root"/scripts/rollback
touch "$root"/server/internal/tasks/tasks.go "$root"/server/internal/tasks/testdata/parse/gen_corpus.go "$root"/server/internal/chat/chat.go "$root"/server/cmd/orbit/main.go \
    "$root"/apps/server/migrations/embed.go "$root"/apps/web/embed.go \
    "$root"/scripts/rollback/20261207081621_agent_approval_modes.sqlite.sql

check areas "$(printf '%s\n' agent docs migrations migrations-postgres mobile ops packages server web)" "$(fd_areas <<'EOF'
server/internal/tasks/tasks.go
apps/server/migrations/20261207081621_agent_approval_modes.sql
apps/server/migrations/postgres/20261207081621_agent_approval_modes.sql
apps/web/src/App.tsx
apps/mobile/app/index.tsx
apps/agent/src/main.ts
packages/api/src/index.ts
deploy/fast-deploy.sh
DEPLOYMENT.local.md
EOF
)"

check "go packages: go files, testdata, embedded SQL; web source is not Go" \
    "$(printf '%s\n' ./apps/server/migrations ./server/internal/chat ./server/internal/tasks)" "$(fd_go_packages "$root" <<'EOF'
server/internal/tasks/testdata/case.json
server/internal/tasks/testdata/parse/case.golden.json.gz
server/internal/tasks/tasks.go
server/internal/chat/chat_test.go
apps/server/migrations/20261207081621_agent_approval_modes.sql
apps/web/src/App.tsx
DEPLOYMENT.local.md
EOF
)"

check "go packages: a deleted package counts for its parent only if the parent has Go files" \
    "./server/cmd/orbit" "$(fd_go_packages "$root" <<'EOF'
server/internal/gone/gone.go
server/cmd/orbit/sub/old.go
EOF
)"

check "go packages: go.mod means all" ALL "$(printf 'server/internal/chat/chat.go\ngo.sum\n' | fd_go_packages "$root")"
check "go packages: docs only" "" "$(printf 'docs/a.md\napps/agent/src/x.ts\n' | fd_go_packages "$root")"

changed=$root/changed
printf './server/internal/tasks\n' >"$changed"
check "direct dependents, test imports included, no transitive ones" \
    "$(printf '%s\n' ./server/cmd/orbit ./server/internal/chat)" "$(fd_dependents "$changed" <<EOF
$FD_MODULE/server/internal/tasks $FD_MODULE/server/internal/platform/db
$FD_MODULE/server/internal/chat fmt   $FD_MODULE/server/internal/tasks
$FD_MODULE/server/cmd/orbit $FD_MODULE/server/internal/tasks $FD_MODULE/server/internal/chat
$FD_MODULE/server/internal/app $FD_MODULE/server/internal/chat
$FD_MODULE/server/internal/tasksextra $FD_MODULE/server/internal/tasksx
EOF
)"

check "migrations: new SQLite, Postgres twin ignored, edits refused" \
    "$(printf '%s\n' 'changed apps/server/migrations/0001_init.sql' 'changed apps/server/migrations/postgres/0002_x.sql' 'new 20261207082007_agent_mcp_apps')" \
    "$(fd_migrations <<'EOF'
A	apps/server/migrations/20261207082007_agent_mcp_apps.sql
A	apps/server/migrations/postgres/20261207082007_agent_mcp_apps.sql
M	apps/server/migrations/0001_init.sql
D	apps/server/migrations/postgres/0002_x.sql
M	apps/server/migrations/embed.go
A	server/internal/tasks/tasks.go
EOF
)"
check "migrations: none" "" "$(printf 'M\tserver/a.go\n' | fd_migrations)"

check "missing rollback files" "scripts/rollback/20261207082007_agent_mcp_apps.sqlite.sql" \
    "$(printf '%s\n' 20261207081621_agent_approval_modes 20261207082007_agent_mcp_apps | fd_missing_rollbacks "$root")"

exit "$failed"
