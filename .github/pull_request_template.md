### What and why


### Tested
<!-- The commands you ran and what they said. Also what you did not test. -->

### Trust boundary
<!-- What can a server, a file or another app now reach or influence that it could not before?
     New dependencies, network calls or stored secrets, and why. "Nothing changes" is an answer. -->

### AI involvement
- Level: None / Assisted / Generated / Agentic
- Tools:
- What a person verified:

### Checklist
- [ ] `go test ./...` in `core`, with and without `-tags krotri`
- [ ] The app's tests pass (`scripts/dev.sh krotri` and `ky`, or `scripts/bundle.sh`)
- [ ] Looked at screenshots of what changed, on a phone's size too
- [ ] AGENTS.md, README, CHANGELOG and docs/PARITY.md still tell the truth
- [ ] Adversarial review run; findings fixed, or argued here
