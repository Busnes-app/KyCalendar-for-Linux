# Contributing

Thank you for wanting to work on this. The app holds somebody's calendar and the session that opens
it, so a change has to clear a few gates. Please read the [Code of Conduct](CODE_OF_CONDUCT.md) first.

## Before you start

- **Bug fixes, tests and documentation:** just send them.
- **Anything larger:** open an issue first. It is cheaper to disagree there than after a weekend of
  work.
- **A vulnerability:** never an issue or a pull request. See [SECURITY.md](SECURITY.md).

[AGENTS.md](AGENTS.md) is the map: layout, rules and commands. Its rules bind people and agents
alike. Some look like oversights until you read them; the sign-in rules most of all.

## Set up

The compilers and Qt come from the Flatpak SDK, so your system needs Flatpak, Go 1.27.5 or newer,
and nothing else.

```sh
flatpak install --user flathub org.kde.Sdk//6.11 org.kde.Platform//6.11 org.flatpak.Builder
cd core && go vet ./... && go test ./... && go test -tags krotri ./...   # the core
cd .. && scripts/bundle.sh krotri-calendar.flatpak                       # the app, with its tests
```

`scripts/dev.sh` builds faster while you work, and runs the same tests.

To test against the real server, build it with `scripts/server.sh build-server` and set
`KYCAL_SERVER` to that file's full path. The tests start it on this machine with a temporary folder
and stop it again. Never test with a real account.

## What a change must do

1. **Pass CI**, for both brands. Never weaken or skip a check to get there.
2. **Bring tests** for new behaviour. A guard that protects an account needs a test that fails
   when the guard is taken out. Take it out once and see.
3. **Fit a phone.** Look at 360 by 720, upright and on its side, light and dark. What is tapped is
   at least 44 px. Nothing needs hover, a right click or a tray. `SHOTS=<folder>` writes pictures.
4. **Leave the formats alone.** Calendar data, recurrence and encryption come from KyCalendar's
   `mobile` package. Do not write a second version, and do not add cryptography.
5. **Keep the documents true:** AGENTS.md, README, CHANGELOG and [docs/PARITY.md](docs/PARITY.md).

## Security trade-offs

The safe way is the default, and what cannot be checked is refused with a sentence that says what to
do. If a change gives up some safety for comfort, say in the pull request what is lost and who can
now do what. These are refused: telemetry, plain HTTP, following redirects with a session, a secret
outside the keyring, and a new way to sign in without a reviewed design.

A new dependency needs a reason. Prefer Qt, then the Go standard library, then what is already in
`core/go.mod`.

## Say when AI helped

AI help is welcome; hidden AI help is not, because a reviewer reads such code differently. Name the
tool in the commit (`Co-Authored-By: <tool> <address>`) and state the level in the pull request:

| Level | Meaning |
|---|---|
| None | You wrote it |
| Assisted | You wrote it, with suggestions |
| Generated | A tool wrote it, and you read and changed it |
| Agentic | An agent wrote and tested it; say what a person checked |

You answer for everything you send, whoever typed it.

## Adversarial review

Before you open the pull request, have your own diff torn apart, by a person or by an AI told to be
hostile. Fix what is real. List what you did not fix and why. The review is about the code, never
about people.

## Commits and pull requests

- Branch off `main`. One change per pull request.
- Conventional Commits: `fix:`, `feat:`, `docs:`, `test:`, `build:`. The body says why.
- Fill in the pull request template, above all what you did **not** test.

By contributing you agree that your work is under the [MIT licence](LICENSE).
