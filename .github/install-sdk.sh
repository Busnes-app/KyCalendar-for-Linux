#!/bin/bash
# Sets up an Ubuntu CI machine with the KDE SDK.
#   .github/install-sdk.sh [more packages…]
set -euo pipefail
sudo apt-get update
# librsvg reads the SVG icons for Flatpak; dbus-run-session gives the keyring test its own bus.
sudo apt-get install -y --no-install-recommends flatpak librsvg2-common dbus "$@"
flatpak remote-add --user --if-not-exists flathub https://flathub.org/repo/flathub.flatpakrepo
for try in 1 2 3 4; do # downloads fail now and then; a retry goes on where the last one stopped
  flatpak install --user --noninteractive flathub org.kde.Platform//6.11 org.kde.Sdk//6.11 && exit
  sleep $((try * 20))
done
echo "could not install the SDK from Flathub" >&2
exit 1
