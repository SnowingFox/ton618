# TON 618 design system

The spec behind every screen. It is derived from `packages/ui/styles/tokens.css`,
`shadcn-bridge.css`, `base.css`, `motion.css` and the components in
`packages/ui/components/ui/`. When this note and the code disagree, the tokens win;
update this note. Reference screens that already follow it: Settings → General,
Settings → Models (`settings/models/connections-section.tsx`), Usage
(`settings/usage/usage-sections.tsx`), the Home composer and the sidebar.

## Principles

- **Monochrome first.** Paper & graphite in light, obsidian in dark, shadcn-like.
  No new hues and no saturation changes to existing tokens. Cards, pills, icons,
  selection states and plan cards use neutral greys and `foreground` only. Colour
  appears only where it is semantic and already established: `destructive` for
  errors / out of credits, and at most muted `text-success` for a live
  "Connected" status. Brand logos render `mono`.
- **Tokens only.** No raw `bg-white`, `bg-black`, hex, `zinc-*` or `neutral-*`.
  A surface that must stay dark in both themes (sign-in art panel) scopes the
  `dark` class on its root, so every token inside resolves to the dark values.
- **One primary per screen.** `Button variant="default"` (solid ink) is the single
  next step. Everything else is `outline`, `ghost` or a text link.
- **Calm selection.** Selected = tinted hairline + wash + check. Never a heavy
  1–1.5px black border.

## Surfaces & elevation

| Level | Use | Recipe |
| --- | --- | --- |
| 0 Ground | App/page background | `bg-bg` (`--bg`), settings content `bg-background` (`--panel`) |
| 1 Panel | Wizard card, dialog, sheet | `bg-card` / `bg-popover`, `rounded-[var(--radius-panel)]`, `border-[0.5px] border-card-hairline`, `shadow-sheet` |
| 1 Card | Settings card, usage card, plan card | `bg-card`, `rounded-[var(--radius-card)]`, `border-[0.5px] border-card-hairline`, `shadow-card` (`SettingsCard`, `UsageCard`) |
| 2 Group | List/option group *inside* a panel | transparent, `rounded-[var(--radius-card)] border-[0.5px] border-border-2`, rows `divide-y-[0.5px] divide-border-1` |
| 2 Well | Non-interactive info, group headers, footers | `bg-section` (3.8% ink), no border, `rounded-[var(--radius-card)]` |
| 1 Composer | Chat composers, approval and question trays | the card recipe: `border-[0.5px] border-card-hairline shadow-card`, the same focused and at rest |
| Tile | Leading icon / logo frame | `IconTile`: `size-8 rounded-md bg-secondary` (sm `size-7`, lg `size-10 rounded-lg`) |

In-page surfaces are flat: a card edge or a well, never both, and no drop shadow. `shadow-overlay`
and `shadow-sheet` are for things that float (menus, popovers, dialogs, sheets).

Hover on rows: `hover:bg-card-hover/50` or `hover:bg-secondary/35`. Hover on a well: `bg-section`
to `bg-secondary`. Nothing lifts or moves.

Emphasis inside a page (recommended plan): keep the flat card surface and use a `border-ring/40`
hairline, without a shadow; do not invert it to a solid block.

## Borders

- Hairlines are `0.5px`: `border-[0.5px]`, `divide-y-[0.5px]`.
- `border-1` (8%) for dividers and row separators; `border-2` (12%) for control
  and group outlines; `border-3` (16%) for hover and empty radio rings.
- `card-hairline` is transparent in light (the `shadow-card` ring draws the edge)
  and `border-1` in dark.

## States

- **Hover:** border steps up one tier (`border-2 → border-3`) plus a faint wash.
- **Selected (option cards, chips):** `OptionCard` / `optionCardClassName(true)`:
  `border-ring/45 bg-secondary/70` + `SelectionIndicator` (filled check).
- **Segmented choice:** `SegmentedControl` — `bg-secondary` track, active segment
  `bg-card shadow-plate`. Same as `TabsList`.
- **Current item** (current plan): `border-ring/45` hairline + `Pill tone="neutral"`.
- **Focus, controls without a caret** (buttons, select triggers, switches, rows):
  `focus-visible:ring-2 ring-ring/25–40`; never remove it.
- **Focus, text fields** (composers, `Input`, `Textarea`, search boxes, comboboxes): no change. No
  darker border, ring, halo or shadow; the caret shows where typing goes. Errors still use the
  `aria-invalid` ring.
- **Disabled:** `opacity-50/60`, `cursor-not-allowed`; no colour change.

## Radii

`--radius-inner` 2px (meter segments) · `--radius-kbd` 3px (skeleton text) ·
`--radius-button` 6px (`rounded-md`: buttons, inputs, tiles, chips) ·
`--radius-card` 8px (`rounded-lg`: cards, groups, option cards) ·
`--radius-panel` 12px (`rounded-xl`: wizard panels, dialogs). Pills are `rounded-full`.
Nested radius = parent radius minus padding, never larger than the parent.

## Spacing rhythm

4px grid. Rows `px-4 py-3`; compact rows `px-3.5 py-2.5`; cards `p-4`; panels
`p-6` (`sm:p-7`). Stack gaps: 1 (title/description), 2.5–3 (controls), 5 (blocks
within a step), 6 (header / body / footer). Section header to card: `gap-2.5`.

## Controls

Heights come from tokens: `--h-control-xs` 24, `-sm` 28, `-base` 32, `-lg` 44
(coarse pointers bump each). `Button size="lg"` and
`h-[var(--h-control-lg)]` inputs are for auth and full-width hero actions only;
forms inside cards use the default 32px.

## Type scale

`text-micro` 11/15 (meta, pills) · `text-caption` 12/16 (descriptions, row meta) ·
`text-label` 13/18 (row titles, section headers) · `text-body` 14/20 · `text-title-sm` 16 ·
`text-title` 18 · `text-title-lg` 20 (wizard titles) ·
`text-display-sm` 24 (prices, editorial headings). Titles `font-semibold
tracking-[-0.02em]`. Numbers that change are `tabular-nums` (sans); `font-mono` is for
code, paths and keys only. Text colours: `text-foreground` → `muted-foreground-1`
(secondary) → `-2` (descriptions) → `-3` (disabled / placeholders).

## Settings pages

Settled with the owner on 2026-12-29 (TON-622). A new page of settings follows this; `SettingsPage`,
`SettingsSection`, `SettingsCard` and `SettingsRow` already draw it (`SettingsLookProvider value="page"`).
Usage and Billing keep their own cards inside the same frame, in a column of 944px (Billing since TON-633, the owner's wish).

- **Frame.** The list stands where the sidebar is, with its width: back arrow, search, rows of 28px, 16px
  between groups, and the person with their organization at the bottom. One list for everything, no second tab
  bar, no switch that changes the list. Below 768px the list is a page of its own, and each page has a way back.
- **Entries.** One word, no "&", and only with a real page behind it. Groups: your own (no label), Organization,
  System. A page that few people need is a link row on the page it belongs to, not a new entry. An address that
  changes gets a line in `MOVED` (`settings-registry.ts`).
- **Column.** 768px wide with 24px at the sides, 64px above the title. Title 22px medium, with at most two
  actions on its right. 40px between sections; a section title is 14px medium. Tables may use 944px.
- **Rows.** A card with rows of at least 64px: name and at most one short line left, control right. Both lines
  are 13px. Hairlines stop 16px before the edges. A name says what it is ("Logo", "Name"), never "Manage your …".
- **Controls.** A choice is `SelectTrigger variant="quiet"`: text and a chevron, no frame. On or off is a
  `Switch`. Text is a `SavedTextField` of 224px or 128px that saves when it is left or with Enter; there is no
  Save button. Buttons are `size="sm"`, `outline` for the one action of a card and `ghost` for the rest.
- **Text.** A sentence only when the person has to act now, or would lose something. No sentence under a page
  title. An empty list says "No keys yet". What isn't open yet says so in the line of its row, and its button is
  off. A saved change needs no toast: the control shows it.
- **Delete** stands last, under "Danger zone", and asks for the name when it is for everyone.
- **Motion.** Hover 100ms, colour only. A page comes in with `ton-pane-in`. Loading rows have the height of the
  real ones, so nothing jumps, also not when the page changes.

## Pills

One component, `Pill` (`@ton618/ui`), `h-5 px-2 text-micro rounded-full` (`size="sm"`
is `h-4` for inline tags such as `SKILL` / `MCP`).

| Tone | Use |
| --- | --- |
| `neutral` | Meta: "Current", "Recommended", "Save 20%", roles, "Ready", "Not configured" |
| `outline` | Availability / detection: "Desktop only", "Detected", "CLI login", `SKILL` |
| `success` | Hairline + muted success text, only for a live "Connected" status |
| `danger` | Errors and "Out of credits" |

`Badge` stays for legacy shadcn uses; new status labels use `Pill`.

## Card patterns

- **Option card:** `OptionCard` → `p-4`, `IconTile` top-left, `SelectionIndicator`
  top-right, `text-label` title + `text-caption` description. `IconTile` is always
  neutral (`bg-secondary text-foreground`); there are no coloured tiles.
- **List row with icon tile:** `IconTile` + title/description column + trailing
  control or `Pill`. Rows live in a Group (level 2) or a `SettingsCard`.
- **Plan card:** Card (level 1) or Group (inside a panel). Name `text-label
  font-semibold`, price `text-display-sm tabular-nums` + `/mo`, a hairline, then
  label/value rows (`text-caption`, values `font-medium text-foreground`) with
  compact figures (`30k`, `128 GB`) so nothing wraps. One CTA at the bottom.
  Recommended plan: `Pill tone="neutral"` and `border-ring/40`, no shadow; its CTA
  is the only `default` button on the screen.
- **Callout:** Well (`bg-section`) with a muted leading icon, `text-caption` copy
  and an optional `outline size="xs"` action.

- **Embedded third-party UI** (`views/ads/answer-ad-card.tsx`): a well with `px-3.5 py-2.5`. Meta
  line (14px icon, name, required label) in `text-caption` / `text-micro` `muted-foreground-1`,
  title `text-label font-medium`, text `text-caption`, and one `outline size="sm"` Button on the
  right. Turn off the provider's own colours, borders, shadows and hover motion.

## Errors

Two looks, by what the error is about (owner, 2026-12-23, 2026-12-27 and 2026-12-29):

- **What stopped a turn: the error card**, `ErrorCard` from `@ton618/ui`, drawn by `turn-error-card.tsx`. Card surface,
  8px corners, a 0.5px border, no wash, no shadow and no coloured text: a 14px icon carries the severity (`error`: something
  broke, `warning`: a limit or a refusal, `neutral`: the person has to choose). The title says what happened, one or two
  muted lines say what helps, then one outline action and at most two quiet ones. The provider's own words go into
  `details`, whole. Retry stands in the card, never below it.
- **Everything around a turn: the quiet notice strip**, `Notice` from `@ton618/ui`. Cloud and sandboxes (couldn't
  start, a limit, waiting, ended, not saved) and blocked permissions; in the transcript, the panel and the sandbox details.
  A flat `bg-section` well (`rounded-[var(--radius-card)]`, no shadow or loud border),
  a subtle 14px status icon, one short sentence and at most one compact `outline size="xs"` `NoticeAction` button. What asks
  for nothing goes into `hint`, a tooltip on the sentence with an "i" on a touch screen. What somebody
  can lose stays in the sentence. `form="block"` stands in for a panel that couldn't
  load. `tone="error"` only when something broke; limits, waiting and paused are `neutral`.

Fields and pages in Settings keep their own errors. A provider that only asks to wait a minute or longer is no error: the
turn goes on by itself, so it is the quiet line with the time and Stop (`model-wait-line.tsx`).

For the error card:

- Do: add a new kind in `server/internal/turnerror`, which reads the provider's status and error type before its text, and its
  words and actions in `turnErrorCopy` (`turn-error-model.ts`).
- Do: for credits and spending caps, in Cloud too, say who can help and when it goes on by itself (`money-stop-copy.ts`).
  Never an amount: whoever may open the thread reads it. "Add credits" and "Raise the cap" are only for owners and admins.
- Don't: guess a cause. `unknown` shows the message and Retry.
- Don't: offer what can't work there. Retry waits until another model is picked where the same one fails again, and Compact
  is only for Claude Code.
- Don't: send the message again by itself. "Use a different model" only opens the picker.

For the quiet line:

- Do: one event, one line. A turn that never started has no second line about its setup.
- Do: put the action that sends the turn again into the line (`turn-notices.tsx`), and no Retry below.
- Don't: a line for what needs nobody. A sandbox that sleeps has none until three days before its date.
- Do: put the request id, the code and a raw message into `details`. They open in place and are
  copied together.
- Do: add a new Cloud code to `packages/views/thread/cloud-problem.ts`, the one table of codes and
  sentences.
- Don't: build a title from a code, show an id in the sentence, or offer two actions.

## Progress

Multi-step flows show progress inside the panel header: "Step N of M · Name" on
the left, M thin segments (`h-1 rounded-full`, done `bg-foreground/45`, current
`bg-foreground`, todo `bg-border-2`) on the right. Never a floating pill.

## Backdrops

Bare routes (sign-in, onboarding, invitations, CLI auth) sit on `bg-bg` with
`BayerDitherCanvas` at `text-foreground/[0.045]` and a radial mask that keeps the
centre clear, so content leads.

## Right pane, trees & motion

- **Tab strip** (`workspace-panel/panel-tab.tsx`): a tab is as wide as its icon and name, at most
  240px, `12.5px` in one weight, so choosing it moves nothing. Active and hovered tabs have the
  `bg-secondary` fill. The × lies over the end of the name, which fades under it. The strip
  scrolls with fades and only as far as the chosen tab needs.
- **What gets a tab:** every file, its changes, a Drive file, a thread and a browser page, each
  once. A file opens in the one italic tab that the next file replaces, until a double click, a
  drag or "Keep open" keeps it. Closing goes to the neighbour. Rules: `panel-tab-moves.ts`.
- **One tree for files** (`packages/views/files/file-tree.tsx`): Files, Drive and every place that
  picks a folder use it. `28px` rows (`38px` on phones), `14px` icons, `16px` steps with a `1px`
  guide line, folders first, muted size and time at the end. Only the rows in view are drawn.
  What can be done with a row is in its menu (right click, long press or ⋯ on hover); a name is
  typed in its row. A wide panel (`620px`) shows the tree beside the open file.
- **One row above a document** (`files/document-header.tsx`): `36px`, the path as a trail, quiet
  icon actions, the rest behind ⋯.
- **Page behind +:** the tools in one row, always in the same place, then Recent, then More.
- **Inline search & status pills:** keep search rows borderless (`Search files` + quiet `⌘P`
  or `/` keycap) with no focus ring or shadow; show runtime context in a quiet hairline pill
  (`border-[0.5px] border-border-2 bg-card` with a crisp `6px` status dot).
- **Calm motion & tree skeletons:** hover, popover, and disclosure transitions stay short and
  quiet (`120–180ms` ease-out, none under reduced motion). Async trees load with indented
  vertical-guide shimmer skeletons (small rounded icon dot + pill bar) matching the final rows.
  Always keep TON 618's theme tokens and established screens intact.

## Dark mode

Everything above resolves from tokens, so no `dark:` overrides are needed. Check:
wells and washes use alpha tokens (`secondary`, `section`) not fixed greys; logos
use `mono` or `currentColor`; the always-dark art panel uses the scoped `dark` class.
Never add `sky-*`, `violet-*`, `emerald-*`, `amber-*`, `teal-*` or similar utilities.

## Loading & motion

Follow `CLAUDE.md`: skeletons with the final footprint (`Skeleton`), `DotGridLoader` +
`ton-shimmer` for in-progress text, no ring spinners. Transitions are 150–200ms on
colour/border/shadow only (`--ease-out`); dialogs use `--dialog-enter-*`. Respect
`prefers-reduced-motion`.
