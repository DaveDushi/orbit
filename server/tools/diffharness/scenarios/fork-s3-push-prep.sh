#!/usr/bin/env bash
# S3 push (Fork, F8): the base database and the APNs test key of the fork-s3-push*.json scenarios.
#
#   fork-s3-push-prep.sh base RUST_BIN   # /tmp/s3push/base.sqlite: Rust `seed` + the rows below; prints --var flags
#   fork-s3-push-prep.sh env             # prints the ORBIT_* exports (throwaway APNs key, sandbox host)
#
# The base gets live sessions with known tokens (owner test@example.com, member member@example.com), a fixed
# VAPID key, a GitHub connection of the seed project to acme/repo, an iPhone of the member, and two unpushed
# notices for the member without an Orbit actor (a customer's email on the seed task, a GitHub review): both
# servers push them at start.
#
# Replay inside a network namespace with loopback only, so every APNs send fails the same way on both sides
# ("APNs did not answer", tried twice) and push_devices.failures counts the pushes each iPhone got:
#
#   unshare -n bash -c 'ip link set lo up; eval "$(fork-s3-push-prep.sh env)"; \
#     /tmp/diffh replay --env-port 0 --snapshot /tmp/s3push/base.sqlite $(cat /tmp/s3push/vars) \
#     --a-bin RUST --b-bin GO -v scenarios/fork-s3-push.json'
set -euo pipefail
work=/tmp/s3push
vapid=c9f58f89813e9f8e872e71f42aa64e1757c9254dcc62b72ddc010bb4043ea11c
owner_token=s3push-owner-session-token-00000000000000000000000000000000000
member_token=s3push-member-session-token-0000000000000000000000000000000000
phone=5a5afeed00000000000000000000000000000000000000000000000000000001

case "${1:-}" in
base)
  bin=${2:?usage: $0 base RUST_BIN}
  mkdir -p "$work"
  [ -f "$work/appkey" ] || { head -c 32 /dev/urandom | base64 >"$work/appkey"; chmod 600 "$work/appkey"; }
  rm -rf "$work/base.sqlite" "$work/seed"
  env -i PATH=/usr/bin:/bin HOME="$work" ORBIT_ENV=development ORBIT_APP_KEY_FILE="$work/appkey" \
    "$bin" --database "$work/base.sqlite" --attachments "$work/seed/att" --backups "$work/seed/bk" seed >&2
  now=1764800000000 far=4102444800000
  q() { sqlite3 "$work/base.sqlite" "$1"; }
  ws=$(q "SELECT id FROM workspaces LIMIT 1")
  project=$(q "SELECT id FROM projects LIMIT 1")
  task=$(q "SELECT id FROM tasks LIMIT 1")
  member=$(q "SELECT id FROM users WHERE email = 'member@example.com'")
  {
    n=0
    for pair in "test@example.com $owner_token" "member@example.com $member_token"; do
      set -- $pair
      hash=$(printf '%s' "$2" | sha256sum | cut -d' ' -f1)
      echo "INSERT INTO sessions (id, token_hash, user_id, created_at, last_activity_at, idle_expires_at, absolute_expires_at) SELECT '01a23dc1-0000-7000-8000-000000053e0$n', X'$hash', id, $now, $far, $far, $far FROM users WHERE email = '$1';"
      n=$((n + 1))
    done
    echo "DELETE FROM push_keys; INSERT INTO push_keys (id, private_key, created_at) VALUES (1, X'$vapid', $now);"
    echo "UPDATE notifications SET pushed_at = $now WHERE pushed_at IS NULL;"
    echo "INSERT INTO push_devices (id, user_id, session_id, token, label, created_at) VALUES ('01a23dc1-0000-7000-8000-000000053d01', '$member', '01a23dc1-0000-7000-8000-000000053e01', '$phone', 'iPhone', $now);"
    echo "INSERT INTO github_apps (workspace_id, app_id, slug, private_key_encrypted, webhook_secret_encrypted, created_at) VALUES ('$ws', 1, 'orbit', X'01', X'01', $now);"
    echo "INSERT INTO github_installations (installation_id, workspace_id, account_login) VALUES (7, '$ws', 'acme');"
    echo "INSERT INTO github_project_connections (project_id, workspace_id, installation_id, repository, label) VALUES ('$project', '$ws', 7, 'acme/repo', 'github');"
    echo "INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, actor_github_login, kind, task_id, dedupe_key, created_at) VALUES ('01a23dc1-0000-7000-8000-000000053a01', '$ws', '$member', NULL, 'customer@example.com', 'task_commented', '$task', 's3push-email', $now);"
    echo "INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, actor_github_login, github_actor_login, kind, dedupe_key, created_at, github_repository, github_pull_number, github_review_state) VALUES ('01a23dc1-0000-7000-8000-000000053a02', '$ws', '$member', NULL, 'octo', 'octo', 'github_review', 's3push-github', $now, 'acme/repo', 7, 'approved');"
  } | sqlite3 "$work/base.sqlite"
  general=$(q "SELECT id FROM chat_conversations WHERE name = 'general'")
  status=$(q "SELECT id FROM task_statuses WHERE project_id = '$project' ORDER BY position LIMIT 1")
  vars="--var tok_owner=$owner_token --var tok_member=$member_token --var ws=$ws --var project=$project --var status=$status --var member_id=$member --var general=$general"
  echo "$vars" >"$work/vars"
  echo "$vars"
  ;;
env)
  mkdir -p "$work"
  [ -f "$work/apns.p8" ] || openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$work/apns.p8" 2>/dev/null
  echo "export ORBIT_ENV=development ORBIT_APP_KEY_FILE=$work/appkey ORBIT_APNS_KEY_FILE=$work/apns.p8 ORBIT_APNS_KEY_ID=KEY1234567 ORBIT_APNS_TEAM_ID=TEAM123456 ORBIT_APNS_SANDBOX=true"
  ;;
*)
  echo "usage: $0 base RUST_BIN | env" >&2
  exit 2
  ;;
esac
