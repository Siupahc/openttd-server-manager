# OpenTTD Server Manager: Go manager + embedded Svelte SPA + headless OpenTTD.
#
#   docker build -t openttd-manager .
#
# Requires BuildKit (the default builder), which provides BUILDPLATFORM and
# TARGETARCH. amd64 uses the official OpenTTD binary. arm64 has no official
# Linux build and uses Debian's (older) openttd package instead.

ARG OPENTTD_VERSION=15.3
ARG OPENGFX_VERSION=8.0
# SHA-256 of the downloads, from the manifest.yaml next to each release on
# cdn.openttd.org. Update them together with the versions above.
ARG OPENTTD_SHA256=f49eb25d61b00f8f4d332fee02b530ad75552d1efb8f2bb01e7ca5e6540fe059
ARG OPENGFX_SHA256=43a0c1dabf39cb865394f3a6cc36d4da5c10ecfaaf55652043104806810903be

# ---- frontend ---------------------------------------------------------------
# The output is platform independent, so build it natively when cross-building.
FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---- backend ----------------------------------------------------------------
# Go cross-compiles natively; no emulation needed.
FROM --platform=$BUILDPLATFORM golang:1.25-bookworm AS backend
ARG TARGETARCH
ARG APP_VERSION=0.1.0-dev
ARG UPDATE_REPO=""
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=frontend /src/web/dist/ ./web/dist/
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X main.version=${APP_VERSION} -X main.defaultUpdateRepo=${UPDATE_REPO}" \
    -o /out/openttd-manager ./cmd/server

# ---- openttd-assets ---------------------------------------------------------
# Downloads and unpacks the release files, so that the download and archive
# tools never reach the runtime image.
FROM --platform=$BUILDPLATFORM debian:bookworm-slim AS openttd-assets
ARG TARGETARCH
ARG OPENTTD_VERSION
ARG OPENGFX_VERSION
ARG OPENTTD_SHA256
ARG OPENGFX_SHA256
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl unzip xz-utils \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /tmp/assets
# OpenGFX: the release zip contains a single tar, which contains the
# opengfx-<version>/ directory.
RUN set -eux; \
    curl -fsSL --retry 3 -o opengfx.zip \
        "https://cdn.openttd.org/opengfx-releases/${OPENGFX_VERSION}/opengfx-${OPENGFX_VERSION}-all.zip"; \
    echo "${OPENGFX_SHA256}  opengfx.zip" | sha256sum -c -; \
    unzip -q opengfx.zip; \
    mkdir -p /out/baseset /out/openttd; \
    tar -xf "opengfx-${OPENGFX_VERSION}.tar" -C /out/baseset --no-same-owner; \
    test -f "/out/baseset/opengfx-${OPENGFX_VERSION}/opengfx.obg"
# OpenTTD: only amd64 uses the official build; /out/openttd stays empty otherwise.
RUN set -eux; \
    if [ "${TARGETARCH}" = "amd64" ]; then \
        curl -fsSL --retry 3 -o openttd.tar.xz \
            "https://cdn.openttd.org/openttd-releases/${OPENTTD_VERSION}/openttd-${OPENTTD_VERSION}-linux-generic-amd64.tar.xz"; \
        echo "${OPENTTD_SHA256}  openttd.tar.xz" | sha256sum -c -; \
        tar -xJf openttd.tar.xz -C /out/openttd --strip-components=1 --no-same-owner; \
        test -x /out/openttd/openttd; \
    fi

# ---- runtime ----------------------------------------------------------------
FROM debian:bookworm-slim AS runtime
ARG TARGETARCH
ARG OPENTTD_VERSION
ARG OPENGFX_VERSION
ARG APP_VERSION=0.1.0-dev

LABEL org.opencontainers.image.title="OpenTTD Server Manager" \
      org.opencontainers.image.version="${APP_VERSION}"

# amd64: libgomp1 and libglib2.0-0 are the only libraries the official binary
# needs on top of the base image and the ones it bundles in /opt/openttd/lib.
# libstdc++6 is what the JGRPP dedicated build downloaded at runtime links to
# (besides libc, libm, libpthread, libdl and libgcc_s, all in the base image).
# wget is used by the health check, ca-certificates for outgoing HTTPS.
RUN set -eux; \
    case "${TARGETARCH}" in \
        amd64) openttd_packages="libgomp1 libglib2.0-0 libstdc++6" ;; \
        arm64) openttd_packages="openttd" ;; \
        *) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates wget ${openttd_packages}; \
    rm -rf /var/lib/apt/lists/*; \
    groupadd --gid 1000 openttd; \
    useradd --uid 1000 --gid 1000 --create-home --shell /usr/sbin/nologin openttd; \
    install -d -o openttd -g openttd /data

COPY --from=openttd-assets /out/openttd/ /opt/openttd/
COPY --from=openttd-assets /out/baseset/ /usr/share/games/openttd/baseset/

# JGRPP compiles in /usr/local/share/games/openttd as its global data
# directory: point its baseset directory at OpenGFX, so that a JGRPP binary
# given through OPENTTD_BIN finds it too.
RUN set -eux; \
    mkdir -p /usr/local/share/games/openttd; \
    ln -s /usr/share/games/openttd/baseset /usr/local/share/games/openttd/baseset

# Make /usr/local/bin/openttd exist on every architecture, expose OpenGFX next
# to the official binary as well, and fail the build if OpenTTD cannot use it.
#
# This is a wrapper and not a symlink on purpose: OpenTTD looks for its baseset
# and language files next to argv[0], so the official build finds nothing when
# started through a symlink. "exec" keeps the PID, signals and stdio intact.
RUN set -eux; \
    if [ "${TARGETARCH}" = "amd64" ]; then \
        openttd_bin=/opt/openttd/openttd; \
    else \
        openttd_bin=/usr/games/openttd; \
    fi; \
    printf '#!/bin/sh\nexec %s "$@"\n' "${openttd_bin}" > /usr/local/bin/openttd; \
    chmod 0755 /usr/local/bin/openttd; \
    mkdir -p /opt/openttd/baseset; \
    ln -s "/usr/share/games/openttd/baseset/opengfx-${OPENGFX_VERSION}" "/opt/openttd/baseset/opengfx-${OPENGFX_VERSION}"; \
    if ldd "${openttd_bin}" | grep "not found"; then exit 1; fi; \
    /usr/local/bin/openttd -h > /tmp/openttd-help.txt 2>&1 || true; \
    head -n 1 /tmp/openttd-help.txt; \
    grep "OpenGFX: " /tmp/openttd-help.txt; \
    if [ "${TARGETARCH}" = "amd64" ]; then grep -qx "OpenTTD ${OPENTTD_VERSION}" /tmp/openttd-help.txt; fi; \
    rm /tmp/openttd-help.txt

COPY --from=backend /out/openttd-manager /usr/local/bin/openttd-manager

ENV LISTEN_ADDR=:8979 \
    DATA_DIR=/data \
    OPENTTD_BIN=/usr/local/bin/openttd \
    PORT_RANGE_START=3979 \
    PORT_RANGE_END=3999 \
    LOG_LEVEL=info

USER openttd
WORKDIR /data
VOLUME ["/data"]

EXPOSE 8979/tcp 3979-3999/tcp 3979-3999/udp

# The port follows LISTEN_ADDR (8979 by default).
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --start-interval=2s --retries=3 \
    CMD wget --quiet --no-proxy --tries=1 --output-document=/dev/null "http://127.0.0.1:${LISTEN_ADDR##*:}/api/health" || exit 1

ENTRYPOINT ["/usr/local/bin/openttd-manager"]
