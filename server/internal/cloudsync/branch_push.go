package cloudsync

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

// ErrWrongBranch: the checkout is not on the thread's own branch, or that is the default branch.
var ErrWrongBranch = errors.New("the checkout is not on the thread's own branch")

// maxPathListBytes bounds the unpacked path list of one push (a million files is about 80 MB).
const maxPathListBytes = 128 << 20

// ShellOutput is what a script printed and how it ended.
type ShellOutput struct {
	Stdout, Stderr string
	ExitCode       int
}

// BranchPush is the only way ton618 itself pushes a thread's branch from a sandbox: at the end of
// a turn (Push) and before the sandbox ends (SaveAndPush). A file on the secret deny list
// (IsSecretPath) never leaves the sandbox this way: it is left out of ton618's own commit, and a
// branch whose unpublished commits contain one is not pushed. What an agent pushes itself is not
// affected.
type BranchPush struct {
	// Run runs a POSIX sh script in the checkout.
	Run func(ctx context.Context, script string, stdin []byte) (ShellOutput, error)
	// Branch is the thread's own branch. Default is the project's default branch, never pushed to.
	Branch, Default string
}

// PushResult says what reached the remote, and by name what did not.
type PushResult struct {
	Commit string // the pushed commit ("" = nothing was pushed)
	// LeftOut: changed files that were not committed, because of the deny list.
	LeftOut []string
	// Refused: denied files in commits that are not on the remote yet. Nothing was pushed: a later
	// commit that deletes the file does not take it out of the history.
	Refused []string
}

// Push pushes the commits the remote does not have.
func (p BranchPush) Push(ctx context.Context) (PushResult, error) {
	out, err := p.outgoing(ctx)
	if err != nil {
		return PushResult{}, err
	}
	return p.push(ctx, out)
}

// SaveAndPush commits the uncommitted work under message and pushes the branch. Nothing is
// committed when the branch can't be pushed anyway.
func (p BranchPush) SaveAndPush(ctx context.Context, message string) (PushResult, error) {
	out, err := p.outgoing(ctx)
	if err != nil {
		return PushResult{}, err
	}
	if len(out.denied) > 0 {
		return PushResult{Refused: out.denied}, nil
	}
	leftOut, err := p.stage(ctx)
	if err != nil {
		return PushResult{}, err
	}
	res, err := p.run(ctx, commitScript(message), nil)
	if err != nil {
		return PushResult{LeftOut: leftOut}, err
	}
	if strings.TrimSpace(res) == "committed" {
		if out, err = p.outgoing(ctx); err != nil {
			return PushResult{LeftOut: leftOut}, err
		}
	}
	pushed, err := p.push(ctx, out)
	pushed.LeftOut = leftOut
	return pushed, err
}

// outgoingCommits is what a push of HEAD would publish.
type outgoingCommits struct {
	head   string
	none   bool     // nothing to publish: no commit yet, or the remote branch already has HEAD
	denied []string // denied files in any commit the remote does not have
}

func (p BranchPush) outgoing(ctx context.Context) (outgoingCommits, error) {
	res, err := p.run(ctx, outgoingScript, nil)
	if err != nil {
		return outgoingCommits{}, err
	}
	res = strings.TrimSpace(res)
	if res == "none" {
		return outgoingCommits{none: true}, nil
	}
	head, list, _ := strings.Cut(res, "\n")
	if len(head) < 40 {
		return outgoingCommits{}, errors.New("could not tell which commits a push would publish")
	}
	if list == "none" {
		return outgoingCommits{head: head, none: true}, nil
	}
	changes, err := decodeChanges(list)
	if err != nil {
		return outgoingCommits{}, err
	}
	return outgoingCommits{head: head, denied: changeNames(deniedChanges(changes))}, nil
}

// push publishes exactly the commit that was checked, whatever the branch points to by now.
func (p BranchPush) push(ctx context.Context, out outgoingCommits) (PushResult, error) {
	if len(out.denied) > 0 {
		return PushResult{Refused: out.denied}, nil
	}
	if out.none {
		return PushResult{}, nil
	}
	if _, err := p.run(ctx, "sha="+shQuote(out.head)+"\n"+pushScript, nil); err != nil {
		return PushResult{}, err
	}
	return PushResult{Commit: out.head}, nil
}

// stage puts every change into the index except denied files, which it returns by name.
func (p BranchPush) stage(ctx context.Context) ([]string, error) {
	res, err := p.run(ctx, "git add -A\n"+stagedScript, nil)
	if err != nil {
		return nil, err
	}
	var leftOut []string
	// Taking files out can change which files git pairs as renames: look again until none is left.
	for range 20 {
		denied, err := stagedDenied(res)
		if err != nil {
			return nil, err
		}
		if len(denied) == 0 {
			slices.Sort(leftOut)
			return slices.Compact(leftOut), nil
		}
		var paths strings.Builder
		for _, c := range denied {
			leftOut = append(leftOut, c.name)
			// Both names of a rename, or the commit would only delete the old one.
			for _, name := range append(c.from, c.name) {
				paths.WriteString(name + "\x00")
			}
		}
		if res, err = p.run(ctx, unstageScript+stagedScript, []byte(paths.String())); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("could not leave the secret files out of the commit")
}

// stagedDenied reads stagedScript's output: the staged changes and, while a merge is in progress,
// the changes compared with the merged side. A file the merge brought in as it is counts for
// neither side; taking it out would undo the other side's change.
func stagedDenied(res string) ([]fileChange, error) {
	ours, theirs, merging := strings.Cut(strings.TrimSpace(res), "\n")
	changes, err := decodeChanges(ours)
	if err != nil {
		return nil, err
	}
	denied := deniedChanges(changes)
	if !merging || len(denied) == 0 {
		return denied, nil
	}
	if changes, err = decodeChanges(theirs); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(denied, func(c fileChange) bool {
		return !slices.ContainsFunc(changes, func(t fileChange) bool { return t.name == c.name })
	}), nil
}

func (p BranchPush) run(ctx context.Context, script string, stdin []byte) (string, error) {
	res, err := p.Run(ctx, "branch="+shQuote(p.Branch)+"\ndefault="+shQuote(p.Default)+"\n"+checkoutScript+script, stdin)
	switch {
	case err != nil:
		return "", err
	case res.ExitCode == 3:
		return "", ErrWrongBranch
	case res.ExitCode != 0:
		msg := strings.TrimSpace(res.Stderr)
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return "", fmt.Errorf("exit %d: %s", res.ExitCode, msg)
	}
	return res.Stdout, nil
}

// fileChange is one entry of git's --name-status -z output.
type fileChange struct {
	status string   // A, M, D, T, R087; one letter per parent for a merge (MM, RR)
	from   []string // the old names of a renamed file; every parent's name for a merge
	name   string
}

// deniedChanges returns the changes that publish a file on the deny list. A deletion publishes
// nothing. A denied file under a new name is still that file, unless the new name is a documented
// template (.env became .env.example).
func deniedChanges(changes []fileChange) []fileChange {
	var out []fileChange
	for _, c := range changes {
		if strings.Trim(c.status, "D") == "" {
			continue
		}
		if IsSecretPath(c.name) || (slices.ContainsFunc(c.from, IsSecretPath) && !envTemplate(path.Base(c.name))) {
			out = append(out, c)
		}
	}
	return out
}

func changeNames(changes []fileChange) []string {
	var names []string
	for _, c := range changes {
		names = append(names, c.name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// decodeChanges reads what emit printed. A cut or damaged list is an error, never a shorter list.
func decodeChanges(encoded string) ([]fileChange, error) {
	unreadable := errors.New("could not read the list of changed files")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, unreadable
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, unreadable
	}
	list, err := io.ReadAll(io.LimitReader(zr, maxPathListBytes+1))
	if err != nil || len(list) > maxPathListBytes {
		return nil, unreadable
	}
	if len(list) == 0 {
		return nil, nil
	}
	if list[len(list)-1] != 0 {
		return nil, unreadable
	}
	fields := strings.Split(string(list[:len(list)-1]), "\x00")
	var out []fileChange
	for i := 0; i < len(fields); {
		status := fields[i]
		names := 1
		switch {
		case strings.ContainsAny(status, "0123456789"): // R087: the old name and the new one
			names = 2
		case len(status) > 1: // a merge: the name at every parent and the new one
			names = len(status) + 1
		}
		if status == "" || strings.Trim(status, "ACDMRTUX0123456789") != "" || i+names >= len(fields) {
			return nil, unreadable
		}
		out = append(out, fileChange{status: status, from: fields[i+1 : i+names : i+names], name: fields[i+names]})
		i += names + 1
	}
	return out, nil
}

func shQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'" }

// checkoutScript starts every script: only the thread's own branch, git's real history (no replaced
// commits), file names taken literally. A failing git command ends the script, so none runs
// inside a pipe.
const checkoutScript = `set -eu
export LC_ALL=C GIT_TERMINAL_PROMPT=0 GIT_NO_REPLACE_OBJECTS=1 GIT_LITERAL_PATHSPECS=1
cur=$(git symbolic-ref -q --short HEAD) || cur=
if [ -z "$cur" ] || [ "$cur" != "$branch" ] || [ "$cur" = "$default" ]; then
  echo "refused: on ${cur:-no branch}" >&2; exit 3
fi
# sha: the last commit. An empty repository has none; its files are compared with an empty tree.
if git rev-parse -q --verify HEAD > /dev/null; then sha=$(git rev-parse --verify 'HEAD^{commit}'); against=$sha
else sha=; against=$(git hash-object -t tree /dev/null); fi
top=$(git rev-parse --show-toplevel)
cd "$top"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# Prints a NUL-separated list so that it survives any file name and stays far below the size limit
# of a message from the sandbox.
emit() {
  gzip -c "$1" > "$tmp/packed"
  if [ "$(wc -c < "$tmp/packed")" -gt 8000000 ]; then echo "too many changed files to check" >&2; exit 4; fi
  base64 < "$tmp/packed" | tr -d '\n'
  echo
}
`

// outgoingScript prints HEAD, then "none" or every file each unpublished commit changes. What the
// remote has comes from the remote: a local remote-tracking ref can name a branch that is gone.
// Heads that moved on since the last fetch are fetched, or commits the remote has had for long
// would count as unpublished. A head that stays unknown only makes the list longer.
const outgoingScript = `if [ -z "$sha" ]; then echo none; exit 0; fi
echo "$sha"
up=$(git rev-parse --verify -q --symbolic-full-name '@{u}' 2>/dev/null) || up=
case "$up" in
refs/remotes/origin/*)
  if ahead=$(git rev-list --count "$up..$sha") && [ "$ahead" = 0 ]; then echo none; exit 0; fi ;;
esac
url=$(git remote get-url --push --all origin)
if [ "$(printf '%s\n' "$url" | wc -l)" -ne 1 ]; then echo "origin pushes to more than one address" >&2; exit 4; fi
git ls-remote -- "$url" HEAD 'refs/heads/*' > "$tmp/heads"
at() { awk -v ref="$1" '$2 == ref { print $1 }' "$tmp/heads"; }
for ref in HEAD "refs/heads/$default" "refs/heads/$cur"; do
  id=$(at "$ref")
  if [ -n "$id" ] && ! git cat-file -e "$id^{commit}" 2>/dev/null; then
    git fetch -q --no-tags --no-write-fetch-head --no-auto-maintenance --no-recurse-submodules -- "$url" "$ref" >&2 || :
  fi
done
there=$(at "refs/heads/$cur")
if [ -n "$there" ]; then
  if [ "$there" = "$sha" ] || git merge-base --is-ancestor "$sha" "$there" 2>/dev/null; then echo none; exit 0; fi
fi
awk '$1 ~ /^[0-9a-f]+$/ { print "^" $1 }' "$tmp/heads" > "$tmp/range"
echo "$sha" >> "$tmp/range"
git rev-list --ignore-missing --stdin < "$tmp/range" > "$tmp/commits"
git diff-tree --stdin -r --root -c -M --combined-all-paths --no-commit-id --name-status -z < "$tmp/commits" > "$tmp/files"
emit "$tmp/files"
`

const stagedScript = `git diff-index --cached -M --name-status -z "$against" -- > "$tmp/files"
emit "$tmp/files"
if [ -e "$(git rev-parse --git-path MERGE_HEAD)" ]; then
  git diff-index --cached --name-status -z MERGE_HEAD -- > "$tmp/files"
  emit "$tmp/files"
fi
`

const unstageScript = `git reset -q --pathspec-from-file=- --pathspec-file-nul
`

// commitScript commits the index when it differs from HEAD, or to finish a merge.
func commitScript(message string) string {
	return `differs=0
git diff-index --cached --quiet "$against" -- || differs=$?
[ "$differs" -le 1 ] || exit "$differs"
if [ "$differs" = 0 ] && [ ! -e "$(git rev-parse --git-path MERGE_HEAD)" ]; then echo nothing; exit 0; fi
git -c user.name=ton618 -c user.email=noreply@ton618.dev commit -q --no-verify -m ` + shQuote(message) + ` >&2
echo committed
`
}

// pushScript publishes $sha and nothing along with it (no tags, no submodules), then makes the
// remote branch the upstream, as git push -u does for a branch name.
const pushScript = `git -c push.followTags=false -c push.recurseSubmodules=no push -q origin "$sha:refs/heads/$cur" >&2
git config "branch.$cur.remote" origin && git config "branch.$cur.merge" "refs/heads/$cur" || :
`
