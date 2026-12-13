# Pure helpers of deploy/fast-deploy.sh: no side effects, input on stdin or in arguments.
# Tests: deploy/fast-deploy-test.sh.

readonly FD_MODULE=github.com/coollabsio/orbit
readonly FD_MIGRATIONS=apps/server/migrations

# stdin: changed paths (git diff --name-only). stdout: sorted area names.
fd_areas() {
    local p
    while IFS= read -r p; do
        case "$p" in
            "$FD_MIGRATIONS"/postgres/*) echo migrations-postgres ;;
            "$FD_MIGRATIONS"/*.sql) echo migrations ;;
            server/* | apps/server/* | go.mod | go.sum | *.go) echo server ;;
            apps/web/*) echo web ;;
            apps/mobile/*) echo mobile ;;
            apps/agent/*) echo agent ;;
            apps/desktop/*) echo desktop ;;
            packages/*) echo packages ;;
            package.json | bun.lock | bun.lockb) echo js-deps ;;
            Dockerfile | .dockerignore) echo image ;;
            deploy/* | scripts/*) echo ops ;;
            *.md | docs/*) echo docs ;;
            *) echo other ;;
        esac
    done | sort -u
}

# stdin: changed paths. $1: repo root (the checked-out commit). stdout: "ALL" (go.mod/go.sum changed)
# or the ./dir of each Go package that holds a changed file (a non-Go file counts for the nearest
# parent directory with Go files: testdata, embedded SQL). Go ignores testdata directories, also a
# `//go:build ignore` generator in one, so a change there counts for the package above it.
fd_go_packages() {
    local out
    out=$(_fd_go_dirs "$1")
    if grep -qx ALL <<<"$out"; then echo ALL; elif [[ -n "$out" ]]; then echo "$out"; fi
}

_fd_go_dirs() {
    local root=$1 p d
    while IFS= read -r p; do
        case "$p" in
            go.mod | go.sum) echo ALL; continue ;;
            *.go | server/* | apps/server/*) ;;
            *) continue ;;
        esac
        d=$(dirname "$p")
        while [[ "$d" != . ]]; do
            if [[ /$d/ != */testdata/* ]] && compgen -G "$root/$d/*.go" >/dev/null; then
                echo "./$d"
                break
            fi
            d=$(dirname "$d")
        done
    done | sort -u
}

# stdin: `go list -f '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}'`
# lines. $1: file with the changed ./dir packages. stdout: the ./dir of each package that imports one
# of them directly (also from its tests) and is not itself in the list.
fd_dependents() {
    awk -v module="$FD_MODULE" '
        FNR == NR { changed[module "/" substr($1, 3)] = 1; next }
        !($1 in changed) { for (i = 2; i <= NF; i++) if ($i in changed) { print "./" substr($1, length(module) + 2); break } }
    ' "$1" - | sort -u
}

# stdin: `git diff --name-status --no-renames <base> <head>` lines. stdout: "new <basename>" for each
# added SQLite migration, "changed <path>" for each edited or deleted migration (SQLite or Postgres:
# a migration must never change once applied).
fd_migrations() {
    local status path
    while IFS=$'\t' read -r status path; do
        case "$path" in
            "$FD_MIGRATIONS"/*.sql | "$FD_MIGRATIONS"/postgres/*.sql) ;;
            *) continue ;;
        esac
        if [[ "$status" != A ]]; then
            echo "changed $path"
        elif [[ "$path" != "$FD_MIGRATIONS"/postgres/* ]]; then
            echo "new $(basename "$path" .sql)"
        fi
    done | sort
}

# stdin: migration basenames. $1: repo root. stdout: the rollback file each one lacks.
fd_missing_rollbacks() {
    local name
    while IFS= read -r name; do
        [[ -f "$1/scripts/rollback/$name.sqlite.sql" ]] || echo "scripts/rollback/$name.sqlite.sql"
    done
}
