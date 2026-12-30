# OpenTTD Server Manager — Engineering Guidelines

## Project Overview

OpenTTD Server Manager is a self-hosted web control panel (inspired by Crafty Controller) for deploying and managing multiple OpenTTD dedicated servers from a single Docker container.

- **UI Language**: English (the source language) and Czech, chosen per user. See principle 6.
- **Target Deployment**: Single Docker container (`docker-compose.yml`) with one persistent `/data` volume, running the Go manager binary + embedded Svelte SPA + supervised OpenTTD server processes.
- **Target Architectures**: `linux/amd64` and `linux/arm64` (e.g., Raspberry Pi), both fully supported.
- **OpenTTD Flavors**: each server runs either vanilla OpenTTD (`vanilla`, 16.0 is bundled) or JGR's Patch Pack (`jgrpp`), chosen by its pinned version. See principle 5.

## Tech Stack

- **Backend**: Go 1.27+, stdlib `net/http` (`http.ServeMux` method+pattern routing), `log/slog` structured logging.
- **Database**: SQLite via `modernc.org/sqlite` (pure Go, **no CGO**).
- **WebSocket**: `github.com/coder/websocket`.
- **Frontend**: Svelte 5 (runes `$state`, `$derived`, `$effect`), Vite, TypeScript (strict), Tailwind CSS v4 (`@tailwindcss/vite`), pure SPA embedded into the Go binary via `//go:embed`.
- **Go Module Path**: `openttd-server-manager`

## Repository Layout

```text
cmd/server/             # Go entrypoint
internal/
  activity/             # Persistent SQLite activity log
  api/                  # HTTP handlers, middleware, SPA static serving
  auth/                 # Authentication & sessions
  backup/               # Server backup archives, restore, schedules & scheduler
  bananas/              # BaNaNaS online content catalog & downloads
  config/               # App configuration from environment variables
  db/                   # SQLite connection & embedded SQL migrations
  events/               # Typed in-process EventBus (pub/sub)
  newgrf/               # Shared NewGRF library, parser & per-server sync
  openttd/
    admin/              # Native Go OpenTTD TCP Admin Port client
    ini/                # INI parser/writer for openttd.cfg & secrets.cfg, flavor-aware defaults
    settings/           # Structured OpenTTD settings catalogs, one per release of vanilla & JGRPP
    versions/           # Downloaded vanilla (cdn.openttd.org) & JGRPP (GitHub Releases) builds, pinnable per server
  process/              # os/exec supervisor, log ring buffer, metrics
  saves/                # Savegame (.sav/.scn) management, vanilla/JGRPP header detection
  server/               # Domain orchestrator
  stats/                # Recorded statistics in SQLite: economy history per game, player commands (APM)
  updates/              # Manager update check against GitHub Releases
  webhooks/             # Outgoing webhooks: store, formats, dispatcher
  ws/                   # WebSocket Hub, client sessions, topic filtering
web/
  embed.go              # //go:embed all:dist helper for Go
  dist/                 # Built frontend assets (contains .gitkeep in git)
  src/                  # Svelte 5 SPA source
```

## Core Architecture Principles

1. **Event-Driven, Zero Polling**:
   - All live UI state flows through a single WebSocket (`/api/ws`) backed by `internal/events.Bus`.
   - New WebSocket connections receive an initial `system.hello` + `snapshot`, then incremental push events only.
   - Never introduce client-side `setInterval` polling for server status, logs, or player counts.
2. **Single Binary Deployment**:
   - `web/embed.go` embeds `web/dist` via `//go:embed all:dist`.
   - Keep `web/dist/.gitkeep` intact so `go build ./...` and `go test ./...` always work without build tags, even before `npm run build`.
   - In development, Vite runs on `:5173` and proxies `/api` (HTTP + WS) to Go on `:8979`.
3. **OpenTTD Isolation & Source of Truth**:
   - Each OpenTTD server lives in `<DATA_DIR>/servers/<server-id>/` with its own `openttd.cfg`, `private.cfg`, `secrets.cfg`, `save/`, and `logs/`.
   - `openttd.cfg` MUST carry `[version] ini_version = 7` (vanilla OpenTTD) or `ini_version = 8` (JGRPP) or the game silently ignores `private.cfg` and `secrets.cfg`.
   - Shared assets (e.g., OpenGFX baseset) live in `<DATA_DIR>/shared/` or system baseset paths.
   - Always launch OpenTTD with `-x` (do not overwrite config files on exit) so the manager stays the single source of truth for configuration.
   - **Explicit pinning**: an image update must never change the release of an existing server. At startup, `versions.Manager.SeedBundled` copies the release bundled in the image (`OPENTTD_BUNDLED_DIR`, `/opt/openttd`) into `<DATA_DIR>/shared/openttd/<version>/` when it is the release of `OPENTTD_BIN` (`main.go` probes both), before `LoadExisting` pins every server that has no version (`""`) to it. `Create` pins new servers to it, `UpdateServer` refuses to unpin one, and `Install` restores it from the bundle offline. A newer image adds its release beside the old one, existing servers keep theirs, new ones get the new one. Deleting a release with `force` leaves its servers pinned to it, unable to start until it is reinstalled or they are moved. Without a seeded default (development, unit tests), `""` still means the default binary.
   - OpenTTD binds both game and admin ports using `[server_bind_addresses]` in `private.cfg` (`0.0.0.0` and `::`, so IPv4 and IPv6), so allocate each instance's `server_admin_port` in a dedicated range that the image does not publish (`ADMIN_PORT_RANGE_START..ADMIN_PORT_RANGE_END`, `14000–14999` by default, outside `PORT_RANGE_START..PORT_RANGE_END`), generate a strong 32-char `admin_password` (OpenTTD's max length) in `secrets.cfg` (`0600`), and authenticate via `AdminJoinSecure` (X25519 PAKE + encrypted session).
4. **Security**:
   - Validate and sanitize all file paths (prevent path traversal on saves/configs/uploads).
   - Never expose `secrets.cfg` passwords or internal admin ports over unauthenticated routes or logs. The admin port and its password are only told to signed in users, for servers with `adminAccess` (principle 7).
   - Use parameterized SQL queries exclusively.
   - Two-factor authentication (TOTP, `internal/auth/twofactor.go`) is optional. A login without the code is answered with `TWO_FACTOR_REQUIRED` only once the password is right, each code works once, and wrong app codes are limited per account (recovery codes are not, so that the owner cannot be kept out). Never log or return the secret or recovery codes other than when they are created. Wrong passwords or codes sent by a signed in user are a `403`: the SPA takes any `401` for an expired session.
   - `openttd-manager reset-2fa <username>` (`cmd/server/command.go`) turns it off from the host. Any other argument is an error, so that a typo never starts a second manager.
5. **OpenTTD Flavors (Vanilla & JGRPP)**:
   - A server's flavor follows from its pinned version: plain versions (`16.0`, ...) are `vanilla`, versions named `jgrpp-<version>` (e.g. `jgrpp-0.74.0`) are `jgrpp`. `internal/openttd/versions` installs both: vanilla from `cdn.openttd.org`, JGRPP from the GitHub Releases of `JGRennison/OpenTTD-patches`. Only the `linux/amd64` and `linux/arm64` dedicated builds are supported, and every archive is verified against a SHA-256 digest (the one GitHub publishes for the release asset).
   - **Every release has its own settings catalog** (`internal/openttd/settings`), from 15.0-beta1 (older ones lack `AdminJoinSecure`) and JGRPP 0.65.4 on, without JGRPP 0.66-rc1 and 0.66.0 (`brokenReleases`: their servers kick every player who founds a company). A `settings.Build` names the release: `BuildOf("15.3")`, `BuildOf("jgrpp-0.74.0")`, or `Newest(flavor)`; an unknown or empty version gets the newest catalog of its flavor. Settings only JGRPP has are flagged `jgrppOnly`. For a server, always pass the build of `ServerView.EffectiveVersion` (the pinned version, else the one of the default binary).
   - The lists in `catalog*.go` describe the newest release of each flavor, plus the settings only older ones have; `history.go` says since and until when a setting exists and what it was like before. `testdata/releases.tsv` holds what all supported releases report about their settings, measured on their binaries, and the unit tests compare every catalog with it. **To support a new release**: add its binary to `OPENTTD_RELEASES_DIR`, run `TestReleases -update` (see below), then fix the catalogs and histories until `go test ./internal/openttd/settings/` passes.
   - JGRPP configs are generated with `ini.ServerConfigParams{Flavor: ini.FlavorJGRPP}` and carry `ini_version = 8`. Its `game_time.*` settings exist twice in `openttd.cfg` (`[gui]`, which a dedicated server takes new games from, and `[game_time]`, the running game's copy), so both are written. `misc.savegame_format` is only read from `openttd.cfg` at start (`ApplyRestart`), and is not a console setting.
   - JGRPP can write zstd-compressed savegames (`OTTS` magic) and marks every savegame version with the `0x8000` extension bit. `saves.DetectHeaderFlavor` tells JGRPP savegames from vanilla ones by either, and every listed save carries its `flavor`.
   - **`linux/arm64`**: neither OpenTTD nor JGRPP publishes Linux ARM64 tarballs. The Docker image compiles the bundled OpenTTD binary from source, and `internal/openttd/versions` downloads extra Vanilla and JGRPP `linux-dedicated-arm64.tar.xz` builds (SHA-256 verified) from the rolling `arm64-builds` prerelease of the manager's own repository (`ARM64_BUILDS_REPO`), produced by `.github/workflows/arm64-builds.yml` on native GitHub ARM64 runners (`debian:bookworm`). On `linux/amd64`, Vanilla comes from `cdn.openttd.org` and JGRPP from the `JGRennison/OpenTTD-patches` GitHub Releases.
   - GitHub API calls (JGRPP releases, ARM64 release lookups, manager update checks) are unauthenticated by default, which GitHub limits to 60 requests per hour and IP address. The optional `GITHUB_TOKEN` raises that to 5000; it needs no scopes for public repositories and is sent to the GitHub API only, never to download hosts.

## API & WebSocket Contracts

### HTTP REST API
- Healthcheck: `GET /api/health` -> `200 OK` `{ "status": "ok", "version": "<ver>" }`
- Versioned endpoints: `/api/v1/...`
- JSON error envelope:
  ```json
  {
    "error": {
      "code": "NOT_FOUND",
      "message": "Human readable message"
    }
  }
  ```

### WebSocket Protocol (`/api/ws`)
All messages are UTF-8 JSON objects.

**Server -> Client**:
```json
{
  "type": "system.hello",
  "serverId": "",
  "timestamp": "2026-12-03T12:00:00Z",
  "data": {}
}
```
Standard event types:
- `system.hello` — `{ "version": string, "serverTime": string }`
- `snapshot` — `{ "servers": [] }` (full initial state on connect)
- `pong` — `{ "timestamp": string }`
- `error` — `{ "code": string, "message": string }`
- `server.state_changed`, `server.log`, `server.console`, `server.chat`, `server.players_updated`, `server.companies_updated`, `server.date_changed`, `server.metrics`, `server.rcon_result`, `server.config_changed`, `server.saves_changed`, `server.activity`, `server.bans_changed`, `server.backups_changed`, `server.economy_recorded`, `server.build_activity`, `newgrfs.changed`, `webhooks.changed`, `versions.changed`

**Client -> Server**:
```json
{
  "type": "subscribe",
  "serverId": "srv-123",
  "topics": ["logs", "console", "metrics"],
  "data": {}
}
```
Standard client message types: `subscribe`, `unsubscribe`, `ping`, `console.command`, `chat.send`.

## Coding Conventions

### Go
- Keep packages focused and dependencies minimal; prefer the standard library.
- Pass `context.Context` as the first parameter for I/O, DB, and lifecycle operations.
- Wrap errors with `fmt.Errorf("context: %w", err)`; never silently discard errors.
- Avoid global mutable state; inject dependencies explicitly via constructors.
- Write unit tests (`*_test.go`) for every new package, especially concurrency-sensitive code (`events`, `ws`, `db`, `api`).
- Always verify with `go vet ./...` and `go test -race ./...` (or `go test ./...` if CGO is unavailable on Windows for `-race`).
- Integration tests (`//go:build integration`) check the manager and its settings catalogs against real dedicated servers; they are skipped when none is available. CI does not run them, except the ones of the manager, which `release.yml` runs on the amd64 image before it is released:
  - manager (`internal/server/integration*_test.go`): `go test -tags integration -v -timeout 20m -run Integration ./internal/server/`, in a container of `OPENTTD_TEST_IMAGE`, or natively on Linux with `OPENTTD_BIN`.
  - all releases (`releases_integration_test.go`): `go test -tags integration -v -timeout 60m -parallel 12 ./internal/openttd/settings/ -run TestReleases`, with `OPENTTD_RELEASES_DIR` set to a Linux (or WSL) directory that has one subdirectory per version with its `openttd` binary and OpenGFX in `baseset/`. `-update` rewrites `testdata/releases.tsv`, which needs all releases in that directory.
  - vanilla (`openttd_integration_test.go`): `go test -tags integration -v ./internal/openttd/settings/ -run TestOpenTTD`, with `OPENTTD_TEST_BIN` set to a Linux binary of the newest release, or else in a container of `OPENTTD_TEST_IMAGE` (default: the image `docker compose build` makes).
  - JGRPP (`jgrpp_integration_test.go`): `go test -tags integration -v ./internal/openttd/settings/ -run TestJGRPP`, with `JGRPP_TEST_BIN` set to a Linux JGRPP 0.74.0 binary that has OpenGFX in `baseset/` next to it (run directly on Linux, or through `wsl` when the tests run on Windows). Without it, a container of `OPENTTD_JGRPP_IMAGE` (default `OPENTTD_TEST_IMAGE`) is used, with the binary `JGRPP_CONTAINER_BIN` (default `/data/shared/openttd/jgrpp-0.74.0/openttd`) or the one extracted from the `jgrpp-linux-dedicated.tar.xz` at `JGRPP_TEST_TARBALL`.

### Frontend (Svelte 5 + TypeScript)
- Use Svelte 5 runes (`$state`, `$derived`, `$props`, `$effect`) — no legacy Svelte 4 `export let` or `writable` stores.
- Strict TypeScript (`strict: true`, no `any`).
- Tailwind CSS v4 utility classes, dark-mode-first design, crisp dashboard aesthetics (clean borders, clear status indicators, high contrast).
- Two themes, **Signal** (default) and **Pixel**, chosen per browser (`lib/theme.svelte.ts`, `data-theme` on `<html>`). Colours, fonts and radii are semantic tokens defined in `src/app.css`: use `bg-canvas/surface/raised`, `border-line/line-strong`, `text-fg-strong/fg/fg-soft/muted/subtle/faint`, `accent`, and the `ok/warn/danger/info/special` tones (`text-ok-fg`, `bg-ok/10`, or the `tone-*` utilities). Never use Tailwind's raw palette (`zinc-*`, `orange-*`, …) or hex colours in components (OpenTTD company colours excepted). Use the shared classes (`surface`, `btn`, `badge`, `input`, `tab`, `label`, `title`) and the `signal:` / `pixel:` variants for theme-specific touches, and check both themes.
- Verify with `npm run check` and `npm run build` in `web/`.
6. **Languages**:
   - **Frontend**: gettext-style, the English text is the key. `t('Save changes')`, `tn(one, other, count)` and `msg()` (a marker for module-level constants) live in `web/src/lib/i18n.svelte.ts`; the dictionaries are in `web/src/locales/<locale>/`. Read `web/src/locales/README.md` before adding or changing UI text: every literal needs a translation and `web/src/locales/translations.test.ts` fails otherwise. Format dates and numbers through `web/src/lib/format.ts`, which follows the language.
   - **The user's language** is `users.language` (`auth.Languages`; empty follows the browser), changed with `PATCH /api/v1/auth/me`. To add a language: add it to `auth.Languages`, to `LOCALES` and `DICTIONARIES` in `i18n.svelte.ts`, and generate its settings locale.
   - **Settings catalogs** stay English in the Go sources. `internal/openttd/settings/locales/<code>.json` holds their translation, applied by `LocalizeCatalog`/`LocalizeCategories` (API: `?lang=`, else the user's language). The file is **generated**: `go run ./internal/openttd/settings/genlocale -openttd <OpenTTD source> -jgrpp <JGRPP source> -lang czech -code cs` pairs every setting with the strings of the game's own language files, then lays `locales/<code>.manual.json` over them (texts the game has no string for, and corrections). Edit the manual file, never the generated one; `-check` fails if anything is left untranslated.
   - Backend error messages and activity log entries are English. The frontend translates the static ones (`MANAGER_MESSAGES` in `web/src/lib/errors.ts`, `activity-meta.ts`).
7. **Admin port access for other tools**:
   - Admin ports come from `ADMIN_PORT_RANGE_START..ADMIN_PORT_RANGE_END`, which must not overlap the game ports, and are never published by the image itself.
   - A server only tells its admin port (`ServerView.adminPort`) and password (`GET /api/v1/servers/{id}/admin-access`) once `adminAccess` is switched on for it; `POST .../admin-access/rotate` replaces the password of a stopped server. Keep the password out of `ServerView`, WebSocket events and logs.

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `LISTEN_ADDR` | `:8979` | HTTP/WS listen address |
| `DATA_DIR` | `./data` | Persistent data directory (SQLite, servers, shared assets) |
| `OPENTTD_BIN` | `openttd` | Path or name of OpenTTD binary |
| `PORT_RANGE_START` | `3979` | First game port auto-assigned to managed servers |
| `PORT_RANGE_END` | `3999` | Last game port auto-assigned to managed servers |
| `ADMIN_PORT_RANGE_START` | `14000` | First admin port auto-assigned to managed servers |
| `ADMIN_PORT_RANGE_END` | `14999` | Last admin port auto-assigned to managed servers; the range must not overlap the game ports |
| `LOG_LEVEL` | `info` | Log level (`debug`, `info`, `warn`, `error`) |
| `ADMIN_USER` | *(empty)* | Optional bootstrap admin username |
| `ADMIN_PASSWORD` | *(empty)* | Optional bootstrap admin password |
| `TRUSTED_PROXIES` | *(empty)* | Comma-separated IPs/CIDRs of reverse proxies whose `X-Forwarded-For` is trusted for login rate limiting; empty trusts none |
| `UPDATE_CHECK_REPO` | *(empty)* | GitHub `owner/repo` checked for newer manager releases; empty falls back to the build-time repo (`UPDATE_REPO` Docker build arg) |
| `DISABLE_UPDATE_CHECK` | *(empty)* | `true` or `1` turns the manager update check off |
| `ARM64_BUILDS_REPO` | *(empty)* | Optional GitHub `owner/repo` hosting the `arm64-builds` release used for `linux/arm64` OpenTTD/JGRPP downloads; empty falls back to the build-time repo (`siupahc/openttd-server-manager`) |
| `OPENTTD_BUNDLED_DIR` | *(empty)* | Directory of the OpenTTD release bundled with the manager (`/opt/openttd` in the Docker image). If it holds the release of `OPENTTD_BIN`, it is copied into `<DATA_DIR>/shared/openttd/<version>/` on startup and servers are pinned to it; empty disables this |
| `GITHUB_TOKEN` | *(empty)* | Optional GitHub token sent to the GitHub API for JGRPP release lookups, ARM64 release lookups and manager update checks; raises the rate limit from 60 to 5000 requests per hour. No scopes needed for public repositories |
