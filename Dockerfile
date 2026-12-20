# OpenTTD Server Manager: Go manager + embedded Svelte SPA + headless OpenTTD.
#
#   docker build -t openttd-manager .
#
# Requires BuildKit (the default builder), which provides BUILDPLATFORM and
# TARGETARCH. Both architectures run the exact OpenTTD ${OPENTTD_VERSION}:
# amd64 uses the official Linux build, arm64 (which has no official build)
# compiles the official source release natively, as a dedicated server. Build
# arm64 on an arm64 machine (or accept a slow emulated build): the openttd-bin
# stage deliberately runs on the target platform.

ARG OPENTTD_VERSION=16.0
ARG OPENGFX_VERSION=8.0
# SHA-256 of the downloads, from the manifest.yaml next to each release on
# cdn.openttd.org. Update them together with the versions above.
ARG OPENTTD_SHA256=a9d5e76a4fd202b1674640cba185dc42cb4032865e8c21da5d1ec931bc629edb
ARG OPENGFX_SHA256=43a0c1dabf39cb865394f3a6cc36d4da5c10ecfaaf55652043104806810903be
# SHA-256 of openttd-<version>-source.tar.xz (the arm64 build), same manifest.
# The source release carries .ottdrev, so the build reports exactly
# "OpenTTD <version>" without any git metadata.
ARG OPENTTD_SRC_SHA256=d4eb1bd9cc1ad433b08c3098e6b45c99651f8c2547fc8c2264648379170df783

# ---- frontend ---------------------------------------------------------------
# The output is platform independent, so build it natively when cross-building.
FROM --platform=$BUILDPLATFORM node:25-alpine AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---- backend ----------------------------------------------------------------
# Go cross-compiles natively; no emulation needed.
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS backend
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

# ---- opengfx-assets ---------------------------------------------------------
# Downloads and unpacks OpenGFX, so that the download and archive tools never
# reach the runtime image. The files are platform independent: no emulation.
FROM --platform=$BUILDPLATFORM debian:bookworm-slim AS opengfx-assets
ARG OPENGFX_VERSION
ARG OPENGFX_SHA256
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl unzip \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /tmp/assets
# The release zip contains a single tar, which contains the
# opengfx-<version>/ directory.
RUN set -eux; \
    curl -fsSL --retry 3 -o opengfx.zip \
        "https://cdn.openttd.org/opengfx-releases/${OPENGFX_VERSION}/opengfx-${OPENGFX_VERSION}-all.zip"; \
    echo "${OPENGFX_SHA256}  opengfx.zip" | sha256sum -c -; \
    unzip -q opengfx.zip; \
    mkdir -p /out/baseset; \
    tar -xf "opengfx-${OPENGFX_VERSION}.tar" -C /out/baseset --no-same-owner; \
    test -f "/out/baseset/opengfx-${OPENGFX_VERSION}/opengfx.obg"

# ---- openttd-bin ------------------------------------------------------------
# No --platform here on purpose: this stage runs on the TARGET platform, so that
# the arm64 image gets an arm64 binary even when BUILDPLATFORM is amd64 (and
# links against the glibc of the debian:bookworm-slim runtime image).
#   amd64: the official generic build.
#   arm64: the official source release, built as a dedicated server.
# /out/openttd holds the unpacked build, with the openttd binary at its root.
FROM debian:bookworm-slim AS openttd-bin
ARG TARGETARCH
ARG OPENTTD_VERSION
ARG OPENTTD_SHA256
ARG OPENTTD_SRC_SHA256
RUN set -eux; \
    case "${TARGETARCH}" in \
        amd64) build_packages="" ;; \
        arm64) build_packages="build-essential cmake ninja-build pkg-config zlib1g-dev liblzma-dev liblzo2-dev libzstd-dev libcurl4-openssl-dev libpng-dev" ;; \
        *) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates curl xz-utils ${build_packages}; \
    rm -rf /var/lib/apt/lists/*
WORKDIR /tmp/openttd
RUN set -eux; \
    mkdir -p /out/openttd; \
    if [ "${TARGETARCH}" = "amd64" ]; then \
        curl -fsSL --retry 3 -o openttd.tar.xz \
            "https://cdn.openttd.org/openttd-releases/${OPENTTD_VERSION}/openttd-${OPENTTD_VERSION}-linux-generic-amd64.tar.xz"; \
        echo "${OPENTTD_SHA256}  openttd.tar.xz" | sha256sum -c -; \
        tar -xJf openttd.tar.xz -C /out/openttd --strip-components=1 --no-same-owner; \
    else \
        curl -fsSL --retry 3 -o openttd-src.tar.xz \
            "https://cdn.openttd.org/openttd-releases/${OPENTTD_VERSION}/openttd-${OPENTTD_VERSION}-source.tar.xz"; \
        echo "${OPENTTD_SRC_SHA256}  openttd-src.tar.xz" | sha256sum -c -; \
        mkdir src; \
        tar -xJf openttd-src.tar.xz -C src --strip-components=1 --no-same-owner; \
        test -f src/.ottdrev; \
        cmake -S src -B build -G Ninja \
            -DCMAKE_BUILD_TYPE=Release \
            -DOPTION_DEDICATED=ON \
            -DOPTION_INSTALL_FHS=OFF \
            -DCPACK_GENERATOR=TXZ \
            -DBUILD_TESTING=OFF; \
        cmake --build build -j "$(nproc)"; \
        (cd build && cpack -G TXZ); \
        bundle="$(find build/bundles build -maxdepth 1 -type f -name '*.tar.xz' ! -name '*-source*' 2>/dev/null | head -n 1)"; \
        test -n "${bundle}"; \
        tar -xJf "${bundle}" -C /out/openttd --strip-components=1 --no-same-owner; \
        rm -rf /tmp/openttd/src /tmp/openttd/build; \
    fi; \
    test -x /out/openttd/openttd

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
# arm64: the dedicated build compiled in openttd-bin links against these
# shared libraries (and libstdc++6), no compiler or -dev package is needed.
# libstdc++6 is also what the JGRPP dedicated builds downloaded at runtime link
# to (besides libc, libm, libpthread, libdl and libgcc_s, all in the base image).
# wget is used by the health check, ca-certificates for outgoing HTTPS.
RUN set -eux; \
    case "${TARGETARCH}" in \
        amd64) openttd_packages="libgomp1 libglib2.0-0 libstdc++6" ;; \
        arm64) openttd_packages="zlib1g liblzma5 liblzo2-2 libzstd1 libcurl4 libpng16-16 libstdc++6" ;; \
        *) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates wget ${openttd_packages}; \
    rm -rf /var/lib/apt/lists/*; \
    groupadd --gid 1000 openttd; \
    useradd --uid 1000 --gid 1000 --create-home --shell /usr/sbin/nologin openttd; \
    install -d -o openttd -g openttd /data

COPY --from=openttd-bin /out/openttd/ /opt/openttd/
COPY --from=opengfx-assets /out/baseset/ /usr/share/games/openttd/baseset/

# JGRPP compiles in /usr/local/share/games/openttd as its global data
# directory: point its baseset directory at OpenGFX, so that a JGRPP binary
# given through OPENTTD_BIN finds it too.
RUN set -eux; \
    mkdir -p /usr/local/share/games/openttd; \
    ln -s /usr/share/games/openttd/baseset /usr/local/share/games/openttd/baseset

# Make /usr/local/bin/openttd exist, expose OpenGFX next to the binary as well,
# and fail the build if OpenTTD cannot use it or is not exactly the pinned
# version (on every architecture).
#
# This is a wrapper and not a symlink on purpose: OpenTTD looks for its baseset
# and language files next to argv[0], so the build finds nothing when
# started through a symlink. "exec" keeps the PID, signals and stdio intact.
RUN set -eux; \
    openttd_bin=/opt/openttd/openttd; \
    printf '#!/bin/sh\nexec %s "$@"\n' "${openttd_bin}" > /usr/local/bin/openttd; \
    chmod 0755 /usr/local/bin/openttd; \
    mkdir -p /opt/openttd/baseset; \
    ln -s "/usr/share/games/openttd/baseset/opengfx-${OPENGFX_VERSION}" "/opt/openttd/baseset/opengfx-${OPENGFX_VERSION}"; \
    if ldd "${openttd_bin}" | grep "not found"; then exit 1; fi; \
    /usr/local/bin/openttd -h > /tmp/openttd-help.txt 2>&1 || true; \
    head -n 1 /tmp/openttd-help.txt; \
    grep "OpenGFX: " /tmp/openttd-help.txt; \
    grep -qx "OpenTTD ${OPENTTD_VERSION}" /tmp/openttd-help.txt; \
    rm /tmp/openttd-help.txt

COPY --from=backend /out/openttd-manager /usr/local/bin/openttd-manager

# OPENTTD_BUNDLED_DIR: at startup the manager copies the bundled release into
# /data/shared/openttd/<version>/ and pins every server to an explicit version,
# so that a newer image adds its release beside the old one instead of silently
# upgrading the existing servers.
ENV LISTEN_ADDR=:8979 \
    DATA_DIR=/data \
    OPENTTD_BIN=/usr/local/bin/openttd \
    OPENTTD_BUNDLED_DIR=/opt/openttd \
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
