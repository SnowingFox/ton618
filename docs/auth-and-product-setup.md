# Auth, Cloudflare (`ton618.ai-skills.sh`), and Platform Magpie Setup

This guide documents how to run Galaxia in full multi-tenant auth mode locally (`make dev-auth`) and in production on `ton618.ai-skills.sh`.

## 1. Local Full Auth Mode (`make dev-auth`)

Local development continues to default to `GALAXIA_AUTH_MODE=local` (`make server`, zero-friction single-user local owner).
To test full multi-provider Sign-In, 6-step Onboarding, Multi-Workspace RBAC, Private Threads, and Billing locally:

```bash
make db-up
make dev-auth
# In another terminal:
make dev-web
```

In `dev-auth` mode:
- **Email 6-digit OTP** works out of the box using `GALAXIA_EMAIL_PROVIDER=dev_log` (the 6-digit login code is printed to server stderr). `make dev-auth` sets `GALAXIA_EMAIL_SIGNIN=on` for that; see "Email sign-in" below.
- **GitHub Sign-In** works via either:
  1. Platform GitHub App (`galaxia github-app create` — supports both Sign-In and repo installation tokens), OR
  2. Standalone GitHub OAuth App (`GALAXIA_GITHUB_CLIENT_ID` + `GALAXIA_GITHUB_CLIENT_SECRET`), callback URL:
     - Local: `http://localhost:5178/api/auth/github/callback`
     - Production: `https://ton618.ai-skills.sh/api/auth/github/callback`
- **Settings → Integrations → GitHub** (users connect their account and install the app on the repositories they choose) uses the deployment's own GitHub App when these are set, and the manifest-registered app otherwise (self-hosting, owners/admins only):
  - `GALAXIA_GITHUB_APP_ID`, `GALAXIA_GITHUB_APP_SLUG`, `GALAXIA_GITHUB_APP_CLIENT_ID`, `GALAXIA_GITHUB_APP_CLIENT_SECRET`
  - `GALAXIA_GITHUB_APP_PRIVATE_KEY` (PEM; literal `\n` allowed) or `GALAXIA_GITHUB_APP_PRIVATE_KEY_FILE`
  - `GALAXIA_GITHUB_APP_WEBHOOK_SECRET` (optional): webhook URL `https://<host>/api/webhooks/github`, events *Installation* and *Installation repositories*
  - On the app: callback URL `https://<host>/api/auth/github/callback`, setup URL `https://<host>/api/integrations/github/callback` (enable *Redirect on update*), expiring user tokens on.
- **Google Sign-In** activates automatically when `GALAXIA_GOOGLE_CLIENT_ID` and `GALAXIA_GOOGLE_CLIENT_SECRET` are set, callback URL:
  - Local: `http://localhost:5178/api/auth/google/callback`
  - Production: `https://ton618.ai-skills.sh/api/auth/google/callback`

### Email sign-in (`GALAXIA_EMAIL_SIGNIN`)

| Value | Email-code sign-in |
| --- | --- |
| `auto` (default) | On with a real mail provider (`cf_email`, `resend`, `smtp`). With the `dev_log` fallback only on a local-auth-mode server that binds loopback and has no public URL (`make server`). |
| `on` | On with a real provider, or with `dev_log` on a loopback developer server (`make dev-auth`, `make dev-mock`). Still refused with `dev_log` on an internet-facing server. |
| `off` | Never. Production runs this way (sign-in is GitHub + Google). |

An internet-facing server is one with `GALAXIA_ENV=production`, a non-loopback `GALAXIA_ADDR`, or
a `GALAXIA_PUBLIC_URL` whose host isn't loopback. When email sign-in is off the server doesn't
build the code service at all: `GET /api/auth/providers` reports `"email": false` and no
`emailProvider`, `POST /api/auth/email/start` and `/verify` answer 404, and no code is generated,
stored or logged. The sign-in page then shows only GitHub and Google. The server logs its
decision at startup (`email sign-in: on|off (...)`).

`dev_log` prints message bodies (and so codes) only on a local development server; anywhere
else it logs that a message was dropped, without its content.

**Account linking.** People who sign in with Google and with GitHub land on the same user when
both providers vouch for the same address: Google's `email_verified`, and GitHub's primary
*verified* address from `/user/emails` (the GitHub App needs the *Email addresses: read*
permission; the standalone OAuth app asks for `user:email`). GitHub's public profile email is
never used to link. A GitHub account without a verified primary address gets its own user with
the `…@users.noreply.github.com` address, and a verified sign-in never takes over an existing
account whose own address was never verified (`/signin?error=email_in_use`).

### Password sign-in, for testing (`GALAXIA_PASSWORD_SIGNIN`)

A testing convenience for a self-hosted server that has no other way to sign several people in
(no GitHub App, Google client or mail provider). It is not a production sign-in method and is off
by default; the hosted server never turns it on.

- `GALAXIA_PASSWORD_SIGNIN=1` mounts `POST /api/auth/password/login` and `/change`, reports
  `"password": true` from `GET /api/auth/providers`, and shows a username + password form on the
  sign-in page, marked *Test sign-in*. Without it the routes answer 404 and the form is hidden.
  Use it with `GALAXIA_AUTH_MODE=jwt` so each person gets their own user and personal workspace.
- `GALAXIA_PASSWORD_ALLOWLIST=alice,bob` (optional) lets only those usernames sign in. Other
  password accounts get the same error as a wrong password.
- There is no sign-up. Accounts are created on the server host, against the server's database:

  ```sh
  galaxia-server password-user create --username alice [--email alice@example.com]   # prints a random password once
  galaxia-server password-user reset --username alice [--password-stdin]               # new password, ends all sessions
  galaxia-server password-user disable --username alice                                # or enable
  galaxia-server password-user list
  ```

  A signed-in user changes their own password under Settings → Account (their other sessions end).
- Passwords are argon2id hashes, compared in constant time. Every failure answers the same
  `incorrect username or password` (unknown user, wrong password, disabled, not on the allowlist).
  A login locks for 15 minutes after 8 failures, and one client address gets 40 attempts per
  15 minutes. The login POST refuses cross-site requests, and the session cookie is HttpOnly,
  SameSite=Lax and Secure behind HTTPS. Passwords are never logged or sent in a URL.

### Developer mock sign-in (`make dev-mock`)

To walk through sign-in, invitations and the 6-step onboarding without real GitHub/Google
accounts, run a **separate** server with developer mock sign-in. The everyday `make server`
(:8618, local auth mode) and `make dev-web` are not affected.

```bash
make db-up
make dev-mock       # jwt server on 127.0.0.1:8628, database ton618_dev (created on first run)
make dev-mock-web   # Vite on :5179 → :8628, without the local-owner secret: you must sign in
```

Open http://127.0.0.1:5179/signin. The page shows a dashed **Developer mock sign-in** section
with preset personas, and the **DEV** pill on the right edge opens the devtool (session, mock
sign-in with custom GitHub/Google/Email users, flow shortcuts such as `/onboarding?step=1..6`,
recent API calls). Personas: `new-github`, `new-google`, `new-email` (not onboarded),
`onboarded-owner` (Free plan, $10 balance), `team-admin` + `team-member` (shared *Mock Team*
workspace), `out-of-credits` (Free, $0) and `invited` (pending invitation to Mock Team).

| Setting | Meaning |
| --- | --- |
| `GALAXIA_DEV_AUTH=1` | Mounts `/api/dev/auth/*` (`personas`, `login`, `reset-onboarding`, `logout-all-mock`, `mock-data`). |
| `DEV_MOCK_ADDR`, `DEV_MOCK_DATABASE_URL`, `DEV_MOCK_WEB_PORT` | Make variables (defaults `127.0.0.1:8628`, `…/ton618_dev`, `5179`); `DATABASE_URL` overrides the database. |
| `GALAXIA_DEV_MOCK=1` | Vite only: proxy to `GALAXIA_API_TARGET` (default `http://127.0.0.1:8628`) without the local secret. |

Mock sign-in is strictly separated from real auth:

- **Startup guard.** With `GALAXIA_DEV_AUTH=1` the server exits (status 2) unless
  `GALAXIA_AUTH_MODE=jwt`, `GALAXIA_ADDR` binds a loopback address, `GALAXIA_PUBLIC_URL` (if set)
  is a loopback URL, `GALAXIA_ENV` is not `production`, and the database is not the live `ton618`
  database. Machines are switched off on this server (its reconciler would otherwise reap the
  live server's containers on the shared Docker daemon).
- **Off means gone.** Without dev auth every `/api/dev/*` path is 404 (and always on the machine
  listener), and the auth resolver rejects mock sessions and mock users' API keys with 401, so a
  database that once held mock data can never be signed into with it.
- **Reserved identities.** Mock users always have an `@mock.galaxia.test` email (`.test` is
  reserved; any requested email is rewritten into it), `users.is_mock`, and only
  `mock_github` / `mock_google` / `mock_email` identities. Migration `020` enforces this in the
  database: a mock user cannot get a real identity or a GitHub link, and no user can move into
  or out of the mock domain. Real GitHub, Google and email sign-in refuse that domain.
- **Own cookie.** Mock sessions use `galaxia_mock_session` (`sessions.is_mock`), which servers
  without dev auth never read; browsers share cookies across ports, so the real
  `galaxia_session` is never overwritten.
- **Visible.** `/api/auth/me` returns `isMock: true`, every response to a mock session carries
  `X-Galaxia-Mock-Session: 1`, and the app shows a **MOCK SESSION** marker.
- **Disposable.** `DELETE /api/dev/auth/mock-data` (devtool → *Clear all mock data*) deletes every
  mock user and the workspaces they own; real rows are never touched.

## 2. Cloudflare DNS & Email Sending (`ton618.ai-skills.sh`)

DNS records provisioned in Cloudflare zone `ai-skills.sh` (`05588cccd9b1b267a6665f1b00f933ac`):
- `AAAA ton618.ai-skills.sh -> 100::` (proxied; point to your origin IP or Cloudflare Tunnel CNAME when deploying)
- `TXT ton618.ai-skills.sh -> "v=spf1 include:_spf.mx.cloudflare.net ~all"`
- `TXT _dmarc.ton618.ai-skills.sh -> "v=DMARC1; p=quarantine; rua=mailto:dmarc@ton618.ai-skills.sh"`

To send live transactional OTP & workspace invite emails from `noreply@ton618.ai-skills.sh` via Cloudflare Email Service:
1. Enable Email Sending for `ton618.ai-skills.sh` in the Cloudflare dashboard (adds DKIM CNAME records).
2. Create a least-privilege Cloudflare API token scoped **only** to `Account → Email Sending → Edit`.
3. Export:
   ```bash
   export GALAXIA_EMAIL_PROVIDER=cf_email
   export GALAXIA_EMAIL_FROM=noreply@ton618.ai-skills.sh
   export GALAXIA_CF_EMAIL_ACCOUNT_ID=587c03d9e8e4bfd3f69f492700086cf7
   export GALAXIA_CF_EMAIL_API_TOKEN="<scoped-email-token>"
   ```
   (Resend `GALAXIA_EMAIL_PROVIDER=resend` + `RESEND_API_KEY` and generic SMTP `GALAXIA_EMAIL_PROVIDER=smtp` are also supported.)

## 3. Platform Official Magpie vs Personal Desktop Relay

- **Platform Official Gateway (`/gateway/official/v1/*`)**:
  - Backed by headless Magpie (`docker compose --profile platform-magpie up -d` or `GALAXIA_OFFICIAL_UPSTREAM_URL` + `GALAXIA_OFFICIAL_UPSTREAM_KEY`).
  - Imports platform Codex / Grok / OpenCode quotas; all calls are metered and billed to workspace credits (`included_model` → `balance`).
  - **Turning Official off (`GALAXIA_OFFICIAL_ROUTES=off`)**, for a server with no Official gateway whose members run only on their own subscriptions, API keys or Magpie. The server stops listing the Official provider and catalog in every models/providers API (`/api/models`, `/api/bootstrap`, `galaxia models`), `/gateway/official/*` returns 404, and Official is refused as a route with `official_unavailable` ("Official models are not offered on this server"): thread, captain, project and preference picks, and turns of older threads still on Official. Inherited Official defaults (project, captain crew config, saved default model, favorites) are dropped, so new threads fall back to the first runnable model. `/api/gateway/status` reports `officialOff: true`, and the web app hides the Official gateway card and the Official API section. Unset (default) keeps Official as before.
- **Personal Local Magpie Relay (`/gateway/r/magpie/v1/*`)**:
  - **Desktop only** (`$0` platform fee, strictly owner-only — never accessible to teammates or other workspaces).
  - Signed-in Galaxia Desktop automatically enrolls via `POST /api/devices/enroll` and streams local `127.0.0.1:3425` Magpie responses over `/ws/nodes` with chunked SSE framing.

## 4. Stripe Billing (Optional)

Without Stripe keys, self-serve checkout grants nothing: `POST /api/billing/checkout/{credits,plan}` returns `503 billing_unavailable` (moving to Free still works) and Settings → Billing / `FundingSheet` show a "Payments aren't set up yet" notice. For local development only, `GALAXIA_BILLING_INSTANT_TOPUP=1` grants immediately; the server ignores it when `GALAXIA_ENV=production`, `GALAXIA_ADDR` binds beyond loopback or `GALAXIA_PUBLIC_URL` is not loopback. Manual grants are operator-only (`/api/admin/billing/*`; jwt mode: `GALAXIA_OFFICIAL_OWNER_USER_ID`). To enable live Stripe Checkout, Billing Portal, and Webhooks:

```bash
export STRIPE_SECRET_KEY="sk_live_..."
export STRIPE_WEBHOOK_SECRET="whsec_..."
# Optional explicit Stripe Price IDs (falls back to inline plan pricing if unset):
# STRIPE_PRICE_LITE_MONTHLY, STRIPE_PRICE_LITE_ANNUAL, STRIPE_PRICE_PRO_MONTHLY, ...
```

Point Stripe webhook events (`checkout.session.completed`, `customer.subscription.deleted`) to `https://ton618.ai-skills.sh/api/webhooks/stripe`.
