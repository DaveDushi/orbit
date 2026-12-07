#!/usr/bin/env bash
# Fork version of w5-w5c-prep.sh (S4c): the same base without the upstream-only rows (mail receipts, outbound mail,
# file links, importer runs: mail and importers are off in the fork), so w5-w5c-auth, -chat, -docs, -admin and
# -export run on it (w5-w5c-mail and -imports do not apply). The authenticator secret is sealed with the
# ORBIT_APP_KEY of this shell (not /tmp/w5/devenv); the mail vars (thread, message, attachment) are "-".
#
#   ORBIT_APP_KEY=… fork-s4c-w5c-prep.sh sqlite|pg
set -euo pipefail
root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
pg_root=postgres://orbit:orbit@127.0.0.1:15432
tpl=go_w5c_tpl
link_token=w5c-file-link-token-00000000000000000000000000000000
email_token=w5c-email-change-token-00000000000000000000000000000000
recovery_token=w5c-recovery-token-0000000000000000000000000000000000
register_token=w5c-register-token-00000000000000000000000000000000000
totp_secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP
code_1=aaaaa-bbbbb
code_2=ccccc-ddddd
pub_token=orb_w5cp_pub_token_0000000000000000000000000000000000000000
export_token=orb_w5ce_exp_token_0000000000000000000000000000000000000000
personal_token=orb_w5cr_per_token_0000000000000000000000000000000000000000

declare -A tokens=(
  [owner]=w5c-owner-session-token-0000000000000000000000000000000000000000
  [member]=w5c-member-session-token-000000000000000000000000000000000000000
  [admin]=w5c-admin-session-token-0000000000000000000000000000000000000000
  [guest]=w5c-guest-session-token-0000000000000000000000000000000000000000
  [outsider]=w5c-outsider-session-token-00000000000000000000000000000000000
)
declare -A extra=(
  [admin]="01a23dc1-0000-7000-8000-000000005ca1|admin3@example.com|admin"
  [guest]="01a23dc1-0000-7000-8000-000000005ca2|guest3@example.com|guest"
  [outsider]="01a23dc1-0000-7000-8000-000000005ca3|outsider3@example.com|"
)
declare -A emails=([owner]=test@example.com [member]=member@example.com)

# sql_rows DIALECT WORKSPACE: the users, memberships and sessions to add. DIALECT: sqlite or pg.
sql_rows() {
  local dialect=$1 ws=$2 now=1764800000000 far=4102444800000 n=0
  for key in admin guest outsider; do
    IFS='|' read -r uid email role <<<"${extra[$key]}"
    echo "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) VALUES ('$uid', '$email', '$email', '$key three', '!', $now, $now);"
    if [ -n "$role" ]; then
      echo "INSERT INTO memberships (id, workspace_id, user_id, role, created_at, updated_at) VALUES ('01a23dc1-0000-7000-8000-000000005cb$n', '$ws', '$uid', '$role', $now, $now);"
    fi
    emails[$key]=$email
    n=$((n + 1))
  done
  n=0
  for key in owner member admin guest outsider; do
    local hash
    hash=$(printf '%s' "${tokens[$key]}" | sha256sum | cut -d' ' -f1)
    local blob="X'$hash'"
    [ "$dialect" = pg ] && blob="decode('$hash', 'hex')"
    echo "INSERT INTO sessions (id, token_hash, user_id, created_at, last_activity_at, idle_expires_at, absolute_expires_at) SELECT '01a23dc1-0000-7000-8000-000000005cc$n', $blob, id, $now, $far, $far, $far FROM users WHERE email = '${emails[$key]}';"
    n=$((n + 1))
  done
  local value hash blob name scopes n=0
  for spec in "pub|tasks:read tasks:write docs:read docs:write mail:read mail:write chat:read|$pub_token" \
    "export|workspace:export|$export_token" "personal|workspace:export:personal|$personal_token"; do
    IFS='|' read -r name scopes value <<<"$spec"
    hash=$(printf '%s' "$value" | sha256sum | cut -d' ' -f1)
    blob="X'$hash'"
    [ "$dialect" = pg ] && blob="decode('$hash', 'hex')"
    echo "INSERT INTO api_tokens (id, workspace_id, name, token_hash, token_prefix, created_by, created_at, scopes, all_projects) SELECT '01a23dc1-0000-7000-8000-000000005ce$n', '$ws', 'w5c $name', $blob, '${value:0:12}', id, $now, '$scopes', 1 FROM users WHERE email = 'test@example.com';"
    n=$((n + 1))
  done
}

# seed_rows WORKSPACE: a page with an older version (the mail rows of w5-w5c-prep.sh are left out).
seed_rows() {
  local ws=$1 now=1764800000000 far=4102444800000
  local content='[{"id":"s1","type":"paragraph","props":{},"content":[{"type":"text","text":"seed text","styles":{}}],"children":[]}]'
  echo "INSERT INTO pages (id, workspace_id, teamspace_id, title, content_json, creator_id, updated_by, created_at, updated_at) SELECT '01a23dc1-0000-7000-8000-000000005d10', '$ws', (SELECT id FROM teamspaces WHERE workspace_id = '$ws' ORDER BY position, id LIMIT 1), 'W5C seed page', '$content', id, id, $now, $now FROM users WHERE email = 'test@example.com';"
  echo "INSERT INTO page_versions (id, workspace_id, page_id, title, content_json, kind, created_by, created_at) SELECT '01a23dc1-0000-7000-8000-000000005d11', '$ws', '01a23dc1-0000-7000-8000-000000005d10', 'W5C old title', '$content', 'auto', id, $now FROM users WHERE email = 'test@example.com';"
}

# auth_rows DIALECT: users for the account steps (they sign in with the dev password), single-use tokens with known values
# (${email_token}, ${recovery_token}, ${register_token}) and an account with two-factor sign-in on (recovery codes
# ${code_1}, ${code_2}; the authenticator secret is not a real one, so only the codes work).
auth_rows() {
  local dialect=$1 now=1764800000000 far=4102444800000 n=1 name uid hash
  blob() { if [ "$dialect" = pg ]; then printf "decode('%s', 'hex')" "$1"; else printf "X'%s'" "$1"; fi; }
  sha() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }
  for name in pw del em conf rec tfa totp; do
    uid=01a23dc1-0000-7000-8000-000000005cf$n
    echo "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) SELECT '$uid', 'w5c-$name@example.com', 'w5c-$name@example.com', 'W5c $name', password_hash, $now, $now FROM users WHERE email = 'test@example.com';"
    n=$((n + 1))
  done
  echo "INSERT INTO email_change_tokens (token_hash, user_id, email, normalized_email, expires_at, created_at) VALUES ($(blob "$(sha "$email_token")"), '01a23dc1-0000-7000-8000-000000005cf4', 'w5c-conf-new@example.com', 'w5c-conf-new@example.com', $far, $now);"
  echo "INSERT INTO recovery_tokens (token_hash, user_id, expires_at, created_at) VALUES ($(blob "$(sha "$recovery_token")"), '01a23dc1-0000-7000-8000-000000005cf5', $far, $now);"
  echo "INSERT INTO registration_tokens (token_hash, normalized_email, expires_at, created_at) VALUES ($(blob "$(sha "$register_token")"), 'w5c-new@example.com', $far, $now);"
  echo "INSERT INTO user_totp (user_id, secret, enabled_at, last_used_step, created_at) VALUES ('01a23dc1-0000-7000-8000-000000005cf6', $(blob 00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff), $now, 0, $now);"
  # an authenticator setup that waits for its first code (${totp_code}: made from totp_secret when the vars are printed)
  local sealed
  sealed=$(cd "$root" && go run ./server/tools/diffharness/scenarios/w5-w5c-seal "$totp_secret")
  echo "INSERT INTO user_totp (user_id, secret, enabled_at, last_used_step, created_at) VALUES ('01a23dc1-0000-7000-8000-000000005cf7', $(blob "$sealed"), NULL, 0, $now);"
  for code in "$code_1" "$code_2"; do
    echo "INSERT INTO user_recovery_codes (user_id, code_hash, created_at) VALUES ('01a23dc1-0000-7000-8000-000000005cf6', $(blob "$(sha "${code//-/}")"), $now);"
  done
}

# totp_now: the code of ${totp_secret} for the current 30 s step (SHA-1, 6 digits).
totp_now() {
  python3 -c 'import base64,hashlib,hmac,struct,sys,time
key=base64.b32decode(sys.argv[1]); c=struct.pack(">Q",int(time.time())//30)
h=hmac.new(key,c,hashlib.sha1).digest(); o=h[-1]&15
print("%06d"%((struct.unpack(">I",h[o:o+4])[0]&0x7fffffff)%1000000))' "$totp_secret"
}

print_vars() {
  local ws=$1 thread_message=$2
  read -r thread message attachment <<<"$thread_message"
  printf -- '--var ws=%s' "$ws"
  for key in owner member admin guest outsider; do printf -- ' --var tok_%s=%s' "$key" "${tokens[$key]}"; done
  printf -- ' --var tok_pub=%s --var tok_export=%s --var tok_personal=%s --var email_token=%s --var recovery_token=%s --var register_token=%s --var totp_code=%s --var code_1=%s --var code_2=%s --var link_token=%s --var outbound=01a23dc1-0000-7000-8000-000000005d01 --var recipient=01a23dc1-0000-7000-8000-000000005d02 --var page=01a23dc1-0000-7000-8000-000000005d10 --var page_version=01a23dc1-0000-7000-8000-000000005d11 --var link=01a23dc1-0000-7000-8000-000000005d03 --var thread=%s --var message=%s --var attachment=%s' "$pub_token" "$export_token" "$personal_token" "$email_token" "$recovery_token" "$register_token" "$(totp_now)" "$code_1" "$code_2" "$link_token" "$thread" "$message" "$attachment"
  echo
}

case "${1:-}" in
sqlite)
  mkdir -p /tmp/w5c
  rm -f /tmp/w5c/base.sqlite
  sqlite3 -readonly "$root/data/orbit.sqlite" ".backup /tmp/w5c/base.sqlite"
  ws=$(sqlite3 /tmp/w5c/base.sqlite "SELECT id FROM workspaces ORDER BY created_at LIMIT 1")
  sql_rows sqlite "$ws" | sqlite3 /tmp/w5c/base.sqlite
  seed_rows "$ws" | sqlite3 /tmp/w5c/base.sqlite
  auth_rows sqlite | sqlite3 /tmp/w5c/base.sqlite
  echo "snapshot: /tmp/w5c/base.sqlite" >&2
  print_vars "$ws" "- - -"
  ;;
pg)
  psql "$pg_root/postgres" -q -c "DROP DATABASE IF EXISTS $tpl" \
    -c "CREATE DATABASE $tpl TEMPLATE template0 LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' LOCALE 'C.UTF-8'" >&2
  key=$(printf %s "$ORBIT_APP_KEY")
  ORBIT_APP_KEY=$key ORBIT_ENV=development ORBIT_DATABASE_URL="$pg_root/$tpl" "$root/target/debug/orbit" migrate run >&2
  ORBIT_APP_KEY=$key ORBIT_ENV=development ORBIT_DATABASE_URL="$pg_root/$tpl" "$root/target/debug/orbit" seed >&2
  ws=$(psql "$pg_root/$tpl" -Atc "SELECT id FROM workspaces ORDER BY created_at LIMIT 1")
  sql_rows pg "$ws" | psql "$pg_root/$tpl" -q >&2
  seed_rows "$ws" | psql "$pg_root/$tpl" -q -v ON_ERROR_STOP=1 >&2
  auth_rows pg | psql "$pg_root/$tpl" -q -v ON_ERROR_STOP=1 >&2
  echo "pg template: $tpl" >&2
  print_vars "$ws" "- - -"
  ;;
vars-sqlite) print_vars "$(sqlite3 /tmp/w5c/base.sqlite "SELECT id FROM workspaces ORDER BY created_at LIMIT 1")" "- - -" ;;
vars-pg) print_vars "$(psql "$pg_root/$tpl" -Atc "SELECT id FROM workspaces ORDER BY created_at LIMIT 1")" "- - -" ;;
*)
  echo "usage: $0 sqlite|pg|vars-sqlite|vars-pg" >&2
  exit 2
  ;;
esac
