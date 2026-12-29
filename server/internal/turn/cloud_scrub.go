package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A snapshot is shared by everybody in a workspace who may read its repository (TON-614). It holds the repository and what its
// setup installed, and nothing of the person whose access built it. The scrub deletes what can hold a sign-in, and then looks
// whether one is left. Then there is no snapshot.

// scrubbedPlaces are deleted, relative to a home folder.
var scrubbedPlaces = []string{
	".ton618", ".git-credentials", ".netrc", "_netrc", ".config/git/credentials", ".config/gh", ".config/glab-cli",
	".claude/.credentials.json", ".claude/projects", ".codex/auth.json", ".codex/sessions",
	".local/share/opencode/auth.json", ".config/opencode/auth.json",
	".docker/config.json", ".aws", ".azure", ".config/gcloud", ".kube", ".vault-token", ".pypirc", ".pgpass",
	".cargo/credentials", ".cargo/credentials.toml", ".terraform.d/credentials.tfrc.json", ".npm/_logs",
	".bash_history", ".zsh_history", ".python_history", ".node_repl_history", ".psql_history", ".mysql_history",
}

// AddScrubbedPlaces adds places in a home folder that hold a sign-in, for a build of ton618 that puts more into a sandbox. Call it
// while the program starts. A token with a prefix also belongs into hiddentoken.Add.
func AddScrubbedPlaces(places ...string) { scrubbedPlaces = append(scrubbedPlaces, places...) }

// otherSecrets are tokens of others, as an extended regular expression: they are never in a home folder without a reason.
const otherSecrets = `glpat-[A-Za-z0-9_-]{20,}|npm_[A-Za-z0-9]{36,}|sk-ant-[A-Za-z0-9_-]{20,}|sk-proj-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|` +
	`AKIA[A-Z0-9]{16}|eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}|-----BEGIN [A-Z ]*PRIVATE KEY`

// cloudScrubScript is the scrub for the user it runs as. It prints names of files, never what is in them.
func cloudScrubScript() string {
	var places strings.Builder
	for _, p := range scrubbedPlaces {
		places.WriteString(" " + target.ShellQuote(p))
	}
	return `set -u
bad() { echo "still present: $1" >&2; exit 1; }
[ -n "${HOME:-}" ] && [ -d "$HOME" ] && cd "$HOME" || { echo "no home folder" >&2; exit 1; }
tokens=` + target.ShellQuote(hiddentoken.Extended()+"|"+otherSecrets) + `
login='://[^/@[:space:]]+:[^/@[:space:]]+@'
for p in` + places.String() + `; do
  rm -rf -- "$p" 2>/dev/null
  if [ -e "$p" ] || [ -L "$p" ]; then bad "~/$p"; fi
done
if [ -d .ssh ]; then
  find .ssh -type f ! -name known_hosts ! -name config ! -name authorized_keys -exec rm -f {} + 2>/dev/null
fi
rm -rf /workspace/.ton618 /workspace/.drive 2>/dev/null
# Files that also say where packages come from stay, without their sign-in.
if [ -f .npmrc ]; then
  grep -viE '_auth|_password|^[[:space:]]*(username|email)[[:space:]]*=|:(username|email)[[:space:]]*=' .npmrc > .npmrc.scrub
  cat .npmrc.scrub > .npmrc && rm -f .npmrc.scrub || bad "~/.npmrc"
fi
if [ -f .gitconfig ]; then
  for s in user credential http; do git config --file .gitconfig --remove-section "$s" 2>/dev/null; done
  git config --file .gitconfig --name-only --list 2>/dev/null | grep -iE '^(credential|http)\.|^user\.' | while IFS= read -r k; do
    git config --file .gitconfig --unset-all "$k" 2>/dev/null
  done
  if git config --file .gitconfig --name-only --list 2>/dev/null | grep -qiE '^credential\.|extraheader$|^user\.'; then bad "~/.gitconfig"; fi
fi
for f in .npmrc .yarnrc .yarnrc.yml .gitconfig .config/git/config .config/pip/pip.conf .pip/pip.conf .bunfig.toml .cargo/config.toml .m2/settings.xml .gradle/gradle.properties; do
  if [ -f "$f" ] && grep -qiE "$login|_auth|npmAuthToken|<password>|<passphrase>|password[[:space:]]*=|token[[:space:]]*=" "$f"; then bad "~/$f"; fi
done
list=$(mktemp) && err=$(mktemp) || exit 1
trap 'rm -f "$list" "$err"' EXIT
# The settings of every repository: git and its helpers write sign-ins there.
for root in /workspace "$HOME"; do
  [ -d "$root" ] || continue
  find "$root" -maxdepth 4 -name node_modules -prune -o -name .git -print 2>/dev/null
done | sort -u > "$list.git"
while IFS= read -r g; do
  if [ -d "$g" ]; then
    git --git-dir="$g" config --local --name-only --list 2>/dev/null | grep -iE '^credential\.|extraheader$|^user\.|^url\.' | while IFS= read -r k; do
      git --git-dir="$g" config --local --unset-all "$k" 2>/dev/null
    done
    if git --git-dir="$g" config --local --name-only --list 2>/dev/null | grep -qiE '^credential\.|extraheader$|^user\.|^url\.' || grep -qE "$login" "$g/config" 2>/dev/null; then bad "$g/config"; fi
    find "$g" -name objects -prune -o -type f -size -2000k -print0 2>>"$err"
  fi
done < "$list.git" > "$list"
rm -f "$list.git"
# Everything else in the home folder, except other repositories and packages. What their files hold is the same for everybody.
[ ! -d /workspace ] || find /workspace -maxdepth 1 -type f -size -2000k -print0 >> "$list" 2>>"$err"
find "$HOME" -xdev -mindepth 1 \( -name node_modules -o -name site-packages -o -path "$HOME/.cache" -o -path "$HOME/.npm/_cacache" -o -path "$HOME/.bun/install" \
  -o -path "$HOME/.cargo/registry" -o -path "$HOME/.cargo/git" -o -path "$HOME/.rustup" -o -path "$HOME/go/pkg" -o -path "$HOME/.gradle/caches" \
  -o -path "$HOME/.m2/repository" -o -path "$HOME/.nvm/versions" -o -path "$HOME/.local/share/pnpm" -o -path "$HOME/.local/share/uv" \
  -o \( -type d -exec test -e {}/.git \; \) \) -prune -o -type f -size -2000k -print0 >> "$list" 2>>"$err"
if grep -v 'No such file or directory' "$err" | grep -q .; then bad "something that can't be read: $(grep -v 'No such file or directory' "$err" | head -n 1)"; fi
: > "$err"
found=$(xargs -0 grep -lIE -e "$tokens" < "$list" 2>"$err" | head -n 3 | tr '\n' ' ')
if [ -n "$found" ]; then bad "what looks like a token in $found"; fi
if grep -v 'No such file or directory' "$err" | grep -q .; then bad "something that can't be read: $(grep -v 'No such file or directory' "$err" | head -n 1)"; fi
echo scrubbed`
}

// rootScrubScript is the part that only root can do: its own home folder, what the start of the agent leaves, and temporary files.
func rootScrubScript() string {
	return `rm -rf /run/ton618-key-* /opt/ton618/ton618-key-* /dev/shm/ton618-key-* 2>/dev/null
find /tmp /var/tmp /dev/shm -xdev -type f -exec rm -f {} + 2>/dev/null
for f in /run/ton618-key-* /opt/ton618/ton618-key-* /dev/shm/ton618-key-*; do
  if [ -e "$f" ]; then echo "still present: $f" >&2; exit 1; fi
done
found=$(grep -rlIE -e ` + target.ShellQuote(hiddentoken.Extended()) + ` /etc /run /opt/ton618 /var/lib/ton618 2>/dev/null | head -n 1)
if [ -n "$found" ]; then echo "still present: what looks like a token in $found" >&2; exit 1; fi
export HOME=/root
( ` + cloudScrubScript() + `
) || exit 1
if grep -qiE '://[^/@[:space:]]+:[^/@[:space:]]+@|extraheader' /etc/gitconfig 2>/dev/null; then echo "still present: a sign-in in /etc/gitconfig" >&2; exit 1; fi`
}

// Scrub removes what can hold a sign-in from a prebuild sandbox and looks whether one is left. The snapshot is never taken when
// it fails.
func (r cloudSetupRunner) Scrub(ctx context.Context, st *sandbox.Started, logf func(string)) error {
	rt, ok := r.c.resolveNode(st.NodeID)
	if !ok {
		return errors.New("the prebuild sandbox's agent is not connected")
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{NodeID: st.NodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		return err
	}
	const limit = 3 * time.Minute
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: cloudScrubScript(), Shell: true, Timeout: limit})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return errors.New(execFailure(res))
	}
	svc, _ := r.c.cloudService()
	if svc == nil {
		return errors.New("cloud is off")
	}
	root, _, err := svc.RunAsRoot(ctx, st, rootScrubScript(), limit)
	if err != nil {
		return err
	}
	if root.ExitCode != 0 {
		return errors.New(execFailure(&target.ExecResult{ExitCode: root.ExitCode, Stdout: root.Stdout, Stderr: root.Stderr}))
	}
	logf("secrets scrubbed and verified")
	return nil
}
