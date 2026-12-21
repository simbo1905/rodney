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
#
# Toolchain requirements (see ladybird/Documentation/BuildInstructionsLadybird.md):
#   Qt 6.10+, a C++23 compiler (clang-22 / gcc-16 range), CMake 3.30+, ninja,
#   nasm, and a Rust toolchain. The .github/workflows/ladybird.yml CI job runs
#   this script inside the official ghcr.io/ladybirdbrowser/ladybird-ci image.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
src="$root/ladybird"
preset="${LADYBIRD_PRESET:-Release}"
targets="${LADYBIRD_TARGETS:-}"

if [ ! -e "$src/CMakeLists.txt" ]; then
    echo "==> Initializing Ladybird submodule"
    git -C "$root" submodule update --init --depth 1 ladybird
fi

echo "==> Ladybird commit: $(git -C "$src" rev-parse HEAD)"
echo "==> Configuring ($preset)"

cd "$src"
cmake --preset "$preset"

if [ -n "$targets" ]; then
    # shellcheck disable=SC2086
    cmake --build --preset "$preset" --target $targets
else
    cmake --build --preset "$preset"
fi

echo "==> Build finished: $src/Build/$(echo "$preset" | tr 'A-Z' 'a-z')/bin"
