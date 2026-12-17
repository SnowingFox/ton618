# Changelog

All notable changes to galaxia are listed here. Versions follow [semver](https://semver.org/); the
desktop app, the `galaxia` CLI and `galaxia-server` ship in lockstep.

## v0.3.0 — Galaxia (2026-12-17)

The platform is now **Galaxia** (formerly TON 618). This release renames it wherever you see
it and wherever your setup depends on it. Existing installs keep working:

- **CLI: `galaxia`.** The command is `galaxia` only (no `ton` alias), published on npm as
  [`@galaxiaio/cli`](https://www.npmjs.com/package/@galaxiaio/cli) 0.3.0 (Node.js 20.19+):
  `npm i -g @galaxiaio/cli`. The previous `@ton618io/cli` package is deprecated.
- **Binaries:** `galaxia-server`, `galaxia-daemon`, `galaxia-gateway` (were `ton618-*`).
- **Environment variables:** `GALAXIA_*`. The server, daemon and CLI still read `TON618_*` and
  print one deprecation line; agent turns get both names for this release.
- **Config directory:** `~/.galaxia`. On first start an existing `~/.ton618` is moved there and
  `~/.ton618` becomes a permanent symlink to it, so saved paths, the local secret and existing
  logins keep working.
- **Daemon service:** LaunchAgent `ai.galaxia.daemon`, systemd user unit `galaxia-daemon`.
  `galaxia daemon install` / `start` removes the old unit first, and the desktop adopts either.
- **Desktop:** Galaxia 0.3.0 (`dev.galaxia.desktop`), artifacts `galaxia-desktop-*`. The first
  launch moves the old `TON 618` profile. It registers `galaxia://` links and still accepts
  `ton618://` for this release. Unsigned builds do not auto-update: download the new app.
- **Wire and storage names:** `X-Galaxia-*` headers, `galaxia_*` cookies and `galaxia_*_` token
  prefixes are written; the old `X-Ton618-*` and `ton618_*` names are still accepted, so nobody
  is logged out and existing API keys, sessions and cookies keep working. `localStorage` keys
  `ton618.*` are copied to `galaxia.*` on load, and stacked-PR git config keys keep reading the
  old `ton-parent` / `ton-landed` names.
- **Kept on purpose:** the `ton618.ai-skills.sh` and `docs-ton618.ai-skills.sh` domains, the
  GitHub repository `SnowingFox/ton618`, the logo mark, issue codes (`TON-…`) and the Postgres
  database and user names.

### CLI (new in 0.3.0)

The CLI changes below were staged for the 0.2.2 publish and ship first in 0.3.0:

### New commands
- **`galaxia outcomes`** (`outcome`, `oc`): list and show a captain's outcomes, and from a captain turn
  propose one, record readings, set the target and task plan, ask for a budget, link threads and
  issues, and propose completion with a report. One-time and ongoing goals (#130, #137).
- **`galaxia automations`** (`automation`, `auto`): scheduled runs. List, show, create, update, run or
  test now, enable/disable, delete, and see run history including skipped runs and why. A
  captain's drafts wait for approval (#132).
- **`galaxia wake`**: wake this thread later (`galaxia wake in 2h`, `galaxia wake at 09:00 --tz …`), list and
  cancel pending wake-ups (#132).
- **`galaxia flows`**: every request to a captain as an Actions run: list, show, create, apply, step,
  note, rename, close, events (#74).
- **`galaxia devices add-ssh` / `ssh-key`**: add an SSH host as a key-only device. `galaxia targets discover
  ssh` is gone; SSH hosts are no longer read from `~/.ssh/config` (#127).
- **`galaxia devices setup-key`**: the install line and `galaxia-daemon pair --key …` for a computer
  without a desktop (#107). `galaxia devices approve` takes the code shown on the device (#95).
- `galaxia threads peek` and `galaxia threads related`; `galaxia issues assign`, `status`, `children` and
  `unlink`; `galaxia devices` is the primary noun, `galaxia machines` an alias.

### Fixes
- All-digit flag values (`--captain 54060114`, `--thread 00123456`) keep the exact text you typed
  instead of becoming numbers (#120).
- `--json` keeps exit code 1 when `browser open`/`goto` or `machines checkpoint` fail, and `galaxia github
  login --json` prints the sign-in link to stderr (#120).
- The saved login token is sent only to the server it was saved for; a 401 says which server needs
  `galaxia login` (#111). `galaxia logout` says when the server did not confirm the session ended (#96).
- `galaxia` no longer prints a `localStorage` ExperimentalWarning on Node 25+.
- A proxy's plain-text or HTML error page, or a 2xx that isn't JSON, is reported as an API error
  with a snippet of the body instead of a raw `SyntaxError`; `Retry-After` is kept on 429/503 (#120).
- Bundles the current `@galaxia/core`, including the `newId()` helper that no longer crashes on
  plain-HTTP origins without `crypto.randomUUID` (#133).

## v0.2.1 (2026-12-15)

Devices that stay online, a desktop app that ships its own daemon and server, and a large
security and tenancy pass.

### Devices
- **The device daemon stays running.** `galaxia-daemon pair` installs a background service (a
  LaunchAgent on macOS, a systemd user unit on Linux) and returns once the computer is connected.
  It survives closing the terminal, crashes, logout and reboot, restarts itself on a new binary
  once no agent is running, and has `status`, `start`, `stop`, `restart`, `uninstall` and `logs`
  (#112).
- **Desktop keeps its computer online.** The desktop app runs its device through the same
  service (adopting one the CLI installed), asks "Keep online / Take offline" when you quit, and
  restarts its in-app daemon if it crashes. Signing in no longer adds the computer by itself
  (#112).
- **Packaged apps include galaxia-daemon and galaxia-server.** v0.2.0 desktop builds were missing
  them (#112).
- **Desktop-first Add a device**, one setup state everywhere, and "Found on <device> · Connect"
  for CLI subscriptions: only Magpie is used automatically (#107, #110, #113).
- Personal devices run only for their owner; pairing codes are bound to the person at the
  computer (#95). An offline device shows when it was last seen and how to bring it back (#112).

### Desktop
- **Electron 45**, a narrow preload with sender checks on every IPC call, a CSP, Electron fuses,
  and signed-only auto-update (#103).

### Captains, threads and models
- **Flows:** every request to a captain runs as an Actions run with issue statuses (#74).
- Faithful conversation carry-over between turns (#109); running chats always show they are
  running (#105); rewind puts the prompt back and never replays a steer (#93).
- A model is never launched on a route that can't serve it (#110).
- View-only thread sharing with editors (#84); Add project in every project picker (#104).

### Security and tenancy
- Every by-id route is scoped to the caller's workspace; requests never run on another tenant's
  node, target or gh login; API keys act with the member's role (#79, #82, #83, #91).
- Sign-out revokes sessions, a Sessions list, session rotation (#96); OAuth round trips are bound
  to the browser that started them (#86); provider and MCP secrets are write-only and sealed
  (#88); realtime sockets follow access (#98); inputs to git, ssh and docker are validated (#97).
- Lark: turns run as the linked sender, bind links prove the Lark person (#94, #99).
- Billing: credits are never granted without a verified payment, and self-hosted servers never
  show "Out of credits" (#81, #85).

### Operations
- Prod SSH only through the Cloudflare tunnel (#80), nightly backups with a restore drill and
  unattended security updates (#100, #101).

## v0.2.0 (2026-12-14)

The launch release: a new look, a public site and docs, a hosted instance, and the Official models
on our own gateway.

### New look
- **New logo and UI refresh.** A halftone pixel black-hole mark with a small pixel sprite, a new
  favicon and desktop icon, and a coherence pass over the app shell (#38, #39, #40).
- **Starfield home.** An animated pixel starfield behind the home screen, with pixel black holes
  and nebulae, and a pixel-dither effort slider (#36, #41).
- **Maker icons.** Every model name is led by its maker's icon, in pickers, headers and settings
  (#50).

### Site and docs
- **Product launch.** A new README with screenshots, a Fumadocs docs site
  (docs-ton618.ai-skills.sh), and one domain for the marketing site and the product
  (ton618.ai-skills.sh) (#37).
- **Restyled site.** "Continue in web" CTA, a new home page, and /features with a page per feature
  (#45).
- **Hero animation.** The home hero is an animated full-app Captains mock (#47).
- **Download button.** "Download the desktop app" now links straight to this release's build for
  your Mac (Apple silicon or Intel) (this release).

### Hosted galaxia
- **Production deploy.** galaxia runs hosted at https://ton618.ai-skills.sh (#42).
- **Web sign-in for subscriptions.** Connect Codex with ChatGPT's device-code sign-in, or Claude by
  pasting a `claude setup-token` token, straight from the browser. Tokens are sealed server-side
  and never shown again (#44).

### Models
- **Official catalog.** 28 models, each named once by its maker (`anthropic/…`, `openai/…`,
  `xai/…`, `moonshotai/…`, `zai/…`, `deepseek/…`, `google/…`, `qwen/…`, `minimax/…`), with context
  size and list prices (#44).
- **galaxia-gateway.** Official models are served by a standalone gateway on operator-owned supply
  in a self-hosted Magpie, billed per user from workspace credits (hold first, settle at list
  price). It never uses your own credentials (#49).
- **No connection gating in the model picker.** Every model is selectable. If a route can't run
  (subscription not connected, missing API key, Official unavailable, sign-in rejected), the turn
  fails fast with one clear sentence and a fix button, such as Connect Codex or Add API key
  (#46).
- **Usage page.** Settings › Usage & Quotas shows credits and token usage over time by source
  (#46).

### Captains
- **Stacked diffs.** Captains split work into branch layers, then restack, land, and react when a
  parent branch moves (`galaxia prs stack | restack | land`) (#43).
- **Lark/Feishu parity.** Connect a Lark bot by QR from the bot's Setup page; link Lark users to
  workspace members; group context, topics, `/issue` and `/help`; images and files both ways; a
  typing indicator (#48).
- **Captain-only Lark.** Lark bots bind to captains only; crew reply through the captain's
  conversation (#51).

### Desktop app
- **Packaged builds.** macOS dmg and zip for Apple silicon and Intel, and Linux AppImage and deb
  for x64 and arm64, attached to the GitHub release. The `galaxia` CLI ships as an npm tarball.

### Fixes and hardening
- Review pass over #43-#50: workspace scoping on target git routes, subscription tokens applied
  only to the owner's turns and removed when a turn ends, fixes to Lark bind links and the typing
  indicator, and restack never rebasing every branch made from trunk (#51).
- Desktop: macOS builds without a Developer ID signature (like this release's) no longer try to
  install updates in the background, which macOS would reject. They check GitHub Releases and
  offer "View release" instead (this release).
