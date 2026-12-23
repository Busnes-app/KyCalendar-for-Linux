#!/bin/bash
# Builds the QtKeychain that the Flatpak bundles, for scripts/dev.sh. Runs inside the KDE SDK.
#   scripts/keychain.sh <prefix>
set -euo pipefail
version=0.18.0 sha256=837af59f2b950760a73eff81ccae817f7d3051183b447438dc610bb984a41691   # as in the Flatpak manifest
prefix=$(realpath -m "${1:?where to install}")
work=$prefix.build
rm -rf "$work"
mkdir -p "$work/source"
curl -fsSL --retry 3 -o "$work/source.tar.gz" "https://github.com/frankosterfeld/qtkeychain/archive/refs/tags/$version.tar.gz"
echo "$sha256  $work/source.tar.gz" | sha256sum --check --quiet
tar -xzf "$work/source.tar.gz" -C "$work/source" --strip-components=1
cmake -S "$work/source" -B "$work/build" -G Ninja -DCMAKE_BUILD_TYPE=RelWithDebInfo -DCMAKE_INSTALL_PREFIX="$prefix" -DCMAKE_INSTALL_LIBDIR=lib \
  -DBUILD_WITH_QT5=OFF -DBUILD_TEST_APPLICATION=OFF -DBUILD_TRANSLATIONS=OFF
cmake --build "$work/build" -j6
cmake --install "$work/build"
rm -rf "$work"
