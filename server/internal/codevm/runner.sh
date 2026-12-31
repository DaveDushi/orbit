#!/bin/bash
# Orbit's runner on a project VM (.ai/project-vms.md). Orbit installs it (op provision) and calls it over exe.dev's
# `ssh <vm>`, as the VM's login user (sudo). The coding agent runs as `coder` (no sudo) in the work tree. The GitHub
# read token lives only in $ROOT/secret during a fetch; coder cannot read $ROOT. Every op gets its input directory
# (files Orbit wrote, mode 0600) as its last argument. The ORBIT_CODE_* variables exist for Orbit's own tests only.
set -euo pipefail

ROOT=${ORBIT_CODE_ROOT:-/var/lib/orbit-code}
WORK=${ORBIT_CODE_WORK:-/home/coder/repo}
GITHUB=${ORBIT_CODE_GITHUB:-https://github.com}
SUDO=${ORBIT_CODE_SUDO-sudo}
MIRROR="$ROOT/mirror.git"
# as_coder runs a command as the coding agent's user.
as_coder() {
	if [ -n "${ORBIT_CODE_AS_SELF:-}" ]; then "$@"; else sudo -u coder -H "$@"; fi
}
cgit() { as_coder git -C "$WORK" "$@"; }

find_claude() {
	if [ -n "${ORBIT_CODE_CLAUDE:-}" ]; then echo "$ORBIT_CODE_CLAUDE"; return; fi
	for path in /home/coder/.local/bin/claude /usr/local/bin/claude /usr/bin/claude; do
		if as_coder test -x "$path"; then echo "$path"; return; fi
	done
	return 1
}

op=${1:-}
shift || true

case "$op" in
provision)
	# The coding agent's user, the runner's private directory, and Claude Code for that user.
	if [ -z "${ORBIT_CODE_AS_SELF:-}" ]; then
		id coder >/dev/null 2>&1 || $SUDO useradd -m -s /bin/bash coder
	fi
	$SUDO install -d -o "$(id -un)" -m 700 "$ROOT" "$ROOT/secret" "$ROOT/tasks"
	if [ -z "${ORBIT_CODE_AS_SELF:-}" ]; then
		$SUDO git config --system --replace-all safe.directory "$MIRROR" "$MIRROR"
		if ! find_claude >/dev/null; then
			# Claude Code's documented installer, for the coder user (~/.local/bin/claude).
			curl -fsSL https://claude.ai/install.sh | as_coder bash >/dev/null
		fi
		find_claude >/dev/null || { echo "Claude Code is not installed for the coder user" >&2; exit 5; }
	fi
	echo ok
	;;
prepare)
	# prepare <task> <owner/repo> <branch> <in>: fetch the branch into the mirror with the read token, then a clean
	# work tree at its head; the setup script (as root) when it changed. Prints the base commit.
	repo=$2 branch=$3 in=$4
	pkill -KILL -u coder 2>/dev/null || true
	install -m 600 "$in/token" "$ROOT/secret/gh-token"
	trap 'rm -f "$ROOT/secret/gh-token"' EXIT
	[ -d "$MIRROR" ] || git init -q --bare "$MIRROR"
	git -C "$MIRROR" -c credential.helper= \
		-c credential.helper="!f() { echo username=x-access-token; echo \"password=\$(cat '$ROOT/secret/gh-token')\"; }; f" \
		fetch -q --prune --no-tags "$GITHUB/$repo.git" "+refs/heads/$branch:refs/heads/$branch"
	rm -f "$ROOT/secret/gh-token"
	base=$(git -C "$MIRROR" rev-parse "refs/heads/$branch")
	chmod -R a+rX "$MIRROR"
	if ! as_coder test -d "$WORK/.git"; then as_coder git clone -q "$MIRROR" "$WORK"; fi
	cgit fetch -q origin "+refs/heads/$branch:refs/remotes/origin/$branch"
	cgit checkout -q -f -B orbit-work "$base"
	cgit clean -q -fd
	# Toolchains the repository needs, when the image has none (best effort; the setup script can do more).
	if [ -z "${ORBIT_CODE_AS_SELF:-}" ]; then
		if as_coder test -f "$WORK/go.mod" && ! command -v go >/dev/null && [ ! -x /usr/local/go/bin/go ]; then
			version=$(as_coder sed -n 's/^go \([0-9][0-9.]*\).*/\1/p' "$WORK/go.mod" | head -1)
			case "$version" in *.*.*) ;; *.*) version="$version.0" ;; esac
			curl -fsSL "https://go.dev/dl/go${version}.linux-$(dpkg --print-architecture).tar.gz" |
				$SUDO tar -C /usr/local -xz || echo "Go $version could not be installed" >&2
		fi
		if as_coder test -f "$WORK/package.json" && ! command -v node >/dev/null; then
			$SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y -q nodejs npm >/dev/null 2>&1 ||
				echo "Node.js could not be installed" >&2
		fi
		if (as_coder test -f "$WORK/bun.lock" || as_coder test -f "$WORK/bun.lockb") && ! command -v bun >/dev/null; then
			curl -fsSL https://bun.sh/install | $SUDO env BUN_INSTALL=/usr/local bash >/dev/null 2>&1 ||
				echo "Bun could not be installed" >&2
		fi
	fi
	if [ -s "$in/setup" ]; then
		hash=$(sha256sum "$in/setup" | cut -c1-16)
		if [ "$(cat "$ROOT/setup-hash" 2>/dev/null || true)" != "$hash" ]; then
			if ! (cd "$WORK" && $SUDO timeout 20m bash "$in/setup") >"$ROOT/setup.log" 2>&1; then
				echo "The project's setup script failed:" >&2
				tail -c 1500 "$ROOT/setup.log" >&2
				exit 3
			fi
			echo "$hash" >"$ROOT/setup-hash"
		fi
	fi
	echo "$base"
	;;
start)
	# start <task> <in>: keep the task's files and run it detached (setsid nohup), so the ssh call returns.
	task=$1 in=$2
	dir="$ROOT/tasks/$task"
	install -d -m 700 "$dir"
	cp "$in"/* "$dir"/
	echo starting >"$dir/state"
	setsid nohup "$0" run "$task" >"$dir/runner.log" 2>&1 </dev/null &
	echo started
	;;
run)
	task=$1
	dir="$ROOT/tasks/$task"
	echo running >"$dir/state"
	claude=$(find_claude) || { echo 127 >"$dir/exit"; echo finished >"$dir/state"; exit 0; }
	set +e
	as_coder env -C "$WORK" HOME="${ORBIT_CODE_HOME:-/home/coder}" \
		PATH="/home/coder/.local/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin" \
		ANTHROPIC_BASE_URL="$(cat "$dir/base_url")" ANTHROPIC_AUTH_TOKEN="$(cat "$dir/model_token")" \
		ANTHROPIC_MODEL="$(cat "$dir/model")" ANTHROPIC_DEFAULT_HAIKU_MODEL="$(cat "$dir/model")" \
		ANTHROPIC_DEFAULT_SONNET_MODEL="$(cat "$dir/model")" ANTHROPIC_DEFAULT_OPUS_MODEL="$(cat "$dir/model")" \
		CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 DISABLE_AUTOUPDATER=1 \
		timeout --kill-after=30s "$(cat "$dir/minutes")m" "$claude" --bare -p "$(cat "$dir/brief")" \
		--append-system-prompt "$(cat "$dir/prompt")" --output-format json --dangerously-skip-permissions \
		--max-budget-usd "$(cat "$dir/budget")" --model "$(cat "$dir/model")" >"$dir/out.json" 2>"$dir/err.log"
	code=$?
	set -e
	rm -f "$dir/model_token"
	pkill -KILL -u coder 2>/dev/null || true
	cgit add -A >>"$dir/err.log" 2>&1 || true
	echo "$code" >"$dir/exit"
	echo finished >"$dir/state"
	;;
status)
	# status <task> <in>: four lines: state, exit code, base64 of Claude Code's JSON answer, base64 of the end of stderr.
	dir="$ROOT/tasks/$1"
	cat "$dir/state" 2>/dev/null || echo missing
	cat "$dir/exit" 2>/dev/null || echo -
	head -c 65536 "$dir/out.json" 2>/dev/null | base64 -w0 || true
	echo
	tail -c 2000 "$dir/err.log" 2>/dev/null | base64 -w0 || true
	echo
	;;
cancel)
	dir="$ROOT/tasks/$1"
	pkill -TERM -u coder 2>/dev/null || true
	sleep 2
	pkill -KILL -u coder 2>/dev/null || true
	rm -f "$dir/model_token"
	echo cancelled
	;;
manifest)
	# manifest <task> <base> <in>: the staged changes against base. First line: STAT files additions deletions. Then
	# one line per file: status (A, M or D), mode, base64 path, base64 content (- for a deletion).
	base=$2
	max_files=${ORBIT_CODE_MAX_FILES:-300} max_bytes=${ORBIT_CODE_MAX_BYTES:-20000000}
	files=0 adds=0 dels=0
	while read -r a d _; do
		files=$((files + 1))
		[ "$a" = "-" ] || adds=$((adds + a))
		[ "$d" = "-" ] || dels=$((dels + d))
	done < <(cgit diff --cached --numstat --no-renames "$base")
	if [ "$files" -gt "$max_files" ]; then echo "The change has $files files (at most $max_files)." >&2; exit 4; fi
	echo "STAT $files $adds $dels"
	total=0
	while IFS= read -r -d '' status && IFS= read -r -d '' path; do
		p64=$(printf %s "$path" | base64 -w0)
		if [ "$status" = "D" ]; then echo "D 000000 $p64 -"; continue; fi
		mode=$(cgit ls-files -s -- "$path" | cut -d' ' -f1)
		case "$mode" in
		120000) content=$(as_coder readlink "$WORK/$path" | tr -d '\n' | base64 -w0) ;;
		100644 | 100755)
			size=$(as_coder stat -c %s "$WORK/$path")
			total=$((total + size))
			if [ "$total" -gt "$max_bytes" ]; then echo "The changed files are larger than $max_bytes bytes." >&2; exit 4; fi
			content=$(as_coder cat "$WORK/$path" | base64 -w0)
			;;
		*) echo "$path has mode $mode (submodules are not supported)." >&2; exit 4 ;;
		esac
		echo "$status $mode $p64 ${content:-}"
	done < <(cgit diff --cached --name-status --no-renames -z "$base")
	;;
*)
	echo "unknown op" >&2
	exit 2
	;;
esac
