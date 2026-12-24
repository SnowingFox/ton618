package cloudsync

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// Complete is the proof that a push saved everything that a person or an agent made: the remote has this branch at
// exactly the checkout's commit, no worktree has a change or an unfinished git operation, there is no stash and no other
// local commit that the remote lacks, and root has no file outside the repository except ton618's own. Files that the
// project ignores don't count, except secret ones.
//
// left names the files that are only here, when they are all that is missing: secret ones, and those that git was told
// not to look at. doubt says what else stands against the proof, or what can't be told ("" = proven); a scan that could
// not read everything proves nothing. err: the check itself did not work, so another try can.
func (p BranchPush) Complete(ctx context.Context, root string) (left []string, doubt string, err error) {
	return p.complete(ctx, root, nil, false)
}

// Checkout is the worktree of another thread in the same clone, and the branch that is its own.
type Checkout struct{ Dir, Branch string }

// CompleteOwn is Complete for one thread, where others work in worktrees of the same clone (TON-430). Only what is in the
// checkout of one of others, while it is on that thread's branch, on that branch, or in a stash made there is not looked
// at. Everything else counts, whoever made it: another worktree, a branch or a commit that belongs to nobody, a file outside.
func (p BranchPush) CompleteOwn(ctx context.Context, root string, others []Checkout) (left []string, doubt string, err error) {
	return p.complete(ctx, root, others, true)
}

func (p BranchPush) complete(ctx context.Context, root string, others []Checkout, own bool) (left []string, doubt string, err error) {
	if root == "" {
		return nil, "", errors.New("the sandbox's workspace is unknown")
	}
	scope, theirs := "whole", ""
	if own {
		scope = "own"
		for _, o := range others {
			if o.Dir == "" || o.Branch == "" || o.Branch == p.Branch || o.Branch == p.Default || strings.ContainsAny(o.Dir+o.Branch, "\n\t") {
				continue // nothing that is surely theirs
			}
			theirs += o.Branch + "\t" + o.Dir + "\n"
		}
	}
	if p.Remote != nil { // what it had when the save began can be gone, also when there was nothing to push
		if err := p.Remote.Refresh(ctx); err != nil {
			return nil, "", err
		}
	}
	heads, err := p.remoteHeads(ctx)
	if err != nil {
		return nil, "", err
	}
	out, err := p.run(ctx, p.source()+"root="+shQuote(root)+"\nscope="+scope+"\nothers="+shQuote(theirs)+"\n"+completeScript, heads)
	if err != nil {
		return nil, "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	switch {
	case lines[0] == "" || lines[0] == "complete" && len(lines) != 4: // no answer is no proof
		return nil, "", errors.New("the check gave no full answer")
	case lines[0] != "complete":
		return nil, lines[0], nil
	}
	changed, err := decodeNames(lines[1])
	if err != nil {
		return nil, "", err
	}
	ignored, err := decodeNames(lines[2])
	if err != nil {
		return nil, "", err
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
	hidden, err := decodeNames(lines[3])
	if err != nil {
		return nil, "", err
	}
	for _, name := range hidden {
		if !installed(name) {
			left = append(left, name)
		}
	}
	slices.Sort(left)
	return slices.Compact(left), "", nil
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

// completeScript prints what stands against a complete push, or "complete" and three lists: the changes, the ignored
// files, and what only this checkout hides from git (TON-419): tracked files marked skip-worktree or assume-unchanged,
// and new files that only .git/info/exclude or a personal ignore file names. A git command that fails ends it, and so
// does a file that vanishes while it looks.
const completeScript = `exec 3>&1
if [ "$from" = server ]; then cat > "$tmp/heads"; fi
no() { echo "$1" >&3; exit 0; }
# reads runs a command that reads the disk. A warning means that it didn't see everything, also when it ends well.
reads() {
  code=0
  "$@" 2> "$tmp/err" || code=$?
  if grep -q 'No such file or directory' "$tmp/err" || { [ "$code" -ne 0 ] && { [ "$1" = git ] || [ ! -s "$tmp/err" ]; }; }; then cat "$tmp/err" >&2; exit 1; fi
  if [ -s "$tmp/err" ]; then no "not everything can be read: $(head -n 1 "$tmp/err")"; fi
}
if [ -z "$sha" ]; then no "nothing is committed"; fi
reads git worktree list --porcelain > "$tmp/list"
sed -n 's/^worktree //p' "$tmp/list" > "$tmp/trees"
# theirs: branches of other threads whose worktree git has at exactly their folder, on exactly their branch.
: > "$tmp/theirs"
: > "$tmp/skip"
printf '%s' "$others" > "$tmp/others.in"
tab=$(printf '\t')
while IFS="$tab" read -r obranch odir; do
  up=$(dirname "$odir")
  if [ -d "$odir" ]; then odir=$(cd "$odir" && pwd -P)
  elif [ -d "$up" ]; then odir=$(cd "$up" && pwd -P)/$(basename "$odir"); fi # it was removed
  at=$(awk -v want="$obranch" '/^worktree /{ dir = substr($0, 10) } $0 == "branch refs/heads/" want { print dir }' "$tmp/list")
  if [ -z "$at" ]; then continue; fi
  real=$at; if [ -d "$at" ]; then real=$(cd "$at" && pwd -P); fi
  if [ "$real" = "$odir" ] && [ "$real" != "$top" ]; then
    printf '%s\n' "$obranch" >> "$tmp/theirs"
    printf '%s\n' "$at" >> "$tmp/skip"
  fi
done < "$tmp/others.in"
grep -vxF -f "$tmp/skip" "$tmp/trees" > "$tmp/scan" || :
: > "$tmp/ignored"
: > "$tmp/status"
: > "$tmp/hidden"
: > "$tmp/own"
: > "$tmp/repositories"
: > "$tmp/roots"
: > "$tmp/headshas"
while IFS= read -r tree; do
  if [ ! -d "$tree" ]; then
    if grep -qxF -e "$tree" "$tmp/skip"; then continue; fi
    no "a worktree is missing"
  fi
  tree=$(cd "$tree" && pwd -P)
  printf '%s\n' "$tree" >> "$tmp/roots"
  printf '%s\n' "$tree/.git" >> "$tmp/own"
done < "$tmp/trees"
while IFS= read -r tree; do
  if [ ! -d "$tree" ]; then no "a worktree is missing"; fi
  tree=$(cd "$tree" && pwd -P)
  if ! git -C "$tree" symbolic-ref -q HEAD > /dev/null; then git -C "$tree" rev-parse -q --verify HEAD >> "$tmp/headshas" || :; fi
  reads git -C "$tree" -c core.fsmonitor=false status --porcelain=v1 -z --no-renames --untracked-files=all --ignore-submodules=none >> "$tmp/status"
  for f in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG rebase-merge rebase-apply; do
    if [ -e "$(cd "$tree" && git rev-parse --path-format=absolute --git-path "$f")" ]; then no "a git operation is not finished"; fi
  done
  reads git -C "$tree" ls-files -z --others --ignored --exclude-standard >> "$tmp/ignored"
  reads git -C "$tree" ls-files -z --others --exclude-per-directory=.gitignore >> "$tmp/hidden"
  reads git -C "$tree" -c core.quotePath=false ls-files --stage -v > "$tmp/index"
  if grep -q '^. 160000 ' "$tmp/index"; then no "there are submodules"; fi
  { grep '^[a-zS] ' "$tmp/index" || :; } | cut -f 2- | tr '\n' '\000' >> "$tmp/hidden"
  reads find "$tree" -name .git -prune -print >> "$tmp/repositories"
done < "$tmp/scan"
other=$(grep -vxF -f "$tmp/own" "$tmp/repositories" | grep -v -e /node_modules/ -e /site-packages/ | head -n 1 || :)
if [ -n "$other" ]; then no "there is another repository in ${other%/.git}"; fi
if git rev-parse -q --verify refs/stash > /dev/null; then
  git stash list --format=%gs > "$tmp/stashes"
  while IFS= read -r other; do
    awk -v a="On $other: " -v b="WIP on $other: " 'index($0, a) != 1 && index($0, b) != 1' "$tmp/stashes" > "$tmp/rest"
    mv "$tmp/rest" "$tmp/stashes"
  done < "$tmp/theirs"
  if [ -s "$tmp/stashes" ] || ! [ -s "$tmp/theirs" ]; then no "there is a stash"; fi
fi
if [ "$from" = origin ]; then
  url=$(git remote get-url --push --all origin)
  if [ "$(printf '%s\n' "$url" | wc -l)" -ne 1 ]; then no "origin pushes to more than one address"; fi
  git ls-remote -- "$url" 'refs/heads/*' 'refs/tags/*' > "$tmp/heads"
fi
at() { awk -v ref="refs/heads/$1" '$2 == ref { print $1 }' "$tmp/heads"; }
# contains: the branch $1 of the remote has this commit in its history. Its tip is fetched when this clone doesn't know it.
# When the server pushes, it has looked itself (ServerPush.Heads): nothing here talks to the host.
contains() {
  if [ "$from" = server ]; then awk -v id="$sha" '$1 == id && $2 == "contained" { found = 1 } END { exit !found }' "$tmp/heads"; return; fi
  tip=$(at "$1")
  if [ -z "$tip" ]; then return 1; fi
  if ! git cat-file -e "$tip^{commit}" 2> /dev/null; then
    git fetch -q --no-tags --no-write-fetch-head --no-auto-maintenance --no-recurse-submodules -- "$url" "refs/heads/$1" >&2 || exit 1
  fi
  git merge-base --is-ancestor "$sha" "$tip"
}
if [ "$(at "$cur")" != "$sha" ] && ! contains "$cur" && ! contains "$default"; then
  if [ -z "$(at "$cur")" ]; then no "the remote does not have this commit: the branch $cur is gone there, and $default does not contain it, as after a squash merge"; fi
  no "the remote does not have this commit"
fi
awk '$1 ~ /^[0-9a-f]+$/ { print "^" $1 }' "$tmp/heads" > "$tmp/range"
set -- --exclude='refs/remotes/*'
if [ "$scope" = own ]; then
  set -- --single-worktree "$@" --exclude=refs/stash
  while IFS= read -r other; do set -- "$@" --exclude="refs/heads/$other"; done < "$tmp/theirs"
  cat "$tmp/headshas" >> "$tmp/range" # detached: --single-worktree looks only at the HEAD of this one
fi
git rev-list --ignore-missing "$@" --all --max-count=1 --stdin < "$tmp/range" > "$tmp/commits"
if [ -s "$tmp/commits" ]; then no "there are commits that are not on the remote"; fi
if [ ! -d "$root" ]; then no "the workspace is missing"; fi
root=$(cd "$root" && pwd -P)
set -- "$root" -path "$root/.drive" -prune -o -path "$root/.ton618" -prune
while IFS= read -r tree; do set -- "$@" -o -path "$tree" -prune; done < "$tmp/roots"
reads find "$@" -o ! -type d -print > "$tmp/others"
if [ -s "$tmp/others" ]; then no "there are files outside the repository"; fi
echo complete
emit "$tmp/status"
emit "$tmp/ignored"
emit "$tmp/hidden"
`
