# Bundled code, icons and fonts

The app itself is under the [MIT licence](LICENSE). It ships with, or is linked to, the following.
The Flatpak carries the licence texts in `/app/share/licenses/com.kysecurity.calendar`.

| What | Where | Licence |
|---|---|---|
| Space Grotesk, a font | `app/fonts` | [SIL Open Font License 1.1](app/fonts/OFL.txt) |
| Lucide, the icons | `app/icons` | [ISC, partly MIT](app/icons/LICENSE) |
| KyCalendar and ky-primitives, the calendar core | `core/go.mod` | [MIT](https://github.com/Busnes-app/kycalendar/blob/main/LICENSE.txt) |
| go-ical | `core/go.mod` | [MIT](https://github.com/emersion/go-ical/blob/master/LICENSE) |
| rrule-go | `core/go.mod` | [MIT](https://github.com/teambition/rrule-go/blob/master/LICENSE) |
| uuid | `core/go.mod` | [BSD 3-Clause](https://github.com/google/uuid/blob/master/LICENSE) |
| Go's net and text modules | `core/go.mod` | [BSD 3-Clause](https://go.dev/LICENSE) |
| The Go runtime and standard library | fetched by the Flatpak build | BSD 3-Clause, the same text |
| QtKeychain | fetched by the Flatpak build | BSD 3-Clause |

Qt and KDE Frameworks come with the `org.kde.Platform` runtime and are linked dynamically (LGPL).

The names and logos of Krotri, Ky and KyCalendar in `packaging/brand` and `packaging/icons` stand for
this product. Please use your own when you publish a changed version.
