# Cloud browser host

`orbit cloud-browser-host` as `orbit-cloud-browser.service` (socket-activated on `/run/orbit-cloud-browser.sock`,
user `orbit-browser`). Design: [`.ai/cloud-browser.md`](../../.ai/cloud-browser.md); user guide:
[`docs/cloud-browser.md`](../../docs/cloud-browser.md).

## Install (once, after the Orbit binary with the cloud browser is deployed)

1. `apt install bubblewrap` (present on the Orbit VM).
2. Chromium: chrome-headless-shell (Chrome for Testing) in `/opt/orbit-browser/chrome-<version>/`, readable by all,
   e.g. `bunx playwright-core install chromium-headless-shell`, then copy
   `~/.cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64` there.
3. `deploy/cloud-browser/setup.sh` (root): user, binary copy `/usr/local/lib/orbit-cloud-browser/orbit`, the socket and
   service units, Orbit's drop-in `orbit.service.d/cloud-browser.conf` (`ORBIT_CLOUD_BROWSER_SOCKET`).
4. `systemctl restart orbit`, then Admin → Cloud browser → On.

## Update, rollback, removal

- After a deploy that changed `server/internal/cloudbrowser/host`: `deploy/cloud-browser/setup.sh` again (it copies the
  binary and restarts the host; running browsers seal their profiles first). Other deploys need nothing.
- **Rollback to an Orbit binary older than the cloud browser:** run `setup.sh --uninstall` first. That binary refuses
  the unknown `ORBIT_CLOUD_BROWSER_SOCKET` and would not start. Schema rollback:
  `scripts/rollback/20261220151520_cloud_browser.*.sql`.
- `setup.sh --purge` also deletes every sealed profile (`/var/lib/orbit-cloud-browser`).
- New Chromium: put it beside the old one, rerun `setup.sh` (it picks the newest `chrome-*`), delete the old folder.

## Checks

```bash
systemctl status orbit-cloud-browser.socket orbit-cloud-browser.service
curl -s --unix-socket /run/orbit-cloud-browser.sock http://h/v1/browsers     # as root: running browsers, memory, CPU
journalctl -u orbit-cloud-browser -n 50                                     # starts, stops, sealed profile sizes
```

Limits: `MemoryMax=4G`, `CPUQuota=200%`, `TasksMax=2048` for all browsers; per browser the Admin memory, 1 CPU and
512 tasks (cgroups under the delegated `orbit-cloud-browser.service` cgroup).
