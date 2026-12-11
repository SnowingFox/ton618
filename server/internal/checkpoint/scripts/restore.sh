#!/usr/bin/env bash
# ton618 portable checkpoint: restore (docs/machines/PLAN.md "Portable checkpoint").
#
# Reads a tar on stdin (built by the server from a checkpoint manifest):
#   cp/version, cp/repos/<i>/{path,kind,worktree_of,head,branch,remote,upstream,refs,base,
#   bundle,staged.patch,unstaged.patch}   per checkout (main checkouts before worktrees)
#   files/<path relative to the workspace> untracked files, Claude sessions, scratch files
#
# Phase 1 (prepare) changes nothing in existing checkouts: it clones missing repositories,
# fetches the base commit from origin when it is missing (best effort), fetches the bundles
# into temporary refs and checks that both patches apply. Any failure
# there removes what it created and leaves the workspace as it was. Phase 2 (apply) stashes
# local changes of an existing checkout, checks out the captured branch/commit, applies the
# staged patch to index + worktree and the unstaged patch to the worktree, then writes files.
set -euo pipefail

WS="${TON618_WORKSPACE:-/workspace}"
WS="${WS%/}"
export GIT_TERMINAL_PROMPT=0
export LC_ALL=C

stage="$(mktemp -d "${TMPDIR:-/tmp}/ton618-restore.XXXXXX")"
created=()
applying=""
cleanup() {
	local rc=$?
	if [ "$rc" -ne 0 ] && [ -z "$applying" ]; then
		local p
		for p in "${created[@]+"${created[@]}"}"; do
			rm -rf -- "$p"
		done
	fi
	rm -rf "$stage"
	exit "$rc"
}
trap cleanup EXIT

fail() {
	echo "restore: $*" >&2
	exit 3
}
log() { echo "restore: $*" >&2; }

in="$stage/in"
mkdir -p "$in"
tar -xpf - -C "$in" --no-same-owner
[ "$(cat "$in/cp/version" 2>/dev/null || true)" = "1" ] || fail "unsupported checkpoint format"

field() { cat "$1/$2" 2>/dev/null || true; }

under_ws() {
	case "$1" in "$WS"/*) return 0 ;; esac
	return 1
}

# check_patches <git dir root> <head> <repo meta dir>: both patches apply on top of head using a
# throwaway index, so nothing in the checkout changes.
check_patches() {
	local repo="$1" head="$2" d="$3" idx="$stage/index.$RANDOM$RANDOM"
	if [ -n "$head" ]; then
		GIT_INDEX_FILE="$idx" git -C "$repo" read-tree "$head" || fail "cannot read $head in $repo"
	else
		GIT_INDEX_FILE="$idx" git -C "$repo" read-tree --empty
	fi
	if [ -s "$d/staged.patch" ]; then
		GIT_INDEX_FILE="$idx" git -C "$repo" apply --cached --binary --whitespace=nowarn "$d/staged.patch" ||
			fail "the staged changes of $repo do not apply to $head"
	fi
	if [ -s "$d/unstaged.patch" ]; then
		GIT_INDEX_FILE="$idx" git -C "$repo" apply --cached --binary --whitespace=nowarn "$d/unstaged.patch" ||
			fail "the unstaged changes of $repo do not apply to $head"
	fi
	rm -f "$idx"
}

# fetch_bundle <repo> <bundle> <remote>: bring the unpushed commits into refs/ton618/restore/*.
fetch_bundle() {
	local repo="$1" b="$2" remote="$3" n=0 sha ref
	if ! git -C "$repo" bundle verify -q "$b" >/dev/null 2>"$stage/verify.err"; then
		if [ -n "$remote" ]; then
			git -C "$repo" fetch -q origin >/dev/null 2>&1 || git -C "$repo" fetch -q "$remote" >/dev/null 2>&1 || true
		fi
		git -C "$repo" bundle verify -q "$b" >/dev/null 2>"$stage/verify.err" ||
			fail "the unpushed commits of $repo cannot be restored: $(tail -n 2 "$stage/verify.err" | tr '\n' ' ')"
	fi
	local -a specs=()
	while read -r sha ref; do
		[ -n "$ref" ] || continue
		specs+=("+$ref:refs/ton618/restore/$n")
		n=$((n + 1))
	done < <(git -C "$repo" bundle list-heads "$b")
	if [ "${#specs[@]}" -gt 0 ]; then
		git -C "$repo" fetch -q --no-tags "$b" "${specs[@]}" || fail "fetching the unpushed commits of $repo failed"
	fi
}

has_commit() { git -C "$1" cat-file -e "$2^{commit}" 2>/dev/null; }

# fetch_commit <repo> <sha> <remote url>: best effort, bring one commit from the remote by id
# (it may sit on no branch anymore). Only objects and FETCH_HEAD change, never a ref or the
# checkout, so this is safe in phase 1.
fetch_commit() {
	local repo="$1" sha="$2" remote="$3"
	[ -n "$sha" ] && [ -n "$remote" ] || return 0
	has_commit "$repo" "$sha" && return 0
	git -C "$repo" fetch -q --no-tags origin "$sha" >/dev/null 2>&1 ||
		git -C "$repo" fetch -q --no-tags "$remote" "$sha" >/dev/null 2>&1 || true
}

mapfile -t metas < <(find "$in/cp/repos" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | sort -V)

# --- phase 1: prepare ----------------------------------------------------------------------
for d in "${metas[@]+"${metas[@]}"}"; do
	p="$(field "$d" path)"
	kind="$(field "$d" kind)"
	head="$(field "$d" head)"
	remote="$(field "$d" remote)"
	under_ws "$p" || fail "checkout path $p is outside $WS"
	case "$kind" in
	main)
		if [ -e "$p/.git" ]; then
			top="$(git -C "$p" rev-parse --show-toplevel 2>/dev/null || true)"
			[ "$top" = "$p" ] || fail "$p exists but is not a git checkout"
		elif [ -e "$p" ] && [ -n "$(ls -A "$p" 2>/dev/null)" ]; then
			fail "$p exists and is not a git checkout"
		else
			mkdir -p "$(dirname "$p")"
			created+=("$p")
			: >"$d/.fresh"
			if [ -n "$remote" ]; then
				log "cloning $remote into $p"
				git clone -q --no-checkout "$remote" "$p" || fail "cloning $remote failed"
			else
				git init -q "$p"
			fi
		fi
		# The base the unpushed commits build on (older checkpoints carry none).
		fetch_commit "$p" "$(field "$d" base)" "$remote"
		if [ -s "$d/bundle" ]; then
			fetch_bundle "$p" "$d/bundle" "$remote"
		fi
		if [ -n "$head" ] && ! has_commit "$p" "$head"; then
			[ -z "$remote" ] || git -C "$p" fetch -q origin >/dev/null 2>&1 || true
			has_commit "$p" "$head" || fail "commit $head of $p is neither in the checkpoint nor on its remote"
		fi
		check_patches "$p" "$head" "$d"
		;;
	worktree)
		main="$(field "$d" worktree_of)"
		[ -e "$main/.git" ] || fail "worktree $p belongs to $main, which is not in the checkpoint"
		if [ -n "$head" ] && ! has_commit "$main" "$head"; then
			fail "commit $head of worktree $p is missing"
		fi
		if [ -e "$p" ]; then
			wtop="$(git -C "$p" rev-parse --show-toplevel 2>/dev/null || true)"
			[ "$wtop" = "$p" ] || fail "$p exists but is not a git worktree"
		fi
		check_patches "$main" "$head" "$d"
		;;
	*) fail "unknown checkout kind $kind for $p" ;;
	esac
done

# --- phase 2: apply ------------------------------------------------------------------------
applying=1
restored=0
# Branches checked out by a checkout in the checkpoint are moved by their own checkout below.
declare -A checked_out=()
for d in "${metas[@]+"${metas[@]}"}"; do
	b="$(field "$d" branch)"
	[ -z "$b" ] || checked_out["refs/heads/$b"]=1
done
for d in "${metas[@]+"${metas[@]}"}"; do
	p="$(field "$d" path)"
	kind="$(field "$d" kind)"
	head="$(field "$d" head)"
	branch="$(field "$d" branch)"
	upstream="$(field "$d" upstream)"
	if [ "$kind" = main ]; then
		repo="$p"
	else
		repo="$(field "$d" worktree_of)"
	fi

	if [ ! -e "$d/.fresh" ] && [ -e "$p/.git" ] && [ -n "$(git -C "$p" status --porcelain --untracked-files=normal 2>/dev/null)" ]; then
		log "stashing local changes in $p"
		git -C "$p" stash push -q -u -m "ton618: before restoring a checkpoint" || fail "stashing local changes in $p failed"
	fi

	if [ "$kind" = main ] && [ -s "$d/refs" ]; then
		while read -r sha ref; do
			[ -n "$ref" ] || continue
			[ -z "${checked_out[$ref]:-}" ] || continue
			has_commit "$repo" "$sha" || continue
			cur="$(git -C "$repo" rev-parse -q --verify "$ref" 2>/dev/null || true)"
			[ "$cur" = "$sha" ] || git -C "$repo" update-ref -m "ton618: restore checkpoint" "$ref" "$sha"
		done <"$d/refs"
	fi

	if [ "$kind" = worktree ] && [ ! -e "$p" ]; then
		mkdir -p "$(dirname "$p")"
		if [ -n "$branch" ] && [ -n "$head" ]; then
			git -C "$repo" worktree add -q -f -B "$branch" "$p" "$head" || fail "creating worktree $p failed"
		elif [ -n "$head" ]; then
			git -C "$repo" worktree add -q -f --detach "$p" "$head" || fail "creating worktree $p failed"
		else
			fail "worktree $p has no commit to restore"
		fi
	elif [ -n "$head" ]; then
		if [ -n "$branch" ]; then
			git -C "$p" checkout -q -f -B "$branch" "$head" || fail "checking out $branch in $p failed"
		else
			git -C "$p" checkout -q -f --detach "$head" || fail "checking out $head in $p failed"
		fi
	elif [ -n "$branch" ]; then
		git -C "$p" symbolic-ref HEAD "refs/heads/$branch"
		git -C "$p" read-tree --empty
	fi

	if [ -n "$branch" ] && [ -n "$upstream" ] && git -C "$p" rev-parse -q --verify "refs/remotes/$upstream" >/dev/null 2>&1; then
		git -C "$p" branch -q --set-upstream-to="$upstream" "$branch" >/dev/null 2>&1 || true
	fi

	if [ -s "$d/staged.patch" ]; then
		git -C "$p" apply --index --binary --whitespace=nowarn "$d/staged.patch" || fail "applying the staged changes in $p failed"
	fi
	if [ -s "$d/unstaged.patch" ]; then
		git -C "$p" apply --binary --whitespace=nowarn "$d/unstaged.patch" || fail "applying the unstaged changes in $p failed"
	fi
	restored=$((restored + 1))
done

for d in "${metas[@]+"${metas[@]}"}"; do
	[ "$(field "$d" kind)" = main ] || continue
	p="$(field "$d" path)"
	git -C "$p" for-each-ref --format='%(refname)' refs/ton618/restore | while read -r ref; do
		git -C "$p" update-ref -d "$ref"
	done
done

files=0
if [ -d "$in/files" ]; then
	mkdir -p "$WS"
	files="$(find "$in/files" \( -type f -o -type l \) | wc -l | tr -d ' ')"
	find "$in/files" -mindepth 1 -maxdepth 1 -print0 | xargs -0 -r cp -a --no-preserve=ownership -t "$WS/"
fi
log "restored $restored checkout(s) and $files file(s)"
