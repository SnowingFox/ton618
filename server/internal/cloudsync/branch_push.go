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

	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// ErrWrongBranch: the checkout is not on the thread's own branch, or that is the default branch.
var ErrWrongBranch = errors.New("the checkout is not on the thread's own branch")

// ErrUnchecked: the push was not made because what it would publish can't be checked.
var ErrUnchecked = errors.New("the push can't be checked")

// errChanged: the branch or the index is not as the save read it, or another git command holds the
// index. Nothing was changed.
var errChanged = errors.New("the checkout is in use")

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
	// Remote stands for the Git host when the server itself pushes (ServerPush). nil: the checkout's origin.
	Remote Remote
	// AuthorName and AuthorEmail are who SaveAndPush commits as (both empty = ton618).
	AuthorName, AuthorEmail string
}

// PushResult says what reached the remote, and by name what did not.
type PushResult struct {
	Commit string // the pushed commit ("" = nothing was pushed)
	// LeftOut: changed files that were not committed, because of the deny list.
	LeftOut []string
	// Refused: denied files in commits that are not on the remote yet (a later commit that deletes
	// the file does not take it out of the history), or in a merge conflict. Nothing was pushed, so
	// the sandbox has the only copy of the work.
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
// committed when the branch can't be pushed anyway. When somebody commits or stages something
// during the save, it starts again.
func (p BranchPush) SaveAndPush(ctx context.Context, message string) (PushResult, error) {
	for try := 1; ; try++ {
		res, err := p.saveAndPush(ctx, message)
		if !errors.Is(err, errChanged) {
			return res, err
		}
		if try == 3 {
			return res, fmt.Errorf("%w: %w", ErrUnchecked, err)
		}
	}
}

func (p BranchPush) saveAndPush(ctx context.Context, message string) (PushResult, error) {
	out, err := p.outgoing(ctx)
	if err != nil {
		return PushResult{}, err
	}
	if len(out.denied) > 0 {
		return PushResult{Refused: out.denied}, nil
	}
	work, err := p.stage(ctx)
	if err != nil {
		return PushResult{}, err
	}
	if len(work.conflicts) > 0 {
		return PushResult{Refused: work.conflicts}, nil
	}
	committed, err := p.commit(ctx, work, message)
	if err != nil {
		return PushResult{LeftOut: work.leftOut}, err
	}
	if committed {
		if out, err = p.outgoing(ctx); err != nil {
			return PushResult{LeftOut: work.leftOut}, err
		}
	}
	pushed, err := p.push(ctx, out)
	pushed.LeftOut = work.leftOut
	return pushed, err
}

// outgoingCommits is what a push of HEAD would publish.
type outgoingCommits struct {
	head   string
	none   bool     // nothing to publish: no commit yet, or the remote branch already has HEAD
	denied []string // denied files in any commit the remote does not have
}

func (p BranchPush) outgoing(ctx context.Context) (outgoingCommits, error) {
	heads, err := p.remoteHeads(ctx)
	if err != nil {
		return outgoingCommits{}, err
	}
	res, err := p.run(ctx, p.source()+outgoingScript, heads)
	if err != nil {
		return outgoingCommits{}, err
	}
	res = strings.TrimSpace(res)
	if res == "none" {
		return outgoingCommits{none: true}, nil
	}
	head, list, _ := strings.Cut(res, "\n")
	if len(head) < 40 {
		return outgoingCommits{}, fmt.Errorf("%w: unknown commits", ErrUnchecked)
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
	if p.Remote != nil {
		var denied *DeniedFilesError
		if err := p.Remote.Publish(ctx, out.head); errors.As(err, &denied) {
			return PushResult{Refused: denied.Names}, nil
		} else if err != nil {
			return PushResult{}, err
		}
		return PushResult{Commit: out.head}, nil
	}
	if _, err := p.run(ctx, "sha="+shQuote(out.head)+"\n"+pushScript, nil); err != nil {
		return PushResult{}, err
	}
	return PushResult{Commit: out.head}, nil
}

// source says in a script where the list of what the remote has comes from.
func (p BranchPush) source() string {
	if p.Remote != nil {
		return "from=server\n"
	}
	return "from=origin\n"
}

// remoteHeads asks Remote what it has of the checkout's commits. Without one the script asks origin itself.
func (p BranchPush) remoteHeads(ctx context.Context) ([]byte, error) {
	if p.Remote == nil {
		return nil, nil
	}
	ids, err := p.run(ctx, offerScript, nil)
	if err != nil {
		return nil, err
	}
	head, tips, _ := strings.Cut(ids, "\n") // "" = nothing is committed yet
	return p.Remote.Heads(ctx, strings.TrimSpace(head), strings.Fields(tips))
}

func (p BranchPush) run(ctx context.Context, script string, stdin []byte) (string, error) {
	res, err := p.Run(ctx, "branch="+shQuote(p.Branch)+"\ndefault="+shQuote(p.Default)+"\n"+checkoutScript+script, stdin)
	switch {
	case err != nil:
		return "", err
	case res.ExitCode == 3:
		return "", ErrWrongBranch
	case res.ExitCode == 4:
		return "", fmt.Errorf("%w: %s", ErrUnchecked, strings.TrimSpace(res.Stderr))
	case res.ExitCode == 5:
		return "", fmt.Errorf("%w: %s", errChanged, strings.TrimSpace(res.Stderr))
	case res.ExitCode != 0:
		msg := textcut.Start(strings.TrimSpace(res.Stderr), 400)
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
	fields, err := decodeNames(encoded)
	if err != nil {
		return nil, err
	}
	return parseChanges(fields)
}

// parseChanges reads the fields of git's --name-status -z output.
func parseChanges(fields []string) ([]fileChange, error) {
	unreadable := fmt.Errorf("%w: unreadable list of files", ErrUnchecked)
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

// decodeNames reads a NUL-separated list that emit printed.
func decodeNames(encoded string) ([]string, error) {
	unreadable := fmt.Errorf("%w: unreadable list of files", ErrUnchecked)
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
	return strings.Split(string(list[:len(list)-1]), "\x00"), nil
}

func shQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'" }

// checkoutScript starts every script: only the thread's own branch, git's real history (no replaced
// commits), file names taken literally. A failing git command ends the script, so none runs
// inside a pipe. Exit 3: wrong branch. Exit 4: the push can't be checked. Exit 5: the
// checkout changed during the save.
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
lock=
trap 'rm -rf "$tmp"; if [ -n "$lock" ]; then rm -f "$lock"; fi' EXIT
trap 'exit 1' HUP INT TERM
# Prints a NUL-separated list so that it survives any file name and stays far below the size limit
# of a message from the sandbox.
emit() {
  gzip -c "$1" > "$tmp/packed"
  if [ "$(wc -c < "$tmp/packed")" -gt 8000000 ]; then echo "too many changed files to check" >&2; exit 4; fi
  base64 < "$tmp/packed" | tr -d '\n'
  echo
}
`

// offerScript names commits of the checkout, so that the server can say which of them the remote has: HEAD on the first line,
// then every tip and the newest ones. One that it doesn't name only makes the list of unpublished files longer.
const offerScript = `echo "$sha"
git rev-list --no-walk --all HEAD 2>/dev/null || :
if [ -n "$sha" ]; then git rev-list --max-count=20000 --all HEAD; fi
`

// outgoingScript prints HEAD, then "none" or every file each unpublished commit changes. What the
// remote has comes from the remote: a local remote-tracking ref can name a branch that is gone.
// Heads that moved on since the last fetch are fetched, or commits the remote has had for long
// would count as unpublished. A head that stays unknown only makes the list longer. When the server pushes, it gives the
// list on stdin, and nothing here talks to the host.
const outgoingScript = `if [ -z "$sha" ]; then echo none; exit 0; fi
echo "$sha"
at() { awk -v ref="$1" '$2 == ref { print $1 }' "$tmp/heads"; }
if [ "$from" = server ]; then
  cat > "$tmp/heads"
  # The branch or the default branch has it. A branch that was merged and deleted there is not made again.
  if awk -v id="$sha" '$1 == id && $2 == "contained" { found = 1 } END { exit !found }' "$tmp/heads"; then echo none; exit 0; fi
else
up=$(git rev-parse --verify -q --symbolic-full-name '@{u}' 2>/dev/null) || up=
case "$up" in
refs/remotes/origin/*)
  if ahead=$(git rev-list --count "$up..$sha") && [ "$ahead" = 0 ]; then echo none; exit 0; fi ;;
esac
url=$(git remote get-url --push --all origin)
if [ "$(printf '%s\n' "$url" | wc -l)" -ne 1 ]; then echo "origin pushes to more than one address" >&2; exit 4; fi
git ls-remote -- "$url" HEAD 'refs/heads/*' > "$tmp/heads"
for ref in HEAD "refs/heads/$default" "refs/heads/$cur"; do
  id=$(at "$ref")
  if [ -n "$id" ] && ! git cat-file -e "$id^{commit}" 2>/dev/null; then
    git fetch -q --no-tags --no-write-fetch-head --no-auto-maintenance --no-recurse-submodules -- "$url" "$ref" >&2 || :
  fi
done
fi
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

// pushScript publishes $sha and nothing along with it (no tags, no submodules), then makes the
// remote branch the upstream, as git push -u does for a branch name.
const pushScript = `git -c push.followTags=false -c push.recurseSubmodules=no push -q origin "$sha:refs/heads/$cur" >&2
git config "branch.$cur.remote" origin && git config "branch.$cur.merge" "refs/heads/$cur" || :
`
