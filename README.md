<p align="center">
  <img src="assets/logo.png" width="112" height="112" alt="OpenTTD Server Manager logo">
</p>

<h1 align="center">OpenTTD Server Manager</h1>

<p align="center">
  Self-hosted web control panel for deploying and managing multiple OpenTTD dedicated servers from a single Docker container.
</p>

<p align="center">
  <a href="https://github.com/Siupahc/openttd-server-manager/actions/workflows/ci.yml">
    <img src="https://github.com/Siupahc/openttd-server-manager/actions/workflows/ci.yml/badge.svg" alt="CI">
  </a>
  <a href="https://github.com/Siupahc/openttd-server-manager/actions/workflows/release.yml">
    <img src="https://github.com/Siupahc/openttd-server-manager/actions/workflows/release.yml/badge.svg" alt="Release">
  </a>
</p>

---

## What it does

OpenTTD Server Manager lets you host and run several OpenTTD multiplayer servers from your browser, without SSH sessions, hand-edited config files or a separate script for every task. Everything runs in one Docker container: start it, open the web panel, and create servers from there. The manager assigns each server its own game port, starts it, restarts it if it crashes, and can launch it again automatically when the host reboots.

Each server has a live dashboard that updates in real time. It shows the in-game date, who is online, how companies are doing (with economy charts) and the server console. From the dashboard you can send console commands, chat with players, move or kick players, and ban by IP. The settings editor groups OpenTTD's most useful options and shows whether each change takes effect immediately or needs a restart. A raw config editor is available when you need finer control.

The manager also takes care of a server's content and history. You can upload, download and load savegames and scenarios, and browse and install NewGRFs from the official BaNaNaS catalog, with their dependencies resolved for you. You can download several OpenTTD versions and choose a version for each server. Manual or scheduled backups can be restored in one click. Webhooks can notify Discord, Slack or any other HTTP endpoint when something happens, and an activity log records what changed and who changed it.

The panel tells you when a new release of the manager is available.

---

## Quick Start (Docker Compose)

### Option A — Run a published image from GHCR

1. Create a directory and `docker-compose.yml`:

```yaml
services:
  openttd-manager:
    image: ghcr.io/siupahc/openttd-server-manager:latest
    container_name: openttd-manager
    restart: unless-stopped
    stop_grace_period: 45s
    ports:
      - "8080:8080"
      - "3979-3999:3979-3999/tcp"
      - "3979-3999:3979-3999/udp"
    volumes:
      - ./data:/data
    environment:
      LISTEN_ADDR: ":8080"
      DATA_DIR: /data
      PORT_RANGE_START: "3979"
      PORT_RANGE_END: "3999"
      LOG_LEVEL: info
      # Optional: behind Nginx / Traefik / Caddy
      # TRUSTED_PROXIES: "127.0.0.1,::1,172.16.0.0/12"

networks:
  default:
    enable_ipv6: true
```

2. On Linux hosts, create `./data` owned by UID/GID `1000` (the non-root user inside the container) before the first launch:

```bash
mkdir -p data && sudo chown -R 1000:1000 data
docker compose up -d
```

The servers accept players over both IPv4 and IPv6. `enable_ipv6` needs Docker 27 or newer, and your host needs an IPv6 address for players to reach it over IPv6.

3. Copy the one-time setup token from the container logs (`docker compose logs openttd-manager`), open **`http://localhost:8080`**, and create your admin account through the first-run setup screen (or set `ADMIN_USER` / `ADMIN_PASSWORD` in `docker-compose.yml` to skip interactive setup).

### Option B — Build from source

```bash
git clone https://github.com/Siupahc/openttd-server-manager.git
cd openttd-server-manager
mkdir -p data && sudo chown -R 1000:1000 data   # Linux hosts
docker compose up -d --build
```

### Updating to a new release

When a new release is published on GitHub, the manager displays an update banner in the UI (and on **System → Manager Updates**). Update with:

```bash
docker compose pull && docker compose up -d
```

> All servers, savegames, downloaded OpenTTD versions, NewGRFs, backups, webhooks, and the SQLite database live in `/data` and are preserved across updates.

---

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | HTTP / WebSocket listen address |
| `DATA_DIR` | `./data` | Persistent data directory (SQLite DB, servers, shared assets, backups) |
| `OPENTTD_BIN` | `openttd` | Default OpenTTD binary path (set to `/usr/local/bin/openttd` in Docker) |
| `PORT_RANGE_START` | `3979` | First game port auto-assigned to managed servers |
| `PORT_RANGE_END` | `3999` | Last game port auto-assigned to managed servers |
| `LOG_LEVEL` | `info` | Structured log level (`debug`, `info`, `warn`, `error`) |
| `ADMIN_USER` | *(empty)* | Optional bootstrap admin username (used only when no users exist) |
| `ADMIN_PASSWORD` | *(empty)* | Optional bootstrap admin password |
| `TRUSTED_PROXIES` | *(empty)* | Comma-separated reverse proxy IPs/CIDRs trusted for `X-Forwarded-For` |
| `UPDATE_CHECK_REPO` | *(build-time)* | GitHub `owner/repo` queried for manager release updates |
| `DISABLE_UPDATE_CHECK` | `false` | Set to `true` to disable outgoing GitHub update checks |

---

## Local Development

Requirements: **Go 1.25+**, **Node.js 22+**.

```bash
# Terminal 1 — Go backend (:8080)
make dev-backend

# Terminal 2 — Svelte 5 + Vite dev server (:5173, proxies /api to :8080)
make dev-frontend
```

Run checks and build a single embedded binary:

```bash
make check   # go vet, go test, svelte-check, vite build
make build   # build single binary with embedded SPA into bin/
```
