#!/bin/bash
# Builds the Flatpak and writes one installable file.
#   scripts/bundle.sh <out.flatpak>      KY_BRAND=ky builds the self-hosted brand
# FLATPAK_USER_DIR picks the installation that holds org.kde.Sdk//6.11 and org.flatpak.Builder.
# The app's own tests run inside the build. The file gets its name only after it was read back and holds this app;
# an older one is removed first, so after a failure there is none. One build at a time in a checkout.
set -euo pipefail
shopt -s extglob
cd "$(dirname "$0")/.."
out=${1:?where to write the bundle}
out=$(realpath -m "$(dirname "$out")")/$(basename "$out")   # links on the way there are fine, one at the name itself is not
[ ! -L "$out" ] && { [ ! -e "$out" ] || [ -f "$out" ]; } || { echo "$out is not an ordinary file; nothing was built" >&2; exit 1; }
root=$PWD
brand=${KY_BRAND:-krotri}
work=$root/build-flatpak
state=${XDG_CACHE_HOME:-$HOME/.cache}/kycalendar-flatpak-builder
exec 8<"$root"
flock -n 8 || { echo "another build is running in $root; nothing was changed" >&2; exit 1; }
rm -rf "$work"   # never pack an earlier build
rm -f "$out"
mkdir -p "$work" "$state" "$(dirname "$out")"
unchecked=$(mktemp -d "$(dirname "$out")/.unchecked-XXXXXX")
# flatpak-builder has no manifest variables, so the brand goes into a copy next to the original.
manifest=packaging/.$brand.yaml
trap 'rm -f "$root/$manifest"; rm -rf "$unchecked"' EXIT
id=com.kysecurity.calendar
sed "s/-DKY_BRAND=krotri/-DKY_BRAND=$brand/" packaging/$id.yaml >"$manifest"
grep -q -- "-DKY_BRAND=$brand\$" "$manifest"
builder=(flatpak-builder)
command -v flatpak-builder >/dev/null || builder=(flatpak run --filesystem="$root" --filesystem="$state" ${FLATPAK_USER_DIR:+--filesystem="$FLATPAK_USER_DIR" --env=FLATPAK_USER_DIR="$FLATPAK_USER_DIR"} org.flatpak.Builder)
"${builder[@]}" --user --force-clean --disable-rofiles-fuse --state-dir="$state" --jobs=6 --repo="$work/repo" "$work/app" "$manifest"
flatpak build-bundle --runtime-repo=https://flathub.org/repo/flathub.flatpakrepo "$work/repo" "$unchecked/$(basename "$out")" "$id" stable   # the manifest's default-branch; without it flatpak looks for "master"
# Read it back into an empty repository: it must be whole, and this one app.
back=$unchecked/repo
mkdir -p "$back"/{objects,tmp,extensions,state,refs/heads,refs/remotes}
printf '[core]\nrepo_version=1\nmode=archive-z2\n' >"$back/config"
flatpak build-import-bundle --no-update-summary "$back" "$unchecked/$(basename "$out")"
holds=$(cd "$back/refs/heads" && find . -type f)
[[ $holds == "./app/$id/"+([^/])/stable ]] || { echo "the bundle holds ${holds:-nothing}, not $id; it was not kept" >&2; exit 1; }
mv -fT "$unchecked/$(basename "$out")" "$out"
sha256sum "$out"
