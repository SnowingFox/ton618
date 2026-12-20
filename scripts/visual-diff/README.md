# Visual diff harness

This dev-only harness captures the settings route set at 1440px and 390px, then compares an after run with a baseline using `pixelmatch`. Run it against a disposable mock stack. Never point it at the live server or database.

```sh
export DATABASE_URL='postgres://ton618:ton618@127.0.0.1:5438/ton618_test_button_reuse?sslmode=disable'
export VISUAL_MOCK_COOKIE='ton_ss_…'
export VISUAL_BASE_URL='http://127.0.0.1:5180'

bun scripts/visual-diff/capture.mjs
bun scripts/visual-diff/diff.mjs
```

The database name must contain `ton618_test_`. Use a web port other than 5178 and an API port other than 8618. Set `VISUAL_ROUTES` to a comma-separated `name=/path` list for another seeded state. Non-zero diffs produce `*-diff.png`, `*-crop.png`, and `diff-table.json` beside the screenshots.
