#!/bin/sh
# Build ton618-daemon and ton618-server for every OS/arch the desktop app ships (TON-143).
# electron-builder copies apps/desktop/bin/<os>-<arch>/ into the app's Resources/bin
# (extraResources in electron-builder.yml), where daemon-manager.ts and server-manager.ts
# look for them. Without this step a packaged app has no daemon and no local server.
#
#   apps/desktop/scripts/build-bins.sh [version]
set -eu
here="$(cd "$(dirname "$0")/.." && pwd)"
root="$(cd "$here/../.." && pwd)"
version="${1:-$(cat "$root/server/cmd/ton618-daemon/VERSION" 2>/dev/null || git -C "$root" describe --tags --always --dirty 2>/dev/null || echo dev)}"
out="$here/bin"
rm -rf "$out"
for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
  os="${target%/*}"
  goarch="${target#*/}"
  # electron-builder's ${os} is mac|linux and its ${arch} is arm64|x64.
  case "$goarch" in amd64) arch=x64 ;; *) arch="$goarch" ;; esac
  case "$os" in darwin) ebos=mac ;; *) ebos="$os" ;; esac
  dir="$out/$ebos-$arch"
  mkdir -p "$dir"
  for cmd in ton618-daemon ton618-server; do
    (cd "$root/server" && CGO_ENABLED=0 GOOS="$os" GOARCH="$goarch" go build -trimpath \
      -ldflags "-s -w -X main.version=$version" -o "$dir/$cmd" "./cmd/$cmd")
  done
  printf '%s\n' "built $dir"
done
