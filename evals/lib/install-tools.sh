#!/usr/bin/env bash
# Installs the pinned tools (gitleaks, oha) as prebuilt release binaries into ~/.cargo/bin when they are missing
# (the directory run.sh puts on PATH; it predates the Go server).
# No compile step, so this is light on the shared VM. Linux x86_64 only.
set -euo pipefail

bin_dir="$HOME/.cargo/bin"
mkdir -p "$bin_dir"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

GITLEAKS=8.30.1
OHA=1.16.0

# fetch <url> <file>
fetch() { curl -fsSL --retry 3 -o "$work/$2" "$1"; }

if ! command -v gitleaks >/dev/null; then
    name="gitleaks_${GITLEAKS}_linux_x64.tar.gz"
    fetch "https://github.com/gitleaks/gitleaks/releases/download/v$GITLEAKS/$name" "$name"
    fetch "https://github.com/gitleaks/gitleaks/releases/download/v$GITLEAKS/gitleaks_${GITLEAKS}_checksums.txt" sums
    (cd "$work" && grep " $name\$" sums | sha256sum -c --quiet)
    mkdir "$work/gitleaks" && tar -xzf "$work/$name" -C "$work/gitleaks"
    install -m 0755 "$work/gitleaks/gitleaks" "$bin_dir/gitleaks"
fi

if ! command -v oha >/dev/null; then
    fetch "https://github.com/hatoo/oha/releases/download/v$OHA/oha-linux-amd64" oha
    install -m 0755 "$work/oha" "$bin_dir/oha"
fi
