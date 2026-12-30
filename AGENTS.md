# KyCalendar for Linux

One Qt 6/QML app for desktops and phones, over a Go core. Keep this file short.

## Layout

- `core/engine`: everything without a window: sign-in, REST client, encrypted store, outbox and
  merge, sync, view layout, reminders, demo. JSON in, JSON out through `Engine.Call`.
- `core/bridge`: the C ABI over it. `core/go.mod` and `go.sum` pin the modules; nothing is vendored.
- `app/`: `Backend` runs engine calls off the GUI thread; `SecretStore` is the keyring; `qml/` is
  the interface; `themes.json` is generated. `packaging/go-sources.json` too.
- `packaging/`: app IDs, brand files, desktop metadata, Flatpak manifest. `tests/`: Qt tests.
- `THIRD_PARTY.md`: what is bundled, under which licence; the package installs the texts.

## Rules

- Calendar's formats, recurrence and encryption come from `github.com/Busnes-app/kycalendar/mobile`.
  Never reimplement one, and never add a cryptographic primitive.
- `core/engine/testdata` holds the server's vectors byte for byte; see its PROVENANCE.md.
- `packaging/brand/*.json` and `app/themes.json` come from ky-ui. Refresh, never edit:
  `node scripts/themes.mjs <ky-ui> origin/main` (`--check` in review).
- Krotri Calendar and KyCalendar are two apps, installed side by side, that share nothing on a device.
  `packaging/app-id.json` is the one place for the IDs, and they never change. The binary, D-Bus name, keyring
  service, folders and file names follow from them in `packaging/brand/brand.cmake`. Nothing may be published
  before `scripts/check-app.py` has passed on the file; `scripts/bundle.sh` runs it and names the file after it passed.
  It lets one program through, in no other folder a second, and one library: a new one is added there on purpose.
- Secrets go to the Secret Service only. No keyring: keep the session in memory and say so. The
  secret never reaches QML, a log or a file: `Backend::call` refuses the account's own calls.
- TLS floor (`core/engine/tls.go`): TLS 1.2, RSA 2048, P-256, system authorities, no redirects.
  It matches the Android client.
- Krotri Account is the Krotri build's first choice, and has no approved Linux design: its button is
  disabled. Do not invent one: no loopback listener, no URL scheme. It will implement the `SignIn` port.
- The second choice in Krotri, and the only one in Ky, is the self-hosted sign-in. It is the same code.
  The Krotri build refuses `krotri.app` and every name under it there, in the spelling that goes on
  the wire (`normalizeOrigin`), and the form then has no password field.
- HTTPS only, in every build and test. Tests put `core/internal/tlsfront` before the real server and
  trust its certificate with `SSL_CERT_FILE`. Do not add a plain-HTTP switch.
- Everything the window knows of one account lives in `Account.qml`, made anew for each account.
  `Backend::leaveAccount` drops the answers still on their way; in the core, `speaksFor` and `quiet`
  keep a late request of one account out of the next. `accountsShareNothing` walks every object.
- Every change of something that exists carries the version the person saw (`base`, `etag`, `was`):
  `core/engine/revision.go`. A local clock is never a version. Never send `If-Match` with a version
  nobody here has seen.
- Work a person did is never lost without a word. It is saved when it is on the disk: `Engine.change`
  writes first and answers after. A write that fails before the rename leaves the old state, here and there,
  and the form stays open; one that fails after it leaves the new state and `save_unsure`, and nothing is
  written before a check.
- Every change on the disk goes through `disk` in `store.go`. `failure_test.go` lets each step of each chain
  fail before, fail after, and end the process. A new step or chain is run there too.
- A store that cannot be read is never written over (`store.go`: try again, stop, or put aside and say so);
  one from a newer version is left alone. The core holds two locks, on the data folder and on a file outside it,
  taken before the store or the keyring is read, and checks that the folder is still the same before it writes.
- Every request that changes something is marked on the disk first (`remember`, `doing`). After an unclear answer
  `landed` compares with the server. The server offers no identity for a new item, so that is never sent again
  without the person's yes, also when nothing like it is found.
- An unreadable or missing entry is not a deleted one: `keep` holds the older version, marked stale.
- The keyring gets one request at a time, until it has really ended (`SecretStore`). The note `leaving` names the
  sessions that are being left or have not arrived. It is on the disk before a sign-out touches anything and before
  the keyring is given a new account's secret, and goes last. The next start signs out whom it names. Nobody is in
  before it is gone.
- Signing out deletes what may refuse first, the store last, and ends the server's session after that.
- An ended session (`expired`) hides everything and is written down. A copy opens by a permission (`.ok`), not by the
  absence of a ban: no permission, or none for 30 days, and the server is asked first. No text claims a reason.
- A yes from the server counts only when it names the account's own user (`sameUser`): before a kept copy opens and
  before a request is sent again with a renewed session. Anybody else is "signed out", and the queue stays.
- An error code counts only with the status the server gives it (`codeStatus`). A 5xx is never a no: the change
  stays and is asked about again. A server without room is said, and holds up nothing else.
- Reminders name nothing unless the setting `reminders/details` is on. They go with it, with the session and with
  the account. What the desktop has not confirmed as taken back is written down (`reminders/owed`) and asked again.
- Server text never reaches a message, a log or the store: `client.go` maps codes to our own words.
- Every call gets an answer. Enter and the button share `Sheet.act()`. What cannot be read is counted.
- What the server is certain to refuse is refused before anything is queued or sent.
- The server's name shows in the sidebar, at the top of Settings and when signing in again.
- No title breaks inside a word. The page shows as many days as can be read (`CalendarPage.fits`);
  overlaps that do not fit side by side go behind "+2 more" (`Util.js` `pack`).
- Every control does something. Anything tapped is at least 44 px on a phone; nothing needs hover,
  a right click or a tray. Words are `i18n()`.

## Commands

```sh
cd core && go vet ./... && go test ./...             # Go 1.27.5 or newer; also with -tags krotri
KYCAL_SERVER=<server binary> go test -tags krotri ./...   # and sign-in and sync with the real server
scripts/dev.sh krotri                                # app build and tests in the KDE SDK; or ky
KYCAL_SERVER=… scripts/dev.sh krotri                 # and the app against the real server
SHOTS=<dir> scripts/dev.sh krotri -R ui              # screenshots; look at every one
KYCAL_SERVER=… scripts/desktop-test.sh               # keyring and notifications, on a private D-Bus session
scripts/bundle.sh out.flatpak                         # and scripts/check-app.py on it: ID, name, program, permissions
scripts/go-sources.py                                # after any change to core/go.mod
```

`scripts/server.sh <out>` builds the server from the KyCalendar commit in `core/go.mod`. Tests start it
on loopback with the push relays off and stop it. Its folder is where nobody else can write, never /tmp.

A changed contract updates this file, README, CHANGELOG and docs/PARITY.md.
