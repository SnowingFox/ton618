#!/usr/bin/env bash
# Nightly config backup of e2bd (sandboxes themselves are ephemeral).
set -euo pipefail

BACKUP_DIR="${E2BD_BACKUP_DIR:-/var/backups/e2bd}"
KEEP_COUNT="${E2BD_KEEP_DAYS:-14}"

umask 077
mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"

TS="$(date -u +%Y%m%d-%H%M%SZ)"
ARCHIVE="${BACKUP_DIR}/e2bd-config-${TS}.tar.gz"

tar -czf "$ARCHIVE" -C / \
  etc/e2bd \
  etc/docker/daemon.json \
  etc/systemd/system/e2bd.service \
  var/lib/e2bd/state/state.json \
  2>/dev/null || true

chmod 600 "$ARCHIVE"
ls -1t "${BACKUP_DIR}"/e2bd-config-*.tar.gz 2>/dev/null | tail -n "+$((KEEP_COUNT + 1))" | xargs -r rm -f
echo "e2bd-backup: wrote ${ARCHIVE}"
