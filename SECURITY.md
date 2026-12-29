# Security policy

This app signs in to a calendar server, keeps a session for it, and keeps a copy of your calendar
on the device. This page says how to report a problem and what the app is responsible for.

Problems in the **server** belong in the
[KyCalendar repository](https://github.com/Busnes-app/kycalendar). If you are not sure, report
here and it will be moved.

## Reporting a vulnerability

Please do not open a public issue. Use GitHub's private form:

1. Open [Security Advisories](https://github.com/Busnes-app/KyCalendar-for-Linux/security/advisories/new).
2. Describe the problem, the version or commit, and how to reproduce it.
3. Please keep it private until a fix is available.

You can expect an answer within 2 business days, then an assessment and a timeline. Findings are
published at the latest after 30 days (critical), 60 (high) or 90 (moderate). You are credited in
the release notes unless you prefer not to be.

Only the newest version gets fixes.

## What the app is responsible for

- **The session and the offline copy's key** are kept in the Secret Service only: never in a file,
  a log or the interface code. Without a working keyring they stay in memory and nothing is written
  to disk. The app says so.
- **The offline copy** is sealed with AES-256-GCM and bound to its server and user, in a folder only
  you can open. Signing out deletes it and the entry in the keyring, and ends the session on the
  server. That you are leaving is written down before anything is touched, "removed" is said only
  after looking, and if a part fails the app says so. The copy with your unsent work is deleted last, and
  only then does the session on the server end: a sign-out that is refused before that leaves you signed in
  with your unsent work. One cut short goes on at the next start. A sign-in cut short is taken back at the
  next start: until the keyring has the secret nothing of the account opens.
- **What you did counts as saved when it is on the disk,** and only then does the app say so. When the
  disk takes nothing the form stays open with what you typed. A copy that cannot be opened is never
  written over: a passing error stops the app with a message, a damaged copy is put aside and you are told,
  and one that a newer version of the app wrote is left alone. A disk that reports an error after it took a
  change is checked before anything else is written, and you are told. One running app has the folder; a second
  start shows the first one's window. The lock is on the folder and on a file outside it.
- **A new event or task whose answer was lost.** The server offers no way to recognise it for certain.
  The app does not send it again before you say so, also when it finds nothing like it, and never takes an
  entry with the same title and time for it. The question can wait. Every change is marked on the disk before
  it is sent. After an unclear answer to a change of something that exists, the app compares with the server
  first, and what it cannot tell comes back to you.
- **An ended session closes the calendar,** also after a restart, until you sign in again. The copy opens
  only with a permission, which the server's yes gives for 30 days and its no takes away. When the disk keeps
  neither that nor the end of the session, the keyring does. Without the permission the server is asked before
  anything shows, and only a yes for the same user counts. The same is checked before a change is sent again with a
  renewed session. The server gives one answer for every reason, so the app names none. Changes not sent yet stay sealed on the
  device until you sign in or sign out.
- **Reminders** say only how soon something is ("Event in 10 minutes"), because a locked screen shows
  them too. Titles and places appear after you choose that in Settings. They leave the desktop when you
  choose against it, when the session ends, and when you sign out. When the desktop does not answer then, the app
  asks again until it has, also after a restart.
- **Your changes and other people's.** Every change names the version you were looking at. One made
  to a newer version is merged where different parts changed, and otherwise given back to you. The
  exception is a calendar's own name and colour, for which the server has no versions: the app looks
  right before it writes and sends only what you changed.
- **One account at a time.** Signing out removes everything of the account from the window, its
  reminders from the desktop and its answers still on the way, before the next one signs in.
- **The connection** is HTTPS only: TLS 1.2 or newer, the system's certificate authorities, RSA of
  at least 2048 bits or elliptic curves of at least 256, SHA-2 signatures. Redirects are never
  followed. No build accepts plain HTTP, not even to the same machine.
- **Krotri passwords.** The Krotri build refuses `krotri.app` and every name under it in the
  self-hosted form, however it is spelled, and takes the password field away.
- **What a server sends** is untrusted: sizes are bounded, text is shown as plain text, links open
  only when they are `https://`, and errors are told in the app's own words. Entries the app cannot
  read are counted, and an older version that could be read stays, marked as such.

## What it does not protect against

- A server you sign in to can read and change every calendar on it that is not end-to-end
  encrypted. This app cannot open encrypted calendars yet.
- An address that merely looks like Krotri's is not refused. International names are shown in the
  `xn--` form after you sign in, which gives a look-alike away.
- Anyone who can use your unlocked desktop session can open the app, and other programs in the
  session may be able to read the keyring.
- An older state put back in place of the newest is not noticed: by someone who can write to your files, or
  by restoring your home folder from a backup. The next sync corrects what the calendar shows. New items that
  were waiting in the older copy are sent again, and an ended session can open until the server is asked.
  Look through your calendar after you restore a backup.
- When neither the disk nor the keyring takes a change, the app cannot write down that a session ended. The next
  start may then show the calendar until the server has answered.
- A sealed copy whose key is gone, because the keyring was reset, cannot be opened by anybody. It stays until
  you sign in and out as the same person, or remove the app's data.
- Go and Qt keep passwords and keys in memory that this app cannot wipe.
- An account that an administrator has disabled or signed out looks like any ended session: the
  calendar is closed, and the sealed copy stays on the device until somebody signs in or out.
- A certificate authority your system trusts can vouch for a false server. Certificates are not
  pinned.
