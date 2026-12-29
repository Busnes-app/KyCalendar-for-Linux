#!/bin/bash
# scripts/bundle.sh leaves a file under the asked name only when all of it went well: no older one, no half one.
# With stand-ins for flatpak and the builder, in a copy of the scripts.
set -euo pipefail
top=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d); trap 'rm -rf "$t"' EXIT
mkdir "$t/bin" "$t/src" "$t/out"
cp -r "$top/scripts" "$top/packaging" "$t/src/"
export PATH=$t/bin:$PATH XDG_CACHE_HOME=$t/cache FAIL OUT=$t/out/app.flatpak
cat >"$t/bin/flatpak-builder" <<'S'
#!/bin/bash
[ ! -e "$OUT" ] || { echo "the older file is still there"; touch "$OUT.stale"; }
[ "$FAIL" != build ]
S
cat >"$t/bin/flatpak" <<'S'
#!/bin/bash
case $1 in
  build-bundle) [ "$4" != "$OUT" ] || touch "$OUT.stale"; echo new >"$4"; [ "$FAIL" != pack ];;
  build-import-bundle) [ "$FAIL" != unreadable ] || exit 1
    app=com.kysecurity.calendar; [ "$FAIL" != other ] || app=org.example.other
    [ "$FAIL" = empty ] || { mkdir -p "$3/refs/heads/app/$app/x86_64"; echo 0 >"$3/refs/heads/app/$app/x86_64/stable"; }
    [ "$FAIL" != two ] || { mkdir -p "$3/refs/heads/app/org.example.other/x86_64"; echo 0 >"$3/refs/heads/app/org.example.other/x86_64/stable"; };;
  *) exit 1;;
esac
S
chmod +x "$t"/bin/*
bad() { echo "FAIL: $*"; cat "$t/log"; exit 1; }
for FAIL in build pack unreadable other empty two ""; do
  for old in yes no; do
    rm -rf "$t/out"; mkdir "$t/out"
    [ $old = no ] || echo old >"$OUT"
    r=0; "$t/src/scripts/bundle.sh" "$OUT" >"$t/log" 2>&1 || r=$?
    left=$(ls -A "$t/out")
    if [ -n "$FAIL" ]; then
      [ $r != 0 ] || bad "$FAIL: said that it went well"
      [ -z "$left" ] || bad "$FAIL, older file: $old: left $left"
    else
      [ $r = 0 ] || bad "exit $r"
      [ "$left" = app.flatpak ] && [ "$(cat "$OUT")" = new ] || bad "left $left"
    fi
  done
done
FAIL=
echo mine >"$t/mine"; rm -f "$OUT"; ln -s "$t/mine" "$OUT"
! "$t/src/scripts/bundle.sh" "$OUT" >"$t/log" 2>&1 || bad "wrote through a link"
[ -L "$OUT" ] && [ "$(cat "$t/mine")" = mine ] || bad "touched what the link leads to"
rm "$OUT"; echo old >"$OUT"
exec 7<"$t/src"; flock 7
! "$t/src/scripts/bundle.sh" "$OUT" >"$t/log" 2>&1 || bad "two builds at a time"
[ "$(cat "$OUT")" = old ] || bad "a build that did not start removed the file"
echo ok
