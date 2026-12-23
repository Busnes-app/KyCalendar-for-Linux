#!/bin/bash
# Collects the app's texts into po/kycalendar.pot. Needs gettext.
set -euo pipefail
cd "$(dirname "$0")/.."
common=(--from-code=UTF-8 --package-name=kycalendar -ci18n -ki18n:1 -ki18nc:1c,2 -ki18np:1,2 -ki18ncp:1c,2,3 --add-location=file)
xgettext "${common[@]}" -C --kde -o po/cpp.tmp.pot app/*.cpp
xgettext "${common[@]}" -L JavaScript -o po/qml.tmp.pot app/qml/*.qml app/qml/*.js
xgettext --add-location=file --from-code=UTF-8 -o po/kycalendar.pot po/cpp.tmp.pot po/qml.tmp.pot
rm -f po/*.tmp.pot
