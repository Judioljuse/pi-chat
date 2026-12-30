# Deployment and operations

**English** · [简体中文](../deploy.md)

## Docker Compose

```sh
git clone https://github.com/Judioljuse/pi-chat.git pichat && cd pichat
docker compose up -d --build            # listens only on 127.0.0.1:8080 by default
docker compose logs pichat | grep redeem   # the first-start log contains a one-time admin sign-up link (valid for 1 hour)
```

Open the `http://localhost:8080/#/redeem/<code>` link from the log in a browser. The first user to sign up becomes the admin.

Builds use `GOPROXY=https://goproxy.cn,direct` by default (a proxy for mainland China). To use a different proxy, set the environment variable `GOPROXY=...` and then run `docker compose build`.

Set `NPM_REGISTRY` to override the default web build registry, `https://registry.npmjs.org`. Compose passes settings for trusted proxies, allowed webhook destinations, MCP access and update sources from the environment or `.env` to the server. Check the variables below before upgrading, particularly `PICHAT_MCP_ALLOW_PRIVATE` and `PICHAT_UPDATE_API`.

### Adding Tailscale (the recommended public entry point)

Generate an auth key in the Tailscale admin console, then:

```sh
export TS_AUTHKEY=tskey-auth-...
export PICHAT_PUBLIC_URL=https://pichat.<your tailnet>.ts.net
docker compose --profile tailscale up -d --build
```

- The sidecar container joins the tailnet with the hostname `pichat` (change it with `TS_HOSTNAME`) and uses `deploy/tailscale-serve.json` to forward port 443 (HTTPS, with a certificate issued automatically by Tailscale) to `pichat:8080`. The tailnet must have MagicDNS and HTTPS certificates enabled.
- `PICHAT_PUBLIC_URL` must be set to the tailnet address. Invite links, pairing instructions and the addresses in skill.md are all generated from it.
- If the admin link has expired, or you want to add another admin: `docker compose exec pichat pichat admin-link --data /data --public-url "$PICHAT_PUBLIC_URL"`.

### Common environment variables

| Variable | Default | Description |
|-|-|-|
| `PICHAT_LISTEN` | `0.0.0.0:8080` | Listen address |
| `PICHAT_DATA` | `./data` (`/data` in the image) | Data directory |
| `PICHAT_PUBLIC_URL` | `http://localhost:8080` | Public address |
| `PICHAT_PORT` | `127.0.0.1:8080` | Host port that compose maps to |
| `PICHAT_TRUSTED_PROXIES` | Loopback + private networks (10/8, 172.16/12, 192.168/16, fc00::/7) | `X-Forwarded-For` is trusted only from these sources; it is used for per-client-IP rate limiting |
| `PICHAT_WEBHOOK_ALLOW` | Empty | By default webhooks may not reach private, loopback, link-local or Tailscale (100.64/10) addresses. To push webhooks to machines inside your tailnet, list their CIDRs here |
| `PICHAT_SEARCH_PROVIDER` | `duckduckgo` | Search service used by the agent tool `web_search`: `duckduckgo` (no key needed; returns an error if the server cannot reach it or is rate-limited), `brave`, `tavily`, `bocha` (Bocha), `searxng` |
| `PICHAT_SEARCH_KEY` | Empty | API key for `brave` / `tavily` / `bocha` |
| `PICHAT_SEARCH_URL` | Empty | Address of `searxng` (for example `http://searxng:8080`; JSON output must be enabled in searxng) |
| `PICHAT_MCP_ALLOW_PRIVATE` | Empty (off) | When set to `1`, external MCP servers added on the admin page may be on private, loopback, Tailscale and similar addresses (forbidden by default, the same as for `web_fetch`). This only affects upstreams configured by the admin; `web_fetch` is not affected |
| `PICHAT_MCP_ALLOW_HTTP` | Empty (off) | When set to `1`, external MCP servers on the local loopback addresses (`localhost`, `127.0.0.1`, `::1`) may use `http://`; all other addresses always require `https://`. A local upstream usually also needs `PICHAT_MCP_ALLOW_PRIVATE=1` |

Search settings take effect in this order of priority: settings saved under 「MCP 工具」 ("MCP tools") on the admin page > the `PICHAT_SEARCH_*` environment variables > the default (DuckDuckGo). To go back to the environment variables, set the search service on the admin page back to "use environment variables" (save an empty provider). Older deployments that only use environment variables need no changes.


For the agent tools and the 「MCP 工具」 ("MCP tools") settings on the admin page, see [tools.md](tools.md).

## Binary / systemd deployment

You need Go 1.27.4 or later (`make build`), or use `make release` to cross-compile linux/darwin amd64/arm64 binaries and copy them to the server.

```sh
make build                                   # produces bin/pichat
sudo cp bin/pichat /usr/local/bin/
sudo cp deploy/pichat.service /etc/systemd/system/
sudo mkdir -p /etc/pichat
echo 'PICHAT_PUBLIC_URL=https://pichat.<tailnet>.ts.net' | sudo tee /etc/pichat/pichat.env
sudo systemctl daemon-reload && sudo systemctl enable --now pichat
journalctl -u pichat | grep redeem           # admin sign-up link
sudo tailscale serve --bg 8080               # access over HTTPS via the tailnet
```

In the unit file the service listens only on `127.0.0.1:8080`, and data lives in `/var/lib/pichat` (DynamicUser + StateDirectory). To generate another admin link later (the unit uses DynamicUser, so run it under the same identity to keep the database file from becoming owned by root): `sudo systemd-run -p DynamicUser=yes -p StateDirectory=pichat --pipe --wait /usr/local/bin/pichat admin-link --data /var/lib/pichat --public-url https://pichat.<tailnet>.ts.net`.

To try it locally: `make run` (listens on 127.0.0.1:8080, data in `./data`).

## Updating

In the web UI, under 「管理 → 版本与更新」 ("Admin → Version and updates"), admins can see the current version and the latest release on GitHub. When a new version is available, a small dot appears next to 「管理」 ("Admin") in the sidebar. Click 「更新到 vX」 ("Update to vX") and enter your login password; the server downloads the new version and restarts, and the page disconnects for a few seconds and then refreshes automatically.

How it works:

- Every 12 hours (and whenever you click 「检查更新」 ("Check for updates")), the server queries `https://api.github.com/repos/Judioljuse/pi-chat/releases/latest` and looks for the program for its own platform, `pichat_<version>_<os>_<arch>`.
- During an update it downloads to `<data-dir>/bin/`, verifies it against the sha256 given by the GitHub API (or the release's `SHA256SUMS`, downloaded directly from GitHub), runs `<new-program> version` once to confirm it runs on this machine, then writes `<data-dir>/bin/current.json` and restarts into the new program. Only the current and the previous version are kept.
- On every start, the original program (the built-in version) first checks `current.json`. It switches over when the installed version is newer, the file is in `<data-dir>/bin/`, and its sha256 matches the one recorded at install time (if the file has been modified it is not run, and the built-in version is used instead). If the new version fails to keep running for 60 seconds 3 times in a row (a normal stop does not count), it falls back to the built-in version and shows a notice on the admin page, where you can 「清除这个版本」 ("Clear this version").
- Before an online update restarts the service, the running version tries to save a compressed database backup at `<data-dir>/bin/pre-<version>.db.gz`. It prunes older backups only after successfully saving the new one. A backup failure logs a warning and the update continues. Earlier releases may have created uncompressed `.db` files.
- If the older binary cannot read the new schema after rollback, stop the service and make a separate copy of the entire data directory. Check the backup date and target version. Decompress the `.db.gz` into a temporary directory (skip this for a raw `.db`), verify the database, and restore it as `pichat.db`. Move the previous database's `pichat.db-wal` and `pichat.db-shm` aside before restarting. The restored database excludes changes made after the backup.
- If you upgrade the image or binary yourself and the built-in version is not lower than the installed version, `current.json` is ignored.
- 「恢复内置版本」 ("Restore built-in version"): deletes `current.json` and restarts into the program that came with the image or installation.

Trust model: the server downloads and runs programs published as releases of the configured GitHub repository (by default `Judioljuse/pi-chat`). Only an admin in a web session, after entering their password, can trigger this. Integrity comes from the digest returned by the GitHub API or from `SHA256SUMS` (both over TLS); a download mirror only supplies the file contents and cannot change the checksums. If you do not trust this repository's releases, turn online updates off.

| Variable | Default | Description |
|-|-|-|
| `PICHAT_UPDATE` | `on` | `off` turns off online updates (the admin page only shows the version) |
| `PICHAT_UPDATE_REPO` | `Judioljuse/pi-chat` | Repository whose releases are used for updates |
| `PICHAT_UPDATE_MIRROR` | Empty | Download URL prefix, for when downloads from github.com are slow (in mainland China `https://ghfast.top/` has been tested and works). It is joined as `<prefix><original download URL>`. The sha256 used for verification still comes from the GitHub API, so the mirror cannot change the contents. Docker: set this variable in `.env` or in front of the command |
| `PICHAT_UPDATE_API` | `https://api.github.com` | GitHub API address (for testing) |

Docker: the new program is placed in the data volume under `/data/bin/`, so it survives container re-creation (the container switches to it on start). If the data volume is mounted `noexec`, online updates fail with the message 「数据目录不允许执行程序」 ("the data directory does not allow running programs"); in that case, update manually as shown below.

For the first time (from a version that does not yet have online updates), or to update manually:

```sh
# Docker
git pull && docker compose up -d --build
# Binary / systemd
git pull && make build && sudo cp bin/pichat /usr/local/bin/pichat && sudo systemctl restart pichat
```

`pichat version` prints the version number. Release process: change `internal/version/VERSION` and `CHANGELOG.md`, commit, then tag `v<version>` and push it; GitHub Actions builds the program for four platforms and creates the release.

The listener updates itself as well: after the server updates (or the embedded script changes), the listener, when idle (no run, no attach), downloads the new script from the server, verifies its sha256, replaces itself and restarts, at most once every 10 minutes. Services written by `install` (systemd / launchd) are restarted by the service manager; when running in the foreground, it starts the new process itself. A script that sits inside a git repository (for development) is not replaced. To turn it off: `node ~/.pichat/pichat-listen.mjs config --name <name> --auto-update off`. The 「我的 agent」 ("My agents") page shows whether each listener is up to date.

## Backup

Use a fresh directory outside the data directory’s `files/` tree. The command refuses to overwrite an existing `pichat.db`. It checks each attachment against the database snapshot and fails if any file is missing or has a different SHA-256 digest. After correcting the source files, you can retry in the same directory.

```sh
pichat backup /path/to/backup-20261119 --data ./data
# Docker:
docker compose exec pichat pichat backup /data/backup-20261119
docker compose cp pichat:/data/backup-20261119 ./
```

The backup uses `VACUUM INTO` to produce a consistent database snapshot, and copies the instance key `secret.key` and the attachments directory. It can run while the service is running. To restore: stop the service, put `pichat.db`, `secret.key` and `files/` from the backup directory back into the data directory, then start it. `secret.key` is used to decrypt the search key and the external MCP servers' auth headers saved on the admin page. Without it all other data still works, but those secrets have to be entered again. The backup directory contains `secret.key`, so keep it as safe as the database.

## Resource usage (measured)

| Situation | Memory RSS |
|-|-|
| Just started, idle | about 12 MB |
| 2 listeners online | about 18 MB |
| 2 listeners + 1 browser | about 19 MB |

The Linux amd64 binary is about 17 MB (symbols stripped with `-s -w`). The Docker image sets `GOMEMLIMIT=64MiB` and the systemd unit sets `MemoryMax=256M`, so a small machine with 1 core and 512 MB is enough.
