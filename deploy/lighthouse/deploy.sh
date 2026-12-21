#!/usr/bin/env bash
# Deploy ton618 to the Lighthouse host (ton618.ai-skills.sh + docs-ton618.ai-skills.sh).
#
#   deploy/lighthouse/deploy.sh [git-ref]      default: origin/main
#
# Cross-compiles ton618-server for linux/amd64 here, uploads it with a `git archive` of the
# ref, then on the host: provisions what is missing (remote.sh setup), builds apps/site,
# apps/docs and the `ton` CLI bundle (/opt/ton618/share/ton618/cli.js, which the server syncs
# into cloud sandboxes), switches /opt/ton618/current, hands ton618-server and ton618-gateway over to the
# new binaries without cutting running turns or model streams (TON-145; README: Deploys) and
# restarts site + docs.
#
# Env: TON618_DEPLOY_HOST (ubuntu@170.106.106.170), TON618_DEPLOY_KEY (~/.ssh/id_ed25519_ton618_deploy)
# SSH goes through the Cloudflare tunnel (public :22 is closed): this needs the ~/.ssh/config
# block for 170.106.106.170 from deploy/lighthouse/README.md (section SSH) and cloudflared.
set -euo pipefail

HOST="${TON618_DEPLOY_HOST:-ubuntu@170.106.106.170}"
KEY="${TON618_DEPLOY_KEY:-$HOME/.ssh/id_ed25519_ton618_deploy}"
REF="${1:-origin/main}"
REPO="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
HERE="$REPO/deploy/lighthouse"
SSH=(ssh -i "$KEY" -o BatchMode=yes "$HOST")

log() { printf '\033[1;32m[deploy]\033[0m %s\n' "$*"; }

cd "$REPO"
[ "$REF" = "origin/main" ] && git fetch -q origin main
REV="$(git rev-parse --short=12 "$REF^{commit}")"
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT

log "release $REV ($REF)"
git archive --format=tar.gz -o "$STAGE/source.tar.gz" "$REV"

log "building ton618-server and ton618-gateway (linux/amd64)"
tmpsrc="$STAGE/src"
mkdir -p "$tmpsrc" && tar -xzf "$STAGE/source.tar.gz" -C "$tmpsrc" server
for cmd in ton618-server ton618-gateway; do
  [ -d "$tmpsrc/server/cmd/$cmd" ] || continue
  (cd "$tmpsrc/server" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
    -ldflags="-s -w -X github.com/SnowingFox/ton618/server/internal/api.ServerRevision=$REV" \
    -o "$STAGE/$cmd" "./cmd/$cmd")
done
rm -rf "$tmpsrc"

# The host-side scripts and units come from this checkout (deploy/lighthouse).
mkdir -p "$STAGE/deploy" && cp -R "$HERE/." "$STAGE/deploy/"

REMOTE="/tmp/ton618-deploy-$REV"
log "uploading to $HOST:$REMOTE"
"${SSH[@]}" "rm -rf '$REMOTE' && mkdir -p '$REMOTE'" || {
  echo "cannot reach $HOST over SSH. Public :22 is closed; SSH goes through the Cloudflare tunnel:" >&2
  echo "add the ~/.ssh/config block from deploy/lighthouse/README.md (section SSH) and install cloudflared." >&2
  exit 1
}
rsync -az -e "ssh -i $KEY -o BatchMode=yes" "$STAGE/source.tar.gz" "$STAGE"/ton618-* "$STAGE/deploy" "$HOST:$REMOTE/"

log "remote setup"
"${SSH[@]}" "sudo bash '$REMOTE/deploy/remote.sh' setup"
log "remote release (bun install + next build, a few minutes)"
"${SSH[@]}" "sudo bash '$REMOTE/deploy/remote.sh' release '$REMOTE' '$REV'"

log "health"
PUBLIC_URL="${TON618_PUBLIC_URL:-https://ton618.ai-skills.sh}"
healthy=""
for _ in $(seq 1 30); do
  if "${SSH[@]}" "curl -fsS -o /dev/null http://127.0.0.1:8000/api/health && curl -fsS -o /dev/null http://127.0.0.1:3000/ && curl -fsS -o /dev/null http://127.0.0.1:8001/docs && systemctl is-active --quiet ton618-gateway magpie"; then
    healthy=1
    break
  fi
  sleep 2
done
if [ -z "$healthy" ]; then
  echo "services did not become healthy; check: ssh $HOST 'sudo journalctl -u ton618-server -u ton618-gateway -u magpie -u ton618-site -u ton618-docs -n 100'" >&2
  exit 1
fi

log "verifying public /sandbox-preview ingress headers ($PUBLIC_URL)"
PROBE_HDR="$STAGE/preview-probe.headers"
PROBE_STATUS="$(curl -sS -D "$PROBE_HDR" -o /dev/null -w '%{http_code}' --max-time 15 "${PUBLIC_URL%/}/sandbox-preview/deploy-health-probe")"
PROBE_CSP="$(grep -i '^content-security-policy:' "$PROBE_HDR" | head -n 1 | tr -d '\r')"
PROBE_CC="$(grep -i '^cache-control:' "$PROBE_HDR" | head -n 1 | tr -d '\r')"
if [ "$PROBE_STATUS" != "404" ] ||
   ! grep -qi 'sandbox' <<<"$PROBE_CSP" ||
   grep -qi 'allow-same-origin' <<<"$PROBE_CSP" ||
   ! grep -qi 'no-store' <<<"$PROBE_CC"; then
  echo "ERROR: public /sandbox-preview ingress check failed on $PUBLIC_URL (status=$PROBE_STATUS)" >&2
  echo "  expected: HTTP 404, Content-Security-Policy with sandbox (no allow-same-origin), Cache-Control with no-store" >&2
  cat "$PROBE_HDR" >&2
  exit 1
fi
log "deployed $REV: $PUBLIC_URL  https://docs-ton618.ai-skills.sh/docs"
exit 0
