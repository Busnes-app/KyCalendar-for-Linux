# Compared with the Android app and the web

Checked against KyCalendar-for-Android `origin/HEAD` and KyCalendar 2a57a52 on 22 December 2026.

| Feature | Linux | Notes |
|---|---|---|
| Month, week, work week, day, agenda | Done | A phone shows three days of the week at a time (five on its side) and turns the page; work week needs five to fit |
| Events at the same time | Done | Side by side where they can be read; the rest behind "+2 more", which lists the day |
| Event details, new, edit, delete | Done | |
| Repeats: daily, weekly on chosen days, monthly, yearly | Done | A rule made elsewhere is shown and kept, not edited |
| This event or the whole series | Done | "This and following" is not in the server |
| Time zones | Partial | Events keep theirs and show in yours; an event's own zone cannot be picked |
| Move an event by dragging | Missing | Edit its times instead |
| Tasks: due, priority, notes, steps, repeat, reminder | Done | Tags are kept, not shown |
| Invitations and answers | Done | One answer for a whole series |
| Guests | Done | When the server can send mail |
| Free/busy, rooms, meeting polls, booking pages | Missing | |
| Reminders | Done | One setting for all events; tasks bring their own. They name nothing until you choose it, because a locked screen shows them |
| Reminders with the window closed | Partial | Through the Background portal; not tried on a phone |
| Push | Missing | The app syncs when opened, when the network returns, and every five minutes while it runs |
| Encrypted offline copy, offline edits, merge | Done | 92 days back, 300 ahead; other months need a connection. After 30 days offline the server must say yes once before the copy opens |
| Calendars and task lists: add, rename, colour, hide, delete | Done | |
| Sharing a calendar | Missing | Calendars shared with you are shown |
| Subscriptions to outside calendars | Done | The server reads the link |
| CSV import | Done | iCalendar files: not in the server's import |
| Self-hosted sign-in: password, first password change, puzzle | Done | Both builds; in Krotri the second choice, and it refuses Krotri addresses |
| Self-hosted sign-in through KyIdentity (single sign-on, TOTP, QR) | Missing | The Calendar server itself has no TOTP or QR; its single sign-on needs a browser redirect, which has no approved Linux design |
| Hosted Krotri sign-in | Missing | No approved Linux design for the key handoff; the button says so |
| End-to-end encrypted calendars | Missing | KyCalendar's exported core has no way to open or seal them. The app counts them and says that they are not shown |
| Demo | Done | |
| Themes | Done | Six pairs per brand, following the system |
| Languages | Partial | Every text of the interface can be translated (`po/`); no translations yet, and the core's error messages are English. The server's own words are never shown |
| Widgets | Missing | |
