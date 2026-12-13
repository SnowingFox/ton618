#!/usr/bin/env bash
# Runs on the Lighthouse host as root (deploy.sh uploads and calls it). Idempotent.
#
#   remote.sh setup                 swap, Node, Bun, ton618 user, dirs, Postgres, env, units
#   remote.sh release <dir> <rev>   install the uploaded release in <dir>, build site + docs,
#                                   switch /opt/ton618/current, restart the services
set -euo pipefail

NODE_VERSION="${NODE_VERSION:-v26.15.0}"
BUN_VERSION="${BUN_VERSION:-bun-v1.4.2}"
ROOT=/opt/ton618
DATA=/var/lib/ton618
ETC=/etc/ton618
KEEP_RELEASES=3
HERE="$(cd "$(dirname "$0")" && pwd)"

log() { printf '\033[1;34m[remote]\033[0m %s\n' "$*"; }

setup() {
  # Swap: next build peaks around 2 GB per app; the box has 3.6 GB RAM.
  if [ ! -f /swapfile-ton618 ]; then
    log "adding 4 GB swap (/swapfile-ton618)"
    fallocate -l 4G /swapfile-ton618
    chmod 600 /swapfile-ton618
    mkswap /swapfile-ton618 >/dev/null
    swapon /swapfile-ton618
    grep -q swapfile-ton618 /etc/fstab || echo '/swapfile-ton618 none swap sw 0 0' >>/etc/fstab
  fi

  if [ "$(/usr/local/bin/node -v 2>/dev/null || true)" != "$NODE_VERSION" ]; then
    log "installing Node $NODE_VERSION"
    tmp="$(mktemp -d)"
    curl -fsSL "https://nodejs.org/dist/$NODE_VERSION/node-$NODE_VERSION-linux-x64.tar.xz" -o "$tmp/node.tar.xz"
    tar -xJf "$tmp/node.tar.xz" -C /usr/local --strip-components=1 \
      --exclude='*/CHANGELOG.md' --exclude='*/README.md' --exclude='*/LICENSE'
    rm -rf "$tmp"
  fi
  if [ "bun-v$(/usr/local/bin/bun --version 2>/dev/null || true)" != "$BUN_VERSION" ]; then
    log "installing Bun $BUN_VERSION"
    command -v unzip >/dev/null || apt-get install -y -qq unzip >/dev/null
    curl -fsSL https://bun.sh/install | BUN_INSTALL=/usr/local bash -s "$BUN_VERSION" >/dev/null
  fi

  id ton618 >/dev/null 2>&1 || useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin ton618
  install -d -o ton618 -g ton618 -m 0750 "$DATA" "$DATA/blobs" "$DATA/worktrees"
  install -d -o root -g root -m 0755 "$ROOT" "$ROOT/bin" "$ROOT/releases" /var/cache/ton618-bun
  install -d -o root -g root -m 0700 "$ETC"
  touch "$ETC/env" && chmod 0600 "$ETC/env"

  # Postgres password: generated once, never printed.
  if [ ! -f "$ETC/postgres.env" ]; then
    log "generating the Postgres password"
    (umask 077 && printf 'POSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 32)" >"$ETC/postgres.env")
  fi
  if ! grep -q '^DATABASE_URL=' "$ETC/env"; then
    pw="$(sed -n 's/^POSTGRES_PASSWORD=//p' "$ETC/postgres.env")"
    printf 'DATABASE_URL=postgres://ton618:%s@127.0.0.1:5432/ton618?sslmode=disable\n' "$pw" >>"$ETC/env"
  fi

  install -m 0644 "$HERE/postgres.compose.yml" "$ETC/postgres.compose.yml"
  log "starting Postgres"
  docker compose -p ton618 -f "$ETC/postgres.compose.yml" up -d --wait --quiet-pull >/dev/null

  for unit in ton618-server ton618-site ton618-docs; do
    install -m 0644 "$HERE/systemd/$unit.service" "/etc/systemd/system/$unit.service"
  done
  systemctl daemon-reload
  systemctl enable ton618-server ton618-site ton618-docs >/dev/null 2>&1
}

release() {
  local src="$1" rev="$2"
  local dir="$ROOT/releases/$rev"
  log "installing release $rev"
  rm -rf "$dir"
  mkdir -p "$dir"
  tar -xzf "$src/source.tar.gz" -C "$dir"

  log "bun install"
  (cd "$dir" && ELECTRON_SKIP_BINARY_DOWNLOAD=1 BUN_INSTALL_CACHE_DIR=/var/cache/ton618-bun \
    /usr/local/bin/bun install --frozen-lockfile >/dev/null)

  export PATH="/usr/local/bin:$PATH" NEXT_TELEMETRY_DISABLED=1 NODE_ENV=production
  log "building docs"
  (cd "$dir/apps/docs" && NODE_OPTIONS=--max-old-space-size=2048 bun run build)
  log "building site"
  (cd "$dir/apps/site" && DOCS_URL=https://docs-ton618.ai-skills.sh \
    NODE_OPTIONS=--max-old-space-size=2560 bun run build)
  chown -R ton618:ton618 "$dir/apps/site/.next" "$dir/apps/docs/.next"

  # Go server binary: keep the previous one for a quick manual rollback.
  [ -f "$ROOT/bin/ton618-server" ] && cp -f "$ROOT/bin/ton618-server" "$ROOT/bin/ton618-server.prev"
  install -m 0755 "$src/ton618-server" "$ROOT/bin/ton618-server.new"
  mv -f "$ROOT/bin/ton618-server.new" "$ROOT/bin/ton618-server"

  ln -sfn "$dir" "$ROOT/current.new" && mv -Tf "$ROOT/current.new" "$ROOT/current"
  echo "$rev" >"$ROOT/REVISION"

  log "restarting services"
  systemctl restart ton618-server ton618-site ton618-docs

  # Prune old releases (never the current one).
  ls -1dt "$ROOT"/releases/*/ | tail -n +$((KEEP_RELEASES + 1)) | while read -r old; do
    [ "$(readlink -f "$old")" = "$(readlink -f "$ROOT/current")" ] || rm -rf "$old"
  done
  rm -rf "$src"
}

case "${1:-}" in
setup) setup ;;
release) release "$2" "$3" ;;
*) echo "usage: $0 setup | release <dir> <rev>" >&2; exit 2 ;;
esac
