#!/bin/bash
# fork-s2-headers.sh: the response policy of the fork (S2) on two running servers: status, `code`, and the
# security headers (CSP, frame, COOP, permissions, referrer, HSTS, nosniff) of the web app, the API, refused
# requests, the hooks host and the app host (ORBIT_PUBLIC_APP_URL), with and without cookies and origins.
# Both servers run in production mode behind a trusted loopback proxy (X-Forwarded-Proto: https), with the same
# ORBIT_PUBLIC_ORIGIN, ORBIT_PUBLIC_HOOKS_URL and ORBIT_PUBLIC_APP_URL (see the defaults below).
# Usage: fork-s2-headers.sh <url A> <url B>. Same URL twice = self check.
A=$1; B=$2
ORIGIN=${ORIGIN:-https://orbit.example}; HOOKS=${HOOKS:-hooks.orbit.example}; APP=${APP:-app.orbit.example}
HOST=${ORIGIN#https://}
big=$(mktemp); head -c 3000000 /dev/zero | tr '\0' 'x' >$big
fails=0; n=0
probe() { # url, then curl args; prints the compared parts
  curl -s -o /tmp/fork-s2-body.$$ -D - "$@" | tr -d '\r' | awk 'NR==1{print $2} tolower($1) ~ /^(content-security-policy|x-frame-options|cross-origin-opener-policy|permissions-policy|referrer-policy|strict-transport-security|x-content-type-options|content-type|retry-after|allow):$/ {print tolower($0)}' | sort
  grep -o '"code":"[a-z_]*"' /tmp/fork-s2-body.$$ | head -1
}
check() { # name, path, curl args…
  local name=$1 path=$2; shift 2; n=$((n+1))
  a=$(probe "$A$path" -H "X-Forwarded-Proto: https" "$@"); b=$(probe "$B$path" -H "X-Forwarded-Proto: https" "$@")
  if [ "$a" == "$b" ]; then echo "same: $name"; else fails=$((fails+1)); echo "### DIFF: $name"; diff <(echo "$a") <(echo "$b"); fi
}
check "web app /" / -H "Host: $HOST"
check "web app /tasks" /tasks -H "Host: $HOST"
check "build manifest" /orbit-build.json -H "Host: $HOST"
check "api me no session" /api/v1/auth/me -H "Host: $HOST"
check "api options" /api/v1/auth/options -H "Host: $HOST"
check "api unknown route" /api/v1/nope -H "Host: $HOST"
check "http without proxy" /api/v1/auth/options -H "Host: $HOST" -H "X-Forwarded-Proto: http"
check "bad proxy header" /api/v1/auth/options -H "Host: $HOST" -H "X-Forwarded-For: nope"
check "write without origin, cookie" /api/v1/auth/logout -X POST -H "Host: $HOST" -H "Cookie: orbit_session=x"
check "write with foreign origin" /api/v1/auth/logout -X POST -H "Host: $HOST" -H "Origin: https://evil.example"
check "write with own origin" /api/v1/auth/logout -X POST -H "Host: $HOST" -H "Origin: $ORIGIN"
check "login without origin" /api/v1/auth/login -X POST -H "Host: $HOST" -H "Content-Type: application/json" --data '{}'
check "native own origin bearer" /api/v1/auth/logout -X POST -H "Host: $HOST" -H "Origin: https://$HOST" -H "Authorization: Bearer nope"
check "native other origin bearer" /api/v1/auth/logout -X POST -H "Host: $HOST" -H "Origin: https://other.example" -H "Authorization: Bearer nope"
check "contract mismatch" /api/v1/auth/options -H "Host: $HOST" -H "X-Orbit-Contract: nope"
check "too large json" /api/v1/auth/login -X POST -H "Host: $HOST" -H "Content-Type: application/json" --data-binary @$big
check "oauth userinfo cookie" /oauth/userinfo -X POST -H "Host: $HOST" -H "Cookie: orbit_session=x"
check "support hook" /api/v1/hooks/support/01a1ea06-bf79-7000-8000-000000000001/secret -X POST -H "Host: $HOOKS" -H "Cookie: orbit_session=x" --data 'x'
check "chat hook" /api/v1/hooks/chat/01a1ea06-bf79-7000-8000-000000000001/secret -X POST -H "Host: $HOOKS" -H "Content-Type: application/json" --data '{}'
check "hooks host web app" / -H "Host: $HOOKS"
check "app host web app" / -H "Host: $APP"
check "app host me with cookie" /api/v1/auth/me -H "Host: $APP" -H "Cookie: orbit_session=x"
check "app host login from app origin" /api/v1/auth/login -X POST -H "Host: $APP" -H "Origin: https://$APP" -H "Content-Type: application/json" --data '{}'
check "app host login, main origin" /api/v1/auth/login -X POST -H "Host: $APP" -H "Origin: $ORIGIN" -H "Content-Type: application/json" --data '{}'
check "app origin on main host" /api/v1/auth/login -X POST -H "Host: $HOST" -H "Origin: https://$APP" -H "Content-Type: application/json" --data '{}'
check "app host write" /api/v1/auth/logout -X POST -H "Host: $APP" -H "Origin: https://$APP"
check "app host authorize" "/oauth/authorize?client_id=x" -H "Host: $APP" -H "Cookie: orbit_session=x"
check "openid configuration" /.well-known/openid-configuration -H "Host: $HOST"
check "health live plain" /health/live -H "Host: $HOST"
rm -f /tmp/fork-s2-body.$$ $big
echo "$n cases, $fails differ"
