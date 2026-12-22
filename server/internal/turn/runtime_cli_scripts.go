package turn

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// The agent's `ton` on a computer that belongs to someone (TON-370, see runtime_cli.go):
//
//	~/.ton618/agent-cli/<hash>/cli.js        the server's bundle
//	~/.ton618/agent-cli/<hash>/package.json  {"type":"module"}
//	~/.ton618/agent-cli/<hash>/bin/ton       the only folder put on PATH, for the agent's process
//	~/.ton618/agent-cli/<hash>/zsh/.zshenv   keeps bin first when the person's .zshenv sets PATH
//	~/.ton618/agent-cli/<hash>/.node         the Node.js that runs it
//	~/.ton618/agent-cli/<hash>/.used         touched by every turn and every `ton` run
//
// <hash> is the sha256 of the first four files, so servers and versions never overwrite each
// other and one digest proves the whole copy. Nothing outside this folder is written: the
// person's own `ton`, ~/.local/bin and their shell files stay as they are.

const minCLINodeVersion = "20.19"

const runtimeCLIPackageJSON = `{"private":true,"type":"module"}` + "\n"

const runtimeCLIWrapper = `#!/bin/sh
# ton618: the ton CLI of the server this agent works for. It is on the agent's PATH only.
d=${0%/*}/..
touch "$d/.used" 2>/dev/null
n=
[ -r "$d/.node" ] && read -r n < "$d/.node"
[ -n "$n" ] && [ -x "$n" ] || n=$(command -v node)
if [ -z "$n" ]; then echo "ton: Node.js ` + minCLINodeVersion + ` or later is not installed on this computer" >&2; exit 127; fi
exec "$n" "$d/cli.js" "$@"
`

// A zsh that only reads .zshenv (zsh -c) keeps this folder as ZDOTDIR, so nested shells are
// covered too. Login and interactive shells go on with the person's own files.
const runtimeCLIZshenv = `# ton618: the person's own .zshenv, then the agent's ton first on PATH.
_ton618_zdotdir=$ZDOTDIR
ZDOTDIR=${TON618_USER_ZDOTDIR:-$HOME}
[ -f "$ZDOTDIR/.zshenv" ] && . "$ZDOTDIR/.zshenv"
[ -n "$TON618_CLI_BIN" ] && export PATH="$TON618_CLI_BIN:$PATH"
[[ -o login || -o interactive ]] || ZDOTDIR=$_ton618_zdotdir
unset _ton618_zdotdir
`

// runtimeCLIKey names a copy after everything in it.
func runtimeCLIKey(b cliBundle) string {
	h := sha256.New()
	h.Write(b.data)
	h.Write([]byte(runtimeCLIPackageJSON + runtimeCLIWrapper + runtimeCLIZshenv))
	return hex.EncodeToString(h.Sum(nil))
}

// systemNodes is where Node.js usually is when it isn't on PATH.
var systemNodes = "/opt/homebrew/bin/node /usr/local/bin/node"

// runtimeCLILib is shared by the prepare and install scripts, which run under any POSIX sh.
const runtimeCLILib = `umask 077
if [ -z "$HOME" ]; then echo "HOME is not set" >&2; exit 5; fi
root="$HOME/.ton618/agent-cli"; d="$root/$key"
digest() {
  if command -v sha256sum >/dev/null 2>&1; then set -- sha256sum
  elif command -v shasum >/dev/null 2>&1; then set -- shasum -a 256
  elif command -v openssl >/dev/null 2>&1; then set -- openssl dgst -sha256 -r
  else return 1; fi
  cat "$d/cli.js" "$d/package.json" "$d/bin/ton" "$d/zsh/.zshenv" 2>/dev/null | "$@" | cut -c1-64
}
starts() { "$1" "$d/cli.js" --version </dev/null >/dev/null 2>&1; }
pick_node() {
  n=; [ -r "$d/.node" ] && read -r n < "$d/.node"
  [ -n "$n" ] && [ -x "$n" ] && return 0
  first=
  for n in "$(command -v node)" $system_nodes "$HOME/n/bin/node" \
    "$HOME/.volta/bin/node" "$HOME"/.nvm/versions/node/*/bin/node \
    "$HOME"/.local/share/fnm/node-versions/*/installation/bin/node \
    "$HOME"/.local/share/mise/installs/node/*/bin/node "$HOME"/.asdf/installs/nodejs/*/bin/node \
    "$(command -v bun)" "$HOME/.bun/bin/bun"; do
    [ -n "$n" ] && [ -x "$n" ] || continue
    case $n in */bun) ;; *) [ -n "$first" ] || first=$n ;; esac
    if starts "$n"; then printf '%s\n' "$n" > "$d/.node.$$" && mv -f "$d/.node.$$" "$d/.node"; return 0; fi
  done
  [ -n "$first" ] && printf 'tried=%s\n' "$("$first" --version </dev/null 2>/dev/null | head -n 1)"
  return 1
}
finish() {
  printf 'home=%s\npath=%s\nzdotdir=%s\n' "$HOME" "$PATH" "$ZDOTDIR"
  [ -f "${ZDOTDIR:-$HOME}/.zshenv" ] && echo zshenv=1
  if pick_node; then echo state=ready; else echo state=no_node; fi
}
`

func runtimeCLIVars(key string) string {
	return "key=" + target.ShellQuote(key) + "\nsystem_nodes=" + target.ShellQuote(systemNodes) + "\n"
}

// runtimeCLIPrepareScript marks the copy as used, then checks it: state=ready, no_node or missing.
func runtimeCLIPrepareScript(key string) string {
	return runtimeCLIVars(key) + runtimeCLILib + `[ -d "$d" ] && touch "$d/.used" 2>/dev/null
if [ -x "$d/bin/ton" ] && [ "$(digest)" = "$key" ]; then finish; else echo state=missing; fi
`
}

// runtimeCLIInstallScript reads the bundle from stdin. Each file is written beside its place and
// renamed, so a turn using the same copy never sees half a file. It then removes the copies no
// turn and no `ton` run used for 14 days. One is moved aside first, and put back when it was
// used in that moment.
func runtimeCLIInstallScript(key string) string {
	return runtimeCLIVars(key) + runtimeCLILib + `mkdir -p "$d/bin" "$d/zsh" || exit 5
next="$d/.next-$$"
trap 'rm -f "$next"' EXIT
put() { cat > "$next" && chmod "$2" "$next" && mv -f "$next" "$d/$1"; }
put cli.js 600 || exit 5
printf '%s' ` + target.ShellQuote(runtimeCLIPackageJSON) + ` | put package.json 600 || exit 5
printf '%s' ` + target.ShellQuote(runtimeCLIZshenv) + ` | put zsh/.zshenv 600 || exit 5
printf '%s' ` + target.ShellQuote(runtimeCLIWrapper) + ` | put bin/ton 700 || exit 5
touch "$d/.used" || exit 5
if ! got=$(digest); then echo "no sha256 tool to check the copy" >&2; exit 4; fi
if [ "$got" != "$key" ]; then rm -f "$d/cli.js"; echo "the copy arrived damaged" >&2; exit 4; fi
finish
cd "$root" || exit 0
unused() { [ -n "$(find "$1/.used" -prune -mtime +14 2>/dev/null)" ]; }
for c in *; do
  [ "$c" != "$key" ] && [ "${#c}" -eq 64 ] && [ -d "$c" ] && [ ! -L "$c" ] || continue
  unused "$c" || continue
  mv "$c" ".old-$c-$$" 2>/dev/null || continue
  if unused ".old-$c-$$" || [ -e "$c" ]; then rm -rf "./.old-$c-$$"; else mv ".old-$c-$$" "$c"; fi
done
for c in .old-*; do [ -d "$c" ] && unused "$c" && rm -rf "./$c"; done
exit 0
`
}

// loginPathScript prints the PATH the person's own shell ends up with. Codex used to take it from
// its shell snapshot, which is off for our turns (harness.TurnRequest.ShellEnv).
const loginPathScript = `s=$(getent passwd "$(id -un)" 2>/dev/null | cut -d: -f7)
[ -n "$s" ] || s=$SHELL
[ -n "$s" ] && [ -x "$s" ] || s=$(command -v zsh || command -v bash)
case ${s##*/} in
  zsh) rc='${ZDOTDIR:-$HOME}/.zshrc' ;;
  bash) rc='$HOME/.bashrc' ;;
  *) exit 0 ;;
esac
DISABLE_AUTO_UPDATE=true ZSH_TMUX_AUTOSTART=false "$s" -lc '[ -f "'"$rc"'" ] && . "'"$rc"'" >/dev/null 2>&1
printf "\nton618_login_path=%s\n" "$PATH"' </dev/null 2>/dev/null
`
