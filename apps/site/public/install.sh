#!/bin/sh
# Install galaxia-daemon, the program that connects a computer to galaxia.
#
#   curl -fsSL https://ton618.ai-skills.sh/install.sh | sh
#   curl -fsSL <server>/install.sh | sh -s -- --server <server> --key <setup key>
#
# It downloads the binary for this OS and CPU (from the latest GitHub release, or from the
# server that served this script when it hosts its own), checks its sha256, and puts it in a
# directory on your PATH (no sudo). With --server and --key (the command the app's Add a device
# dialog copies) it then pairs this computer in one go (`galaxia-daemon pair`), which installs a
# background service, so the computer stays online after the terminal closes and after a
# restart. Without them it does not pair or start anything. If that service is already
# installed, it restarts on the new binary by itself once no agent is running.
#
# Options (after `sh -s --`):
#   --server <url>      the server to pair with
#   --key <setup key>   single-use setup key from Add a device (pairs without approval)
#   --name <name>       display name for this computer (default: its hostname)
#
# Environment:
#   GALAXIA_VERSION      release tag to install (default: latest), e.g. v0.2.1
#   GALAXIA_INSTALL_DIR  where to put the binary (default: first writable of
#                       /opt/homebrew/bin, /usr/local/bin, ~/.local/bin)
#   GALAXIA_RELEASES     base URL of the releases (default: GitHub SnowingFox/ton618)
#   GALAXIA_DOWNLOAD_BASE  a folder URL with galaxia-daemon-<os>-<arch> and
#                       galaxia-daemon-checksums.txt (a server that hosts its own builds)
set -eu

# @server-defaults@ (a server that serves this script sets its own defaults on this line)
REPO_RELEASES="${GALAXIA_RELEASES:-https://github.com/SnowingFox/ton618/releases}"
VERSION="${GALAXIA_VERSION:-latest}"
DOWNLOAD_BASE="${GALAXIA_DOWNLOAD_BASE:-}"
PAIR_SERVER="${GALAXIA_PAIR_SERVER:-}"
SETUP_KEY="${GALAXIA_SETUP_KEY:-}"
PAIR_NAME=""
BIN=galaxia-daemon

say() { printf '%s\n' "$*"; }
fail() { printf 'galaxia: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --server) [ $# -ge 2 ] || fail "--server needs a URL"; PAIR_SERVER="$2"; shift 2 ;;
    --server=*) PAIR_SERVER="${1#--server=}"; shift ;;
    --key) [ $# -ge 2 ] || fail "--key needs a setup key"; SETUP_KEY="$2"; shift 2 ;;
    --key=*) SETUP_KEY="${1#--key=}"; shift ;;
    --name) [ $# -ge 2 ] || fail "--name needs a name"; PAIR_NAME="$2"; shift 2 ;;
    --name=*) PAIR_NAME="${1#--name=}"; shift ;;
    *) fail "unknown option $1 (use --server, --key, --name)" ;;
  esac
done
if [ -n "$SETUP_KEY" ] && [ -z "$PAIR_SERVER" ]; then
  fail "--key needs --server"
fi

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "unsupported OS $(uname -s); galaxia-daemon runs on macOS and Linux" ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) fail "unsupported CPU $(uname -m); galaxia-daemon is built for arm64 and amd64" ;;
esac

if [ -n "$DOWNLOAD_BASE" ]; then
  base="${DOWNLOAD_BASE%/}"
elif [ "$VERSION" = latest ]; then
  base="$REPO_RELEASES/latest/download"
else
  base="$REPO_RELEASES/download/$VERSION"
fi
asset="$BIN-$os-$arch"

if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL --retry 2 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -q -O "$2" "$1"; }
else
  fail "needs curl or wget"
fi

tmp="$(mktemp -d 2>/dev/null || mktemp -d -t galaxia)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Downloading ${asset}..."
fetch "$base/$asset" "$tmp/$BIN" || fail "couldn't download $base/$asset"
fetch "$base/$BIN-checksums.txt" "$tmp/checksums.txt" || fail "couldn't download the checksums"

want="$(awk -v f="$asset" '$2 == f || $2 == "*"f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || fail "no checksum for $asset"
if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$tmp/$BIN" | awk '{ print $1 }')"
else
  got="$(shasum -a 256 "$tmp/$BIN" | awk '{ print $1 }')"
fi
[ "$got" = "$want" ] || fail "checksum mismatch for $asset"
chmod 755 "$tmp/$BIN"

on_path() {
  case ":$PATH:" in *":$1:"*) return 0 ;; esac
  return 1
}
dir="${GALAXIA_INSTALL_DIR:-}"
if [ -z "$dir" ]; then
  for d in /opt/homebrew/bin /usr/local/bin "$HOME/.local/bin"; do
    if on_path "$d" && [ -d "$d" ] && [ -w "$d" ]; then
      dir="$d"
      break
    fi
  done
fi
[ -n "$dir" ] || dir="$HOME/.local/bin"
mkdir -p "$dir" || fail "can't create $dir"
mv -f "$tmp/$BIN" "$dir/$BIN" || fail "can't write $dir/$BIN"
if [ "$os" = darwin ]; then
  # Downloaded with curl, so there is no quarantine flag; clear it anyway in case.
  xattr -d com.apple.quarantine "$dir/$BIN" 2>/dev/null || true
fi

say "Installed $("$dir/$BIN" version 2>/dev/null || echo "$BIN") to $dir/$BIN"
if ! on_path "$dir"; then
  say ""
  say "Add it to your PATH:"
  say "  export PATH=\"$dir:\$PATH\""
fi
if [ -n "$PAIR_SERVER" ]; then
  say ""
  say "Connecting this computer to $PAIR_SERVER..."
  set -- pair --server "$PAIR_SERVER"
  [ -n "$PAIR_NAME" ] && set -- "$@" --name "$PAIR_NAME"
  # The key goes through the environment, not argv (other users can read process lists).
  GALAXIA_SETUP_KEY="$SETUP_KEY" exec "$dir/$BIN" "$@" </dev/null
fi
say "To connect this computer, run: galaxia-daemon pair --server ${GALAXIA_SERVER_DEFAULT:-https://ton618.ai-skills.sh}"
