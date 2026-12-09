#!/usr/bin/env bash
#
# Builds a dedicated (headless) OpenTTD or JGRPP server for linux/arm64 and
# packs it the way the manager's internal/openttd/versions installer expects:
#
#   <output-dir>/openttd-<version>-linux-dedicated-arm64.tar.xz
#   <output-dir>/openttd-<version>-linux-dedicated-arm64.tar.xz.sha256
#
# The archive has a single top-level directory, openttd-<version>-linux-dedicated-arm64/,
# holding the openttd binary next to baseset/, lang/, ai/, game/ and scripts/.
#
# Usage: scripts/build-arm64-openttd.sh <version> <output-dir>
#
#   <version>  15.3              vanilla OpenTTD, built from github.com/OpenTTD/OpenTTD
#              jgrpp-0.74.0      JGRPP, built from github.com/JGRennison/OpenTTD-patches
#
# The git tag of the same name is built, so <version> must be an existing tag.
#
# Run it on a native arm64 machine, inside a debian:bookworm container, so that
# the binary links against the glibc (2.36) and libstdc++ of the debian:bookworm-slim
# image the manager runs in. Build dependencies:
#
#   build-essential cmake ninja-build pkg-config git ca-certificates curl xz-utils
#   zlib1g-dev liblzma-dev liblzo2-dev libzstd-dev libcurl4-openssl-dev libpng-dev
#
# The cloned source tree is never modified: OpenTTD derives its version from git
# ("-m" is appended as soon as a tracked file changes, which makes the server
# incompatible with official clients), so the build is out-of-tree and only the
# resulting archive is repacked.
#
# Environment:
#   ALLOW_NON_ARM64=1   skip the "must run on aarch64" guard (local testing only)
#   KEEP_WORKDIR=1      keep the temporary build directory

set -euo pipefail

VERSION_RE='^(jgrpp-)?[0-9]+(\.[0-9]+)+(-[A-Za-z0-9.]+)?$'

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

[ "$#" -eq 2 ] || die "usage: $0 <version> <output-dir>"
version="$1"
out_dir="$2"

# The version ends up in a git ref, a path and a command line: be strict.
[[ "$version" =~ $VERSION_RE ]] || die "invalid version '$version' (expected e.g. 15.3 or jgrpp-0.74.0)"

if [ "${ALLOW_NON_ARM64:-0}" != "1" ]; then
    case "$(uname -m)" in
        aarch64 | arm64) ;;
        *) die "this script builds natively and must run on arm64, not $(uname -m)" ;;
    esac
fi

if [[ "$version" == jgrpp-* ]]; then
    repo="https://github.com/JGRennison/OpenTTD-patches.git"
else
    repo="https://github.com/OpenTTD/OpenTTD.git"
fi

for tool in git cmake ninja cpack tar xz sha256sum ldd; do
    command -v "$tool" > /dev/null 2>&1 || die "missing required tool: $tool"
done

mkdir -p "$out_dir"
out_dir="$(cd "$out_dir" && pwd)"

work="$(mktemp -d "${TMPDIR:-/tmp}/openttd-arm64.XXXXXX")"
cleanup() {
    if [ "${KEEP_WORKDIR:-0}" = "1" ]; then
        log "keeping $work"
    else
        rm -rf "$work"
    fi
}
trap cleanup EXIT

src_dir="$work/src"
build_dir="$work/build"
top="openttd-${version}-linux-dedicated-arm64"
archive="$top.tar.xz"

# ---- fetch ------------------------------------------------------------------
log "cloning $repo at tag $version"
git clone --quiet --depth 1 --branch "$version" "$repo" "$src_dir"

# ---- build ------------------------------------------------------------------
log "configuring"
cmake -S "$src_dir" -B "$build_dir" -G Ninja \
    -DCMAKE_BUILD_TYPE=Release \
    -DOPTION_DEDICATED=ON \
    -DOPTION_INSTALL_FHS=OFF \
    -DCPACK_GENERATOR=TXZ \
    -DBUILD_TESTING=OFF

# The whole default target is built, not just "openttd": cpack installs the
# language files, basesets and scripts too, and fails when one is missing.
log "building"
cmake --build "$build_dir" -j "$(nproc)"

log "packaging"
(cd "$build_dir" && cpack -G TXZ)

bundle=""
for dir in "$build_dir/bundles" "$build_dir"; do
    [ -d "$dir" ] || continue
    while IFS= read -r candidate; do
        case "$candidate" in
            *-source*) continue ;;
        esac
        bundle="$candidate"
        break
    done < <(find "$dir" -maxdepth 1 -type f -name '*.tar.xz' | sort)
    [ -n "$bundle" ] && break
done
[ -n "$bundle" ] || die "cpack did not produce a .tar.xz bundle"
log "bundle: $bundle"

# ---- normalise the layout ---------------------------------------------------
# Whatever the top-level directory cpack picked, the archive handed out has
# exactly one, named after the file.
extract_dir="$work/extract"
stage_dir="$work/stage"
mkdir -p "$extract_dir" "$stage_dir"
tar -xJf "$bundle" -C "$extract_dir" --no-same-owner

shopt -s nullglob dotglob
entries=("$extract_dir"/*)
shopt -u nullglob dotglob
[ "${#entries[@]}" -gt 0 ] || die "the bundle is empty"

if [ "${#entries[@]}" -eq 1 ] && [ -d "${entries[0]}" ]; then
    mv "${entries[0]}" "$stage_dir/$top"
else
    mkdir "$stage_dir/$top"
    mv "${entries[@]}" "$stage_dir/$top/"
fi

tmp_archive="$work/$archive"
tar --sort=name --owner=0 --group=0 --numeric-owner -C "$stage_dir" -cf - "$top" \
    | xz -T0 -9 -c > "$tmp_archive"

# ---- verify what is shipped -------------------------------------------------
# Unpack the final archive, not the staging tree, so that the packing itself is
# covered by the checks.
final_dir="$work/final"
mkdir -p "$final_dir"

bad_entries="$(tar -tJf "$tmp_archive" | grep -v -e "^${top}/" -e "^${top}\$" || true)"
[ -z "$bad_entries" ] || die "archive entries outside $top/: $bad_entries"

tar -xJf "$tmp_archive" -C "$final_dir" --no-same-owner
root="$final_dir/$top"

[ -x "$root/openttd" ] || die "$top/openttd is missing or not executable"
[ -d "$root/baseset" ] || die "$top/baseset/ is missing"
[ -d "$root/lang" ] || die "$top/lang/ is missing"

log "checking shared libraries"
ldd_out="$(ldd "$root/openttd" 2>&1 || true)"
printf '%s\n' "$ldd_out" >&2
if grep -q 'not found' <<< "$ldd_out"; then
    die "openttd links against libraries that are not available"
fi

# The version line has to be exactly "OpenTTD <version>": a "-m" suffix or
# "norev" means the source tree was modified or had no git metadata.
log "checking the reported version"
help_out="$("$root/openttd" -h 2>&1 || true)"
reported="$(grep -m 1 '^OpenTTD ' <<< "$help_out" || true)"
expected="OpenTTD $version"
if [ "$reported" != "$expected" ]; then
    printf '%s\n' "$help_out" | head -n 5 >&2
    die "openttd reports '${reported:-nothing}', expected '$expected'"
fi
log "$reported"

# ---- publish ----------------------------------------------------------------
mv "$tmp_archive" "$out_dir/$archive"
(cd "$out_dir" && sha256sum "$archive" > "$archive.sha256")

log "wrote $out_dir/$archive"
cat "$out_dir/$archive.sha256"
