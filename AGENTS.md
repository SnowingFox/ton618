# Agent notes

Read [CLAUDE.md](CLAUDE.md) first; it holds the project conventions for every agent (Claude, Codex, others).

## UI design philosophy

- Keep surfaces flat and restrained. Overview section header bars (Flows, Drive, Memory, Integrations, Outcomes, PR stacks, Issues) keep their light grey pill fill (`SECTION_BAR` in `packages/views/workspace-panel/section-bar.ts`: `bg-secondary`, `hover:bg-secondary-hover` when interactive). The content cards and lists under them stay borderless with no background fill. Use spacing, quiet icons and muted metadata for hierarchy.
- Use one 0.5px hairline under the page header. Avoid stacked horizontal dividers. Give sidebar resize handles a generous invisible hit area without a second visible seam, and keep scrollbars unobtrusive.
- Use an icon-only `+` with an accessible name for header create actions. Keep desktop controls, buttons and rows at 12–13px in normal weights. Reserve 16px for mobile touch inputs.
- Flat surfaces: a card (`CARD_CLASS`) or a grey well (`bg-section`), never both, with no drop shadow and no lift on hover. Shadows are for menus, popovers, dialogs and sheets.
- A text field or composer looks the same focused and at rest: no darker border, ring, halo or shadow. Controls without a caret keep their `focus-visible` ring.
- Third-party UI is redrawn with our tokens and components, never shipped in its default style.
- Compare new UI with Issues, Devices, Settings and the chat (light, dark, phone width) before calling it done. Full spec: [docs/design-system.md](docs/design-system.md).

## UI primitives (`@ton618/ui`) — no raw controls in new or modified UI

- **Legacy stays untouched (存量不动):** do not mass-sweep untouched legacy view files.
- **New components & any UI file you modify:** MUST use `@ton618/ui` primitives (`Button` for action/icon buttons, `Pressable` for unstyled clickable rows/cards/tabs/disclosures, `Input`, `Select`, `Textarea`, `Dialog`, `DropdownMenu`, `Popover`, `Switch`, `Tooltip`, etc.). Never hand-roll raw `<button>`, `<input>`, `<select>`, or `<textarea>` in `packages/views/` or `apps/`.
- **Layout safety:** NEVER wrap multi-line rows, cards, or section headers in `<Button>` — use `<Pressable>` so `Button`'s centering/nowrap/height styles never break layouts.
- **Shrink-only ratchet:** `config/ui-primitives-baseline.txt` freezes existing per-file raw control counts and may only shrink, enforced by `bun run check:ui-primitives` (`bun run check` / `make check`) and the `ui-primitives-ratchet` CI workflow (same model as `scripts/check-file-size.mjs`). When migrating or removing raw controls, tighten the baseline with `bun run check:ui-primitives -- --update --write`.

## Go tests and the live database

The local server's database (`ton618` on 127.0.0.1:5438) is the owner's live data. Go tests read only `TON618_TEST_DATABASE_URL`, skip without it, and refuse the live `ton618` database, `config.DefaultDatabaseURL`, and any database name without `test`.

- Run `make test-go` (or `make test`): it creates a throwaway `ton618_test_*` database, runs the suite, and drops it. Scope with `GO_TEST_ARGS='./internal/db/ -run TestX' make test-go`.
- Bringing your own database: name it `ton618_test_*` and set `TON618_TEST_DATABASE_URL=…` inline on the same command line as `go test`. Never rely on an earlier `export`.
- New test helpers get their DSN from `testdb.DSN(t)` (`server/internal/testdb`). Never read `DATABASE_URL` in a test.

## Code size and module naming

Source files (`.go`, `.ts`, `.tsx`, `.mjs`, `.css`) have a **600-line** non-blank, non-comment budget (**1000** for tests), enforced by `bun run check` (`make check`) and the `file-size-ratchet` CI workflow.

- Existing oversized files are grandfathered in `config/file-size-baseline.txt` and may **never grow**; the baseline may only shrink (`bun run check:file-size -- --update --write`).
- Split oversized files along responsibilities instead of bypassing the check. Name new files after the concrete domain concept — never `helpers`, `utils`, `common`, or `misc`. See [CLAUDE.md](CLAUDE.md) for the full conventions.
