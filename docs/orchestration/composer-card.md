# composer-card

The message composer: a transparent `<textarea>` over a token-highlighting backdrop, a slash/@
autocomplete menu, attachment staging, and a toolbar that picks harness, model, effort and mode.
`composer-logic.ts` holds the pure half — text goes in, a submit/steer/btw/slash decision and
highlight spans come out — so both the card and sent transcript bubbles share one tokenizer.

## What it owns

`packages/views/composer/composer-card.tsx` renders the card and owns imperatively only what React
cannot express: caret tracking, textarea auto-grow, drag depth, menu index and the image lightbox.
`packages/views/composer/composer-logic.ts` owns every rule that is testable without a DOM — slash
parsing, skill matching, `/plan` and `/btw` prefixes, and what Enter should do. The card never
parses text itself; it asks the logic module and renders the answer.

## Entry points

- [composer-card.tsx:140](packages/views/composer/composer-card.tsx:140) — `ComposerCard`, the exported component.
- [composer-card.tsx:73](packages/views/composer/composer-card.tsx:73) — `ComposerCardProps`; `draftKey` vs `value` picks store-owned or controlled draft.
- [composer-card.tsx:628](packages/views/composer/composer-card.tsx:628) — `submitAction` memo, the one place live text becomes an action.
- [composer-card.tsx:674](packages/views/composer/composer-card.tsx:674) — `handleKeyDown`; maps Enter / Mod+Enter onto that action per `enterToSend`.
- [composer-card.tsx:482](packages/views/composer/composer-card.tsx:482) — `handlePaste` and `handleDrop` (515) feed `processAttachmentFiles`.
- [composer-logic.ts:356](packages/views/composer/composer-logic.ts:356) — `resolveComposerSubmitAction`, the submit decision tree.
- [composer-logic.ts:331](packages/views/composer/composer-logic.ts:331) — `resolveComposerPrimaryControl`, the stop-vs-send button rule.
- [composer-logic.ts:179](packages/views/composer/composer-logic.ts:179) — `tokenizeComposerText`, the shared highlighter.

## Invariants

- The backdrop and `<textarea>` must render the identical string; segments preserve offsets byte-for-byte
  so highlighting aligns (`composer-logic.ts:179`).
- `/plan` only counts at the head of the text and only when followed by whitespace or end of input; the
  same holds for `/btw` (`composer-logic.ts:72`).
- Slash autocomplete must not fire inside URLs or Unix paths, nor when the caret sits mid-word
  (`composer-logic.ts:117`).
- Enter while streaming steers the live turn, it never cancels it and never submits a second turn
  (`composer-card.tsx:660`).
- A selected harness must be able to run the selected model; an incompatible persisted model is swapped
  once per harness signature (`composer-card.tsx:331`).

## Sharp edges

- `SLASH_WORD_RE` is a module-level `/g` regex; any new call site that forgets to reset `lastIndex`
  silently drops matches (`composer-logic.ts:222`).
- The plan-mode sync effect skips the first render after a thread switch on purpose; removing that guard
  rewrites drafts when navigating between threads (`composer-card.tsx:357`).
- Auto-grow caps the textarea at 240px and snapshots scrollbar gutter; changing the cap or the empty-value
  branch breaks backdrop scroll sync (`composer-card.tsx:381`).
- Drag handling is ref-counted via `dragDepthRef`; a missing decrement on one child leaves the drop zone
  stuck highlighted (`composer-card.tsx:496`).
- Toolbar children are `React.memo`'d so typing does not re-render them; adding a new prop that changes per
  keystroke reintroduces the per-keystroke cost (`composer-card.tsx:122`).
