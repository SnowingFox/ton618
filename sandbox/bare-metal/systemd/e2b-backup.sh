#!/usr/bin/env bash
# Nightly backup for bare-metal E2B Embed: PostgreSQL dump, seed-state secrets,
# and host config (running sandboxes are ephemeral and intentionally excluded).
#
# Env overrides:
#   E2B_COMPOSE_DIR  Directory containing sandbox/bare-metal/compose.yaml (default: /opt/ton618/sandbox/bare-metal)
#   E2B_BACKUP_DIR   Destination directory for encrypted/0600 backup archives (default: /var/backups/e2b-embed)
#   E2B_KEEP_DAYS    Number of archives to keep (default: 14)
set -euo pipefail

COMPOSE_DIR="${E2B_COMPOSE_DIR:-/opt/ton618/sandbox/bare-metal}"
BACKUP_DIR="${E2B_BACKUP_DIR:-/var/backups/e2b-embed}"
KEEP_COUNT="${E2B_KEEP_DAYS:-14}"

umask 077
mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"

TS="$(date -u +%Y%m%d-%H%M%SZ)"
STAGE="$(mktemp -d "${BACKUP_DIR}/.stage-${TS}-XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT

cd "$COMPOSE_DIR"

# 1. Logical PostgreSQL dump (teams, API keys, template metadata, limits).
docker compose exec -T postgres pg_dump -U postgres -Fc postgres > "${STAGE}/postgres.dump"

# 2. Seed-state volume (/run/e2b/team-api-key, /run/e2b/api.env, /run/e2b/sdk.env).
docker compose run --rm --no-deps --entrypoint sh api-secrets -c \
  'tar -cf - -C /run/e2b .' > "${STAGE}/seed-state.tar"

# 3. Bare-metal compose config & host tuning files.
mkdir -p "${STAGE}/config"
for f in "${COMPOSE_DIR}/.env" "${COMPOSE_DIR}/compose.yaml" \
         /etc/sysctl.d/90-ton618-e2b.conf /etc/sysctl.d/90-e2b.conf \
         /etc/modules-load.d/e2b.conf /etc/modprobe.d/e2b-nbd.conf; do
  [ -f "$f" ] && cp -a "$f" "${STAGE}/config/"
done
[ -d "${COMPOSE_DIR}/env" ] && cp -a "${COMPOSE_DIR}/env" "${STAGE}/config/"

ARCHIVE="${BACKUP_DIR}/e2b-embed-${TS}.tar.gz"
tar -czf "$ARCHIVE" -C "$STAGE" .
chmod 600 "$ARCHIVE"

# Prune old archives beyond KEEP_COUNT.
ls -1t "${BACKUP_DIR}"/e2b-embed-*.tar.gz 2>/dev/null | tail -n "+$((KEEP_COUNT + 1))" | xargs -r rm -f

echo "e2b-backup: wrote ${ARCHIVE} ($(du -h "$ARCHIVE" | awk '{print $1}'))"
