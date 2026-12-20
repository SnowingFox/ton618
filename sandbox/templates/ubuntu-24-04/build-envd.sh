#!/usr/bin/env bash
# Build a static linux/<arch> `envd` binary from vendored sandbox/e2b-runtime/packages/envd
# with envd-docker.patch applied in an isolated temp directory (never mutates sandbox/e2b-runtime/).
#
# Usage:
#   ./sandbox/templates/ubuntu-24-04/build-envd.sh [--arch amd64|arm64] [--out <path>] [--check]
set -euo pipefail

ARCH="$(go env GOARCH 2>/dev/null || echo amd64)"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"
OUT="${SCRIPT_DIR}/envd"
CHECK_ONLY=0

while [ $# -gt 0 ]; do
  case "$1" in
    --arch)
      shift
      [ $# -gt 0 ] || { echo "error: --arch requires amd64 or arm64" >&2; exit 2; }
      ARCH="$1"
      ;;
    --out)
      shift
      [ $# -gt 0 ] || { echo "error: --out requires a path" >&2; exit 2; }
      OUT="$1"
      ;;
    --check)
      CHECK_ONLY=1
      ;;
    -h|--help)
      echo "Usage: build-envd.sh [--arch amd64|arm64] [--out <path>] [--check]"
      exit 0
      ;;
    *)
      echo "error: unknown option: $1" >&2
      exit 2
      ;;
  esac
  shift
done

E2B_ROOT="${REPO_ROOT}/sandbox/e2b-runtime"
PATCH_FILE="${SCRIPT_DIR}/envd-docker.patch"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ton618-envd-build-XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

mkdir -p "${TMP_DIR}/packages"
cp -a "${E2B_ROOT}/packages/envd" "${TMP_DIR}/packages/envd"
cp -a "${E2B_ROOT}/packages/shared" "${TMP_DIR}/packages/shared"

git apply --directory="${TMP_DIR}" --unsafe-paths "$PATCH_FILE" 2>/dev/null || \
  (cd "$TMP_DIR" && patch -p1 < "$PATCH_FILE")

echo "build-envd: envd-docker.patch applied cleanly"

if [ "$CHECK_ONLY" -eq 1 ]; then
  (cd "${TMP_DIR}/packages/envd" && GOWORK=off go test ./internal/port/...)
  echo "build-envd: check passed"
  exit 0
fi

echo "build-envd: compiling static linux/${ARCH} envd -> ${OUT}"
(
  cd "${TMP_DIR}/packages/envd"
  GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="${ARCH}" \
    go build -mod=readonly -trimpath -ldflags "-s -w" -o "${OUT}.tmp" .
)
mv "${OUT}.tmp" "${OUT}"
chmod 0755 "${OUT}"
echo "build-envd: wrote ${OUT} ($(du -h "$OUT" | awk '{print $1}'))"
