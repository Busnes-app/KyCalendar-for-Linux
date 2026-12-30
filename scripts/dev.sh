#!/bin/bash
# Configure, build and test inside the KDE SDK, so the host needs only Flatpak and Go.
#   scripts/dev.sh [ky|krotri] [ctest arguments…]     KYCAL_SERVER=<binary> adds the real-server tests
# FLATPAK_USER_DIR picks the Flatpak installation, KYCAL_GO a Go 1.27.5+ command, KEYCHAIN a prefix
# with QtKeychain. Without KEYCHAIN one is built, once, in build-keychain.
set -euo pipefail
cd "$(dirname "$0")/.."
brand=${1:-krotri}; shift || true
root=$PWD
go=${KYCAL_GO:-$(go env GOROOT)/bin/go}
cache=$("$go" env GOCACHE)
(cd core && "$go" mod download)   # the sandbox reads the modules and cannot fetch any
modules=$("$go" env GOMODCACHE)
keychain=${KEYCHAIN:-$root/build-keychain}
build=$root/build-$brand
exec ${KYCAL_WRAP:-} flatpak run --devel --share=network --filesystem="$root" --filesystem="$(dirname "$(dirname "$go")")":ro \
  --filesystem="$cache" --filesystem="$modules":ro --env=GOMODCACHE="$modules" --env=GOPROXY=off \
  ${KEYCHAIN:+--filesystem="$KEYCHAIN":ro} ${KYCAL_SERVER:+--filesystem="$KYCAL_SERVER":ro} \
  ${TMPDIR:+--filesystem="$TMPDIR"} --env=GOCACHE="$cache" --env=GOTOOLCHAIN=local --env=KYCAL_SERVER="${KYCAL_SERVER:-}" \
  --env=SHOTS="${SHOTS:-}" ${SHOTS:+--filesystem="$SHOTS"} --cwd="$root" --command=bash org.kde.Sdk//6.11 -euc '
    build=$1 brand=$2 go=$3 keychain=$4; shift 4
    [ -d "$keychain" ] || scripts/keychain.sh "$keychain" >"$keychain.log" 2>&1 || { cat "$keychain.log"; exit 1; }
    cmake -S . -B "$build" -G Ninja -DCMAKE_BUILD_TYPE=RelWithDebInfo -DKY_BRAND="$brand" -DKYCAL_GO="$go" \
      -DCMAKE_PREFIX_PATH="$keychain" >"$build.log" 2>&1 || { cat "$build.log"; exit 1; }
    cmake --build "$build" -j6
    LD_LIBRARY_PATH="$keychain/lib:$keychain/lib64" ctest --test-dir "$build" --output-on-failure -j4 "$@"
  ' dev "$build" "$brand" "$go" "$keychain" "$@"
