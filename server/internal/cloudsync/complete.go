package cloudsync

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Proof is what a look at a checkout says about a push.
type Proof struct {
	// Left names the files that are only here, when they are all that is missing: secret ones, and those that git was told
	// not to look at.
	Left []string
	// Doubt says what else stands against the proof, or what can't be told ("" = proven). A scan that could not read
	// everything proves nothing.
	Doubt string
	// Pull is the pull request on GitHub that has the commit, when no branch has it any more (0 = a branch has it).
	Pull int
}

// Complete: nothing that a person or an agent made is only here.
func (p Proof) Complete() bool { return p.Doubt == "" && len(p.Left) == 0 }

// Complete is the proof that a push saved everything that a person or an agent made: the remote has the checkout's commit in
// this branch or the default one, or GitHub has it as the last one of a pull request, no worktree has a change or an unfinished
// git operation, there is no stash and no other local commit that the remote lacks, no submodule was ever checked out, and root
// has no file outside the repository except ton618's own. Files that the project ignores don't count, except secret ones. An
// error: the check itself did not work, so another try can.
func (p BranchPush) Complete(ctx context.Context, root string) (Proof, error) {
	return p.complete(ctx, root, nil, false)
}

// KnownPushed is Complete as far as the checkout knows: with what the remote had when git last pushed or fetched here. The
// remote isn't asked, so this proves nothing about now. It is for a host that only the person may talk to (TON-505).
func (p BranchPush) KnownPushed(ctx context.Context, root string) (Proof, error) {
	p.Remote = lastKnown{p}
	return p.complete(ctx, root, nil, false)
}

// lastKnown is the remote as the checkout remembers it.
type lastKnown struct{ p BranchPush }

func (k lastKnown) Heads(ctx context.Context, _ string, _ []string) ([]byte, error) {
	out, err := k.p.run(ctx, lastKnownScript, nil)
	return []byte(out), err
}
func (lastKnown) Refresh(context.Context) error { return nil }
func (lastKnown) Publish(context.Context, string) error {
	return errors.New("nothing is pushed to a remote that isn't asked")
}

const lastKnownScript = `at() { git rev-parse -q --verify "refs/remotes/origin/$1^{commit}" || :; }
there=$(at "$cur"); main=$(at "$default")
if [ -n "$there" ]; then printf '%s\trefs/heads/%s\n' "$there" "$cur"; fi
for id in $there $main; do
  if [ -n "$sha" ] && git merge-base --is-ancestor "$sha" "$id"; then printf '%s\tcontained\n' "$sha"; break; fi
done
git for-each-ref --format='%(objectname) known' refs/remotes/origin
`

// Checkout is the worktree of another thread in the same clone, and the branch that is its own.
type Checkout struct{ Dir, Branch string }

// CompleteOwn is Complete for one thread, where others work in worktrees of the same clone (TON-430). Only what is in the
// checkout of one of others, while it is on that thread's branch, on that branch, or in a stash made there is not looked
// at. Everything else counts, whoever made it: another worktree, a branch or a commit that belongs to nobody, a file outside.
func (p BranchPush) CompleteOwn(ctx context.Context, root string, others []Checkout) (Proof, error) {
	return p.complete(ctx, root, others, true)
}

func (p BranchPush) complete(ctx context.Context, root string, others []Checkout, own bool) (Proof, error) {
	if root == "" {
		return Proof{}, errors.New("the sandbox's workspace is unknown")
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
			return Proof{}, err
		}
	}
	heads, err := p.remoteHeads(ctx)
	if err != nil {
		return Proof{}, err
	}
	out, err := p.run(ctx, p.source()+"root="+shQuote(root)+"\nscope="+scope+"\nothers="+shQuote(theirs)+"\n"+completeScript, heads)
	if err != nil {
		return Proof{}, err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	proven, number, pulled := lines[0] == "complete", "", false
	if number, pulled = strings.CutPrefix(lines[0], "complete "); pulled {
		proven = true
	}
	var proof Proof
	if pulled {
		if proof.Pull, err = strconv.Atoi(number); err != nil || proof.Pull <= 0 {
			return Proof{}, errors.New("the check named no pull request")
		}
	}
	switch {
	case lines[0] == "" || proven && len(lines) != 4: // no answer is no proof
		return Proof{}, errors.New("the check gave no full answer")
	case !proven:
		return Proof{Doubt: lines[0]}, nil
	}
	changed, err := decodeNames(lines[1])
	if err != nil {
		return Proof{}, err
	}
	ignored, err := decodeNames(lines[2])
	if err != nil {
		return Proof{}, err
	}
	var left []string
	for _, entry := range changed { // "XY name"
		if len(entry) < 4 || !IsSecretPath(entry[3:]) {
			return Proof{Doubt: "files are not committed"}, nil
		}
		left = append(left, entry[3:])
	}
	for _, name := range ignored {
		switch {
		case installed(name):
		case strings.HasSuffix(name, "/"): // git doesn't look into a repository inside this one
			return Proof{Doubt: "there is another repository in " + name}, nil
		case IsSecretPath(name):
			left = append(left, name)
		}
	}
	hidden, err := decodeNames(lines[3])
	if err != nil {
		return Proof{}, err
	}
	for _, name := range hidden {
		if !installed(name) {
			left = append(left, name)
		}
	}
	slices.Sort(left)
	proof.Left = slices.Compact(left)
	return proof, nil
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

// completeScript prints what stands against a complete push, or "complete", with the number of a pull request when only
// that has the commit, and three lists: the changes, the ignored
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
# theirdirs: the .git folders of those worktrees, when that is really what lies in the folder now.
: > "$tmp/theirs"
: > "$tmp/theirdirs"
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
    if [ "$(git -C "$real" rev-parse --show-toplevel 2> /dev/null)" = "$real" ] && [ "$(git -C "$real" symbolic-ref -q HEAD)" = "refs/heads/$obranch" ]; then
      git -C "$real" rev-parse --absolute-git-dir >> "$tmp/theirdirs"
    fi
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
common=$(git rev-parse --path-format=absolute --git-common-dir)
while IFS= read -r tree; do
  if [ ! -d "$tree" ]; then
    if grep -qxF -e "$tree" "$tmp/skip"; then continue; fi
    no "a worktree is missing"
  fi
  tree=$(cd "$tree" && pwd -P)
  # Git goes by the path. Another clone can be there by now, or an empty folder, in which git finds the repository around it.
  if [ "$(git -C "$tree" rev-parse --show-toplevel 2> /dev/null)" != "$tree" ] || [ "$(git -C "$tree" rev-parse --path-format=absolute --git-common-dir)" != "$common" ]; then
    no "something else is in the folder of a worktree"
  fi
  printf '%s\n' "$tree" >> "$tmp/roots"
  printf '%s\n' "$tree/.git" >> "$tmp/own"
done < "$tmp/trees"
# A checkout of a submodule leaves its repository in the .git folder of its worktree, also after the submodule's folder was
# emptied, its entry removed, or the worktree itself is gone and git doesn't list it any more. So this doesn't go by the list.
# Its name there can be any, so every one counts (TON-548).
printf '%s\n' "$common" > "$tmp/dirs"
if [ -e "$common/worktrees" ] || [ -L "$common/worktrees" ]; then
  reads find -L "$common/worktrees" -mindepth 1 -maxdepth 1 -type d -print >> "$tmp/dirs"
fi
while IFS= read -r dir; do
  if [ "$dir" != "$common" ] && [ ! -s "$dir/gitdir" ]; then no "git doesn't know where a worktree is"; fi
  if grep -qxF -e "$dir" "$tmp/theirdirs"; then continue; fi
  if [ -e "$dir/modules" ] || [ -L "$dir/modules" ]; then
    reads find "$dir/modules" ! -type d -print > "$tmp/inner"
    if [ -s "$tmp/inner" ]; then no "a submodule was checked out, and what was made in it may be only here"; fi
  fi
done < "$tmp/dirs"
while IFS= read -r tree; do
  if [ ! -d "$tree" ]; then no "a worktree is missing"; fi
  tree=$(cd "$tree" && pwd -P)
  if ! git -C "$tree" symbolic-ref -q HEAD > /dev/null; then git -C "$tree" rev-parse -q --verify HEAD >> "$tmp/headshas" || :; fi
  reads git -C "$tree" -c core.quotePath=false ls-files --stage -v > "$tmp/index"
  # A submodule that was never checked out is an entry like any other, and git status shows when it changed. But git says
  # nothing about what lies in its empty folder.
  { grep '^. 160000 ' "$tmp/index" || :; } | cut -f 2- > "$tmp/submodules"
  while IFS= read -r name; do
    case "$name" in \"*) no "there is a submodule with a name that can't be read" ;; esac # git has quoted it
    if [ -L "$tree/$name" ]; then no "there is a link in the place of the submodule $name"; fi
    if [ ! -d "$tree/$name" ]; then continue; fi # git status shows it
    reads ls -A "$tree/$name" > "$tmp/inner"
    if [ -s "$tmp/inner" ]; then no "there are files in the folder of the submodule $name"; fi
  done < "$tmp/submodules"
  reads git -C "$tree" -c core.fsmonitor=false status --porcelain=v1 -z --no-renames --untracked-files=all --ignore-submodules=none >> "$tmp/status"
  for f in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG rebase-merge rebase-apply; do
    if [ -e "$(cd "$tree" && git rev-parse --path-format=absolute --git-path "$f")" ]; then no "a git operation is not finished"; fi
  done
  reads git -C "$tree" ls-files -z --others --ignored --exclude-standard >> "$tmp/ignored"
  reads git -C "$tree" ls-files -z --others --exclude-per-directory=.gitignore >> "$tmp/hidden"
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
# findPull sets pull to the pull request on GitHub whose last commit is exactly this one. GitHub keeps that commit, also after
# a squash merge and without its branch (TON-469). GitLab deletes its own such names after two weeks, and what other hosts do
# is not known: there it finds nothing. Neither when the server pushes: then nothing here talks to the host.
pull=
findPull() {
  if [ "${from:-origin}" = server ]; then return 0; fi
  case "$url" in https://* | ssh://* | *@*:*) ;; *) return 0 ;; esac # a folder here can have any name
  host=$(printf '%s\n' "$url" | sed -e 's|^[A-Za-z][A-Za-z0-9+.-]*://||' -e 's|/.*||' -e 's|.*@||' -e 's|:.*||' | tr 'A-Z' 'a-z')
  case "$host" in
  github.com | www.github.com | ssh.github.com) ;;
  *) return 0 ;;
  esac
  git ls-remote -- "$url" 'refs/pull/*/head' > "$tmp/pulls"
  pull=$(awk -v sha="$sha" '$1 == sha && $2 ~ /^refs\/pull\/[0-9]+\/head$/ { split($2, ref, "/"); if (ref[3] + 0 > last) last = ref[3] + 0 } END { if (last) print last }' "$tmp/pulls")
}
if [ "$(at "$cur")" != "$sha" ] && ! contains "$cur" && ! contains "$default"; then
  if [ -n "$(at "$cur")" ]; then no "the remote does not have this commit"; fi
  findPull
  if [ -z "$pull" ]; then no "the remote does not have this commit: the branch $cur is gone there, and $default does not contain it, as after a squash merge"; fi
  printf '%s\t%s\n' "$sha" "refs/pull/$pull/head" >> "$tmp/heads" # what comes before it is there too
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
echo "complete${pull:+ $pull}"
emit "$tmp/status"
emit "$tmp/ignored"
emit "$tmp/hidden"
`
