# Ubuntu 24.04 default sandbox template for ton618:
#   - Ubuntu 24.04 LTS, user `user` (uid 1000, default shell /usr/bin/zsh with ~/.zshrc),
#     passwordless sudo, /workspace
#   - Full toolchain: Node 24/pnpm/yarn/bun, Python 3.12/uv/ruff, Go 1.26, Rust/clippy/rustfmt,
#     OpenJDK 21, Docker CLI, gh, psql/mysql/redis-cli/sqlite3, ffmpeg, LibreOffice
#   - Google Chrome (amd64) or Chromium (arm64) + Playwright shared library deps
#   - On-demand XFCE4 + TigerVNC + websockify/noVNC desktop stack (/usr/local/bin/ton618-desktop)
#   - claude / codex / opencode CLIs (desktop is NOT started at boot)
#   - `ton` CLI fallback (/opt/ton618/cli/cli.js, /usr/local/bin/ton): the repo bundle from
#     `make sandbox-template-cli` (ton-cli/cli.js), else @ton618io/cli@${TON_CLI_NPM_VERSION}.
#     The server syncs its own bundle to $HOME/.ton618 at turn start, which wins on PATH.
#
# Build targets (run `make sandbox-template-cli` in the repo root first to bake the current CLI):
#   - Firecracker / E2B Embed (E2B injects its own /fc-envd/envd):
#       docker build --target base -t ton618/sandbox-ubuntu-24-04:base .
#   - Docker fallback (sandbox/e2bd — run ./build-envd.sh first to produce ./envd):
#       ./build-envd.sh && docker build -t e2b-template/ubuntu-24-04:latest .
#
# All upstream download URLs default to public endpoints and can be overridden via --build-arg.
FROM ubuntu:24.04 AS base

ARG APT_MIRROR=http://archive.ubuntu.com
ARG KEEP_APT_MIRROR=0
ARG NODE_DIST=https://nodejs.org/dist
ARG NODE_VERSION=24.24.0
ARG NPM_REGISTRY=https://registry.npmjs.org
ARG NPM_BUILD_REGISTRY=
# Optional npm registry used inside running sandboxes; empty = NPM_REGISTRY (public npm).
ARG NPM_RUNTIME_REGISTRY=
# Optional host allowlist for Yarn when NPM_RUNTIME_REGISTRY uses plain HTTP on a local relay.
ARG YARN_UNSAFE_HTTP_WHITELIST=
ARG PIP_INDEX=https://pypi.org/simple
ARG GO_DIST=https://go.dev/dl
ARG GO_VERSION=1.26.12
ARG RUSTUP_DIST_SERVER=https://static.rust-lang.org
ARG RUSTUP_UPDATE_ROOT=https://static.rust-lang.org/rustup
ARG RUSTUP_INIT_URL=https://sh.rustup.rs
ARG BUN_INSTALL_URL=https://bun.sh/install
ARG CHROME_DEB_URL=https://dl.google.com/linux/direct/google-chrome-stable_current_amd64.deb
ARG CLAUDE_CODE_VERSION=2.1.352
ARG CODEX_VERSION=0.179.0
ARG OPENCODE_VERSION=1.19.5
# Published `ton` CLI baked when ton-cli/cli.js is absent; empty = bake no CLI (the server's
# per-turn sync still installs its own). The version actually baked is in /opt/ton618/cli/VERSION;
# the e2b.build.ton_cli_npm_fallback label only records this setting.
ARG TON_CLI_NPM_VERSION=0.2.1
# Optional GitHub-only HTTPS CONNECT proxy (empty = direct). Never sets global http(s)_proxy.
ARG GIT_GITHUB_PROXY=

ENV DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8 LC_ALL=C.UTF-8

# 1. Core CLI, zsh, build toolchain, Python 3.12, OpenJDK 21, DB clients, Docker CLI, gh, ffmpeg, LibreOffice.
RUN set -eux; \
    cp /etc/apt/sources.list.d/ubuntu.sources /tmp/ubuntu.sources.orig; \
    sed -i -E "s#https?://(archive|security)\.ubuntu\.com#${APT_MIRROR}#g" /etc/apt/sources.list.d/ubuntu.sources; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      ca-certificates curl wget git git-lfs openssh-client gnupg sudo bash zsh \
      coreutils procps psmisc lsof iproute2 iputils-ping dnsutils net-tools socat \
      jq ripgrep fd-find fzf htop strace less vim nano tmux \
      unzip zip xz-utils bzip2 zstd tar file tree rsync locales tzdata tini sqlite3 \
      build-essential gcc g++ clang cmake ninja-build pkg-config gdb make \
      python3 python3-pip python3-venv python3-dev python3-wheel \
      openjdk-21-jdk \
      postgresql-client default-mysql-client redis-tools \
      gh docker.io ffmpeg \
      libreoffice-writer libreoffice-calc libreoffice-impress libreoffice-common; \
    ln -sf /usr/bin/fdfind /usr/local/bin/fd; \
    ln -sf /usr/bin/python3 /usr/local/bin/python; \
    git lfs install --system --skip-repo || true; \
    rm -rf /var/lib/apt/lists/*

# 2. XFCE4 desktop stack + TigerVNC + websockify/noVNC + Playwright/Chrome shared library deps + fonts.
#    Desktop is started on demand by /usr/local/bin/ton618-desktop, never at sandbox boot.
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      xfce4 xfce4-terminal dbus-x11 x11-xserver-utils x11-utils xdotool xclip xsel \
      tigervnc-standalone-server tigervnc-common tigervnc-tools \
      websockify novnc adwaita-icon-theme \
      fonts-dejavu-core fonts-liberation fonts-noto-core fonts-noto-color-emoji fonts-noto-cjk \
      libnss3 libnspr4 libatk1.0-0t64 libatk-bridge2.0-0t64 libcups2t64 libdrm2 libdbus-1-3 \
      libxkbcommon0 libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 libasound2t64 \
      libpango-1.0-0 libcairo2 libatspi2.0-0t64 libxshmfence1 libgtk-3-0t64 \
      libgdk-pixbuf-2.0-0 libglib2.0-0t64 libwayland-client0 libxtst6 libxss1 libu2f-udev libvulkan1; \
    rm -rf /var/lib/apt/lists/*

# 3. Google Chrome (amd64) and restore public ubuntu.sources unless KEEP_APT_MIRROR=1.
RUN set -eux; \
    arch="$(dpkg --print-architecture)"; \
    if [ "$arch" = "amd64" ]; then \
      curl -fsSL "${CHROME_DEB_URL}" -o /tmp/google-chrome.deb; \
      apt-get update; \
      apt-get install -y --no-install-recommends /tmp/google-chrome.deb; \
      rm -f /tmp/google-chrome.deb; \
      if [ -f /usr/share/applications/google-chrome.desktop ]; then \
        sed -i 's#/usr/bin/google-chrome-stable#/usr/local/bin/google-chrome#g' /usr/share/applications/google-chrome.desktop; \
      fi; \
    fi; \
    if [ "${KEEP_APT_MIRROR}" != "1" ]; then \
      cp /tmp/ubuntu.sources.orig /etc/apt/sources.list.d/ubuntu.sources; \
    fi; \
    rm -rf /var/lib/apt/lists/* /tmp/ubuntu.sources.orig

# 4. Node 24, pnpm, yarn, bun, agent CLIs (claude/codex/opencode), Python uv + ruff, and arm64 Chromium fallback.
RUN set -eux; \
    case "$(dpkg --print-architecture)" in \
      amd64) node_arch=x64 ;; \
      arm64) node_arch=arm64 ;; \
      *) echo "unsupported arch: $(dpkg --print-architecture)" >&2; exit 1 ;; \
    esac; \
    curl -fsSL "${NODE_DIST}/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${node_arch}.tar.xz" -o /tmp/node.tar.xz; \
    tar -xJf /tmp/node.tar.xz -C /usr/local --strip-components=1; \
    rm -f /tmp/node.tar.xz; \
    node --version; npm --version; \
    npm install -g --no-fund --no-audit --registry "${NPM_BUILD_REGISTRY:-$NPM_REGISTRY}" \
      pnpm yarn \
      "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
      "@openai/codex@${CODEX_VERSION}" \
      "opencode-ai@${OPENCODE_VERSION}"; \
    curl -fsSL "${BUN_INSTALL_URL}" | BUN_INSTALL=/usr/local bash; \
    ln -sf /usr/local/bin/bun /usr/local/bin/bunx; \
    pnpm --version; yarn --version; bun --version; \
    claude --version; codex --version; opencode --version; \
    if [ "$(dpkg --print-architecture)" = "arm64" ] && [ ! -x /opt/google/chrome/google-chrome ]; then \
      mkdir -p /opt/playwright; \
      PLAYWRIGHT_BROWSERS_PATH=/opt/playwright npx --yes --registry "${NPM_BUILD_REGISTRY:-$NPM_REGISTRY}" playwright install chromium; \
      chmod -R a+rX /opt/playwright; \
    fi; \
    REG="${NPM_RUNTIME_REGISTRY:-$NPM_REGISTRY}"; \
    npm config set registry "$REG" --location=global; \
    printf 'registry=%s\n' "$REG" > /usr/local/etc/npmrc; \
    pnpm config set registry "$REG" --location=global 2>/dev/null || pnpm config set registry "$REG" --global; \
    yarn config set registry "$REG" --global; \
    printf 'registry=%s\n' "$REG" > /etc/skel/.npmrc; \
    printf 'registry "%s"\n' "$REG" > /etc/skel/.yarnrc; \
    cp /etc/skel/.npmrc /etc/skel/.yarnrc /root/; \
    npm cache clean --force; rm -rf /root/.npm; \
    pip3 config --global set global.index-url "${PIP_INDEX}"; \
    pip3 config --global set global.break-system-packages true; \
    pip3 install --no-cache-dir --index-url "${PIP_INDEX}" uv ruff; \
    uv --version; ruff --version

# 5. Go toolchain (symlinked into /usr/local/bin so envd commands find it without custom PATH).
RUN set -eux; \
    go_arch="$(dpkg --print-architecture)"; \
    curl -fsSL "${GO_DIST}/go${GO_VERSION}.linux-${go_arch}.tar.gz" -o /tmp/go.tar.gz; \
    rm -rf /usr/local/go; \
    tar -C /usr/local -xzf /tmp/go.tar.gz; \
    rm -f /tmp/go.tar.gz; \
    ln -sf /usr/local/go/bin/go /usr/local/bin/go; \
    ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt; \
    go version

# 6. Rust toolchain via rustup (read-only shared RUSTUP_HOME; each user uses own ~/.cargo).
RUN set -eux; \
    export RUSTUP_HOME=/usr/local/rustup CARGO_HOME=/usr/local/cargo; \
    export RUSTUP_DIST_SERVER="${RUSTUP_DIST_SERVER}" RUSTUP_UPDATE_ROOT="${RUSTUP_UPDATE_ROOT}"; \
    curl -fsSL "${RUSTUP_INIT_URL}" -o /tmp/rustup-init.sh; \
    sh /tmp/rustup-init.sh -y --no-modify-path --profile minimal --component rustfmt,clippy; \
    rm -f /tmp/rustup-init.sh; \
    chmod -R a+rX /usr/local/rustup /usr/local/cargo; \
    for b in rustc cargo rustfmt cargo-fmt cargo-clippy clippy-driver rustup rustdoc; do \
      [ -x "/usr/local/cargo/bin/$b" ] && ln -sf "/usr/local/cargo/bin/$b" "/usr/local/bin/$b"; \
    done; \
    rustc --version; cargo --version

# 7. User `user` (uid 1000, default shell /usr/bin/zsh, passwordless sudo), XFCE defaults,
#    desktop/chrome wrappers, and shell environment.
#    Ubuntu 24.04 ships a default `ubuntu` user at uid 1000 — remove it first.
COPY xfce4-defaults /etc/skel/.config/xfce4
COPY zshrc /etc/skel/.zshrc
COPY ton618-desktop /usr/local/bin/ton618-desktop
COPY google-chrome-wrapper /usr/local/bin/google-chrome
COPY ton618-env.sh /etc/profile.d/ton618-env.sh
COPY ton-cli /tmp/ton-cli

RUN set -eux; \
    chmod 0755 /usr/local/bin/ton618-desktop /usr/local/bin/google-chrome /etc/profile.d/ton618-env.sh; \
    chmod 0644 /etc/skel/.zshrc; \
    ln -sf /usr/local/bin/google-chrome /usr/local/bin/google-chrome-stable; \
    ln -sf /usr/local/bin/google-chrome /usr/local/bin/chromium; \
    ln -sf /usr/local/bin/google-chrome /usr/local/bin/chromium-browser; \
    printf '\n[ -r /etc/profile.d/ton618-env.sh ] && . /etc/profile.d/ton618-env.sh\n' >> /etc/bash.bashrc; \
    mkdir -p /etc/zsh; \
    printf '\n[ -r /etc/profile.d/ton618-env.sh ] && . /etc/profile.d/ton618-env.sh\n' >> /etc/zsh/zshrc; \
    userdel -r ubuntu 2>/dev/null || true; \
    groupdel ubuntu 2>/dev/null || true; \
    useradd -m -s /usr/bin/zsh -u 1000 user; \
    printf 'user ALL=(ALL) NOPASSWD:ALL\n' > /etc/sudoers.d/user; \
    chmod 0440 /etc/sudoers.d/user; \
    mkdir -p /home/user/go /code /workspace /run/e2b /opt/ton618/bin; \
    chown -R user:user /home/user /code /workspace

# 8. `ton` CLI fallback (TON-347): the self-contained repo bundle when present, else the published
#    package. The server's per-turn sync ($HOME/.ton618/bin/ton) replaces it on PATH.
RUN set -eux; \
    mkdir -p /opt/ton618/cli; \
    if [ -s /tmp/ton-cli/cli.js ]; then \
      install -m 0755 /tmp/ton-cli/cli.js /opt/ton618/cli/cli.js; \
      printf '{"private":true,"type":"module"}\n' > /opt/ton618/cli/package.json; \
    elif [ -n "${TON_CLI_NPM_VERSION}" ]; then \
      npm install -g --no-fund --no-audit --registry "${NPM_BUILD_REGISTRY:-$NPM_REGISTRY}" "@ton618io/cli@${TON_CLI_NPM_VERSION}"; \
      ln -sf "$(npm root -g)/@ton618io/cli/dist/cli.js" /opt/ton618/cli/cli.js; \
      npm cache clean --force; rm -rf /root/.npm; \
    fi; \
    rm -rf /tmp/ton-cli; \
    if [ -e /opt/ton618/cli/cli.js ]; then \
      ln -sf /opt/ton618/cli/cli.js /usr/local/bin/ton; \
      ton --version 2>/dev/null | tee /opt/ton618/cli/VERSION; \
      grep -Eq '^ton v[0-9]' /opt/ton618/cli/VERSION; \
    fi

# envd does not start login shells, so global defaults go through ENV.
ARG NPM_RUNTIME_REGISTRY
ARG YARN_UNSAFE_HTTP_WHITELIST
ENV SHELL=/usr/bin/zsh \
    NPM_CONFIG_REGISTRY=${NPM_RUNTIME_REGISTRY} \
    YARN_NPM_REGISTRY_SERVER=${NPM_RUNTIME_REGISTRY} \
    YARN_UNSAFE_HTTP_WHITELIST=${YARN_UNSAFE_HTTP_WHITELIST} \
    RUSTUP_HOME=/usr/local/rustup \
    GOPATH=/home/user/go \
    CHROME_BIN=/usr/local/bin/google-chrome \
    PUPPETEER_EXECUTABLE_PATH=/usr/local/bin/google-chrome

RUN if [ -n "$GIT_GITHUB_PROXY" ]; then git config --system http.https://github.com/.proxy "$GIT_GITHUB_PROXY"; fi; \
    git config --system --list || true

WORKDIR /home/user
LABEL e2b.template="ton618-agent" \
      e2b.os="ubuntu-24.04" \
      e2b.shell="zsh" \
      e2b.cap.pty="true" \
      e2b.cap.desktop="true" \
      e2b.cap.ports="true" \
      e2b.cap.desktop_port="6080" \
      e2b.cli.claude="${CLAUDE_CODE_VERSION}" \
      e2b.cli.codex="${CODEX_VERSION}" \
      e2b.cli.opencode="${OPENCODE_VERSION}" \
      e2b.build.ton_cli_npm_fallback="${TON_CLI_NPM_VERSION}"

# Final stage for Docker fallback (sandbox/e2bd): bundles patched static `envd`.
# Run `./build-envd.sh` beforehand to build `./envd` from `sandbox/e2b-runtime/packages/envd`.
FROM base AS docker
COPY envd /usr/local/bin/envd
RUN chmod 0755 /usr/local/bin/envd && /usr/local/bin/envd -version
CMD ["/usr/local/bin/envd", "-isnotfc", "-no-cgroups"]
