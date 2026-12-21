#!/bin/sh
# verify.sh <version-file>: the image build's check of the baked `ton` fallback (TON-347). It must
# exit 0 and print `ton vX.Y.Z`; the version goes to <version-file> only when both hold.
set -eu
out="$1"
v="$(ton --version 2>/dev/null)" || { echo "ton --version failed" >&2; exit 1; }
case "$v" in
"ton v"[0-9]*) ;;
*) echo "ton --version printed no version: $v" >&2; exit 1 ;;
esac
printf '%s\n' "$v" > "$out"
printf '%s\n' "$v"
