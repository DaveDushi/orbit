#!/usr/bin/env bash
set -uo pipefail

api_port=${ORBIT_DEV_API_PORT:-8080}
web_port=${ORBIT_DEV_WEB_PORT:-8888}
public_origin=${ORBIT_PUBLIC_ORIGIN:-http://127.0.0.1:${web_port}}
marker=$(mktemp)
backend_pid=""

stop_backend() {
    if [ -n "$backend_pid" ]; then
        kill "$backend_pid" 2>/dev/null || true
        wait "$backend_pid" 2>/dev/null || true
        backend_pid=""
    fi
}

cleanup() {
    stop_backend
    rm -f "$marker"
}
trap 'cleanup; exit 0' INT TERM
trap cleanup EXIT

start_backend() {
    touch "$marker"
    (
        child_pid=""
        stop_child() {
            if [ -n "$child_pid" ]; then
                kill "$child_pid" 2>/dev/null || true
                wait "$child_pid" 2>/dev/null || true
                child_pid=""
            fi
        }
        trap 'stop_child; exit 0' INT TERM
        trap stop_child EXIT

        ORBIT_ENV=development go run ./server/cmd/orbit migrate run --seed &
        child_pid=$!
        wait "$child_pid" || exit $?
        child_pid=""

        ORBIT_ENV=development go run ./server/cmd/orbit serve --listen "127.0.0.1:${api_port}" --origin "$public_origin" &
        child_pid=$!
        wait "$child_pid"
    ) &
    backend_pid=$!
}

changed_sources() {
    find \
        go.mod go.sum server apps/server/migrations packages/api/embed.go packages/api/src/generated/openapi.json \
        -type f \( -name '*.go' -o -name '*.sql' -o -name 'go.mod' -o -name 'go.sum' -o -name 'openapi.json' \) \
        -newer "$marker" -print -quit | grep -q .
}

start_backend
while true; do
    sleep 0.5
    if changed_sources; then
        printf '\nBackend source changed. Rebuilding and restarting Orbit...\n' >&2
        stop_backend
        start_backend
    elif [ -n "$backend_pid" ] && ! kill -0 "$backend_pid" 2>/dev/null; then
        wait "$backend_pid" 2>/dev/null || true
        backend_pid=""
        printf '\nOrbit stopped. Change a backend source file to rebuild it.\n' >&2
    fi
done
