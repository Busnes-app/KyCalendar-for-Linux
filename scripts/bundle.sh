#!/bin/bash
# Builds the Flatpak and writes one installable file.
#   scripts/bundle.sh <out.flatpak>      KY_BRAND=ky builds the self-hosted brand
# FLATPAK_USER_DIR picks the installation that holds org.kde.Sdk//6.11 and org.flatpak.Builder.
# The app's own tests run inside the build.
set -euo pipefail
cd "$(dirname "$0")/.."
out=$(realpath -m "${1:?where to write the bundle}")
root=$PWD
brand=${KY_BRAND:-krotri}
work=$root/build-flatpak
state=${XDG_CACHE_HOME:-$HOME/.cache}/kycalendar-flatpak-builder
rm -rf "$work"   # never pack an earlier build
mkdir -p "$work" "$state" "$(dirname "$out")"
# flatpak-builder has no manifest variables, so the brand goes into a copy next to the original.
manifest=packaging/.$brand.yaml
trap 'rm -f "$root/$manifest"' EXIT
id=$(python3 -c 'import json, sys; print(json.load(open("packaging/app-id.json"))[sys.argv[1]])' "$brand")
command=krotri-calendar; [ "$brand" = krotri ] || command=kycalendar
sed "s/^id: .*/id: $id/; s/^command: .*/command: $command/; s/-DKY_BRAND=krotri/-DKY_BRAND=$brand/" packaging/flatpak.yaml >"$manifest"
grep -q -- "-DKY_BRAND=$brand\$" "$manifest"
builder=(flatpak-builder)
command -v flatpak-builder >/dev/null || builder=(flatpak run --filesystem="$root" --filesystem="$state" ${FLATPAK_USER_DIR:+--filesystem="$FLATPAK_USER_DIR" --env=FLATPAK_USER_DIR="$FLATPAK_USER_DIR"} org.flatpak.Builder)
"${builder[@]}" --user --force-clean --disable-rofiles-fuse --state-dir="$state" --jobs=6 --repo="$work/repo" "$work/app" "$manifest"
flatpak build-bundle --runtime-repo=https://flathub.org/repo/flathub.flatpakrepo "$work/repo" "$out" "$id" stable   # the manifest's default-branch; without it flatpak looks for "master"
scripts/check-app.py "$brand" "$out" || { rm -f "$out"; exit 1; }   # nobody gets one app under the other's ID or name
sha256sum "$out"
