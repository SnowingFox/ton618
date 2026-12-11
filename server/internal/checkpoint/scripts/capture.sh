#!/usr/bin/env bash
# ton618 portable checkpoint: capture (docs/machines/PLAN.md "Portable checkpoint").
#
# Writes a tar stream to stdout:
#   cp/version                          format version ("1")
#   cp/repos/<i>/path                   absolute checkout path
#   cp/repos/<i>/kind                   main | worktree
#   cp/repos/<i>/worktree_of            main checkout path (worktrees)
#   cp/repos/<i>/head                   HEAD commit ("" when unborn)
#   cp/repos/<i>/branch                 checked-out branch ("" when detached)
#   cp/repos/<i>/remote                 origin (or first remote) URL
#   cp/repos/<i>/upstream               upstream of the branch (origin/main)
#   cp/repos/<i>/base                   newest commit of HEAD a remote already has (the commit
#                                       the unpushed work builds on; "" without remote refs)
#   cp/repos/<i>/unpushed_count         commits in the bundle (main checkouts) or on HEAD and on
#                                       no remote (worktrees)
#   cp/repos/<i>/refs                   "<sha> refs/heads/<name>" lines (main checkouts)
#   cp/repos/<i>/bundle                 unpushed commits (git bundle, main checkouts)
#   cp/repos/<i>/staged.patch           git diff --cached --binary
#   cp/repos/<i>/unstaged.patch         git diff --binary
#   cp/repos/<i>/skipped                untracked files over the size limit ("<size>\t<path>\n")
#   cp/scratch.skipped                  scratch files over the size limit
#   workspace/...                       untracked (non-ignored) files <= 2 MB, the Claude
#                                       session directory, and every other workspace file outside
#                                       a checkout (<= 2 MB; dependency/cache dirs skipped)
#
# Ignored files (.env, node_modules) never leave the machine. Exits non-zero with a message on
# stderr when a limit is exceeded or git fails.
set -euo pipefail

WS="${TON618_WORKSPACE:-/workspace}"
WS="${WS%/}"
MAX_FILE="${TON618_CP_MAX_FILE:-2097152}"
MAX_CLAUDE="${TON618_CP_MAX_CLAUDE:-67108864}"
MAX_TOTAL="${TON618_CP_MAX_TOTAL:-536870912}"
CLAUDE_DIR="$WS/.ton618/claude"

export GIT_TERMINAL_PROMPT=0
export LC_ALL=C

stage="$(mktemp -d "${TMPDIR:-/tmp}/ton618-cp.XXXXXX")"
tmprefs=()
cleanup() {
	local r
	for r in "${tmprefs[@]+"${tmprefs[@]}"}"; do
		git -C "${r%%|*}" update-ref -d "${r#*|}" >/dev/null 2>&1 || true
	done
	rm -rf "$stage"
}
trap cleanup EXIT

fail() {
	echo "checkpoint: $*" >&2
	exit 3
}

mb() { echo $(( ($1 + 1048575) / 1048576 )); }

list="$stage/files.list"
: >"$list"
mkdir -p "$stage/cp/repos"
printf '1' >"$stage/cp/version"
total=0

# fsize prints the size of a file or symlink (the link itself, never its target).
fsize() { stat -c %s -- "$1" 2>/dev/null || echo 0; }

add_file() {
	printf '%s\0' "${1#/}" >>"$list"
	total=$(( total + $2 ))
}

git_q() { git -c core.quotePath=false "$@"; }

# --- discover checkouts -------------------------------------------------------------------
declare -a mains=() worktrees=() wt_main=()
declare -A seen=()

if [ -d "$WS" ]; then
	while IFS= read -r -d '' dotgit; do
		repo="$(dirname "$dotgit")"
		case "$repo" in "$WS/.ton618" | "$WS/.ton618/"*) continue ;; esac
		git -C "$repo" rev-parse --is-inside-work-tree >/dev/null 2>&1 || continue
		top="$(git -C "$repo" rev-parse --show-toplevel 2>/dev/null)" || continue
		[ "$top" = "$repo" ] || continue
		# Submodules travel with their superproject's commits, not as checkouts.
		[ -z "$(git -C "$repo" rev-parse --show-superproject-working-tree 2>/dev/null)" ] || continue
		[ -z "${seen[$repo]:-}" ] || continue
		gitdir="$(cd "$repo" && cd "$(git rev-parse --git-dir)" && pwd -P)"
		common="$(cd "$repo" && cd "$(git rev-parse --git-common-dir)" && pwd -P)"
		if [ "$gitdir" != "$common" ]; then
			continue # a linked worktree: picked up through its main checkout below
		fi
		seen[$repo]=1
		mains+=("$repo")
	done < <(find "$WS" -maxdepth 3 -name .git \( -type d -o -type f \) -not -path "$WS/.ton618/*" -print0 2>/dev/null | sort -z)
fi

for repo in "${mains[@]+"${mains[@]}"}"; do
	while IFS= read -r line; do
		case "$line" in
		"worktree "*)
			wt="${line#worktree }"
			[ "$wt" != "$repo" ] || continue
			case "$wt" in "$WS"/*) ;; *) continue ;; esac
			[ -d "$wt" ] || continue
			[ -z "${seen[$wt]:-}" ] || continue
			seen[$wt]=1
			worktrees+=("$wt")
			wt_main+=("$repo")
			;;
		esac
	done < <(git -C "$repo" worktree list --porcelain 2>/dev/null)
done

# --- per checkout -------------------------------------------------------------------------
idx=0
capture_checkout() { # path kind main
	local repo="$1" kind="$2" main="$3"
	local d="$stage/cp/repos/$idx"
	mkdir -p "$d"
	printf '%s' "$repo" >"$d/path"
	printf '%s' "$kind" >"$d/kind"
	printf '%s' "$main" >"$d/worktree_of"

	local head branch remote_name remote upstream
	head="$(git -C "$repo" rev-parse -q --verify 'HEAD^{commit}' 2>/dev/null || true)"
	branch="$(git -C "$repo" symbolic-ref -q --short HEAD 2>/dev/null || true)"
	remote_name="origin"
	if ! git -C "$repo" remote get-url origin >/dev/null 2>&1; then
		remote_name="$(git -C "$repo" remote 2>/dev/null | head -n1 || true)"
	fi
	remote=""
	if [ -n "$remote_name" ]; then
		remote="$(git -C "$repo" remote get-url "$remote_name" 2>/dev/null || true)"
	fi
	upstream=""
	if [ -n "$branch" ]; then
		upstream="$(git -C "$repo" rev-parse --abbrev-ref --symbolic-full-name '@{u}' 2>/dev/null || true)"
	fi
	printf '%s' "$head" >"$d/head"
	printf '%s' "$branch" >"$d/branch"
	printf '%s' "$remote" >"$d/remote"
	printf '%s' "$upstream" >"$d/upstream"

	# The base: HEAD itself when a remote has it, else the first boundary commit of the
	# unpushed range (what the bundle's prerequisites are). Without remote refs there is none.
	local base="" has_remote_refs=""
	has_remote_refs="$(git -C "$repo" for-each-ref --count=1 --format=x refs/remotes 2>/dev/null || true)"
	if [ -n "$head" ] && [ -n "$has_remote_refs" ]; then
		if [ -z "$(git -C "$repo" rev-list -n 1 HEAD --not --remotes 2>/dev/null || true)" ]; then
			base="$head"
		else
			base="$( (git -C "$repo" rev-list --boundary HEAD --not --remotes 2>/dev/null || true) | sed -n '/^-/{s/^-//p;q;}')"
		fi
	fi
	printf '%s' "$base" >"$d/base"
	local unpushed=0
	if [ "$kind" != main ] && [ -n "$head" ]; then
		unpushed="$(git -C "$repo" rev-list --count HEAD --not --remotes 2>/dev/null || echo 0)"
	fi
	printf '%s' "$unpushed" >"$d/unpushed_count"

	if [ "$kind" = main ]; then
		git -C "$repo" for-each-ref --format='%(objectname) %(refname)' refs/heads >"$d/refs"
		if [ -n "$head" ] || [ -s "$d/refs" ]; then
			local -a revs=()
			[ -z "$head" ] || revs+=(HEAD)
			revs+=(--branches)
			# Detached linked worktrees with unpushed commits: pin their HEADs for the bundle.
			local j
			for j in "${!worktrees[@]}"; do
				[ "${wt_main[$j]}" = "$repo" ] || continue
				local wt="${worktrees[$j]}" wthead
				git -C "$wt" symbolic-ref -q HEAD >/dev/null 2>&1 && continue
				wthead="$(git -C "$wt" rev-parse -q --verify 'HEAD^{commit}' 2>/dev/null || true)"
				[ -n "$wthead" ] || continue
				local ref="refs/ton618/checkpoint/wt$j"
				git -C "$repo" update-ref "$ref" "$wthead"
				tmprefs+=("$repo|$ref")
				revs+=("$ref")
			done
			if ! git -C "$repo" -c pack.threads=1 bundle create "$d/bundle" "${revs[@]}" --not --remotes >/dev/null 2>"$d/bundle.err"; then
				if grep -q 'empty bundle' "$d/bundle.err"; then
					rm -f "$d/bundle"
				else
					fail "git bundle in $repo failed: $(tail -n 3 "$d/bundle.err" | tr '\n' ' ')"
				fi
			fi
			rm -f "$d/bundle.err"
			if [ -f "$d/bundle" ]; then
				total=$(( total + $(fsize "$d/bundle") ))
				git -C "$repo" rev-list --count "${revs[@]}" --not --remotes >"$d/unpushed_count" 2>/dev/null || printf '0' >"$d/unpushed_count"
			fi
		fi
	fi

	local diffopts=(--binary --no-color --no-ext-diff --no-textconv --ignore-submodules=all --src-prefix=a/ --dst-prefix=b/)
	git_q -C "$repo" diff --cached "${diffopts[@]}" >"$d/staged.patch" || fail "git diff --cached in $repo failed"
	git_q -C "$repo" diff "${diffopts[@]}" >"$d/unstaged.patch" || fail "git diff in $repo failed"
	[ -s "$d/staged.patch" ] || rm -f "$d/staged.patch"
	[ -s "$d/unstaged.patch" ] || rm -f "$d/unstaged.patch"
	for p in "$d/staged.patch" "$d/unstaged.patch"; do
		[ -f "$p" ] && total=$(( total + $(fsize "$p") ))
	done

	: >"$d/skipped"
	local rel abs size
	while IFS= read -r -d '' rel; do
		case "$rel" in */) continue ;; esac # nested repository
		abs="$repo/$rel"
		[ -f "$abs" ] || [ -L "$abs" ] || continue
		size="$(fsize "$abs")"
		if [ "$size" -gt "$MAX_FILE" ]; then
			printf '%s\t%s\n' "$size" "$abs" >>"$d/skipped"
			continue
		fi
		add_file "$abs" "$size"
	done < <(git_q -C "$repo" ls-files --others --exclude-standard -z 2>/dev/null)
	[ -s "$d/skipped" ] || rm -f "$d/skipped"
	idx=$(( idx + 1 ))
}

for repo in "${mains[@]+"${mains[@]}"}"; do
	capture_checkout "$repo" main ""
done
for j in "${!worktrees[@]}"; do
	capture_checkout "${worktrees[$j]}" worktree "${wt_main[$j]}"
done

# --- Claude sessions ---------------------------------------------------------------------
if [ -d "$CLAUDE_DIR" ]; then
	claude_total=0
	while IFS= read -r -d '' f; do
		size="$(fsize "$f")"
		claude_total=$(( claude_total + size ))
		add_file "$f" "$size"
	done < <(find "$CLAUDE_DIR" \( -type f -o -type l \) -print0 2>/dev/null | sort -z)
	if [ "$claude_total" -gt "$MAX_CLAUDE" ]; then
		fail "the Claude session directory $CLAUDE_DIR is $(mb "$claude_total") MB, over the $(mb "$MAX_CLAUDE") MB checkpoint limit"
	fi
fi

# --- non-repository workspace files ------------------------------------------------------
# Everything under the workspace that is not inside a checkout (repos carry their own untracked
# files) and not the Claude session dir: notes, scratch output, downloaded inputs. Dependency
# and cache directories are rebuilt, not restored, so they are skipped.
if [ -d "$WS" ]; then
	: >"$stage/cp/scratch.skipped"
	prune=()
	for repo in "${mains[@]+"${mains[@]}"}" "${worktrees[@]+"${worktrees[@]}"}"; do
		prune+=(-path "$repo" -o)
	done
	while IFS= read -r -d '' f; do
		size="$(fsize "$f")"
		if [ "$size" -gt "$MAX_FILE" ]; then
			printf '%s\t%s\n' "$size" "$f" >>"$stage/cp/scratch.skipped"
			continue
		fi
		add_file "$f" "$size"
	done < <(find "$WS" \( "${prune[@]+"${prune[@]}"}" -path "$WS/.ton618" -o -name .git -o -name node_modules \
		-o -name .venv -o -name venv -o -name __pycache__ -o -name .cache -o -name .npm -o -name .pnpm-store \
		-o -name target -o -name dist -o -name build -o -name .next \) -prune \
		-o \( -type f -o -type l \) -print0 2>/dev/null | sort -z)
	[ -s "$stage/cp/scratch.skipped" ] || rm -f "$stage/cp/scratch.skipped"
fi

if [ "$total" -gt "$MAX_TOTAL" ]; then
	fail "the checkpoint would be $(mb "$total") MB, over the $(mb "$MAX_TOTAL") MB limit"
fi

# GNU tar exits 1 when a file changed while it was read (a session log being appended); the
# copy is still complete up to that point.
rc=0
tar -cf - --numeric-owner --warning=no-file-changed -C "$stage" cp -C / --null --no-recursion -T "$list" || rc=$?
if [ "$rc" -gt 1 ]; then
	exit "$rc"
fi
