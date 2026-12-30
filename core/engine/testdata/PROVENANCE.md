# Test vectors

`v2-split.json` is a byte-for-byte copy of KyCalendar's `internal/skeleton/testdata/v2-split.json`
at commit `2a57a5232cd4b39a6f4193d9f83bddc56af9f660`, the commit `core/go.mod` pins. Refresh both
together; `TestVectorsMatchThePinnedCore` fails when the pinned core and the vectors drift apart:

    git -C <KyCalendar> show <commit>:internal/skeleton/testdata/v2-split.json > core/engine/testdata/v2-split.json
