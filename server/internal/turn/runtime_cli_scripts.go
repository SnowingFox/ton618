package turn

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// The agent's `ton` on a computer that belongs to someone (TON-370, see runtime_cli.go):
//
//	~/.ton618/agent-cli/<hash>/cli.js        the server's bundle
//	~/.ton618/agent-cli/<hash>/bin/ton       the only folder put on PATH, for the agent's process
//	~/.ton618/agent-cli/<hash>/…             the other files in agentcli/
//	~/.ton618/agent-cli/<hash>/.ton618-cli   says that ton618 made this folder
//	~/.ton618/agent-cli/<hash>/.node         the Node.js that runs it
//	~/.ton618/agent-cli/<hash>/.used         touched by every turn and every `ton` run
//
// <hash> is the sha256 of the bundle and the files in agentcli/, so servers and versions never
// overwrite each other and one digest proves the whole copy. Nothing outside this folder is
// written: the person's own `ton`, ~/.local/bin and their shell files stay as they are.

const minCLINodeVersion = "20.19"

//go:embed agentcli
var agentCLIFiles embed.FS

// runtimeCLIFiles are the files beside cli.js, in the order they are hashed.
var runtimeCLIFiles = []struct{ path, source, mode string }{
	{"package.json", "package.json", "600"},
	{"bin/ton", "ton", "700"},
	{"zsh/.zshenv", "zshenv", "600"},
	{"bash-env", "bash-env", "600"},
	{"start-codex", "start-codex", "700"},
	{"shell-env.js", "shell-env.js", "600"},
}

func runtimeCLIFile(source string) string {
	b, err := agentCLIFiles.ReadFile("agentcli/" + source)
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}

// runtimeCLIKey names a copy after everything in it.
func runtimeCLIKey(b cliBundle) string {
	h := sha256.New()
	h.Write(b.data)
	for _, f := range runtimeCLIFiles {
		h.Write([]byte(runtimeCLIFile(f.source)))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// systemNodes is where Node.js usually is when it isn't on PATH.
var systemNodes = "/opt/homebrew/bin/node /usr/local/bin/node"

// runtimeCLILib is shared by the prepare and install scripts, which run under any POSIX sh.
const runtimeCLILib = `umask 077
if [ -z "$HOME" ]; then echo "HOME is not set" >&2; exit 5; fi
root="$HOME/.ton618/agent-cli"; d="$root/$key"
digest() {
  dir=$1
  if command -v sha256sum >/dev/null 2>&1; then set -- sha256sum
  elif command -v shasum >/dev/null 2>&1; then set -- shasum -a 256
  elif command -v openssl >/dev/null 2>&1; then set -- openssl dgst -sha256 -r
  else return 1; fi
  (cd "$dir" 2>/dev/null && cat cli.js $files 2>/dev/null) | "$@" | cut -c1-64
}
verified() { [ -f "$d/.ton618-cli" ] && [ -x "$d/bin/ton" ] && [ -x "$d/start-codex" ] && [ "$(digest "$d")" = "$key" ]; }
starts() { [ -n "$1" ] && [ -x "$1" ] && "$1" "$d/cli.js" --version </dev/null >/dev/null 2>&1; }
pick_node() {
  n=; [ -r "$d/.node" ] && read -r n < "$d/.node"
  starts "$n" && return 0
  first=
  for n in "$(command -v node)" $system_nodes "$HOME/n/bin/node" \
    "$HOME/.volta/bin/node" "$HOME"/.nvm/versions/node/*/bin/node \
    "$HOME"/.local/share/fnm/node-versions/*/installation/bin/node \
    "$HOME"/.local/share/mise/installs/node/*/bin/node "$HOME"/.asdf/installs/nodejs/*/bin/node \
    "$(command -v bun)" "$HOME/.bun/bin/bun"; do
    [ -n "$n" ] && [ -x "$n" ] || continue
    case $n in */bun) ;; *) [ -n "$first" ] || first=$n ;; esac
    if starts "$n"; then
      # bin/ton and start-codex run the recorded one, so a choice that can't be recorded is a failure.
      printf '%s\n' "$n" > "$d/.node.$$" && mv -f "$d/.node.$$" "$d/.node" && return 0
      exit 5
    fi
  done
  rm -f "$d/.node"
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
	var names []string
	for _, f := range runtimeCLIFiles {
		names = append(names, f.path)
	}
	return "key=" + target.ShellQuote(key) + "\nfiles=" + target.ShellQuote(strings.Join(names, " ")) +
		"\nsystem_nodes=" + target.ShellQuote(systemNodes) + "\n"
}

// runtimeCLIPrepareScript marks the copy as used, then checks it: state=ready, no_node or missing.
func runtimeCLIPrepareScript(key string) string {
	return runtimeCLIVars(key) + runtimeCLILib + `[ -f "$d/.used" ] && touch "$d/.used" 2>/dev/null
if verified; then finish; else echo state=missing; fi
`
}

// runtimeCLIInstallScript reads the bundle from stdin. The copy is built and checked in a folder
// of its own and then renamed into place, so a late or damaged upload never touches one that
// works. It then removes the copies no turn and no `ton` run used for 14 days: only folders with
// our name and our mark. One is moved aside first, and put back when it was used in that moment.
func runtimeCLIInstallScript(key string) string {
	var put strings.Builder
	for _, f := range runtimeCLIFiles {
		put.WriteString("printf '%s' " + target.ShellQuote(runtimeCLIFile(f.source)) + " > \"$new/" + f.path + "\" && chmod " + f.mode + " \"$new/" + f.path + "\" || exit 5\n")
	}
	return runtimeCLIVars(key) + runtimeCLILib + `if verified; then
  cat >/dev/null; touch "$d/.used"; finish; exit 0
fi
new="$root/.new-$key-$$"; old="$root/.old-$key-$$"
trap 'rm -rf "$new"' EXIT
mkdir -p "$new/bin" "$new/zsh" && : > "$new/.ton618-cli" && : > "$new/.used" || exit 5
cat > "$new/cli.js" || exit 5
` + put.String() + `if ! got=$(digest "$new"); then echo "no sha256 tool to check the copy" >&2; exit 4; fi
if ! verified; then
  if [ "$got" != "$key" ]; then echo "the copy arrived damaged" >&2; exit 4; fi
  if [ -e "$d" ]; then mv "$d" "$old" || exit 5; fi
  mv "$new" "$d" || exit 5
  rm -rf "$d/${new##*/}" "$old" # inside: another launch put its copy there first
fi
finish
cd "$root" || exit 0
is_key() {
  [ "${#1}" -eq 64 ] || return 1
  case $1 in *[!0123456789abcdef]*) return 1 ;; esac
}
is_temp() {
  t=${1#.new-}; t=${t#.old-}
  [ "$t" != "$1" ] || return 1
  case ${t##*-} in '' | *[!0123456789]*) return 1 ;; esac
  is_key "${t%-*}"
}
unused() { [ -n "$(find "$1/.used" -prune -mtime +14 2>/dev/null)" ]; }
for c in * .new-* .old-*; do
  [ "$c" != "$key" ] && [ -d "$c" ] && [ ! -L "$c" ] && [ -f "$c/.ton618-cli" ] || continue
  if is_temp "$c"; then
    unused "$c" && rm -rf "./$c"
  elif is_key "$c" && unused "$c"; then
    mv "$c" ".old-$c-$$" 2>/dev/null || continue
    if unused ".old-$c-$$" || [ -e "$c" ]; then rm -rf "./.old-$c-$$"; else mv ".old-$c-$$" "$c"; fi
  fi
done
exit 0
`
}
