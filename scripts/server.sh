#!/bin/bash
# Builds the real KyCalendar server, from the commit core/go.mod pins, for the tests (KYCAL_SERVER).
#   scripts/server.sh <out>
set -euo pipefail
cd "$(dirname "$0")/.."
out=$(realpath -m "${1:?where to write the server}")
commit=$(sed -nE 's/.*Busnes-app\/kycalendar v[^ ]*-([0-9a-f]{12})$/\1/p' core/go.mod)
test -n "$commit"
source=$(mktemp -d)
trap 'rm -rf "$source"' EXIT
git clone -q --filter=blob:none https://github.com/Busnes-app/kycalendar "$source"
git -C "$source" checkout -q "$commit"
cd "$source"
go build -o "$out" ./cmd/server
