#!/usr/bin/env bash
# Installs or updates the cloud browser host on this VM (.ai/cloud-browser.md). Run as root:
#   deploy/cloud-browser/setup.sh             install, or update the host's binary copy and restart it
#   deploy/cloud-browser/setup.sh --uninstall stop and remove the units and Orbit's drop-in (profiles stay)
#   deploy/cloud-browser/setup.sh --purge     --uninstall, and delete every sealed profile
#   deploy/cloud-browser/setup.sh --host-only install the host without Orbit's drop-in (to test it first)
# Orbit's drop-in sets ORBIT_CLOUD_BROWSER_SOCKET: an Orbit binary older than the cloud browser refuses that unknown
# variable and does not start. Before a rollback to such a binary: --uninstall.
# Rerun it after a deploy that changed server/internal/cloudbrowser/host (a restart stops the running browsers; their
# profiles are sealed first). Orbit reads ORBIT_CLOUD_BROWSER_SOCKET at its start: restart orbit after the first install.
set -euo pipefail
CHROME=${CHROME:-$(ls -d /opt/orbit-browser/chrome-*/chrome-headless-shell 2>/dev/null | sort -V | tail -1)}
ORBIT_BIN=${ORBIT_BIN:-/usr/local/bin/orbit}
LIB=/usr/local/lib/orbit-cloud-browser
UNITS=/etc/systemd/system
HERE=$(cd "$(dirname "$0")" && pwd)

uninstall() {
    systemctl disable --now orbit-cloud-browser.socket orbit-cloud-browser.service 2>/dev/null || true
    rm -f "$UNITS/orbit-cloud-browser.socket" "$UNITS/orbit-cloud-browser.service" "$UNITS/orbit.service.d/cloud-browser.conf"
    rm -rf "$LIB"
    systemctl daemon-reload
    echo "removed; restart orbit so it stops using the socket"
}
HOST_ONLY=0
case "${1:-}" in
    --host-only) HOST_ONLY=1 ;;
    --uninstall) uninstall; exit 0 ;;
    --purge) uninstall; rm -rf /var/lib/orbit-cloud-browser /var/lib/private/orbit-cloud-browser; echo "profiles deleted"; exit 0 ;;
    "") ;;
    *) echo "usage: $0 [--uninstall|--purge]"; exit 2 ;;
esac

[[ $EUID -eq 0 ]] || { echo "run as root"; exit 1; }
command -v bwrap >/dev/null || { echo "install bubblewrap first (apt install bubblewrap)"; exit 1; }
[[ -x "$CHROME" ]] || { echo "no Chromium: put chrome-headless-shell (Chrome for Testing) in /opt/orbit-browser/chrome-<version>/, e.g. from 'bunx playwright-core install chromium-headless-shell' (~/.cache/ms-playwright)"; exit 1; }
id orbit-browser >/dev/null 2>&1 || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin orbit-browser
chmod -R a+rX "$(dirname "$CHROME")"
install -d -o root -g root -m 0755 "$LIB"
install -o root -g root -m 0755 "$ORBIT_BIN" "$LIB/orbit.new" && mv "$LIB/orbit.new" "$LIB/orbit"
install -m 0644 "$HERE/orbit-cloud-browser.socket" "$UNITS/orbit-cloud-browser.socket"
sed "s|@CHROME@|$CHROME|" "$HERE/orbit-cloud-browser.service" > "$UNITS/orbit-cloud-browser.service"
if ((!HOST_ONLY)); then
    grep -qa "ORBIT_CLOUD_BROWSER_" "$ORBIT_BIN" || { echo "$ORBIT_BIN has no cloud browser: deploy it first"; exit 1; }
    install -d "$UNITS/orbit.service.d"
    printf '[Service]\nEnvironment=ORBIT_CLOUD_BROWSER_SOCKET=/run/orbit-cloud-browser.sock\n' > "$UNITS/orbit.service.d/cloud-browser.conf"
fi
systemctl daemon-reload
systemctl enable --now orbit-cloud-browser.socket
if systemctl is-active --quiet orbit-cloud-browser.service; then systemctl restart orbit-cloud-browser.service; fi
echo "installed: $LIB/orbit, Chromium $CHROME; restart orbit once so it reads ORBIT_CLOUD_BROWSER_SOCKET"
