# Changelog

All notable changes to ton618 are listed here. Versions follow [semver](https://semver.org/); the
desktop app, the `ton` CLI and `ton618-server` ship in lockstep.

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

### Hosted ton618
- **Production deploy.** ton618 runs hosted at https://ton618.ai-skills.sh (#42).
- **Web sign-in for subscriptions.** Connect Codex with ChatGPT's device-code sign-in, or Claude by
  pasting a `claude setup-token` token, straight from the browser. Tokens are sealed server-side
  and never shown again (#44).

### Models
- **Official catalog.** 28 models, each named once by its maker (`anthropic/…`, `openai/…`,
  `xai/…`, `moonshotai/…`, `zai/…`, `deepseek/…`, `google/…`, `qwen/…`, `minimax/…`), with context
  size and list prices (#44).
- **ton618-gateway.** Official models are served by a standalone gateway on operator-owned supply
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
  parent branch moves (`ton prs stack | restack | land`) (#43).
- **Lark/Feishu parity.** Connect a Lark bot by QR from the bot's Setup page; link Lark users to
  workspace members; group context, topics, `/issue` and `/help`; images and files both ways; a
  typing indicator (#48).
- **Captain-only Lark.** Lark bots bind to captains only; crew reply through the captain's
  conversation (#51).

### Desktop app
- **Packaged builds.** macOS dmg and zip for Apple silicon and Intel, and Linux AppImage and deb
  for x64 and arm64, attached to the GitHub release. The `ton` CLI ships as an npm tarball.

### Fixes and hardening
- Review pass over #43-#50: workspace scoping on target git routes, subscription tokens applied
  only to the owner's turns and removed when a turn ends, fixes to Lark bind links and the typing
  indicator, and restack never rebasing every branch made from trunk (#51).
- Desktop: macOS builds without a Developer ID signature (like this release's) no longer try to
  install updates in the background, which macOS would reject. They check GitHub Releases and
  offer "View release" instead (this release).
