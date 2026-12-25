#!/usr/bin/env bash
# Runs on the Lighthouse host as root (deploy.sh uploads and calls it). Idempotent.
#
#   remote.sh setup                 swap, Node, Bun, ton618 user, dirs, Postgres, env, units,
#                                   magpie (Official supply), ton618-gateway, SSH hardening,
#                                   nightly backups and security updates
#   remote.sh supply                magpie + gateway secrets only (part of setup)
#   remote.sh ssh                   sshd keys-only + public :22 closed (part of setup)
#   remote.sh backups               ton618-backup script + nightly timer (part of setup)
#   remote.sh updates               unattended security updates, reboot window 20:30 UTC (part of setup)
#   remote.sh release <dir> <rev>   install the uploaded release in <dir>, build site + docs and
#                                   the `ton` CLI bundle (/opt/ton618/share/ton618/cli.js links to
#                                   an immutable copy of it; synced into cloud sandboxes, swapped
#                                   and rolled back with ton618-server), switch /opt/ton618/current, then hand ton618-server and
#                                   ton618-gateway over to the new binaries without cutting
#                                   running turns or model streams (TON-145) and restart site + docs
set -euo pipefail

NODE_VERSION="${NODE_VERSION:-v26.15.0}"
# Official SHA-256 from https://nodejs.org/dist/v26.15.0/SHASUMS256.txt (node-v26.15.0-linux-x64.tar.xz).
NODE_SHA256="${NODE_SHA256:-8cca2e7a67e8e7d21ba7929638b18c5ad1c77a3229c1105b687dd1522b7c3fc6}"
BUN_VERSION="${BUN_VERSION:-bun-v1.4.2}"
# Official SHA-256 from https://github.com/oven-sh/bun/releases/download/bun-v1.4.2/SHASUMS256.txt.
BUN_SHA256="${BUN_SHA256:-36368faef7527875d5ffa52e53cd48021741f2a83eb6208a8dd64068d422a913}"
BUN_BASELINE_SHA256="${BUN_BASELINE_SHA256:-c678040f14fe0440eb839d37cbd0ce4c051a32da72806ac97de6a6aab6bf728f}"
ROOT=/opt/ton618
DATA=/var/lib/ton618
ETC=/etc/ton618
KEEP_RELEASES=3
# magpie is pinned: upgrades go through this file (a new version and its SHA-256 from
# https://usemagpie.ai/api/latest, asset magpie-cli-linux-amd64), never magpie's self-update.
MAGPIE_VERSION="${MAGPIE_VERSION:-0.1.6363}"
MAGPIE_SHA256="${MAGPIE_SHA256:-c82522efcd904a65243eb0b09f07b4a8136d96376cb1bde3edcf28627bf7cadc}"
HERE="$(cd "$(dirname "$0")" && pwd)"
# Checksums of the unit + env each long-running service was last (re)started with. A reload
# hands over the old process's environment, so a changed unit or env file needs a restart.
STATE="$ROOT/state"

log() { printf '\033[1;34m[remote]\033[0m %s\n' "$*"; }

https_curl() {
  curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 --max-redirs 5 "$@"
}

verify_sha256() {
  local file="$1" want got
  want="$(printf '%s' "$2" | tr 'A-Z' 'a-z')"
  if [[ ! "$want" =~ ^[0-9a-f]{64}$ ]]; then
    echo "ERROR: invalid expected SHA-256 '$want' for $file" >&2
    return 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    got="$(sha256sum "$file" | awk '{ print tolower($1) }')"
  else
    got="$(shasum -a 256 "$file" | awk '{ print tolower($1) }')"
  fi
  if [ "$got" != "$want" ]; then
    echo "ERROR: SHA-256 mismatch for $file (got $got, want $want)" >&2
    return 1
  fi
}

install_node() {
  local prefix="${LOCAL_PREFIX:-/usr/local}" tmp
  log "installing Node $NODE_VERSION"
  tmp="$(mktemp -d)"
  if ! https_curl "https://nodejs.org/dist/$NODE_VERSION/node-$NODE_VERSION-linux-x64.tar.xz" -o "$tmp/node.tar.xz" ||
    ! verify_sha256 "$tmp/node.tar.xz" "$NODE_SHA256"; then
    rm -rf "$tmp"
    return 1
  fi
  tar -xJf "$tmp/node.tar.xz" -C "$prefix" --strip-components=1 \
    --exclude='*/CHANGELOG.md' --exclude='*/README.md' --exclude='*/LICENSE'
  rm -rf "$tmp"
}

install_bun() {
  local prefix="${LOCAL_PREFIX:-/usr/local}" target="${BUN_TARGET:-}" want_sha tmp
  if [ -z "$target" ]; then
    if [ -r /proc/cpuinfo ] && grep -qw avx2 /proc/cpuinfo; then
      target="linux-x64"
    else
      target="linux-x64-baseline"
    fi
  fi
  case "$target" in
    linux-x64) want_sha="$BUN_SHA256" ;;
    linux-x64-baseline) want_sha="$BUN_BASELINE_SHA256" ;;
    *) echo "ERROR: unsupported Bun target '$target'" >&2; return 1 ;;
  esac
  log "installing Bun $BUN_VERSION ($target)"
  tmp="$(mktemp -d)"
  if ! https_curl "https://github.com/oven-sh/bun/releases/download/$BUN_VERSION/bun-$target.zip" -o "$tmp/bun.zip" ||
    ! verify_sha256 "$tmp/bun.zip" "$want_sha"; then
    rm -rf "$tmp"
    return 1
  fi
  mkdir -p "$tmp/extract" "$prefix/bin"
  unzip -oq "$tmp/bun.zip" -d "$tmp/extract"
  install -m 0755 "$tmp/extract/bun-$target/bun" "$prefix/bin/bun"
  ln -sfn bun "$prefix/bin/bunx"
  rm -rf "$tmp"
}

config_sum() { cat "$@" 2>/dev/null | sha256sum | cut -d' ' -f1; }
state_get() { cat "$STATE/$1.sum" 2>/dev/null || true; }
state_put() { install -d -m 0755 "$STATE" && echo "$2" >"$STATE/$1.sum"; }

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
    install_node
  fi
  if [ "bun-v$(/usr/local/bin/bun --version 2>/dev/null || true)" != "$BUN_VERSION" ]; then
    command -v unzip >/dev/null || apt-get install -y -qq unzip >/dev/null
    install_bun
  fi

  id ton618 >/dev/null 2>&1 || useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin ton618
  install -d -o ton618 -g ton618 -m 0750 "$DATA" "$DATA/blobs" "$DATA/worktrees" "$DATA/saves"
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

  for unit in ton618-server ton618-site ton618-docs ton618-gateway; do
    install -m 0644 "$HERE/systemd/$unit.service" "/etc/systemd/system/$unit.service"
  done
  setup_supply
  systemctl daemon-reload
  systemctl enable ton618-server ton618-site ton618-docs ton618-gateway >/dev/null 2>&1
  setup_ssh
  setup_backups
  setup_updates
}

# setup_backups (TON-113): ton618-backup.timer runs /usr/local/sbin/ton618-backup at 19:30 UTC
# (03:30 Asia/Shanghai): pg_dump -Fc of every ton618 database plus secret.key, blobs and the
# host config, one root 0600 tar per night in /var/backups/ton618 (0700), 14 kept. README: Backups.
setup_backups() {
  install -d -o root -g root -m 0700 /var/backups/ton618
  install -m 0755 "$HERE/backup/ton618-backup" /usr/local/sbin/ton618-backup
  for unit in ton618-backup.service ton618-backup.timer; do
    install -m 0644 "$HERE/backup/$unit" "/etc/systemd/system/$unit"
  done
  systemctl daemon-reload
  systemctl enable --now ton618-backup.timer >/dev/null 2>&1
}

# setup_updates (TON-112): unattended-upgrades installs noble-security (this image ships it
# commented out, so nothing was installed for months) and reboots at 20:30 UTC (04:30
# Asia/Shanghai) when an update needs it. Automatic-Reboot-Time goes to `shutdown -r` in host
# local time, so it is computed from the time zone. apt-daily-upgrade.timer runs at 20:00 UTC,
# after the 19:30 UTC backup. -updates stays off, as in the stock file. The original file is
# kept once in /root (not in apt.conf.d, where apt would read the copy too).
setup_updates() {
  local f=/etc/apt/apt.conf.d/50unattended-upgrades bak=/root/50unattended-upgrades.bak-ton112 tmp cfg want rt
  # shellcheck disable=SC2016 # apt expands ${distro_id}, not the shell
  local sec='"${distro_id}:${distro_codename}-security";'
  rt="$(date -d '20:30 UTC' +%H:%M)"
  if [ ! -f "$f" ]; then
    log "WARNING: $f is missing: install unattended-upgrades for automatic security updates"
    return 0
  fi
  [ -f "$bak" ] || install -m 0600 "$f" "$bak"
  tmp="$(mktemp)"
  sed -E \
    -e 's@^([[:space:]]*)//[[:space:]]*("\$\{distro_id\}:\$\{distro_codename\}-security";)@\1\2@' \
    -e 's@^[[:space:]]*(//)?[[:space:]]*Unattended-Upgrade::Automatic-Reboot "[a-z]+";@Unattended-Upgrade::Automatic-Reboot "true";@' \
    -e "s@^[[:space:]]*(//)?[[:space:]]*Unattended-Upgrade::Automatic-Reboot-Time \"[^\"]*\";@Unattended-Upgrade::Automatic-Reboot-Time \"$rt\";@" \
    "$f" >"$tmp"
  grep -qF "	$sec" "$tmp" || sed -i "/^Unattended-Upgrade::Allowed-Origins {/a\\	$sec" "$tmp"
  grep -q '^Unattended-Upgrade::Automatic-Reboot "true";' "$tmp" ||
    echo 'Unattended-Upgrade::Automatic-Reboot "true";' >>"$tmp"
  grep -q "^Unattended-Upgrade::Automatic-Reboot-Time \"$rt\";" "$tmp" ||
    echo "Unattended-Upgrade::Automatic-Reboot-Time \"$rt\";" >>"$tmp"
  if ! cmp -s "$tmp" "$f"; then
    log "unattended-upgrades: noble-security on, reboot window $rt (20:30 UTC; backup: $bak)"
    install -m 0644 "$tmp" "$f"
  fi
  rm -f "$tmp"
  cfg="$(apt-config dump Unattended-Upgrade)"
  for want in "Unattended-Upgrade::Allowed-Origins:: $sec" 'Unattended-Upgrade::Automatic-Reboot "true";' \
    "Unattended-Upgrade::Automatic-Reboot-Time \"$rt\";"; do
    grep -qxF "$want" <<<"$cfg" || { echo "unattended-upgrades: want '$want' (apt-config dump)" >&2; exit 1; }
  done

  install -d -m 0755 /etc/systemd/system/apt-daily-upgrade.timer.d
  if ! cmp -s "$HERE/apt/apt-daily-upgrade.timer.conf" /etc/systemd/system/apt-daily-upgrade.timer.d/ton618.conf; then
    install -m 0644 "$HERE/apt/apt-daily-upgrade.timer.conf" /etc/systemd/system/apt-daily-upgrade.timer.d/ton618.conf
    systemctl daemon-reload
    systemctl restart apt-daily-upgrade.timer
  fi
}

# setup_ssh (TON-111): sshd takes keys only (no passwords, no root login, no X11), and public :22
# is closed. SSH arrives through the Cloudflare tunnel (ssh-ton618.ai-skills.sh ->
# ssh://localhost:22), so the firewall only goes on once cloudflared has that rule; without it
# this host would be unreachable. The ubuntu password stays set: it is the console break-glass.
setup_ssh() {
  local d=/etc/ssh/sshd_config.d changed="" cfg
  if ! cmp -s "$HERE/ssh/00-ton618-hardening.conf" "$d/00-ton618-hardening.conf"; then
    install -m 0644 "$HERE/ssh/00-ton618-hardening.conf" "$d/00-ton618-hardening.conf"
    changed=1
  fi
  # The 00- file already wins (sshd keeps the first value it reads); comment cloud-init's
  # "PasswordAuthentication yes" out too so the files read the way sshd applies them.
  if [ -f "$d/50-cloud-init.conf" ] && grep -q '^PasswordAuthentication yes' "$d/50-cloud-init.conf"; then
    sed -i 's/^PasswordAuthentication yes$/# & (TON-111: see 00-ton618-hardening.conf)/' "$d/50-cloud-init.conf"
    changed=1
  fi
  sshd -t
  cfg="$(sshd -T)"
  for want in "passwordauthentication no" "kbdinteractiveauthentication no" "permitrootlogin no"; do
    grep -qx "$want" <<<"$cfg" || { echo "sshd hardening did not take effect: want '$want' (sshd -T)" >&2; exit 1; }
  done
  if [ -n "$changed" ]; then
    log "sshd: keys only, no root login"
    systemctl try-reload-or-restart ssh
  fi

  install -m 0644 "$HERE/ssh/ton618-ssh-firewall.service" /etc/systemd/system/ton618-ssh-firewall.service
  systemctl daemon-reload
  verify_cloudflared_preview_ingress /etc/cloudflared/config.yml || return 1
  if ! grep -qE '^[[:space:]]*service:[[:space:]]*ssh://(localhost|127\.0\.0\.1):22[[:space:]]*$' /etc/cloudflared/config.yml 2>/dev/null; then
    log "WARNING: public :22 stays open: add the ssh://localhost:22 ingress to cloudflared first (README: SSH)"
    return 0
  fi
  if ! cmp -s "$HERE/ssh/ton618-ssh.nft" "$ETC/ton618-ssh.nft" || ! systemctl is-active --quiet ton618-ssh-firewall; then
    log "closing public :22 (SSH only through the tunnel)"
    install -m 0600 "$HERE/ssh/ton618-ssh.nft" "$ETC/ton618-ssh.nft"
    systemctl enable ton618-ssh-firewall.service >/dev/null 2>&1
    systemctl reload-or-restart ton618-ssh-firewall.service
  fi
}

# verify_cloudflared_preview_ingress <config-path>: fail-closed ingress guard (TON-253 H-1).
# Requires the config file to exist and be readable, and enforces an exact allowlisted complete-prefix
# expression for /sandbox-preview on PUBLIC_HOSTNAME (default ton618.ai-skills.sh) targeting
# http://127.0.0.1:8000 strictly BEFORE any catch-all or shadowing rule for that hostname.
verify_cloudflared_preview_ingress() {
  local cfg="${1:-/etc/cloudflared/config.yml}"
  local host="${PUBLIC_HOSTNAME:-ton618.ai-skills.sh}"
  if [ ! -r "$cfg" ]; then
    echo "ERROR: cloudflared ingress config '$cfg' is missing or unreadable." >&2
    return 1
  fi
  python3 -I - "$cfg" "$host" <<'PY' && return 0
import fnmatch, re, sys

cfg_path, prod_host = sys.argv[1], sys.argv[2].strip().lower().rstrip(".")

def host_matches(rule_host: str, target: str) -> bool:
    rh = rule_host.strip().lower().rstrip(".")
    th = target.strip().lower().rstrip(".")
    if not rh:
        return True  # cloudflared catch-all rule with no hostname matches everything
    return rh == th or fnmatch.fnmatchcase(th, rh)

def unquote(val: str) -> str:
    val = val.strip()
    if len(val) >= 2 and val[0] == val[-1] and val[0] in ("'", '"'):
        return val[1:-1]
    m = re.search(r"\s+#", val)
    return val[:m.start()].strip() if m else val

def is_valid_preview_path(pat: str) -> bool:
    pat = pat.strip()
    if pat in ("^/sandbox-preview(/|$)", "^/sandbox-preview(/.*)?$"):
        return True
    for suffix in (r"(/|$)", r"(/.*)?$"):
        if pat.startswith("^/(") and pat.endswith(")" + suffix):
            inner = pat[len("^/("):-len(")" + suffix)]
            alts = inner.split("|")
            if alts and all(re.fullmatch(r"[a-z0-9-]+", a) for a in alts) and "sandbox-preview" in alts:
                return True
    return False

def is_disjoint_literal_prefix(pat: str) -> bool:
    """True iff pat is strictly anchored to literal top-level segment(s) disjoint from sandbox-preview."""
    pat = pat.strip()
    for suffix in (r"(/|$)", r"(/.*)?$"):
        if not pat.endswith(suffix):
            continue
        body = pat[:-len(suffix)]
        if body.startswith("^/(") and body.endswith(")"):
            alts = body[len("^/("):-1].split("|")
            if alts and all(re.fullmatch(r"[a-z0-9-]+", a) for a in alts) and "sandbox-preview" not in alts:
                return True
        if body.startswith("^/"):
            segs = body[2:].split("/")
            if segs and all(re.fullmatch(r"[a-z0-9-]+", s) for s in segs) and segs[0] != "sandbox-preview":
                return True
    return False

rules = []
in_ingress = False
current = None
with open(cfg_path, "r", encoding="utf-8") as fh:
    for raw in fh:
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if indent == 0:
            if stripped.startswith("ingress:"):
                in_ingress = True
                continue
            if in_ingress:
                break
            continue
        if not in_ingress:
            continue
        if stripped.startswith("- "):
            if current is not None:
                rules.append(current)
            current = {"hostname": "", "path": "", "service": ""}
            rest = stripped[2:].strip()
            if ":" in rest:
                k, v = rest.split(":", 1)
                k = k.strip()
                if k in current:
                    current[k] = unquote(v)
        elif current is not None and ":" in stripped:
            k, v = stripped.split(":", 1)
            k = k.strip()
            if k in current:
                current[k] = unquote(v)
if current is not None:
    rules.append(current)

if not rules:
    sys.stderr.write(f"ERROR: {cfg_path} contains no ingress rules.\n")
    sys.exit(2)

for idx, rule in enumerate(rules):
    rh = rule["hostname"].strip().lower().rstrip(".")
    if not host_matches(rh, prod_host):
        continue
    pat = rule["path"].strip()
    svc = rule["service"].strip().rstrip("/")
    if rh and is_valid_preview_path(pat):
        if svc != "http://127.0.0.1:8000":
            sys.stderr.write(f"ERROR: {cfg_path} rule #{idx+1} routes /sandbox-preview to {svc!r} instead of 'http://127.0.0.1:8000'.\n")
            sys.exit(4)
        sys.exit(0)
    # Every earlier rule matching prod_host (exact, wildcard like *.ai-skills.sh, or empty catch-all)
    # MUST be a strictly disjoint anchored literal top-level prefix excluding "sandbox-preview".
    if rh and is_disjoint_literal_prefix(pat):
        continue
    sys.stderr.write(f"ERROR: {cfg_path} rule #{idx+1} (hostname={rh!r}, path={pat!r}, service={svc!r}) precedes the /sandbox-preview rule and is not a provably disjoint literal top-level prefix.\n")
    sys.exit(3)

sys.stderr.write(f"ERROR: {cfg_path} is missing an allowlisted /sandbox-preview rule for {prod_host} targeting http://127.0.0.1:8000.\n")
sys.exit(2)
PY
  echo "Add this rule BEFORE http://127.0.0.1:3000 (see deploy/lighthouse/cloudflared-ingress.example.yml):" >&2
  echo "  - hostname: ${host}" >&2
  echo "    path: ^/(api|ws|gateway|sandbox-preview)(/|\$)" >&2
  echo "    service: http://127.0.0.1:8000" >&2
  echo "Then run: sudo systemctl restart cloudflared" >&2
  return 1
}

# setup_supply: magpie (operator-owned Official supply) and the ton618-gateway secrets.
# magpie listens on 10.86.0.1:3425 (a dummy link), where it requires a gateway key, and
# nftables lets only ton618-gw and root reach it. Secrets are generated here, never printed.
setup_supply() {
  id magpie >/dev/null 2>&1 || useradd --system --home-dir /var/lib/magpie --shell /usr/sbin/nologin magpie
  id ton618-gw >/dev/null 2>&1 || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin ton618-gw
  install -d -o magpie -g magpie -m 0700 /var/lib/magpie
  install -d -o root -g root -m 0755 /opt/magpie
  install -d -o root -g root -m 0700 /var/backups/magpie

  local bin="/opt/magpie/magpie-$MAGPIE_VERSION"
  if [ ! -x "$bin" ]; then
    log "installing magpie $MAGPIE_VERSION"
    local tmp; tmp="$(mktemp)"
    https_curl "https://usemagpie.ai/files/v$MAGPIE_VERSION/magpie-cli-linux-amd64" -o "$tmp" ||
      https_curl "https://github.com/yetone/magpie-releases/releases/download/v$MAGPIE_VERSION/magpie-cli-linux-amd64" -o "$tmp"
    if ! verify_sha256 "$tmp" "$MAGPIE_SHA256"; then
      rm -f "$tmp"
      return 1
    fi
    install -m 0755 "$tmp" "$bin" && rm -f "$tmp"
  fi
  ln -sfn "$bin" /opt/magpie/magpie

  install -m 0600 "$HERE/magpie/ton618-supply.nft" "$ETC/ton618-supply.nft"
  install -m 0755 "$HERE/magpie/magpie-supply" /usr/local/sbin/magpie-supply
  for unit in ton618-supply-net.service magpie.service magpie-backup.service magpie-backup.timer; do
    install -m 0644 "$HERE/magpie/$unit" "/etc/systemd/system/$unit"
  done

  # Gateway secrets: one service token (both directions server <-> gateway) and the key that
  # signs the per-request principal. The server reads the same values from its env file.
  touch "$ETC/gateway.env" && chmod 0600 "$ETC/gateway.env"
  for var in TON618_GATEWAY_TOKEN TON618_GATEWAY_PRINCIPAL_KEY; do
    grep -q "^$var=" "$ETC/gateway.env" || printf '%s=%s\n' "$var" "$(openssl rand -hex 32)" >>"$ETC/gateway.env"
  done
  local tok pkey
  tok="$(sed -n 's/^TON618_GATEWAY_TOKEN=//p' "$ETC/gateway.env")"
  pkey="$(sed -n 's/^TON618_GATEWAY_PRINCIPAL_KEY=//p' "$ETC/gateway.env")"
  sed -i '/^TON618_OFFICIAL_GATEWAY_\(URL\|TOKEN\|PRINCIPAL_KEY\)=/d' "$ETC/env"
  printf 'TON618_OFFICIAL_GATEWAY_URL=http://127.0.0.1:8100\nTON618_OFFICIAL_GATEWAY_TOKEN=%s\nTON618_OFFICIAL_GATEWAY_PRINCIPAL_KEY=%s\n' "$tok" "$pkey" >>"$ETC/env"
  unset tok pkey
  [ -f "$ETC/supply.json" ] || (umask 077 && echo '{"accounts":{}}' >"$ETC/supply.json")
  # The operator: TON618_OFFICIAL_OWNER_USER_ID / _WORKSPACE_ID in /etc/ton618/env decide who the
  # owner (all operator accounts) and the team (owner's workspace members) are. Not guessed:
  # unset, every caller uses the shared pool of operator API keys.

  systemctl daemon-reload
  systemctl enable --now ton618-supply-net.service >/dev/null 2>&1
  # Restarting supply-net restarts magpie (Requires=), which cuts every Official stream in
  # flight: only when its unit or rules changed (TON-145).
  local net_sum mp_sum
  net_sum="$(config_sum /etc/systemd/system/ton618-supply-net.service "$ETC/ton618-supply.nft")"
  if [ -z "$(state_get ton618-supply-net)" ] && systemctl is-active --quiet ton618-supply-net.service; then
    state_put ton618-supply-net "$net_sum" # first run after TON-145: already applied
  elif [ "$(state_get ton618-supply-net)" != "$net_sum" ]; then
    systemctl restart ton618-supply-net.service
    state_put ton618-supply-net "$net_sum"
  fi
  # Privacy and pinning, set before magpie first serves: no usage stats sent, no self-update,
  # request text hidden from its logs, its own request log kept 30 days.
  for kv in "noStats on" "noUsageStats on" "noAutoUpdate on" "noAutoDownload on" "hideRequestText on" \
    "gatewayKeepDays 30" "signInLinkOnly on"; do
    # shellcheck disable=SC2086
    runuser -u magpie -- env HOME=/var/lib/magpie XDG_CONFIG_HOME=/var/lib/magpie/.config \
      /opt/magpie/magpie settings set $kv >/dev/null
  done
  systemctl enable magpie.service magpie-backup.timer >/dev/null 2>&1
  mp_sum="$( (cat /etc/systemd/system/magpie.service; readlink -f /opt/magpie/magpie) | sha256sum | cut -d' ' -f1)"
  if [ -z "$(state_get magpie)" ] && systemctl is-active --quiet magpie.service; then
    state_put magpie "$mp_sum" # first run after TON-145: already running this version
  elif [ "$(state_get magpie)" != "$mp_sum" ] || ! systemctl is-active --quiet magpie.service; then
    systemctl restart magpie.service
    state_put magpie "$mp_sum"
  fi
  systemctl start magpie-backup.timer
}

server_health() { curl -fsS --max-time 3 http://127.0.0.1:8000/api/health 2>/dev/null; }
json_field() { python3 -I -c 'import json,sys
try: print(json.load(sys.stdin).get(sys.argv[1], ""))
except Exception: print("")' "$1"; }
main_pid() { systemctl show -p MainPID --value "$1"; }
# shellcheck source=hold-turns.sh
. "$HERE/hold-turns.sh"

# wait_idle <seconds>: before a hard restart, wait for the main process's turns to finish
# (generations that are already draining are not stopped by a restart: KillMode=process).
wait_idle() {
  local max="$1" waited=0 h a
  while [ "$waited" -lt "$max" ]; do
    h="$(server_health)" || return 0
    a="$(json_field activeTurns <<<"$h")"
    if [ "${a:-0}" = 0 ]; then return 0; fi
    [ $((waited % 60)) = 0 ] && log "hard restart waits for ${a} running turn(s)"
    sleep 5
    waited=$((waited + 5))
  done
  log "WARNING: turns still running after ${max}s; restarting anyway (they end resumable)"
}

# upgrade_server <rev>: hand ton618-server over to the binary just installed. `systemctl reload`
# (SIGUSR2) starts it on the same listening socket; it becomes the unit's main process and the
# old process keeps running its turns until they finish (cap TON618_DRAIN_TIMEOUT, 30m). A hard
# restart only for a first start, a changed unit or env file, or where Cloud is on (hold-turns.sh).
upgrade_server() {
  local rev="$1" sum old new h
  sum="$(config_sum /etc/systemd/system/ton618-server.service "$ETC/env")"
  if ! systemctl is-active --quiet ton618-server; then
    hard_restart_server "$sum" "not running" || return 1
    return 0
  fi
  if [ "$(state_get ton618-server)" != "$sum" ]; then
    hard_restart_server "$sum" "unit or env changed" || return 1
    return 0
  fi
  if cloud_is_on; then
    hard_restart_server "$sum" "Cloud is on: no hot reload" || return 1
    return 0
  fi
  old="$(main_pid ton618-server)"
  log "ton618-server: zero-downtime reload (pid $old drains its turns)"
  systemctl reload ton618-server
  for _ in $(seq 1 90); do
    new="$(main_pid ton618-server)"
    h="$(server_health || true)"
    if [ -n "$h" ] && [ "$new" != "$old" ] && [ "$new" != 0 ] &&
      [ "$(json_field pid <<<"$h")" = "$new" ] && [ "$(json_field revision <<<"$h")" = "$rev" ]; then
      log "ton618-server: pid $new serves $rev ($(json_field drainingTurns <<<"$h") turn(s) draining)"
      return
    fi
    sleep 1
  done
  # The new binary did not take over (it failed to boot: journal). The old process is still
  # serving; release() puts its binary and its `ton` CLI back (restore_server_pair) so a later
  # restart does not start the broken one.
  log "ERROR: ton618-server reload did not hand over in 90s; the old process keeps serving"
  journalctl -u ton618-server -n 40 --no-pager >&2 || true
  return 1
}

# ton618-server and the `ton` CLI bundle it syncs into cloud sandboxes are one pair (TON-347).
# share/ton618/cli.js links to an immutable copy, share/ton618/cli-<sha12>.js, outside the
# release dirs (a retry or a prune never touches the live one); the server resolves the link and
# reads the bundle at boot, so a running or draining server keeps its own CLI.
# swap_server_pair installs the new binary and points the link at the new bundle, remembering
# what was there; restore_server_pair puts both back, including a server or bundle that was
# absent before (a failed first install leaves neither behind).
PAIR_SWAPPED=""
PAIR_PREV_SERVER=""
PAIR_PREV_CLI=""
swap_server_pair() {
  local src="$1" bundle="$2" link="$ROOT/share/ton618/cli.js"
  PAIR_PREV_SERVER=""
  if [ -f "$ROOT/bin/ton618-server" ]; then
    cp -f "$ROOT/bin/ton618-server" "$ROOT/bin/ton618-server.prev"
    PAIR_PREV_SERVER=1
  fi
  install -d -m 0755 "$ROOT/share/ton618"
  rm -f "$link.prev"
  if [ -L "$link" ]; then
    PAIR_PREV_CLI="link:$(readlink "$link")"
  elif [ -e "$link" ]; then
    PAIR_PREV_CLI=file
    cp -f "$link" "$link.prev"
  else
    PAIR_PREV_CLI=none
  fi
  PAIR_SWAPPED=1
  install -m 0755 "$src" "$ROOT/bin/ton618-server.new"
  mv -f "$ROOT/bin/ton618-server.new" "$ROOT/bin/ton618-server"
  ln -sfn "$bundle" "$link.new"
  mv -Tf "$link.new" "$link"
}

restore_server_pair() {
  local link="$ROOT/share/ton618/cli.js"
  [ -n "$PAIR_SWAPPED" ] || return 0
  PAIR_SWAPPED=""
  log "release failed: putting the previous ton618-server and its ton CLI back"
  if [ -z "$PAIR_PREV_SERVER" ]; then
    rm -f "$ROOT/bin/ton618-server" || true
  elif [ -f "$ROOT/bin/ton618-server.prev" ]; then
    install -m 0755 "$ROOT/bin/ton618-server.prev" "$ROOT/bin/ton618-server.new" &&
      mv -f "$ROOT/bin/ton618-server.new" "$ROOT/bin/ton618-server" || true
  fi
  case "$PAIR_PREV_CLI" in
  link:*) { ln -sfn "${PAIR_PREV_CLI#link:}" "$link.new" && mv -Tf "$link.new" "$link"; } || true ;;
  file) mv -f "$link.prev" "$link" || true ;;
  none) rm -f "$link" || true ;;
  esac
}

hard_restart_server() {
  if systemctl is-active --quiet ton618-server && cloud_is_on; then
    hold_and_drain || return 1
  else
    wait_idle "${TON618_DEPLOY_IDLE_WAIT:-600}"
  fi
  log "ton618-server: restart ($2)"
  # A rejected restart fails the release (its EXIT trap puts the previous pair back); the new
  # config is recorded only once the server took it.
  systemctl restart ton618-server || { log "ERROR: ton618-server restart failed"; end_hold || true; return 1; }
  state_put ton618-server "$1"
  if [ -n "$HELD" ]; then
    # The new version serves already, so its files stay; the deploy still fails, because nobody can start a turn.
    after_restart || HOLD_STUCK=1
  fi
}

# upgrade_gateway <binary-changed>: same for ton618-gateway (SIGUSR2 = new binary on the same
# socket; the old process finishes the model streams it serves). Unchanged binary: SIGHUP
# (systemctl reload) re-reads routes.json. A changed unit or gateway.env (keys): restart.
upgrade_gateway() {
  local changed="$1" sum old new
  sum="$(config_sum /etc/systemd/system/ton618-gateway.service "$ETC/gateway.env")"
  if ! systemctl is-active --quiet ton618-gateway || [ "$(state_get ton618-gateway)" != "$sum" ]; then
    log "ton618-gateway: restart (first start, unit or keys changed)"
    systemctl restart ton618-gateway
    state_put ton618-gateway "$sum"
    return
  fi
  if [ -z "$changed" ]; then
    systemctl reload ton618-gateway
    return
  fi
  old="$(main_pid ton618-gateway)"
  log "ton618-gateway: zero-downtime upgrade (pid $old finishes its streams)"
  kill -USR2 "$old"
  for _ in $(seq 1 30); do
    new="$(main_pid ton618-gateway)"
    if [ "$new" != "$old" ] && [ "$new" != 0 ] && curl -s -o /dev/null --max-time 3 http://127.0.0.1:8100/healthz; then
      return
    fi
    sleep 1
  done
  log "WARNING: ton618-gateway upgrade did not hand over in 30s; restart"
  systemctl restart ton618-gateway
}

release() {
  local src="$1" rev="$2"
  local dir="$ROOT/releases/$rev"
  # Never rebuild the live release in place (a retry of the deployed revision): build beside it,
  # so a failed retry leaves the running site, docs and server files intact.
  if [ -e "$dir" ] && [ "$(readlink -f "$ROOT/current")" = "$(readlink -f "$dir")" ]; then
    dir="$ROOT/releases/$rev.$(date +%s)"
  fi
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
  # The built-in sample ad (README, Ads): off unless this host says ADS_SAMPLE=1.
  local ads_sample=""
  if grep -qx 'ADS_SAMPLE=1' "$ETC/site.env" 2>/dev/null; then ads_sample=1; fi
  # Real ads: only the switch goes into the build. The key is read by the running site alone.
  local ads_live=""
  if grep -qx 'GRAVITY_ADS_LIVE=1' "$ETC/site.env" 2>/dev/null; then ads_live=1; fi
  log "building site"
  (cd "$dir/apps/site" && DOCS_URL=https://docs-ton618.ai-skills.sh \
    NEXT_PUBLIC_ADS_SAMPLE="$ads_sample" NEXT_PUBLIC_ADS_LIVE="$ads_live" NODE_OPTIONS=--max-old-space-size=2560 bun run build)
  chown -R ton618:ton618 "$dir/apps/site/.next" "$dir/apps/docs/.next"
  # The `ton` CLI the server syncs into cloud sandboxes at turn start (TON-347): one
  # self-contained file, copied to share/ton618/cli-<sha12>.js (immutable, outside the release
  # dirs) and linked from bin/../share/ton618/cli.js by the swap below.
  log "building the ton CLI bundle"
  (cd "$dir" && bun run build:cli >/dev/null)
  [ -s "$dir/apps/cli/dist/cli.js" ] || { echo "ERROR: the ton CLI bundle was not built" >&2; exit 1; }
  local cli_sha cli_bundle
  cli_sha="$(sha256sum "$dir/apps/cli/dist/cli.js" | cut -c1-12)"
  cli_bundle="$ROOT/share/ton618/cli-$cli_sha.js"
  install -d -m 0755 "$ROOT/share/ton618"
  install -m 0644 "$dir/apps/cli/dist/cli.js" "$cli_bundle.new"
  mv -f "$cli_bundle.new" "$cli_bundle"

  # Go binaries: keep the previous ones for a quick manual rollback. A running process keeps
  # its own (replaced) binary; the reload below starts the new one at the same path. The
  # server swaps together with its CLI bundle, and both go back if anything below fails.
  local gw_changed=""
  if [ -f "$src/ton618-gateway" ]; then
    cmp -s "$src/ton618-gateway" "$ROOT/bin/ton618-gateway" || gw_changed=1
    [ -f "$ROOT/bin/ton618-gateway" ] && cp -f "$ROOT/bin/ton618-gateway" "$ROOT/bin/ton618-gateway.prev"
    install -m 0755 "$src/ton618-gateway" "$ROOT/bin/ton618-gateway.new"
    mv -f "$ROOT/bin/ton618-gateway.new" "$ROOT/bin/ton618-gateway"
  fi
  trap restore_server_pair EXIT
  if [ -f "$src/ton618-server" ]; then
    swap_server_pair "$src/ton618-server" "$cli_bundle"
  fi

  ln -sfn "$dir" "$ROOT/current.new" && mv -Tf "$ROOT/current.new" "$ROOT/current"
  echo "$rev" >"$ROOT/REVISION"

  # The gateway's magpie keys and allow-lists follow this release's routes.json; the gateway
  # itself is handled by upgrade_gateway (the sync leaves it alone).
  # The tool comes from this release too: an older one would sync the new routes by its own rules.
  install -m 0755 "$ROOT/current/deploy/lighthouse/magpie/magpie-supply" /usr/local/sbin/magpie-supply
  TON618_GATEWAY_ROUTES="$ROOT/current/deploy/lighthouse/gateway/routes.json" MAGPIE_SUPPLY_SKIP_GATEWAY=1 \
    /usr/local/sbin/magpie-supply sync >/dev/null
  upgrade_gateway "$gw_changed"
  verify_cloudflared_preview_ingress /etc/cloudflared/config.yml || exit 1
  upgrade_server "$rev" || exit 1
  trap - EXIT
  log "restarting site + docs"
  systemctl restart ton618-site ton618-docs

  # Prune old releases (never the current one).
  ls -1dt "$ROOT"/releases/*/ | tail -n +$((KEEP_RELEASES + 1)) | while read -r old; do
    [ "$(readlink -f "$old")" = "$(readlink -f "$ROOT/current")" ] || rm -rf "$old"
  done
  # Old CLI bundles too (never the linked one; a running server read its own at boot).
  ls -1t "$ROOT"/share/ton618/cli-*.js 2>/dev/null | tail -n +$((KEEP_RELEASES + 1)) | while read -r old; do
    [ "$(readlink -f "$old")" = "$(readlink -f "$ROOT/share/ton618/cli.js")" ] || rm -f "$old"
  done
  rm -rf "$src"
  if [ -n "$HOLD_STUCK" ]; then
    log "ERROR: $rev is live, but new turns are still held. End the hold by hand (see above)"
    exit 1
  fi
}

case "${1:-}" in
setup) setup ;;
supply) setup_supply ;;
ssh) setup_ssh ;;
backups) setup_backups ;;
updates) setup_updates ;;
release) release "$2" "$3" ;;
*) echo "usage: $0 setup | supply | ssh | backups | updates | release <dir> <rev>" >&2; exit 2 ;;
esac
