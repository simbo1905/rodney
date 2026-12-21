#!/usr/bin/env bash
# Build Ladybird from the pinned submodule in this repository.
#
# Produces the Ladybird browser binary and the WebDriver automation server
# (bin/ladybird-driver) in ladybird/Build/release/bin/.
#
# Usage:
#   scripts/build-ladybird.sh                        # build all targets
#   LADYBIRD_TARGETS="WebDriver" scripts/build-ladybird.sh   # build a subset
#   LADYBIRD_PRESET=Debug scripts/build-ladybird.sh
#   LADYBIRD_SRC=/path/to/ladybird-checkout scripts/build-ladybird.sh  # build a standalone checkout instead of the submodule
#   LADYBIRD_INSTALL_PREFIX=/tmp/ladybird-dist scripts/build-ladybird.sh  # also install the ladybird_Runtime component
#
# Toolchain requirements (see ladybird/Documentation/BuildInstructionsLadybird.md):
#   Qt 6.10+, a C++23 compiler (clang-22 / gcc-16 range), CMake 3.30+, ninja,
#   nasm, and a Rust toolchain. The .github/workflows/ladybird.yml CI job runs
#   this script inside the official ghcr.io/ladybirdbrowser/ladybird-ci image.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
src="${LADYBIRD_SRC:-$root/ladybird}"
preset="${LADYBIRD_PRESET:-Release}"
targets="${LADYBIRD_TARGETS:-}"
install_prefix="${LADYBIRD_INSTALL_PREFIX:-}"

if [ ! -e "$src/CMakeLists.txt" ]; then
    echo "==> Initializing Ladybird submodule"
    git -C "$root" submodule update --init --depth 1 ladybird
fi

echo "==> Ladybird commit: $(git -C "$src" rev-parse HEAD)"
echo "==> Bootstrapping vcpkg"

cd "$src"
python3 "$src/Meta/ladybird.py" vcpkg --preset "$preset"

echo "==> Configuring ($preset)"
cmake --preset "$preset"

if [ -n "$targets" ]; then
    # shellcheck disable=SC2086
    cmake --build --preset "$preset" --target $targets
else
    cmake --build --preset "$preset"
fi

if [ -n "$install_prefix" ]; then
    echo "==> Installing into $install_prefix"
    cmake --install "$src/Build/release" --prefix "$install_prefix" \
        --component ladybird_Runtime --strip
fi

echo "==> Build finished: $src/Build/$(echo "$preset" | tr 'A-Z' 'a-z')/bin"
