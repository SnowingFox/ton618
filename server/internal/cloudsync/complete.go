package cloudsync

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// Complete is the proof that the remote has everything that a person or an agent made: every local commit is on one of
// its branches or tags now, no worktree has a change or an unfinished git operation, there is no stash, and root has no
// file outside the repository except ton618's own. Files that the project ignores don't count, except secret ones. It
// holds without a push too, when nothing was made.
//
// left names the secret files that are only here, when they are all that is missing. doubt says what else stands against
// the proof, or what can't be told ("" = proven). err: the check itself did not work, so another try can.
func (p BranchPush) Complete(ctx context.Context, root string) (left []string, doubt string, err error) {
	changed, ignored, doubt, err := p.look(ctx, root)
	if err != nil || doubt != "" {
		return nil, doubt, err
	}
	for _, entry := range changed { // "XY name"
		if len(entry) < 4 || !IsSecretPath(entry[3:]) {
			return nil, "files are not committed", nil
		}
		left = append(left, entry[3:])
	}
	for _, name := range ignored {
		switch {
		case installed(name):
		case strings.HasSuffix(name, "/"): // git doesn't look into a repository inside this one
			return nil, "there is another repository in " + name, nil
		case IsSecretPath(name):
			left = append(left, name)
		}
	}
	slices.Sort(left)
	return slices.Compact(left), "", nil
}

// Untouched is the proof that nobody made anything since the checkout: as Complete, and there is no ignored file either,
// except installed packages. Such a sandbox can end without a warning, so what is unclear counts as touched.
func (p BranchPush) Untouched(ctx context.Context, root string) (bool, error) {
	changed, ignored, doubt, err := p.look(ctx, root)
	return err == nil && doubt == "" && len(changed) == 0 && !slices.ContainsFunc(ignored, func(name string) bool { return !installed(name) }), err
}

// look runs completeScript: the changes and the ignored files of all worktrees, or what stands against a proof.
func (p BranchPush) look(ctx context.Context, root string) (changed, ignored []string, doubt string, err error) {
	if root == "" {
		return nil, nil, "", errors.New("the sandbox's workspace is unknown")
	}
	out, err := p.runIn(ctx, "readonly=1\n", "root="+shQuote(root)+"\n"+completeScript, nil)
	if err != nil {
		return nil, nil, "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	switch {
	case lines[0] == "" || lines[0] == "complete" && len(lines) != 3: // no answer is no proof
		return nil, nil, "", errors.New("the check gave no full answer")
	case lines[0] != "complete":
		return nil, nil, lines[0], nil
	}
	if changed, err = decodeNames(lines[1]); err != nil {
		return nil, nil, "", err
	}
	ignored, err = decodeNames(lines[2])
	return changed, ignored, "", err
}

// installed reports whether a package manager put the file there. Test keys and the like are in many packages, and
// nobody keeps work in one.
func installed(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == "node_modules" || part == "site-packages" {
			return true
		}
	}
	return false
}

// completeScript prints what stands against a complete push, or "complete", the changes and the ignored files. A git
// command that fails ends it.
const completeScript = `no() { echo "$1"; exit 0; }
if [ -z "$sha" ]; then no "nothing is committed"; fi
git worktree list --porcelain > "$tmp/list"
sed -n 's/^worktree //p' "$tmp/list" > "$tmp/trees"
: > "$tmp/ignored"
: > "$tmp/status"
while IFS= read -r tree; do
  if [ ! -d "$tree" ]; then no "a worktree is missing"; fi
  git -C "$tree" status --porcelain=v1 -z --no-renames --untracked-files=all --ignore-submodules=none >> "$tmp/status"
  for f in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG rebase-merge rebase-apply; do
    if [ -e "$(cd "$tree" && git rev-parse --path-format=absolute --git-path "$f")" ]; then no "a git operation is not finished"; fi
  done
  git -C "$tree" ls-files -z --others --ignored --exclude-standard >> "$tmp/ignored"
  if [ -n "$(git -C "$tree" ls-files --stage | grep '^160000' || :)" ]; then no "there are submodules"; fi
done < "$tmp/trees"
if git rev-parse -q --verify refs/stash > /dev/null; then no "there is a stash"; fi
url=$(git remote get-url --push --all origin)
if [ "$(printf '%s\n' "$url" | wc -l)" -ne 1 ]; then no "origin pushes to more than one address"; fi
git ls-remote -- "$url" HEAD 'refs/heads/*' 'refs/tags/*' > "$tmp/heads"
fetch_moved_heads
awk '$1 ~ /^[0-9a-f]+$/ { print "^" $1 }' "$tmp/heads" > "$tmp/range"
git rev-list --ignore-missing --exclude='refs/remotes/*' --all --max-count=1 --stdin < "$tmp/range" > "$tmp/commits"
if [ -s "$tmp/commits" ]; then no "there are commits that are not on the remote"; fi
if [ ! -d "$root" ]; then no "the workspace is missing"; fi
root=$(cd "$root" && pwd -P)
set -- "$root" -path "$root/.drive" -prune -o -path "$root/.ton618" -prune
while IFS= read -r tree; do set -- "$@" -o -path "$(cd "$tree" && pwd -P)" -prune; done < "$tmp/trees"
find "$@" -o ! -type d -print > "$tmp/others"
if [ -s "$tmp/others" ]; then no "there are files outside the repository"; fi
echo complete
emit "$tmp/status"
emit "$tmp/ignored"
`
