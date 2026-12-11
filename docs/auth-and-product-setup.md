# Auth, Cloudflare (`ton618.ai-skills.sh`), and Platform Magpie Setup

This guide documents how to run TON 618 in full multi-tenant auth mode locally (`make dev-auth`) and in production on `ton618.ai-skills.sh`.

## 1. Local Full Auth Mode (`make dev-auth`)

Local development continues to default to `TON618_AUTH_MODE=local` (`make server`, zero-friction single-user local owner).
To test full multi-provider Sign-In, 6-step Onboarding, Multi-Workspace RBAC, Private Threads, and Billing locally:

```bash
make db-up
make dev-auth
# In another terminal:
make dev-web
```

In `dev-auth` mode:
- **Email 6-digit OTP** works out of the box using `TON618_EMAIL_PROVIDER=dev_log` (the 6-digit login code is printed to server stderr).
- **GitHub Sign-In** works via either:
  1. Platform GitHub App (`ton github-app create` — supports both Sign-In and repo installation tokens), OR
  2. Standalone GitHub OAuth App (`TON618_GITHUB_CLIENT_ID` + `TON618_GITHUB_CLIENT_SECRET`), callback URL:
     - Local: `http://localhost:5178/api/auth/github/callback`
     - Production: `https://ton618.ai-skills.sh/api/auth/github/callback`
- **Settings → Integrations → GitHub** (users connect their account and install the app on the repositories they choose) uses the deployment's own GitHub App when these are set, and the manifest-registered app otherwise (self-hosting, owners/admins only):
  - `TON618_GITHUB_APP_ID`, `TON618_GITHUB_APP_SLUG`, `TON618_GITHUB_APP_CLIENT_ID`, `TON618_GITHUB_APP_CLIENT_SECRET`
  - `TON618_GITHUB_APP_PRIVATE_KEY` (PEM; literal `\n` allowed) or `TON618_GITHUB_APP_PRIVATE_KEY_FILE`
  - `TON618_GITHUB_APP_WEBHOOK_SECRET` (optional): webhook URL `https://<host>/api/webhooks/github`, events *Installation* and *Installation repositories*
  - On the app: callback URL `https://<host>/api/auth/github/callback`, setup URL `https://<host>/api/integrations/github/callback` (enable *Redirect on update*), expiring user tokens on.
- **Google Sign-In** activates automatically when `TON618_GOOGLE_CLIENT_ID` and `TON618_GOOGLE_CLIENT_SECRET` are set, callback URL:
  - Local: `http://localhost:5178/api/auth/google/callback`
  - Production: `https://ton618.ai-skills.sh/api/auth/google/callback`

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
   export TON618_EMAIL_PROVIDER=cf_email
   export TON618_EMAIL_FROM=noreply@ton618.ai-skills.sh
   export TON618_CF_EMAIL_ACCOUNT_ID=587c03d9e8e4bfd3f69f492700086cf7
   export TON618_CF_EMAIL_API_TOKEN="<scoped-email-token>"
   ```
   (Resend `TON618_EMAIL_PROVIDER=resend` + `RESEND_API_KEY` and generic SMTP `TON618_EMAIL_PROVIDER=smtp` are also supported.)

## 3. Platform Official Magpie vs Personal Desktop Relay

- **Platform Official Gateway (`/gateway/official/v1/*`)**:
  - Backed by headless Magpie (`docker compose --profile platform-magpie up -d` or `TON618_OFFICIAL_UPSTREAM_URL` + `TON618_OFFICIAL_UPSTREAM_KEY`).
  - Imports platform Codex / Grok / OpenCode quotas; all calls are metered and billed to workspace credits (`included_model` → `balance`).
- **Personal Local Magpie Relay (`/gateway/r/magpie/v1/*`)**:
  - **Desktop only** (`$0` platform fee, strictly owner-only — never accessible to teammates or other workspaces).
  - Signed-in TON 618 Desktop automatically enrolls via `POST /api/devices/enroll` and streams local `127.0.0.1:3425` Magpie responses over `/ws/nodes` with chunked SSE framing.

## 4. Stripe Billing (Optional)

Without Stripe keys, plan switches and credit top-ups in Settings → Billing and `FundingSheet` run immediately against the Postgres ledger (ideal for local dev/self-hosting). To enable live Stripe Checkout, Billing Portal, and Webhooks:

```bash
export STRIPE_SECRET_KEY="sk_live_..."
export STRIPE_WEBHOOK_SECRET="whsec_..."
# Optional explicit Stripe Price IDs (falls back to inline plan pricing if unset):
# STRIPE_PRICE_LITE_MONTHLY, STRIPE_PRICE_LITE_ANNUAL, STRIPE_PRICE_PRO_MONTHLY, ...
```

Point Stripe webhook events (`checkout.session.completed`, `customer.subscription.deleted`) to `https://ton618.ai-skills.sh/api/webhooks/stripe`.
