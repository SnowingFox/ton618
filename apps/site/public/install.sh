#!/bin/sh
# Install ton618-daemon, the program that connects a computer to ton618.
#
#   curl -fsSL https://ton618.ai-skills.sh/install.sh | sh
#   curl -fsSL <server>/install.sh | sh -s -- --server <server> --key <setup key>
#
# It downloads the binary for this OS and CPU (from the latest GitHub release, or from the
# server that served this script when it hosts its own), checks its sha256 (and detached
# signature when TON618_RELEASE_PUBLIC_KEY is configured), and puts it in a directory on your
# PATH (no sudo). With --server and --key (the command the app's Add a device dialog copies) it
# then pairs this computer in one go (`ton618-daemon pair`), which installs a background
# service, so the computer stays online after the terminal closes and after a restart. Without
# them it does not pair or start anything. If that service is already installed, it restarts on
# the new binary by itself once no agent is running.
#
# Options (after `sh -s --`):
#   --server <url>      the server to pair with
#   --key <setup key>   single-use setup key from Add a device (pairs without approval)
#   --name <name>       display name for this computer (default: its hostname)
#   --force             pair again even if this computer is already paired with the server
#
# Environment:
#   TON618_VERSION            release tag to install (default: latest), e.g. v0.2.1
#   TON618_INSTALL_DIR        where to put the binary (default: first writable of
#                             /opt/homebrew/bin, /usr/local/bin, ~/.local/bin)
#   TON618_RELEASES           base URL of the releases (default: GitHub SnowingFox/ton618)
#   TON618_DOWNLOAD_BASE      a folder URL with ton618-daemon-<os>-<arch> and
#                             ton618-daemon-checksums.txt (a server that hosts its own builds)
#   TON618_RELEASE_PUBLIC_KEY optional minisign public key (RW... or .pub file) or Ed25519 PEM
#                             public key (file or inline) to verify checksums signature
#   TON618_VERIFY_SIG         set to 1 to require signature verification (fails if key unset)
set -eu

# @server-defaults@ (a server that serves this script sets its own defaults on this line)
REPO_RELEASES="${TON618_RELEASES:-https://github.com/SnowingFox/ton618/releases}"
VERSION="${TON618_VERSION:-latest}"
DOWNLOAD_BASE="${TON618_DOWNLOAD_BASE:-}"
RELEASE_PUBLIC_KEY="${TON618_RELEASE_PUBLIC_KEY:-}"
VERIFY_SIG="${TON618_VERIFY_SIG:-0}"
PAIR_SERVER="${TON618_PAIR_SERVER:-}"
SETUP_KEY="${TON618_SETUP_KEY:-}"
PAIR_NAME=""
PAIR_FORCE=0
BIN=ton618-daemon

say() { printf '%s\n' "$*"; }
fail() { printf 'ton618: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --server) [ $# -ge 2 ] || fail "--server needs a URL"; PAIR_SERVER="$2"; shift 2 ;;
    --server=*) PAIR_SERVER="${1#--server=}"; shift ;;
    --key) [ $# -ge 2 ] || fail "--key needs a setup key"; SETUP_KEY="$2"; shift 2 ;;
    --key=*) SETUP_KEY="${1#--key=}"; shift ;;
    --name) [ $# -ge 2 ] || fail "--name needs a name"; PAIR_NAME="$2"; shift 2 ;;
    --name=*) PAIR_NAME="${1#--name=}"; shift ;;
    --force) PAIR_FORCE=1; shift ;;
    --force=*)
      case "${1#--force=}" in
        1 | [Tt] | [Tt][Rr][Uu][Ee] | [Yy][Ee][Ss] | [Oo][Nn]) PAIR_FORCE=1 ;;
        0 | [Ff] | [Ff][Aa][Ll][Ss][Ee] | [Nn][Oo] | [Oo][Ff][Ff]) PAIR_FORCE=0 ;;
        *) fail "invalid value for --force: ${1#--force=} (use true or false)" ;;
      esac
      shift
      ;;
    *) fail "unknown option $1 (use --server, --key, --name, --force)" ;;
  esac
done
if [ -n "$SETUP_KEY" ] && [ -z "$PAIR_SERVER" ]; then
  fail "--key needs --server"
fi
if [ "$PAIR_FORCE" -eq 1 ] && [ -z "$PAIR_SERVER" ]; then
  fail "--force needs --server"
fi

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "unsupported OS $(uname -s); ton618-daemon runs on macOS and Linux" ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) fail "unsupported CPU $(uname -m); ton618-daemon is built for arm64 and amd64" ;;
esac

url_origin() {
  case "$1" in
    https://*)
      rest="${1#https://}"
      printf 'https://%s' "${rest%%/*}"
      ;;
    http://*)
      rest="${1#http://}"
      printf 'http://%s' "${rest%%/*}"
      ;;
    *)
      printf ''
      ;;
  esac
}

check_effective_url() {
  orig="$1"
  eff="$2"
  dest="$3"
  if [ -z "$eff" ]; then
    rm -f "$dest"
    fail "couldn't determine effective URL for $orig"
  fi
  case "$eff" in
    *"/.."* | *"../"* | *"\\"*)
      rm -f "$dest"
      fail "refused path-traversal redirect to $eff"
      ;;
  esac
  case "$orig" in
    https://*)
      case "$eff" in
        https://*) ;;
        *)
          rm -f "$dest"
          fail "refused HTTPS downgrade redirect to $eff"
          ;;
      esac
      ;;
  esac
  orig_origin="$(url_origin "$orig")"
  eff_origin="$(url_origin "$eff")"
  if [ "$eff_origin" = "$orig_origin" ]; then
    return 0
  fi
  case "$orig" in
    http://*)
      if [ "$eff_origin" = "https://${orig_origin#http://}" ]; then
        return 0
      fi
      ;;
  esac
  case "$eff_origin" in
    https://objects.githubusercontent.com | https://release-assets.githubusercontent.com)
      return 0
      ;;
    https://github.com)
      case "$eff" in
        "${REPO_RELEASES%/}/"*) return 0 ;;
      esac
      ;;
  esac
  rm -f "$dest"
  fail "refused redirect to untrusted URL: $eff"
}

if command -v curl >/dev/null 2>&1; then
  fetch() {
    case "$1" in
      https://*)
        eff="$(curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 --max-redirs 5 --retry 2 -w '%{url_effective}' -o "$2" "$1")" || return 1
        check_effective_url "$1" "$eff" "$2"
        ;;
      http://*)
        eff="$(curl -fsSL --proto '=http,https' --proto-redir '=http,https' --max-redirs 5 --retry 2 -w '%{url_effective}' -o "$2" "$1")" || return 1
        check_effective_url "$1" "$eff" "$2"
        ;;
      *)
        fail "unsupported download URL scheme: $1"
        ;;
    esac
  }
elif command -v wget >/dev/null 2>&1; then
  wget_help="$(wget --help 2>&1 || true)"
  wget_has() { printf '%s\n' "$wget_help" | grep -q -- "$1"; }
  resolve_redirect_url() {
    base_url="$1"
    loc="$2"
    case "$loc" in
      https://* | http://*) printf '%s' "$loc" ;;
      //*)
        case "$base_url" in
          https://*) printf 'https:%s' "$loc" ;;
          http://*) printf 'http:%s' "$loc" ;;
          *) printf '%s' "$loc" ;;
        esac
        ;;
      /*) printf '%s%s' "$(url_origin "$base_url")" "$loc" ;;
      [A-Za-z]*:*) printf '%s' "$loc" ;;
      *) printf '%s/%s' "${base_url%/*}" "$loc" ;;
    esac
  }
  fetch() {
    orig="$1"
    dest="$2"
    case "$orig" in
      https://*)
        if ! wget_has '--https-only' || ! wget_has '--max-redirect' || ! wget_has '--server-response'; then
          fail "wget does not support HTTPS-only pinned redirects (--https-only/--max-redirect/--server-response); install curl or upgrade wget"
        fi
        ;;
      http://*)
        if ! wget_has '--max-redirect' || ! wget_has '--server-response'; then
          fail "wget does not support pinned redirects (--max-redirect/--server-response); install curl or upgrade wget"
        fi
        ;;
      *)
        fail "unsupported download URL scheme: $orig"
        ;;
    esac
    cur="$orig"
    hop=0
    hdrs="$tmp/wget-headers"
    while [ "$hop" -le 5 ]; do
      : >"$hdrs"
      case "$cur" in
        https://*)
          if wget_has '--secure-protocol'; then
            set -- -q --server-response --max-redirect=0 --https-only --secure-protocol=TLSv1_2 -O "$dest" "$cur"
          else
            set -- -q --server-response --max-redirect=0 --https-only -O "$dest" "$cur"
          fi
          ;;
        http://*)
          set -- -q --server-response --max-redirect=0 -O "$dest" "$cur"
          ;;
        *)
          rm -f "$dest"
          fail "unsupported download URL scheme: $cur"
          ;;
      esac
      rc=0
      wget "$@" 2>"$hdrs" || rc=$?
      if [ "$rc" -eq 0 ]; then
        check_effective_url "$orig" "$cur" "$dest"
        return 0
      fi
      status="$(awk '/^[[:space:]]*HTTP\/[0-9.]+[[:space:]]+[0-9][0-9][0-9]/ { code=$2 } END { print code }' "$hdrs")"
      loc="$(awk '{
        line=$0; sub(/\r$/, "", line);
        low=tolower(line);
        if (low ~ /^[[:space:]]*location:[[:space:]]*/) {
          sub(/^[[:space:]]*[^:]+:[[:space:]]*/, "", line);
          sub(/[[:space:]]+\[following\][[:space:]]*$/, "", line);
          val=line;
        }
      } END { print val }' "$hdrs")"
      case "$status" in
        301 | 302 | 303 | 307 | 308)
          [ -n "$loc" ] || { rm -f "$dest"; return 1; }
          if [ "$hop" -ge 5 ]; then
            rm -f "$dest"
            fail "too many redirects for $orig"
          fi
          next="$(resolve_redirect_url "$cur" "$loc")"
          check_effective_url "$orig" "$next" "$dest"
          cur="$next"
          hop=$((hop + 1))
          rm -f "$dest"
          ;;
        *)
          rm -f "$dest"
          return 1
          ;;
      esac
    done
    rm -f "$dest"
    fail "too many redirects for $orig"
  }
else
  fail "needs curl or wget"
fi

if [ -n "$DOWNLOAD_BASE" ]; then
  base="${DOWNLOAD_BASE%/}"
elif [ "$VERSION" = latest ]; then
  resolved_tag=""
  if command -v curl >/dev/null 2>&1; then
    case "$REPO_RELEASES" in
      https://*)
        redir="$(curl -fsS --proto '=https' --tlsv1.2 --max-redirs 0 -o /dev/null -w '%{redirect_url}' "${REPO_RELEASES%/}/latest" 2>/dev/null || true)"
        case "$redir" in
          "${REPO_RELEASES%/}/tag/"*)
            cand="${redir#"${REPO_RELEASES%/}/tag/"}"
            cand="${cand%%[?/#]*}"
            case "$cand" in
              "" | *[!A-Za-z0-9._-]*) ;;
              *) resolved_tag="$cand" ;;
            esac
            ;;
        esac
        ;;
    esac
  fi
  if [ -n "$resolved_tag" ]; then
    base="${REPO_RELEASES%/}/download/$resolved_tag"
  else
    base="${REPO_RELEASES%/}/latest/download"
  fi
else
  base="${REPO_RELEASES%/}/download/$VERSION"
fi
asset="$BIN-$os-$arch"

tmp="$(mktemp -d 2>/dev/null || mktemp -d -t ton618)"
trap 'rm -rf "$tmp"' EXIT INT TERM

verify_checksums_sig() {
  sums_file="$1"
  case "$VERIFY_SIG" in
    1 | true | yes | on)
      [ -n "$RELEASE_PUBLIC_KEY" ] || fail "TON618_VERIFY_SIG=1 requires TON618_RELEASE_PUBLIC_KEY"
      ;;
  esac
  [ -n "$RELEASE_PUBLIC_KEY" ] || return 0

  key_is_pem=0
  keyfile=""
  case "$RELEASE_PUBLIC_KEY" in
    *"-----BEGIN "*)
      key_is_pem=1
      keyfile="$tmp/release.pub.pem"
      printf '%s\n' "$RELEASE_PUBLIC_KEY" >"$keyfile"
      ;;
    *)
      if [ -f "$RELEASE_PUBLIC_KEY" ] && grep -q -- '-----BEGIN ' "$RELEASE_PUBLIC_KEY" 2>/dev/null; then
        key_is_pem=1
        keyfile="$RELEASE_PUBLIC_KEY"
      fi
      ;;
  esac

  if [ "$key_is_pem" -eq 1 ]; then
    command -v openssl >/dev/null 2>&1 || fail "openssl is required to verify Ed25519 PEM checksums signature"
    fetch "$base/$BIN-checksums.txt.sig" "$tmp/checksums.txt.sig" || fail "couldn't download checksums signature ($base/$BIN-checksums.txt.sig)"
    openssl pkeyutl -verify -pubin -inkey "$keyfile" -rawin -in "$sums_file" -sigfile "$tmp/checksums.txt.sig" >/dev/null 2>&1 ||
      fail "checksums signature verification failed"
    return 0
  fi

  command -v minisign >/dev/null 2>&1 || fail "minisign is required to verify minisign checksums signature"
  fetch "$base/$BIN-checksums.txt.minisig" "$tmp/checksums.txt.minisig" || fail "couldn't download checksums signature ($base/$BIN-checksums.txt.minisig)"
  if [ -f "$RELEASE_PUBLIC_KEY" ]; then
    minisign -Vm "$sums_file" -x "$tmp/checksums.txt.minisig" -p "$RELEASE_PUBLIC_KEY" >/dev/null 2>&1 ||
      fail "checksums signature verification failed"
  else
    minisign -Vm "$sums_file" -x "$tmp/checksums.txt.minisig" -P "$RELEASE_PUBLIC_KEY" >/dev/null 2>&1 ||
      fail "checksums signature verification failed"
  fi
}

say "Downloading ${asset}..."
fetch "$base/$BIN-checksums.txt" "$tmp/checksums.txt" || fail "couldn't download the checksums"
verify_checksums_sig "$tmp/checksums.txt"

want="$(awk -v f="$asset" '$2 == f || $2 == "*"f { print tolower($1); exit }' "$tmp/checksums.txt")"
case "$want" in
  "" | *[!0-9a-f]*) fail "invalid or missing checksum for $asset" ;;
esac
[ "${#want}" -eq 64 ] || fail "invalid checksum length for $asset"

fetch "$base/$asset" "$tmp/$BIN" || fail "couldn't download $base/$asset"

if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$tmp/$BIN" | awk '{ print tolower($1) }')"
else
  got="$(shasum -a 256 "$tmp/$BIN" | awk '{ print tolower($1) }')"
fi
[ "$got" = "$want" ] || fail "checksum mismatch for $asset"
chmod 755 "$tmp/$BIN"

on_path() {
  case ":$PATH:" in *":$1:"*) return 0 ;; esac
  return 1
}
dir="${TON618_INSTALL_DIR:-}"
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
  if [ -n "$PAIR_NAME" ]; then
    set -- "$@" --name "$PAIR_NAME"
  fi
  if [ "$PAIR_FORCE" -eq 1 ]; then
    set -- "$@" --force
  fi
  # The key goes through the environment, not argv (other users can read process lists).
  TON618_SETUP_KEY="$SETUP_KEY" exec "$dir/$BIN" "$@" </dev/null
fi
say "To connect this computer, run: ton618-daemon pair --server ${TON618_SERVER_DEFAULT:-https://ton618.ai-skills.sh}"
