#!/bin/bash
# Tests the keyring and notification code on a private bus that cannot start the desktop's own
# services: once with stand-ins and once without. Run scripts/dev.sh first.
#   scripts/desktop-test.sh [build folder]      KYCAL_SERVER=<binary>, and KEYCHAIN=<prefix> as for scripts/dev.sh
set -euo pipefail
cd "$(dirname "$0")/.."
: "${KYCAL_SERVER:?the server binary, from scripts/server.sh: without it a test would be left out}"
root=$PWD build=${1:-build-krotri}
export root build KEYCHAIN=${KEYCHAIN:-$root/build-keychain}
exec dbus-run-session --config-file="$root/tests/private-bus.conf" -- bash -euc '
  run() { flatpak run --share=network --filesystem="$KYCAL_SERVER":ro --env=KYCAL_SERVER="$KYCAL_SERVER" --env=SSL_CERT_FILE="$root/$build/tests/desktop.pem" --talk-name=org.freedesktop.secrets --filesystem="$root" --filesystem="$KEYCHAIN":ro --cwd="$root" \
    --env=LD_LIBRARY_PATH="$KEYCHAIN/lib:$KEYCHAIN/lib64" --env=QT_QPA_PLATFORM=offscreen --env=SECRET_BACKEND=service --env=QT_LOGGING_RULES= "$@" --command="$build/tests/desktoptest" org.kde.Sdk//6.11; }
  run --env=NO_KEYRING=1
  coproc DESKTOP { python3 tests/fake_desktop.py; }
  trap "kill $DESKTOP_PID" EXIT
  read -r -t 10 ready <&"${DESKTOP[0]}"
  run'
