# docs-site — `apps/site`

## What it owns
The public Next.js 16 marketing page for TON 618: one statically composed landing page
(hero, products, captains, workflow, models, run-anywhere, pricing, closing) that is the
project's shop window. It owns nothing at runtime and calls no API; every claim, number and
mock window on it is hand-written JSX. It shares the app's design tokens, icons and a few
widgets with `packages/ui` by importing TypeScript source, not built packages.

## Entry points
- `apps/site/app/page.tsx:12` — the whole page; section order here is the marketing narrative.
- `apps/site/app/layout.tsx:8` — self-hosted Inter + Geist Mono from `packages/ui/assets/fonts`, dark-only `<html>` at `:41`.
- `apps/site/lib/site.ts:5` — `NAV_LINKS` anchors and the GitHub/releases/docs URLs used by header, hero and footer.
- `apps/site/components/site/site-header.tsx:21` — scroll listener drives the sticky blur; mobile nav is a `Sheet`.
- `apps/site/components/site/primitives.tsx:63` — `SectionHeader`/`Panel`/`Inset`; every section is built from these, so edits here move the whole page.
- `apps/site/components/site/hero.tsx:34` — hero copy, CTA pair and the "works with" logo strip.
- `apps/site/components/site/product-window.tsx:320` — the mock app window, including a seeded `LiveDuration` at 127s.
- `apps/site/components/site/workflow.tsx:27` — tabbed feature section (the `#features` anchor); tab state is local, content is a `TABS` literal at `:9`.
- `apps/site/components/site/closing.tsx:127` — footer columns and changelog; the last place stale links and dates show up.
- `apps/site/next.config.ts:6` — `transpilePackages: ["@ton618/ui"]` is what makes source imports from the workspace compile.

## Invariants
- Any `@ton618/ui` file whose classes render must be listed in the `@source` block in `app/globals.css` (`:6`–`:8`); Tailwind never scans the package on its own.
- Section ids must stay in sync with `NAV_LINKS`; the anchors are plain `#id` links with no router fallback.
- Live numbers stay in fixed-width tabular slots (`LiveDuration`, `tabular-nums` at `product-window.tsx:175`) so the page never jitters, matching the root CLAUDE.md rule.
- Dark only. Colours come from the tokens in `app/globals.css`; raw `oklch()` literals are confined to gradient and mock-UI decoration.
- Components are server components unless they need state or an effect; "use client" is opt-in per file.
- Content is code: no CMS, no markdown source. Copy edits are JSX edits reviewed with the diff.
- Section spacing rhythm (`pt-28 sm:pt-36` on every section) and the 1200px container are the shared layout contract; a section that deviates reads as a different site.
- Imports stay under `@/` (tsconfig `paths`) or the workspace packages; there is no deep relative-escape convention and no path aliasing beyond `@/*`.
- Nothing on the page fetches at runtime, so the page must build and render with no server or database present.

## Sharp edges
- The `@source` list is exhaustive, not a glob (`app/globals.css:6`–`:8`): dropping in a new shared widget renders it unstyled with no error.
- Anchor ids live in eight different components (`products.tsx:20`, `workflow.tsx:29`) while `NAV_LINKS` lives in `lib/site.ts:5`; renaming either silently kills a nav link and no test covers it.
- `LiveDuration` returns early under `prefers-reduced-motion` (`live-duration.tsx:20`), so the mock window shows a frozen duration for those users — intended, but it makes the "live" claim motion-only.
- Product facts are duplicated by hand: prices at `pricing.tsx:13` and fleet stats at `captains.tsx:139` will drift from the app and from each other.
- `cn` is the published `cn` package (`lib/utils.ts:1`), not `clsx` + `tailwind-merge`; pasted shadcn snippets that assume the usual util may behave differently.
- The changelog in `closing.tsx:9` is a hand-kept date list; nothing regenerates it from git, so it goes stale silently.
- `typecheck` is `next typegen && tsc --noEmit` (`package.json:10`); bare `tsc` misses generated route types, and Next 16's conventions differ from older docs — read `node_modules/next/dist/docs/` per `apps/site/AGENTS.md`.
