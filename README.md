# Krotri Calendar for Linux

A native calendar for Linux desktops and phones. See your events by month, week, day or agenda,
keep tasks, answer invitations and get reminders. An encrypted copy on the device keeps it working
without a connection. It is one Qt 6 app in one Flatpak, made for Plasma, GNOME, Plasma Mobile and
Phosh.

**Status: 0.1.0, first version, no release yet.** You need to build it yourself. It has been
tested on a desktop computer, not yet on a real phone.

## What you need

A calendar server. This app is a client for [KyCalendar](https://github.com/Busnes-app/kycalendar),
a server that you or your organisation runs, reachable over HTTPS with a valid certificate. Without
one you can still press **Try demo**: it shows sample events and talks to nobody.

The hosted **Krotri Account** cannot be used on Linux yet. Its button is there, and says so.

## Build and install

You need [Flatpak](https://flatpak.org/setup/) and about 5 GB of disk space. Nothing else is
installed on your system: the compilers live in the Flatpak SDK.

```sh
flatpak remote-add --user --if-not-exists flathub https://flathub.org/repo/flathub.flatpakrepo
flatpak install --user flathub org.kde.Sdk//6.11 org.kde.Platform//6.11 org.flatpak.Builder
git clone https://github.com/Busnes-app/KyCalendar-for-Linux
cd KyCalendar-for-Linux
scripts/bundle.sh krotri-calendar.flatpak
flatpak install --user krotri-calendar.flatpak
flatpak run com.krotri.calendar
```

The build runs the app's tests. To remove the app and everything it kept:
`flatpak uninstall --user --delete-data com.krotri.calendar`. Sign out first, so that the entry
in your keyring goes too.

## Sign in

1. Choose **Use a self-hosted server**.
2. Enter your server's address, such as `calendar.example.com`, then your user name and password.
   A new account may ask you to choose a new password first.

Settings, and the sidebar on a desktop, show which server you are signed in to. Never type a Krotri
password there: the form refuses Krotri's own addresses.

## Two apps, one source

| | Krotri Calendar | KyCalendar |
|---|---|---|
| App ID | `com.krotri.calendar` | `com.kysecurity.calendar` |
| Build | `scripts/bundle.sh <file>` | `KY_BRAND=ky scripts/bundle.sh <file>` |
| Sign-in | Krotri Account (not yet on Linux), or a self-hosted server | a self-hosted server |
| Default colours | Heather | Busnes |

Both can be installed side by side. They share nothing: each has its own data, settings and sign-in.

## What works

[docs/PARITY.md](docs/PARITY.md) compares every feature with the Android app and the web. The main
gaps: end-to-end encrypted calendars are not shown (the app says how many there are), there is no
single sign-on, and there is no push, so the app syncs when it opens and every five minutes.

## Privacy

- The session and the key of the offline copy are kept in the desktop's keyring (Secret Service).
  Without a keyring the app keeps nothing on the device and says so.
- The offline copy is encrypted (AES-256-GCM). Signing out deletes it.
- After you restore a backup, look through your calendar: the app cannot tell an older copy from the newest
  ([SECURITY.md](SECURITY.md)).
- Reminders say how soon, not what, until you choose otherwise in Settings.
- The app talks to your calendar server only. There is no telemetry.

## Taking part

- [CONTRIBUTING.md](CONTRIBUTING.md): how to propose a change, and what it must pass.
- [SECURITY.md](SECURITY.md): how to report a vulnerability privately.
- [AGENTS.md](AGENTS.md): how the source is laid out, its rules and commands.
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) and [CHANGELOG.md](CHANGELOG.md).

## Licence

[MIT](LICENSE). Bundled code, icons and fonts keep their own licences:
[THIRD_PARTY.md](THIRD_PARTY.md).
