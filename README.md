<p align="center">
  <img src="assets/icon.svg" width="72" height="72" alt="OpenTTD Server Manager logo">
</p>

<h1 align="center">OpenTTD Server Manager</h1>

<p align="center">
  Self-hosted web control panel for deploying and managing multiple OpenTTD dedicated servers from a single Docker container.
</p>

<p align="center">
  <a href="https://github.com/<owner>/openttd-server-manager/actions/workflows/ci.yml">
    <img src="https://github.com/<owner>/openttd-server-manager/actions/workflows/ci.yml/badge.svg" alt="CI">
  </a>
  <a href="https://github.com/<owner>/openttd-server-manager/actions/workflows/release.yml">
    <img src="https://github.com/<owner>/openttd-server-manager/actions/workflows/release.yml/badge.svg" alt="Release">
  </a>
</p>

---

## Features

- **Multi-server lifecycle** — Create, start, stop, restart, auto-start on boot, and auto-restart on crash with automatic game port (`3979–3999`) and internal Admin Port isolation.
- **OpenTTD Multi-Version Manager** — Download and verify official OpenTTD releases (SHA-256) on demand from `cdn.openttd.org`, link OpenGFX automatically, and pin each server to its own OpenTTD version.
- **Native OpenTTD Admin Port (v15.3+)** — Pure-Go `AdminJoinSecure` (X25519 PAKE + encrypted session) powering real-time console/RCON, game date, players, companies, economy, vehicle/station stats, and chat over a single WebSocket (**zero polling**).
- **Guided & Raw Configuration** — 64 structured OpenTTD settings across 7 categories (live RCON / restart / new-game aware with pending-restart tracking), secure password handling in `secrets.cfg`, plus a lossless raw INI editor for `openttd.cfg` and `private.cfg`.
- **Savegames & Scenarios** — *Save Now*, drag-and-drop upload with progress bar (`.sav` / `.scn` magic header validation), download, rename, delete, hot-load, and startup save / latest-autosave resume.
- **NewGRF Library & BaNaNaS Browser** — Built-in online BaNaNaS catalog search & 1-click install (with automatic dependency resolution), local `.grf`/`.tar` upload with binary GRF v1/v2 metadata & exact OpenTTD MD5 parsing, and per-server `[newgrf]` ordering & parameters.
- **Players, Moderation & Chat** — Online player list, move to company/spectator, kick/ban with reason, persistent IP/CIDR banlist (with loopback protection), and bidirectional in-game chat (broadcast, company, whisper) with unread counter.
- **Companies & Economy Charts** — Company cards using the official 16-colour OpenTTD palette, zero-dependency interactive SVG charts (Company Value, Cash, Annual Income, Performance, Vehicles), and idle company reset.
- **Scheduled Backups & 1-Click Restore** — Manual and scheduled `.tar.gz` archives with retention pruning (`openttd.cfg`, `private.cfg`, saves, scenarios, NewGRFs + `manifest.json`, **never `secrets.cfg`**) and safe 1-click restore preserving secrets and manager-owned ports.
- **Outgoing Webhooks & Activity Log** — Persistent SQLite audit trail (per-server & global) plus asynchronous notifications to **Discord**, **Slack**, or **Generic JSON (HMAC-SHA256)** with event/server filters and 1-click testing.
- **Single Container, Update Alerts & CI/CD** — Embedded Svelte 5 SPA + pure-Go SQLite binary (no CGO), built-in GitHub release update notifications, and multi-arch (`linux/amd64`, `linux/arm64`) GHCR Docker releases.

---

## Quick Start (Docker Compose)

### Option A — Run a published image from GHCR

1. Create a directory and `docker-compose.yml`:

```yaml
services:
  openttd-manager:
    image: ghcr.io/<owner>/openttd-server-manager:latest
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
```

2. On Linux hosts, create `./data` owned by UID/GID `1000` (the non-root user inside the container) before the first launch:

```bash
mkdir -p data && sudo chown -R 1000:1000 data
docker compose up -d
```

3. Open **`http://localhost:8080`** and create your admin account through the first-run setup screen.

### Option B — Build from source

```bash
git clone https://github.com/<owner>/openttd-server-manager.git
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

## Publishing Releases (GitHub Actions + GHCR)

Pushing a semantic version tag triggers [`.github/workflows/release.yml`](.github/workflows/release.yml), which runs the full test suite, builds and pushes multi-arch Docker images (`linux/amd64`, `linux/arm64`) to `ghcr.io/<owner>/<repo>`, bakes `APP_VERSION` & `UPDATE_REPO` into the binary, and creates a GitHub Release automatically:

```bash
git tag -a v1.0.0 -m "v1.0.0"
git push origin v1.0.0
```

Pre-release tags containing a hyphen (e.g. `v1.1.0-rc1`) are published as GitHub pre-releases without moving the `latest` Docker tag.

> **Tip:** Replace `<owner>` in the badge URLs and image snippets above with your GitHub username/organization once pushed.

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
