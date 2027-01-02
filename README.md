<p align="center">
  <img src="assets/logo.png" width="112" height="112" alt="OpenTTD Server Manager logo">
</p>

<h1 align="center">OpenTTD Server Manager</h1>

<p align="center">
  Lightweight, Go-based web control panel for running multiple OpenTTD dedicated servers from a single Docker container.
</p>

<p align="center">
  <a href="https://github.com/Siupahc/openttd-server-manager/actions/workflows/ci.yml">
    <img src="https://github.com/Siupahc/openttd-server-manager/actions/workflows/ci.yml/badge.svg" alt="CI">
  </a>
  <a href="https://github.com/Siupahc/openttd-server-manager/releases/latest">
    <img src="https://img.shields.io/github/v/release/Siupahc/openttd-server-manager" alt="Latest Release">
  </a>
</p>

---

## What is OpenTTD Server Manager?

A self-hosted control panel built in **Go** and **Svelte**, designed to be fast, lightweight, and easy to deploy anywhere, from a VPS to a Raspberry Pi. Everything ships in one small container with a single `/data` volume.

- **Multi-server management:** auto-assigned ports, auto-start on boot, auto-restart on crash, auto-save on stop/shutdown.
- **Live dashboard:** real-time console, chat, players & IP moderation, companies, economy charts that survive restarts, and who builds how much (APM).
- **Map & config editor:** full solo-style world generation options, guided OpenTTD settings, and raw INI editor.
- **Content & versions:** savegame/scenario manager, built-in BaNaNaS NewGRF browser (with dependencies), and multi-version OpenTTD switcher for vanilla OpenTTD and [JGR's Patch Pack](#jgrs-patch-pack-jgrpp).
- **Ops-ready:** scheduled backups with 1-click restore, Discord/Slack/HTTP webhooks, activity log, and release update alerts.
- **English and Czech:** every user picks the [language](#language) of the panel; the OpenTTD settings are described in the words of the game's own translation.
- **Open to your tools:** a server can [share its admin port](#metrics-and-other-tools-on-the-admin-port) with a metrics exporter or a bot.

### JGR's Patch Pack (JGRPP)

Besides vanilla OpenTTD, a server can run **[JGR's Patch Pack](https://github.com/JGRennison/OpenTTD-patches)** (0.65.4 or newer, except the broken 0.66.0): bigger maps, wallclock timekeeping, more vehicles and many extra settings. Pick it in the OpenTTD versions list: the manager downloads the `linux/amd64` dedicated build from the project's GitHub Releases and verifies its SHA-256 digest. On `linux/arm64` (neither OpenTTD nor JGRPP publish ARM64 Linux builds), the Docker image compiles OpenTTD from source and the manager downloads additional Vanilla and JGRPP ARM64 builds (SHA-256 verified) from this project's rolling `arm64-builds` release, built on native GitHub ARM64 runners. Servers keep the version they are pinned to, and every release gets its own settings, with its own limits and defaults; JGRPP adds over a hundred (time & clocks, difficulty, economy, vehicles and more). JGRPP savegames (including zstd-compressed ones) are recognised in the savegame manager.

> JGRPP and ARM64 downloads and the update check use the GitHub API, which limits anonymous clients to 60 requests per hour. Set the optional [`GITHUB_TOKEN`](#environment-variables) if you hit that limit.

### Themes

The UI ships with two themes. Switch between them in **System → Appearance** or with the palette button at the bottom of the sidebar. The choice is saved per browser.

**Signal** (default): graphite panels, signal lamps and split-flap figures.

![Dashboard in the Signal theme](assets/screenshots/dashboard-signal.png)

**Pixel**: warm bevelled panels and pixel type, inspired by the classic game look.

![Dashboard in the Pixel theme](assets/screenshots/dashboard-pixel.png)

### Language

The panel speaks **English** and **Czech**. Pick the language in **System → Appearance**, or on the sign-in page. The choice is saved with your account, so it follows you to every browser; until you choose, the panel follows the language of the browser.

The OpenTTD settings (their names, help texts and the names of their values) are taken from the Czech translation of OpenTTD and of JGR's Patch Pack, so they read the same as in the game. What the manager logs and what OpenTTD itself answers, such as console output and some error details, stays in English.

---

## Getting Started with Docker

Pre-built multi-arch images are published on GitHub Container Registry for **`linux/amd64`** and **`linux/arm64`** (e.g., Raspberry Pi, ARM servers). The container runs as non-root (`UID/GID 1000`).

Image: `ghcr.io/siupahc/openttd-server-manager:latest`

### Docker Compose (recommended)

Create a `docker-compose.yml`:

```yaml
services:
  openttd-manager:
    image: ghcr.io/siupahc/openttd-server-manager:latest
    container_name: openttd-manager
    restart: unless-stopped
    stop_grace_period: 45s
    ports:
      - "8979:8979"                # Web UI
      - "3979-3999:3979-3999/tcp"  # OpenTTD game ports
      - "3979-3999:3979-3999/udp"
    volumes:
      - ./data:/data
    environment:
      PORT_RANGE_START: "3979"
      PORT_RANGE_END: "3999"

networks:
  default:
    enable_ipv6: true
```

Prepare the data directory (Linux) and start the container:

```bash
mkdir -p data && sudo chown -R 1000:1000 data
docker compose up -d
docker compose logs openttd-manager
```

Copy the one-time **`setupToken`** printed in the logs, open **`http://localhost:8979`**, and create your admin account.

> **IPv6 note:** `enable_ipv6: true` requires Docker 27+ and lets players connect over both IPv4 and IPv6. If your host doesn't use Docker 27+, you can remove the `networks:` block.

### Docker Run

```bash
mkdir -p data && sudo chown -R 1000:1000 data

docker run -d \
  --name openttd-manager \
  --restart unless-stopped \
  --stop-timeout 45 \
  -p 8979:8979 \
  -p 3979-3999:3979-3999/tcp \
  -p 3979-3999:3979-3999/udp \
  -v "$(pwd)/data:/data" \
  ghcr.io/siupahc/openttd-server-manager:latest
```

### Two-factor authentication

Turn it on right after creating the admin account, or later under **System & Diagnostics**. It works with any authenticator app (Google Authenticator, Authy, Aegis, password managers…) and gives you ten single-use recovery codes.

Lost both your device and the recovery codes? Turn it off from the host, then sign in with your password:

```bash
docker exec openttd-manager openttd-manager reset-2fa <username>
```

If every code is rejected, the clock of the host is probably wrong: codes depend on the time, with a tolerance of 30 seconds.

### Metrics and other tools on the admin port

Every server has an OpenTTD **admin port**, which the manager itself uses. It is not published and its password is not shown, unless you decide to share it with another tool: a metrics exporter such as [openttd-metrics](https://github.com/petrleocompel/openttd-metrics), a Discord bot, or anything else that speaks the admin protocol.

1. Open the server, go to **Settings** and switch on **Share the admin port** in the card *Admin port for external tools*. The card then shows the port, the password and a ready-made environment for openttd-metrics.
2. Make the port reachable for the tool. Admin ports are assigned from `ADMIN_PORT_RANGE_START`..`ADMIN_PORT_RANGE_END` (`14000`..`14999` by default), separately from the game ports:
   - **Same Compose project or Docker network** (recommended): nothing to publish. The tool connects to `openttd-manager:<admin port>`.
   - **Another host**: publish the ports you need, preferably bound to an address only that host reaches, for example `"10.0.0.5:14000-14009:14000-14009/tcp"`. Narrow the range with the two variables first if you want to publish all of it.

```yaml
services:
  openttd-manager:
    image: ghcr.io/siupahc/openttd-server-manager:latest
    # ... as above ...

  openttd-metrics:
    image: ghcr.io/petrleocompel/openttd-metrics:latest
    restart: unless-stopped
    environment:
      OTTD_HOST: openttd-manager           # the service name, on the shared network
      OTTD_PORT: "14000"                   # the admin port the card shows
      OTTD_PASSWORD: ${OTTD_ADMIN_PASSWORD}
      GAME_TAG: main
      # Optional savegame metrics: the save directory of that server.
      OTTD_SAVE_DIR: /data/servers/<server id>/save
      # ... INFLUX_* and the rest: see the openttd-metrics README ...
    volumes:
      - ./data:/data:ro
```

> **The admin port gives full control over the game**: console, saves, kicks and bans. The connection is encrypted and needs the password, but do not publish the port to the internet without a reason. Switching the sharing off later only hides the password again; to lock out a tool that already has it, stop the server and use **Change the password** in the same card.

### Updating

The web panel notifies you when a new release is available. Update with:

```bash
docker compose pull && docker compose up -d
```

Running servers automatically save before stopping and resume from their latest autosave on startup. Everything in `/data` is preserved.

Updating the image never changes the OpenTTD release of your servers. Every server is pinned to an explicit version installed under `/data/shared/openttd/<version>/`, and the release bundled in the image is copied there on startup. When a newer image bundles a newer OpenTTD (say 16.0 to 17.0), that release is added beside the old one: existing servers keep theirs (their savegames are not upgraded and players need no new client), new servers get the new one, and you move a server over from its settings when you want to.

---

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `LISTEN_ADDR` | `:8979` | HTTP / WebSocket listen address |
| `DATA_DIR` | `/data` | Persistent directory (SQLite DB, servers, saves, backups, versions) |
| `PORT_RANGE_START` | `3979` | First game port auto-assigned to managed servers |
| `PORT_RANGE_END` | `3999` | Last game port auto-assigned to managed servers |
| `ADMIN_PORT_RANGE_START` | `14000` | First admin port auto-assigned to managed servers. Not published unless you [share it with other tools](#metrics-and-other-tools-on-the-admin-port) |
| `ADMIN_PORT_RANGE_END` | `14999` | Last admin port auto-assigned to managed servers. The range must not overlap the game ports |
| `LOG_LEVEL` | `info` | Log level (`debug`, `info`, `warn`, `error`) |
| `ADMIN_USER` | *(empty)* | Optional bootstrap admin username (skips interactive setup) |
| `ADMIN_PASSWORD` | *(empty)* | Optional bootstrap admin password |
| `TRUSTED_PROXIES` | *(empty)* | Reverse proxy IPs/CIDRs trusted for `X-Forwarded-For` (e.g. behind Nginx/Traefik) |
| `DISABLE_UPDATE_CHECK` | `false` | Set to `true` to disable GitHub release checks |
| `ARM64_BUILDS_REPO` | *(empty)* | Optional GitHub `owner/repo` hosting the `arm64-builds` release for `linux/arm64` OpenTTD/JGRPP downloads; empty falls back to the build-time repo (`siupahc/openttd-server-manager`) |
| `GITHUB_TOKEN` | *(empty)* | Optional GitHub token for JGRPP and ARM64 release lookups and update checks. Raises the API rate limit from 60 to 5000 requests/hour; no scopes needed for public repositories |
| `OPENTTD_BIN` | `/usr/local/bin/openttd` | Path to the default OpenTTD binary |
| `OPENTTD_BUNDLED_DIR` | `/opt/openttd` | Directory of the OpenTTD release bundled in the image, copied into `/data/shared/openttd/<version>/` on startup when it is the release of `OPENTTD_BIN`; empty disables it |

---

## Building from Source & Development

### Build the Docker image locally

```bash
git clone https://github.com/Siupahc/openttd-server-manager.git
cd openttd-server-manager
mkdir -p data && sudo chown -R 1000:1000 data
docker compose up -d --build
```

### Local dev (Go 1.27+ & Node.js 22+)

```bash
make dev-backend   # Go API on :8979
make dev-frontend  # Svelte 5 + Vite on :5173 (proxies /api)
make check         # go vet, go test, svelte-check, vite build
make build         # Single binary with embedded SPA in bin/
```

---

## AI Usage

AI tools were used to help write the codebase and generate the current logo. If you're an artist and would like to design a proper logo for the project, feel free to open an issue or reach out, I'd be very happy to replace it.

---

## License

Licensed under **AGPLv3** (see [LICENSE](LICENSE)).  
The Docker image bundles [OpenTTD](https://www.openttd.org/) and [OpenGFX](https://github.com/OpenTTD/OpenGFX), both licensed under GPLv2.
