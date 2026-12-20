#!/bin/sh
set -eu

database_url=${DATABASE_URL:?DATABASE_URL must point at a disposable test database}
case "$database_url" in
  *ton618_test_*) ;;
  *) echo "visual diff requires a ton618_test_* database" >&2; exit 2 ;;
esac

api_target=${TON618_API_TARGET:-}
case "$api_target" in
  *:8618*|*127.0.0.1:8618*) echo "refusing the live API port" >&2; exit 2 ;;
esac

web_url=${VISUAL_BASE_URL:-http://127.0.0.1:5180}
case "$web_url" in
  *:5178*) echo "refusing the live web port" >&2; exit 2 ;;
esac

export HOME="${TMPDIR:-/tmp}/ton618-visual-home.$$"
mkdir -p "$HOME"
export PATH="$PWD/scripts/visual-diff/stubs:$PATH"

bun scripts/visual-diff/capture.mjs
bun scripts/visual-diff/diff.mjs
