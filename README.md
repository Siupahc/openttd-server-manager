<img src="assets/icon.svg" width="64" height="64" alt="">

# OpenTTD Server Manager

Self-hosted web control panel for deploying and managing OpenTTD dedicated servers from a single Docker container.

> Milestone 4 (v1.0): auth, multi-server lifecycle, OpenTTD 15.3 Admin Port, settings & savegames, players & moderation, companies & economy charts, bidirectional chat, persistent activity log, NewGRF library & `[newgrf]` manager, scheduled backups, and outgoing webhooks (Discord, Slack, Generic HMAC).

## Quick start (Docker)

```bash
# On Linux hosts, create the data directory owned by UID/GID 1000 first:
# mkdir -p data && sudo chown -R 1000:1000 data

docker compose up -d --build
```

Open `http://localhost:8080`.

See [docker-compose.yml](docker-compose.yml) for ports (`8080` for the web UI, `3979-3999` TCP/UDP for game servers) and environment variables.

## Local development

Requirements: Go 1.25+, Node.js 22+.

```bash
# Terminal 1 — Go backend (:8080)
make dev-backend

# Terminal 2 — Svelte 5 + Vite dev server (:5173, proxies /api to :8080)
make dev-frontend
```

Run checks and build:

```bash
make check   # go vet, go test, svelte-check, vite build
make build   # build embedded single binary into bin/
```
