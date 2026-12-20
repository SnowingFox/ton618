#!/usr/bin/env bash
# Sync vendored upstream E2B runtime (Apache-2.0) into sandbox/e2b-runtime/.
#
# Usage:
#   ./sandbox/scripts/sync-e2b-upstream.sh [--ref <branch|tag|sha>] [--repo <url>] [--dry-run]
#
# Clones upstream into a temporary directory, syncs files into sandbox/e2b-runtime/
# without upstream .git metadata or CI/editor boilerplate, prunes unused optional
# build-tag indirect module entries, and refreshes sandbox/e2b-runtime/UPSTREAM.md.
set -euo pipefail

REPO_URL="https://github.com/e2b-dev/runtime.git"
REF="main"
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: sync-e2b-upstream.sh [options]

Options:
  --ref <ref>     Upstream branch, tag, or full commit SHA to sync (default: main)
  --repo <url>    Upstream git URL (default: https://github.com/e2b-dev/runtime.git)
  --dry-run       Preview rsync changes without modifying sandbox/e2b-runtime/
  -h, --help      Show this help
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --ref)
      shift
      [ $# -gt 0 ] || { echo "error: --ref requires an argument" >&2; exit 2; }
      REF="$1"
      ;;
    --repo)
      shift
      [ $# -gt 0 ] || { echo "error: --repo requires an argument" >&2; exit 2; }
      REPO_URL="$1"
      ;;
    --dry-run)
      DRY_RUN=1
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
  shift
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
TARGET_DIR="${REPO_ROOT}/sandbox/e2b-runtime"
ENVD_PATCH="${REPO_ROOT}/sandbox/templates/ubuntu-24-04/envd-docker.patch"

for cmd in git rsync perl; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "error: missing required tool: $cmd" >&2; exit 1; }
done

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/e2b-runtime-sync-XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "sync-e2b-upstream: fetching ${REPO_URL} @ ${REF}"
if [[ "$REF" =~ ^[0-9a-fA-F]{40}$ ]]; then
  git init -q "$TMP_DIR/upstream"
  git -C "$TMP_DIR/upstream" remote add origin "$REPO_URL"
  git -C "$TMP_DIR/upstream" fetch --depth 1 origin "$REF"
  git -C "$TMP_DIR/upstream" checkout -q FETCH_HEAD
else
  git clone --depth 1 --branch "$REF" "$REPO_URL" "$TMP_DIR/upstream"
fi

SHA="$(git -C "$TMP_DIR/upstream" log -1 --format='%H')"
COMMIT_DATE="$(git -C "$TMP_DIR/upstream" log -1 --format='%cI')"
COMMIT_SUBJECT="$(git -C "$TMP_DIR/upstream" log -1 --format='%s')"
TODAY="$(date -u +%Y-%m-%d)"

echo "sync-e2b-upstream: resolved ${SHA} (${COMMIT_DATE}) ${COMMIT_SUBJECT}"

# Prune unused optional-build-tag (-tags=sonic) indirect module entries in the staging copy
# so --dry-run diffs match the final tree accurately.
find "$TMP_DIR/upstream/packages" \( -name 'go.mod' -o -name 'go.sum' \) -print0 \
  | xargs -0 perl -i -ne 'print unless m{github\.com/[^/]+/(sonic(/loader)?|gopkg)\s}'

RSYNC_ARGS=(
  -rlpgoD
  --checksum
  --delete
  --exclude='/.git'
  --exclude='/.github/workflows'
  --exclude='/.github/actions'
  --exclude='/.cursor'
  --exclude='/.vscode'
  --exclude='/.devcontainer'
  --exclude='/.env.local'
  --exclude='**/.env.local'
  --exclude='/UPSTREAM.md'
)

if [ "$DRY_RUN" -eq 1 ]; then
  echo "sync-e2b-upstream: dry-run diff against ${TARGET_DIR}:"
  rsync --dry-run --itemize-changes "${RSYNC_ARGS[@]}" "$TMP_DIR/upstream/" "$TARGET_DIR/"
  exit 0
fi

mkdir -p "$TARGET_DIR"
rsync "${RSYNC_ARGS[@]}" "$TMP_DIR/upstream/" "$TARGET_DIR/"

FILE_COUNT="$(find "$TARGET_DIR" -type f ! -name 'UPSTREAM.md' | wc -l | tr -d ' ')"
SIZE_HUMAN="$(du -sh "$TARGET_DIR" | awk '{print $1}')"

cat > "${TARGET_DIR}/UPSTREAM.md" <<EOF
# Upstream E2B Runtime Provenance

This directory is a vendored copy of the upstream open-source E2B Runtime
repository, tracked directly in \`ton618\` so we can customize and maintain our
bare-metal KVM / Firecracker sandbox stack alongside \`ton618\`.

## Snapshot Metadata

- **Upstream repository:** \`${REPO_URL%.git}\`
- **License:** Apache License 2.0 (see [\`LICENSE\`](./LICENSE))
- **Upstream commit SHA:** \`${SHA}\`
- **Upstream commit date:** \`${COMMIT_DATE}\`
- **Upstream commit subject:** \`${COMMIT_SUBJECT}\`
- **Vendored date:** \`${TODAY}\`
- **Vendored footprint:** ${FILE_COUNT} files, ~${SIZE_HUMAN} (excluding git metadata)

## What Is Included

- \`embed/\` — E2B Embed single-node bare-metal / Docker Compose / Kubernetes / Terraform stack
- \`packages/api/\` — E2B REST control-plane API & DB migrations
- \`packages/orchestrator/\` — Firecracker VM orchestrator & template manager
- \`packages/client-proxy/\` — Edge proxy for sandbox traffic (\`E2b-Sandbox-Id\` / \`E2b-Sandbox-Port\` and subdomain routing)
- \`packages/envd/\` — In-sandbox daemon (Connect-RPC process/PTY/filesystem/files/metrics)
- \`packages/auth/\`, \`packages/clickhouse/\`, \`packages/scheduling-api/\`, \`packages/shared/\`, \`packages/local-dev/\`, \`packages/otel-collector/\`
- \`firecracker/\` — Guest kernel & Firecracker build configs
- \`spec/\` — OpenAPI & protobuf specifications
- \`docs/\`, \`scripts/\`, \`Makefile\`, \`go.work\`, \`LICENSE\`

## Pruned / Adjusted During Vendoring

To keep this repository clean, self-contained, and compliant with repository
hygiene guards:

1. **Removed \`.git/\`** so \`sandbox/e2b-runtime/\` is tracked directly as normal
   files rather than a nested git repository.
2. **Removed upstream CI/editor metadata**: \`.github/workflows/\`,
   \`.github/actions/\`, \`.cursor/\`, \`.vscode/\`, and \`.devcontainer/\` (\`.github/assets/\`
   is retained because upstream READMEs link those diagrams).
3. **Removed local dev \`.env.local\` samples** (\`packages/*/.env.local\`,
   \`packages/shared/scripts/.env.local\`) that are gitignored at the repository
   root and contain hardcoded local development signing keys.
4. **Pruned unused optional-build-tag indirect Go module lines**: upstream
   depends on \`github.com/gin-gonic/gin\`, whose optional \`//go:build sonic\` JSON
   codec adds unused indirect \`sonic\`/\`gopkg\` entries to \`go.mod\` / \`go.sum\` in
   \`packages/{api,auth,orchestrator,shared}\`. Zero \`.go\` files in E2B import
   them, and removing those indirect lines preserves \`go build -mod=readonly\`
   and \`go list -mod=readonly\` across every package.

## Syncing With Upstream

Use [\`../scripts/sync-e2b-upstream.sh\`](../scripts/sync-e2b-upstream.sh) to pull
a newer commit or tag cleanly:

\`\`\`bash
./sandbox/scripts/sync-e2b-upstream.sh              # sync latest origin/main
./sandbox/scripts/sync-e2b-upstream.sh --ref <sha>  # pin a specific commit or tag
./sandbox/scripts/sync-e2b-upstream.sh --dry-run    # preview changes only
\`\`\`

After syncing:

1. Review \`git diff sandbox/e2b-runtime/\` (especially \`embed/compose/\` pins and
   any custom bare-metal patches we carry).
2. Verify the Docker-mode \`envd\` patch still applies cleanly:
   \`./sandbox/templates/ubuntu-24-04/build-envd.sh --check\`
3. Update the pinned commit SHA in root \`THIRD_PARTY_NOTICES.md\`.
4. Run \`bun run check:file-size\` and the forbidden-terms scan before committing.
EOF

echo ""
echo "sync-e2b-upstream: synced ${FILE_COUNT} files (${SIZE_HUMAN}) at ${SHA}"

if [ -f "$ENVD_PATCH" ]; then
  if git apply --check --directory=sandbox/e2b-runtime "$ENVD_PATCH" 2>/dev/null; then
    echo "sync-e2b-upstream: envd-docker.patch applies cleanly"
  else
    echo "sync-e2b-upstream: WARNING — envd-docker.patch needs rebasing against ${SHA}" >&2
  fi
fi

echo ""
echo "Next steps:"
echo "  1. Inspect changes:    git status && git diff --stat sandbox/e2b-runtime/"
echo "  2. Update pins:        compare sandbox/e2b-runtime/embed/compose/.env with sandbox/bare-metal/.env.example"
echo "  3. Update attribution: set commit SHA ${SHA} in THIRD_PARTY_NOTICES.md"
echo "  4. Verify checks:      bun run check:file-size"
