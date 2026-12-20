# Ubuntu 24.04 Sandbox Template (`ton618-agent`)

Default full-stack sandbox template for `ton618` cloud threads — works on both
**bare-metal KVM / Firecracker** ([`../../bare-metal/`](../../bare-metal/)) and
the **non-KVM Docker fallback** ([`../../e2bd/`](../../e2bd/)).

## What Is Included

- **OS & User:** Ubuntu 24.04 LTS, `user` (uid `1000`, passwordless sudo), `/workspace`
- **Default Shell:** `/usr/bin/zsh` with clean, fast [`zshrc`](./zshrc) (git branch prompt, completion, history, xterm-256color bindings) and shared [`ton618-env.sh`](./ton618-env.sh)
- **Toolchains:** Node 24 (`pnpm`, `yarn`, `bun`), Python 3.12 (`uv`, `ruff`), Go 1.26, Rust (`rustup`, `cargo`, `clippy`, `rustfmt`), OpenJDK 21, Docker CLI, `gh`, `psql`, `mysql`, `redis-cli`, `sqlite3`, `ffmpeg`, LibreOffice
- **Agent CLIs:** `claude`, `codex`, `opencode` installed globally in `/usr/local/bin`
- **Browser:** Google Chrome (amd64) or Playwright Chromium (arm64) wrapped by [`google-chrome-wrapper`](./google-chrome-wrapper) (`--no-sandbox`, `--disable-dev-shm-usage`)
- **On-Demand Remote Desktop:** XFCE4 + TigerVNC (`127.0.0.1:5900`) + `websockify`/noVNC (`0.0.0.0:6080`) launched **only on demand** via [`ton618-desktop`](./ton618-desktop) (zero overhead at boot)

## Building for Bare-Metal KVM (E2B Embed / Firecracker)

E2B Embed injects its own Firecracker `envd` binary (`/fc-envd/envd`) during
template build, so build the `base` stage and publish it via the E2B SDK / CLI:

```bash
# On the bare-metal Linux host (or CI builder with outbound HTTPS):
cd sandbox/templates/ubuntu-24-04
docker build --target base -t ton618/sandbox-ubuntu-24-04:base .
```

Then register/build it in E2B Embed under alias `ton618-agent` (see
`sandbox/e2b-runtime/embed/docs/REFERENCE.md` -> *Building templates*).

## Building for Docker Fallback (`sandbox/e2bd`)

1. Build the patched static Linux `envd` binary from our vendored
   `sandbox/e2b-runtime/packages/envd/` (applies [`envd-docker.patch`](./envd-docker.patch)
   in a temp directory so `sandbox/e2b-runtime/` stays clean):

   ```bash
   ./sandbox/templates/ubuntu-24-04/build-envd.sh --arch amd64
   ```

2. Build the Docker template image on the Linux sandbox host:

   ```bash
   cd sandbox/templates/ubuntu-24-04
   docker build -t e2b-template/ubuntu-24-04:latest .
   ```

3. Point `/etc/e2bd/templates.json` (`base`, `ton618-agent`, `ubuntu-24-04`) at
   `e2b-template/ubuntu-24-04:latest` (`e2bd` reloads `templates.json` live).

## Mirror & Version Build Arguments

Every upstream download URL defaults to public endpoints and can be overridden
for regional mirrors or version bumps:

| Build Arg | Public Default |
|---|---|
| `APT_MIRROR` | `http://archive.ubuntu.com` |
| `KEEP_APT_MIRROR` | `0` (`0` restores Ubuntu default sources after build) |
| `NODE_DIST` / `NODE_VERSION` | `https://nodejs.org/dist` / `24.24.0` |
| `NPM_REGISTRY` | `https://registry.npmjs.org` |
| `NPM_BUILD_REGISTRY` | *(empty -> `NPM_REGISTRY`)* |
| `NPM_RUNTIME_REGISTRY` | *(empty -> `NPM_REGISTRY`)* |
| `YARN_UNSAFE_HTTP_WHITELIST` | *(empty; set host IP only if using a plain-HTTP relay)* |
| `PIP_INDEX` | `https://pypi.org/simple` |
| `GO_DIST` / `GO_VERSION` | `https://go.dev/dl` / `1.26.12` |
| `RUSTUP_DIST_SERVER` / `RUSTUP_UPDATE_ROOT` | `https://static.rust-lang.org` / `.../rustup` |
| `BUN_INSTALL_URL` | `https://bun.sh/install` |
| `CHROME_DEB_URL` | `https://dl.google.com/linux/direct/google-chrome-stable_current_amd64.deb` |
| `CLAUDE_CODE_VERSION` / `CODEX_VERSION` / `OPENCODE_VERSION` | `2.1.352` / `0.179.0` / `1.19.5` |
| `GIT_GITHUB_PROXY` | *(empty = direct)* |

## Smoke Test

Run [`template_smoke.py`](./template_smoke.py) against any E2B-compatible
endpoint (KVM Embed or `e2bd`) to verify OS, `zsh` default shell, `.zshrc`,
full toolchain, headless Chrome, `envd` PTY, on-demand desktop start/stop,
`403` guard without `e2b-traffic-access-token`, and WebSocket RFB handshake:

```bash
python3 -m venv .venv && .venv/bin/pip install e2b
E2B_API_KEY="e2b_..." \
E2B_API_URL="http://127.0.0.1:3000" \
E2B_SANDBOX_URL="http://127.0.0.1:3002" \
TEMPLATE="ton618-agent" \
  .venv/bin/python sandbox/templates/ubuntu-24-04/template_smoke.py
```
