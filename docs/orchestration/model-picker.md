# Model picker

## What it owns

The composer's model-selection surface: a trigger showing the active model, effort and fast-mode,
plus a popover (desktop) or sheet (mobile) listing every model the current harness can run, grouped
by favorites, featured, route or provider. It also owns effort clamping, favorites persistence, and the
floating detail card with alternate routes and quota.

## Entry points

- `packages/views/model-picker/model-picker.tsx:46` — `ModelPickerProps`; harness, modelKey, routeId and effort arrive from the composer, callbacks go back up.
- `packages/views/model-picker/model-picker.tsx:134` — `ModelPicker`, the single exported component that builds rows, geometry and both shells.
- `packages/views/model-picker/model-picker.tsx:194` — `harnessModels`, the strict harness filter over `useModels()`.
- `packages/views/model-picker/model-picker.tsx:206` — grouping memo; search flattens to one "Results" group, everything else splits favorites/featured/route-provider plus an `older` tail.
- `packages/views/model-picker/model-picker.tsx:374` — `recomputeDesktopGeometry`, which shifts the popover and decides right-vs-inline placement of the detail card.
- `packages/views/model-picker/model-picker.tsx:554` — `selectEntry`, the only commit path for a model choice, including effort clamp and fast-mode downgrade.
- `packages/views/model-picker/model-picker.tsx:353` — `cardQuota`, the quota match for the previewed model on the current target.
- `packages/views/model-picker/model-picker.tsx:763` — `renderDetailCard`, the desktop right-side and mobile inline detail panel.
- `packages/views/model-picker/model-picker.tsx:580` — `handleSearchKeyDown`, keyboard navigation and left/right effort stepping.
- `packages/core/protocol/models.ts:12` — `ModelCatalogEntry`, the shape every row, card and grouping decision reads from.

## Invariants

- Only models whose `harnesses` include the current harness are listed; there is no fallback to the full catalog (`model-picker.tsx:194`, `models.ts:20`).
- `rowId` is `${groupId}:${entryKey}`, so the same model appearing in Favorites and its provider group highlights independently (`model-picker.tsx:62`).
- `clampEffort` always returns a member of the entry's `efforts`, or the incoming effort when the list is empty; no caller may pass an off-list value onward (`model-picker.tsx:115`).
- Effort and fast-mode changes apply to the active model only: the card calls `selectEntry(cardModel, false)` before reporting a change when the previewed row is not the active one (`model-picker.tsx:554`, `:780`).
- `navRows` is the single ordered source for arrow keys, Enter and highlight lookup; anything rendered in the list must also be reachable through it (`model-picker.tsx:329`).
- Toggling a favorite writes the store first and then persists the whole list through `updatePreferences`, so the store, not local state, is the source of truth (`model-picker.tsx:543`).

## Sharp edges

- Popover/card widths are duplicated as constants (`POPOVER_WIDTH`, `CARD_WIDTH`, `RAIL_WIDTH`) at `model-picker.tsx:100-104` and consumed by hand-rolled viewport math at `:374`; changing CSS width without changing these clips the detail card.
- The close effect resets `search`, highlight, `scrolled` and `activeAnchor` but not `showOlder`, so the "older models" expansion survives reopening (`model-picker.tsx:362-370`).
- Scroll-anchor tracking clears the highlight when the highlighted row leaves view (`model-picker.tsx:480`); restoring it must go through `setHighlightedRowId`, which also writes `highlightRef` used by keyboard nav (`:185`).
- Hover timers (`hoverTimer`, `leaveTimer`) can fire after close; any new async preview state must be cleared in the same close effect (`model-picker.tsx:362`).
- Search matches name, key, provider, routeLabel and badge, but ranking only inspects the name (`searchTier`, `model-picker.tsx:120`), so provider/badge matches land in the unsorted tier 2 tail.
- The trigger falls back to `findModelEntry(allModels, ...)` when the harness filter drops the active model (`model-picker.tsx:612`); the label can therefore show a model the list will not offer.
- `handleSearchKeyDown` bails out while `event.nativeEvent.isComposing`, so arrow keys during IME composition never move the highlight (`model-picker.tsx:580`).
