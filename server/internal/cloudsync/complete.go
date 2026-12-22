package cloudsync

import (
	"context"
	"strings"
)

// Complete reports whether nothing that a person or an agent made is only in the sandbox: the remote has
// this branch at exactly the checkout's commit, no worktree has a change or an unfinished git operation,
// there is no stash and no other local commit that the remote lacks, and root has no file outside the
// repository except ton618's own. Files that the project ignores don't count, except secret ones. why
// says what stands against it. Everything that can't be told counts as not complete.
func (p BranchPush) Complete(ctx context.Context, root string) (ok bool, why string) {
	if root == "" {
		return false, "the sandbox's workspace is unknown"
	}
	out, err := p.run(ctx, "root="+shQuote(root)+"\n"+completeScript, nil)
	if err != nil {
		return false, err.Error()
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if lines[0] != "complete" || len(lines) != 2 {
		return false, lines[0]
	}
	ignored, err := decodeNames(lines[1])
	if err != nil {
		return false, err.Error()
	}
	for _, name := range ignored {
		if installed(name) {
			continue
		}
		if strings.HasSuffix(name, "/") { // git doesn't look into a repository inside this one
			return false, "there is another repository in " + name
		}
		if IsSecretPath(name) {
			return false, "a secret file is only here: " + name
		}
	}
	return true, ""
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

// completeScript prints what stands against a complete push, or "complete" and the ignored files. A git
// command that fails ends it.
const completeScript = `no() { echo "$1"; exit 0; }
if [ -z "$sha" ]; then no "nothing is committed"; fi
git worktree list --porcelain > "$tmp/list"
sed -n 's/^worktree //p' "$tmp/list" > "$tmp/trees"
: > "$tmp/ignored"
while IFS= read -r tree; do
  if [ ! -d "$tree" ]; then no "a worktree is missing"; fi
  git -C "$tree" status --porcelain=v1 -z --untracked-files=all --ignore-submodules=none > "$tmp/status"
  if [ -s "$tmp/status" ]; then no "files are not committed"; fi
  for f in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG rebase-merge rebase-apply; do
    if [ -e "$(cd "$tree" && git rev-parse --path-format=absolute --git-path "$f")" ]; then no "a git operation is not finished"; fi
  done
  git -C "$tree" ls-files -z --others --ignored --exclude-standard >> "$tmp/ignored"
  if [ -n "$(git -C "$tree" ls-files --stage | grep '^160000' || :)" ]; then no "there are submodules"; fi
done < "$tmp/trees"
if git rev-parse -q --verify refs/stash > /dev/null; then no "there is a stash"; fi
url=$(git remote get-url --push --all origin)
if [ "$(printf '%s\n' "$url" | wc -l)" -ne 1 ]; then no "origin pushes to more than one address"; fi
git ls-remote -- "$url" 'refs/heads/*' 'refs/tags/*' > "$tmp/heads"
if [ "$(awk -v ref="refs/heads/$cur" '$2 == ref { print $1 }' "$tmp/heads")" != "$sha" ]; then no "the remote does not have this commit"; fi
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
emit "$tmp/ignored"
`
