package cloudsync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// uncommittedWork is the work of a checkout as git trees, without the files on the deny list. They
// are built in a private index: the person's own index is read, never written.
type uncommittedWork struct {
	head string // the last commit ("none" in an empty repository)
	// staged is the person's index and all the whole checkout. stagedOnly: the index has a version
	// of a file that is neither in head nor in the checkout.
	staged, all string
	stagedOnly  bool
	leftOut     []string // denied files with changes
	conflicts   []string // denied files with an unresolved merge conflict
}

// stage builds the trees. It leaves out denied files and says which.
func (p BranchPush) stage(ctx context.Context) (uncommittedWork, error) {
	var leave []string
	var leftOut []string
	// Taking files out can change which files git pairs as renames: look again until none is left.
	for range 20 {
		stdin := ""
		if len(leave) > 0 {
			stdin = strings.Join(leave, "\x00") + "\x00"
		}
		res, err := p.run(ctx, stageScript, []byte(stdin))
		if err != nil {
			return uncommittedWork{}, err
		}
		work, denied, err := readStage(res)
		if err != nil || len(work.conflicts) > 0 {
			return work, err
		}
		if len(denied) == 0 {
			slices.Sort(leftOut)
			work.leftOut = slices.Compact(leftOut)
			return work, nil
		}
		for _, c := range denied {
			leftOut = append(leftOut, c.name)
			// Both names of a rename, or the commit would only delete the old one.
			leave = append(append(leave, c.from...), c.name)
		}
	}
	return uncommittedWork{}, fmt.Errorf("%w: the secret files can't be left out", ErrUnchecked)
}

// readStage reads stageScript's output and returns the denied changes still in the trees.
func readStage(res string) (work uncommittedWork, denied []fileChange, err error) {
	lines := strings.Split(strings.TrimSpace(res), "\n")
	ids := strings.Fields(lines[0])
	if len(ids) != 3 || (len(lines) != 4 && len(lines) != 6) {
		return work, nil, errors.New("could not read the uncommitted changes")
	}
	work.head, work.staged, work.all = ids[0], ids[1], ids[2]
	lists := make([][]fileChange, len(lines)-1)
	for i := range lists {
		if lists[i], err = decodeChanges(lines[i+1]); err != nil {
			return work, nil, err
		}
	}
	staged, all, sinceStaged := lists[0], lists[1], lists[2]
	for _, c := range staged {
		work.stagedOnly = work.stagedOnly || hasChange(sinceStaged, c.name)
	}
	denied = append(deniedChanges(staged), deniedChanges(all)...)
	if len(lists) == 5 {
		// A merge is in progress. A file it brought in as it is stays: taking it out would undo the
		// other side's change.
		theirs, conflicts := lists[3], lists[4]
		denied = slices.DeleteFunc(denied, func(c fileChange) bool { return !hasChange(theirs, c.name) })
		work.conflicts = changeNames(deniedChanges(conflicts))
	}
	return work, denied, nil
}

func hasChange(changes []fileChange, name string) bool {
	return slices.ContainsFunc(changes, func(c fileChange) bool { return c.name == name })
}

// commit puts work on the branch, exactly as it was checked. It reports false when there is nothing to commit.
func (p BranchPush) commit(ctx context.Context, work uncommittedWork, message string) (bool, error) {
	two := "0"
	if work.stagedOnly {
		two = "1"
	}
	res, err := p.run(ctx, "was="+work.head+" staged="+shQuote(work.staged)+" all="+shQuote(work.all)+" two="+two+
		" message="+shQuote(message)+"\n"+commitScript, nil)
	return strings.TrimSpace(res) == "committed", err
}

// stageScript reads the files to leave out from stdin. It prints the last commit and the two trees,
// then what they change: last commit to index, last commit to checkout, index to checkout. While a
// merge is in progress it adds the changes compared with the merged side, and the conflicts.
const stageScript = `cat > "$tmp/leave"
index=$(git rev-parse --git-path index)
merging=$(git rev-parse --git-path MERGE_HEAD)
if [ -f "$index" ]; then cp -p "$index" "$tmp/index"; fi
export GIT_INDEX_FILE="$tmp/index"
leave() { if [ -s "$tmp/leave" ]; then git reset -q --pathspec-from-file="$tmp/leave" --pathspec-file-nul; fi; }
git diff --name-status --diff-filter=U -z > "$tmp/conflicts"
staged=
if [ ! -s "$tmp/conflicts" ]; then leave; staged=$(git write-tree); fi
git add -A
leave
all=$(git write-tree)
if [ -z "$staged" ]; then staged=$all; fi
echo "${sha:-none} $staged $all"
changes() { git diff-tree -r --name-status -z "$@" -- > "$tmp/files"; emit "$tmp/files"; }
changes -M "$against" "$staged"
changes -M "$against" "$all"
changes --no-renames "$staged" "$all"
if [ -e "$merging" ]; then
  changes --no-renames MERGE_HEAD "$all"
  emit "$tmp/conflicts"
fi
`

// commitScript commits $all on top of $was, and before it $staged when $two is 1. The person's index
// then gets the committed files and nothing else, before the branch moves: an index behind its
// branch would undo the commit with the next one.
const commitScript = `if [ "${sha:-none}" != "$was" ]; then echo "the branch moved during the save" >&2; exit 1; fi
commit() { git -c user.name=ton618 -c user.email=noreply@ton618.dev commit-tree "$@" -m "$message"; }
merging=$(git rev-parse --git-path MERGE_HEAD)
new=$sha
: > "$tmp/paths"
if [ "$two" = 1 ]; then
  if [ -n "$sha" ]; then new=$(commit "$staged" -p "$sha"); else new=$(commit "$staged"); fi
  git diff-tree -r --name-only --no-renames -z "$against" "$staged" -- >> "$tmp/paths"
fi
before=$(git rev-parse --verify "${new:-$against}^{tree}")
if [ "$all" != "$before" ] || [ -e "$merging" ]; then
  set -- "$all"
  if [ -n "$new" ]; then set -- "$@" -p "$new"; fi
  if [ -e "$merging" ]; then for id in $(cat "$merging"); do set -- "$@" -p "$id"; done; fi
  new=$(commit "$@")
fi
if [ "$new" = "$sha" ]; then echo nothing; exit 0; fi
git diff-tree -r --name-only --no-renames -z "$against" "$all" -- >> "$tmp/paths"
git diff --name-only --diff-filter=U -z >> "$tmp/paths"
if [ -s "$tmp/paths" ]; then git reset -q "$new" --pathspec-from-file="$tmp/paths" --pathspec-file-nul >&2; fi
git update-ref -m "commit: $message" "refs/heads/$cur" "$new" "$sha"
for f in MERGE_HEAD MERGE_MSG MERGE_MODE CHERRY_PICK_HEAD REVERT_HEAD; do rm -f "$(git rev-parse --git-path "$f")"; done
echo committed
`
