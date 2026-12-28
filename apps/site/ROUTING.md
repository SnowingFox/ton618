# One domain: landing, app and server on ton618.ai-skills.sh

`apps/site` is the single front end on `ton618.ai-skills.sh`. It serves the marketing pages
and mounts the product as a component, so the site and the app share one origin, one
session cookie and one sign-in. The docs stay on their own domain.

It works like multica (`apps/web` with `app/(landing)` and the product in one Next app),
with one difference: the product is the existing React app (`packages/views`) mounted
client-side. It isn't rewritten as Next pages.

## Route table

| Path | Owner | How |
|---|---|---|
| `/` | site | `app/(landing)/page.tsx`, static, SEO metadata |
| `/features` | site | `app/(landing)/features/page.tsx`, static |
| `/features/threads`, `/features/captains`, `/features/machines` | site | `app/(landing)/features/[slug]/page.tsx`, static (`FEATURE_PAGES` in `lib/site.ts`) |
| `/icon.svg`, `/_next/*` | site | Next assets |
| `/docs`, `/docs/*` | docs | 308 to `DOCS_URL` (default `https://docs-ton618.ai-skills.sh`), path kept |
| `/api/*` | server | ton618-server REST API (auth, sign-in callbacks, webhooks included) |
| `/ws/*` | server | WebSockets: `/ws/events`, `/ws/threads/{id}`, `/ws/nodes`, `/ws/browser-host` |
| `/gateway`, `/gateway/*` | server | model gateway and relay |
| `/sandbox-preview`, `/sandbox-preview/*` | server | isolated sandbox previews (`Content-Security-Policy: sandbox ...`, opaque origin) |
| `/install.sh`, `/downloads`, `/downloads/*` | server, through the site | daemon installer, daemon and desktop builds. The tunnel sends them to the site, which streams them from ton618-server where `TON618_FILES_SERVER_URL` is set (below). Unset: `/install.sh` is `public/install.sh`, `/downloads` is the app's |
| `/previews/:id` | app | authenticated app-origin Wake page for sleeping previews (owner-only Wake) |
| `/?ls=<secret>` | server | local-mode login link only (sets `ton618_ls`, 303s back to `/`) |
| `/privacy` | site | `app/(landing)/privacy/page.tsx`: what is sent for an ad and for Cloud (English and Chinese). It asks the server (`cloudCopies` in `/api/health`) and names the copies of sandbox files only where there are some |
| `/terms` | site | `app/(landing)/terms/page.tsx`, static: what Cloud may not be used for (English and Chinese) |
| `/ads/answer`, `/ads/answer/seen` | site | POST from the app only: the real ad above the message box and its view report (`packages/core/ads`); "off" unless `GRAVITY_ADS_LIVE=1` and a key |
| anything else | app | `app/(app)/[...slug]`: client-only `Ton618WebApp` (react-router) |

The app's own paths are unchanged:

- `/new`, `/threads`, `/threads/:id`, `/captains[/:id]`, `/workstreams[/:id]` (legacy `/bots[/:id]` redirects)
- `/captains/connectors`, `/captains/outcomes[/:ref]`, `/captains/automations`, `/automations[/:id]`
- `/fleet`, `/issues`, `/projects[/:id]`, `/devices` (legacy `/machines[/:id]` and `/devboxes` redirect)
- `/settings/*`, `/admin/*`
- `/signin`, `/cli-auth`, `/invitations`, `/onboarding`

The landing pages and the app are two route groups with their own root layouts:

- `app/(landing)`: site CSS and theme.
- `app/(app)`: the app's CSS and its pre-paint appearance script.

Moving between the two groups is a full page load. Navigation inside the app stays client-side.

## Tunnel ingress (production)

Send these prefixes on `ton618.ai-skills.sh` straight to ton618-server, and everything else
to the site (`next start`):

```
/api              (and /api/*)
/ws/              (WebSocket upgrades: /ws/events, /ws/threads/*, /ws/nodes, /ws/browser-host)
/gateway          (and /gateway/*)
/sandbox-preview  (and /sandbox-preview/* — MUST route directly to ton618-server before Next.js)
```

Example `cloudflared` config (see also `deploy/lighthouse/cloudflared-ingress.example.yml`):

```yaml
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/(api|ws|gateway|sandbox-preview)(/|$)
    service: http://127.0.0.1:8618
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:5190
  - hostname: docs-ton618.ai-skills.sh
    service: http://127.0.0.1:5191
  - service: http_status:404
```

`/install.sh` and `/downloads/*` need no rule of their own: they go to the site, and the site passes
them on.

### `/install.sh` and `/downloads/*`

Set `TON618_FILES_SERVER_URL` to ton618-server on the same host (`http://127.0.0.1:8000` on Lighthouse) and
restart the site. It is read when the site starts, so no new build is needed.

- `proxy.ts` checks the path, puts it into an internal header and drops that header from everybody else's
  requests. A rule in `next.config.ts` (before the files in `public/`) leads to `pages/api/server-files.ts`,
  which asks the server (`packages/core/downloads/server-files.ts`).
- Only plain file names under `/downloads/` get through. The server gets the path, the range and the
  "changed since" headers. No cookie, no sign-in, no address of the caller and no query.
- Files are streamed with the server's length and type. HEAD and ranges work. Everything is
  `no-store, no-transform`: a daemon keeps its file name across releases, so a kept copy would not fit the
  new checksums.
- A missing file is a 404 and a server that is away a 503, both as plain text. Never a page:
  `install.sh` would save it as the program.
- Not a plain rewrite: Next would turn `/downloads/%2e%2e/api/…` into `/api/…` on the server.

Test it with a build: `cd apps/site && bun run build`, then `bun test ./scripts/site-downloads.test.mjs`.

On the server, set `TON618_PUBLIC_URL=https://ton618.ai-skills.sh`. That makes it:

- name this host in `/install.sh` and in the download addresses it gives to daemons,
- build OAuth callback URLs on this host,
- accept this origin for CORS, CSRF and WebSocket checks.

`make dev-auth` already allows this origin.

The local-mode login link (`/?ls=`) only matters for a local-mode server. A public jwt-mode
server never uses it, so it doesn't need its own ingress rule.

## Auth

There is one cookie per origin. The server sets `ton618_session` (or, in local mode,
`ton618_ls`) on `ton618.ai-skills.sh`, and every request from the landing pages and the app
carries it.

- **App:** `AuthGate` in `packages/views/settings/auth-gate.tsx` asks `GET /api/auth/me` on
  load. A 401 sends you to `/signin?return=…`, the app's own sign-in page on the same origin.
- **Landing header:** asks the same endpoint (`components/site/session.tsx`).
  - 200 (signed in): the primary button is **Open app** and links to `/new`.
  - 401 (signed out): **Sign in** plus **Continue in web**, both linking to
    `/signin?return=/new`.
  - While the check runs, both slots keep their size.
- **Hero and CTA:** **Download the desktop app** (the macOS dmg the server names in `GET /api/desktop/download`, see
  `lib/site.ts`, Apple silicon or Intel by client hints; other platforms get
  `/releases/latest`) next to **Continue in web**,
  which links to `/new` when signed in and `/signin?return=/new` otherwise. The label never
  changes, only the link.
- **Docs:** public, no auth. They link back to the app at `https://ton618.ai-skills.sh/new`.

## API and WebSocket URLs

The browser platform adapter (`packages/core/platform/web/platform.ts`) uses the page origin
for `/api` and `ws(s)://<host>/ws` unless a base URL is passed. The site never passes one,
so all calls are same-origin.

- To target another server anyway, set `NEXT_PUBLIC_API_BASE_URL` / `NEXT_PUBLIC_WS_BASE_URL`
  (the Vite host still reads `VITE_API_BASE_URL` / `VITE_WS_BASE_URL`).

## Env

| Variable | Default | Used for |
|---|---|---|
| `DOCS_URL` | `http://localhost:5191` in `next dev`, else `https://docs-ton618.ai-skills.sh` | `/docs` redirect, every docs link |
| `TON618_SERVER_URL` | `http://127.0.0.1:8618` in `next dev`, unset in production | Next proxies `/api`, `/ws`, `/gateway` to it when set |
| `TON618_FILES_SERVER_URL` | unset | run time: ton618-server for `/install.sh` and `/downloads/*` |
| `NEXT_PUBLIC_ADS_LIVE` | unset (off) | build time: `1` lets the app ask `/ads/answer` for a real ad |
| `GRAVITY_ADS_LIVE`, `GRAVITY_API_KEY` | unset (off) | run time, server only, read on every request: real ads need both |
| `TON618_INTERNAL_SERVER_URL` | unset | run time: where `/ads/answer` and `/privacy` reach ton618-server |
| `NEXT_PUBLIC_ADS_SAMPLE` | unset (off) | build time: `1` shows the built-in sample ad above the message box after an answer finishes. It sends and loads nothing |
| `TON618_DEV_MOCK` | off | dev: don't inject the local-owner secret (sign in like production) |
| `TON618_LOCAL_SECRET_FILE` | `~/.ton618/local-secret` | dev: the secret the proxy adds for a local-mode server |

## Dev

`next dev` sits in front of the Go server the way the Vite host does:

- **Rewrites:** `/api`, `/ws` and `/gateway` are proxied to `TON618_SERVER_URL`. Next proxies
  WebSocket upgrades on external rewrites.
- **Local secret:** `proxy.ts` adds the local-owner secret for a local-mode server, so
  `make dev-web` and the site share one local session. In production this bridge does nothing.

```sh
make server                                   # :8618 (or make dev-mock for sign-in)
cd apps/docs && bun run dev                   # :5191
cd apps/site && bun run dev                   # :5190, landing + app + API on one origin
# against the mock sign-in server instead:
TON618_SERVER_URL=http://127.0.0.1:8628 TON618_DEV_MOCK=1 bun run dev
```

With a jwt-mode server, add the site's origin to `TON618_ALLOWED_ORIGINS`. For example,
`make dev-mock` allows `:5179` by default, so add `http://localhost:5190` to it.

`apps/web` (Vite, used by the desktop dev loop) is unchanged in behaviour. It and the site
mount the same `Ton618WebApp` from `@ton618/views`.
