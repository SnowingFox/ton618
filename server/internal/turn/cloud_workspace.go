package turn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Files a sandbox holds outside the project's own save (TON-362): everything a thread with no git
// remote and no uploaded folder writes, files next to a checkout, repositories made in the sandbox,
// and a checkout whose branch can't be pushed. They are kept as one change set against nothing,
// with the caps, ignore rules and secret deny list of folder uploads.
//
// Both directions use only what every deployed agent already understands: the files are staged as
// hard links in a folder with an empty baseline, which the agent packs like any folder's changes.

// checkoutStageDir holds files of a checkout that lives under .ton618 (a linked worktree): paths
// with .ton618 in them are never uploaded.
const checkoutStageDir = "ton618-checkout"

// stageWorkspaceScript args: workspace root, stage directory, the project's checkout ("" = none), 1 when
// that checkout is saved already, 1 when .drive is saved already. It prints "<files> <left>": left
// is 1 when the unsaved checkout has commits elsewhere than HEAD, or a stash. Each further line is a
// file whose name an archive can't hold (cloudsync.SafePath), so it is never dropped in silence.
const stageWorkspaceScript = `set -euo pipefail
root=$1; stage=$2; checkout=$3; covered=$4; drive=$5
cd "$root"; root=$(pwd -P); umask 077
list="$stage.list"; found="$stage.found"; names="$stage.names"
trap 'rm -f "$list" "$found" "$names"' EXIT
mkdir -p "$stage/.git"; : > "$names"; printf '[]' > "$stage/.git/cloud-base.json"
if [ -n "$checkout" ]; then checkout=$(cd "$checkout" && pwd -P); fi
G() { git -c core.quotepath=off -c core.fsmonitor=false -c core.hooksPath=/dev/null -c safe.directory='*' "$@"; }

# The files of the repository in the current directory that are not on one of its remotes.
changed() {
  local base=""
  if G rev-parse -q --verify HEAD >/dev/null; then
    refs=$(G for-each-ref --count=200 --sort=-committerdate --format='%(objectname)' refs/remotes)
    if [ -n "$refs" ]; then base=$(G merge-base HEAD $refs || true); fi
  fi
  if [ -n "$base" ]; then G diff --name-only -z --no-renames --no-ext-diff --diff-filter=d "$base" --; else G ls-files -c -z; fi
  G ls-files -o --exclude-standard -z
}

# Reports a file whose name an archive can't hold.
odd() {
  case "/$1/" in
  *[:\\]*|*$'\n'*|*$'\r'*|*./*|*" /"*) printf '%q\n' "$1" >> "$names"; return 0 ;;
  esac
  return 1
}

# Links the regular files listed on stdin (relative to the current directory) into $1.
link() {
  while IFS= read -r -d '' f; do
    f=${f#./}
    case "$f" in .ton618/*) continue ;; .drive/*) if [ "$drive" = 1 ]; then continue; fi ;; esac
    if [ -f "$f" ] && [ ! -L "$f" ] && ! odd "$f"; then printf '%s\0' "$f"; fi
  done > "$list"
  if [ ! -s "$list" ]; then return 0; fi
  mkdir -p "$1"
  if cp --version >/dev/null 2>&1; then
    xargs -0 cp -l --parents -t "$1" -- < "$list" 2>/dev/null || xargs -0 cp --remove-destination --parents -t "$1" -- < "$list"
  else
    while IFS= read -r -d '' f; do
      case "$f" in */*) mkdir -p "$1/${f%/*}" ;; esac
      ln -f "$f" "$1/$f" 2>/dev/null || cp -f "$f" "$1/$f"
    done < "$list"
  fi
}

skip=( -path ./.ton618 )
if [ "$drive" = 1 ]; then skip+=( -o -path ./.drive ); fi
if [ "$root" = "$(cd "$HOME" && pwd -P)" ]; then skip+=( -o -path './.*' ); fi
heavy=( -name node_modules )
for d in .venv venv dist build .next target .cache __pycache__ .hg .svn .pytest_cache .mypy_cache .ruff_cache .nuxt .svelte-kit .turbo; do
  heavy+=( -o -name "$d" )
done

rootrepo=0; left=0
stage_repo() { # $1 = its directory, $2 = where its files go in the stage
  if [ "$(cd "$1" && pwd -P)" = "$checkout" ]; then
    if [ "$covered" = 1 ]; then
      # A folder copy's change set leaves odd names out without a word.
      if [ -f "$1/.git/cloud-base.json" ]; then
        while IFS= read -r -d '' f; do odd "$f" || true; done < <(cd "$1" && G ls-files -o -m --exclude-standard -z)
      fi
      return 0
    fi
    if [ -n "$(cd "$1" && G log --branches --not --remotes HEAD --oneline -1 2>/dev/null)" ] || (cd "$1" && G rev-parse -q --verify refs/stash >/dev/null); then left=1; fi
  fi
  (cd "$1" && changed | link "$2")
}

find . \( "${skip[@]}" -o "${heavy[@]}" \) -prune -o -name .git -print0 -prune > "$found"
while IFS= read -r -d '' g; do
  r=${g%/.git}; r=${r#./}
  if [ "$r" = . ]; then rootrepo=1; stage_repo . "$stage"; continue; fi
  esc=$(printf '%s' "$r" | sed 's/[][*?\\]/\\&/g')
  skip+=( -o -path "./$esc" )
  stage_repo "$r" "$stage/$r"
done < "$found"
case "$checkout" in
"$root"/.ton618/*|"")
  if [ -n "$checkout" ]; then
    find "$checkout" \( "${heavy[@]}" \) -prune -o -name .git -print0 -prune > "$found"
    while IFS= read -r -d '' g; do
      r=${g%/.git}; rel=${r#"$checkout"}
      stage_repo "$r" "$stage/` + checkoutStageDir + `$rel"
    done < "$found"
  fi ;;
esac
if [ "$rootrepo" = 0 ]; then
  find . \( "${skip[@]}" \) -prune -o -type d \( "${heavy[@]}" \) -prune -o -type f -print0 > "$found"
  link "$stage" < "$found"
fi
n=$(find "$stage" -path "$stage/.git" -prune -o -type f -print | wc -l | tr -d ' ')
echo "$n $left"
head -n 20 "$names"`

// placeWorkspaceScript args: workspace root, unpacked files, the project's checkout ("" = none). It moves
// the files into place and removes the folder they were unpacked in.
const placeWorkspaceScript = `set -euo pipefail
root=$1; from=$2; checkout=$3
put() {
  if [ -z "$(cd "$1" && find . -type f -print | head -n 1)" ]; then return 0; fi
  mkdir -p "$2"
  (cd "$1" && find . -type f -print0 | tar --null -T - -cf -) | (cd "$2" && tar -xf -)
}
rm -rf "$from/.git"
if [ -n "$checkout" ] && [ -d "$from/` + checkoutStageDir + `" ]; then
  put "$from/` + checkoutStageDir + `" "$checkout"
  rm -rf "$from/` + checkoutStageDir + `"
fi
put "$from" "$root"
rm -rf "$from"`

// cloudBash runs a bash script with args in a sandbox.
func cloudBash(ctx context.Context, tgt target.ExecutionTarget, req target.ExecRequest, script string, args ...string) (*target.ExecResult, error) {
	var b strings.Builder
	b.WriteString("exec /bin/bash -c " + target.ShellQuote(script) + " bash")
	for _, a := range args {
		b.WriteString(" " + target.ShellQuote(a))
	}
	req.Command, req.Args, req.Shell = b.String(), nil, true
	return tgt.ExecOnce(ctx, req)
}

// workspaceStage is a folder of hard links to the files of a workspace that need saving.
type workspaceStage struct {
	dir     string
	files   int
	left    bool     // the unsaved checkout has work that isn't a file at HEAD
	odd     []string // files whose names can't be stored
	cleanup func()
}

func stageWorkspace(ctx context.Context, tgt target.ExecutionTarget, root, checkout string, covered, driveSaved bool) (workspaceStage, error) {
	st := workspaceStage{dir: path.Join(root, ".ton618", "save-"+uuid.NewString())}
	st.cleanup = func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = tgt.ExecOnce(cctx, target.ExecRequest{Command: "rm -rf " + target.ShellQuote(st.dir), Shell: true, Timeout: 30 * time.Second})
	}
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	res, err := cloudBash(ctx, tgt, target.ExecRequest{Timeout: 90 * time.Second}, stageWorkspaceScript, root, st.dir, checkout, flag(covered), flag(driveSaved))
	if err != nil {
		return st, fmt.Errorf("couldn't read the workspace: %w", err)
	}
	if res.ExitCode != 0 {
		return st, errors.New("couldn't read the workspace: " + execFailure(res))
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	st.odd = lines[1:]
	n, left, _ := strings.Cut(lines[0], " ")
	if st.files, err = strconv.Atoi(n); err != nil {
		return st, errors.New("couldn't read the workspace: unexpected answer")
	}
	st.left = left == "1"
	return st, nil
}

// emptyManifestHash is the manifest hash of a change set with no files.
var emptyManifestHash = func() string {
	sum := sha256.Sum256([]byte("[]"))
	return hex.EncodeToString(sum[:])
}()

// skippedError reports files over the per-file cap: they are only in the sandbox.
func skippedError(skipped []string) error {
	if len(skipped) == 0 {
		return nil
	}
	shown := skipped
	if len(shown) > 3 {
		shown = shown[:3]
	}
	names := strings.Join(shown, ", ")
	if n := len(skipped) - len(shown); n > 0 {
		names += fmt.Sprintf(" and %d more", n)
	}
	return fmt.Errorf("%s over %s can't be saved: %s", countOf(len(skipped), "file", "files"), cloudsync.Size(cloudsync.Policy().FileBytes), names)
}

func countOf(n int, one, many string) string {
	return cloudsync.FormatInt(n) + " " + plural(n, one, many)
}

// saveCloudWorkspace stores the staged files for the thread. An error means some of them are only
// in the sandbox.
func (c *Coordinator) saveCloudWorkspace(ctx context.Context, thread protocol.Thread, nodeID string, stage workspaceStage) (cloudsync.Summary, error) {
	ss, blobs, uploader, ok := c.cloudSyncReady()
	if !ok {
		if stage.files == 0 {
			return cloudsync.Summary{}, nil
		}
		return cloudsync.Summary{}, errors.New("this server has no file storage")
	}
	prev, err := ss.GetCloudThreadSync(ctx, thread.ID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return cloudsync.Summary{}, err
	}
	now := time.Now().UTC()
	save := db.CloudWorkspaceSave{ThreadID: thread.ID, WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, At: now, ExpiresAt: now.Add(db.DefaultCloudSyncRetention)}
	if stage.files > 0 {
		sbSync, err := c.resolveSandboxSyncNode(ctx, thread, nodeID)
		if err != nil {
			return cloudsync.Summary{}, err
		}
		pull, err := cloudsync.PullFromNode(ctx, sbSync.CloudSync, uploader, cloudsync.PullRequest{
			WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ThreadID: thread.ID, UserID: thread.CreatedByUserID,
			FolderKey: "workspace",
			NodeReq:   cloudsync.Request{Kind: cloudsync.Changes, Dir: stage.dir, Limits: cloudsync.Policy()},
			ReuseExisting: func(hash string) (string, string, bool) {
				if hash == emptyManifestHash {
					return "none", "", true
				}
				if hash != prev.WorkspaceSummary.ManifestHash || prev.WorkspaceBlobKey == "" {
					return "", "", false
				}
				ok, err := blobs.Exists(ctx, prev.WorkspaceBlobKey)
				return prev.WorkspaceBlobKey, prev.WorkspaceSHA256, err == nil && ok
			},
		})
		if err != nil {
			return cloudsync.Summary{}, err
		}
		if pull.OverCap {
			return cloudsync.Summary{}, errors.New(pull.Summary.Over)
		}
		save.Summary = pull.Summary
		if pull.Summary.Files > 0 {
			save.BlobKey, save.SHA256, save.Bytes = pull.BlobKey, pull.ArchiveSHA256, pull.ArchiveBytes
		}
	}
	if save.BlobKey != "" || prev.WorkspaceBlobKey != "" {
		if _, err := ss.SaveCloudWorkspace(ctx, save); err != nil {
			return cloudsync.Summary{}, err
		}
	}
	if n := len(stage.odd); n > 0 {
		return save.Summary, fmt.Errorf("%s can't be saved because of the name (a colon, a backslash, or a dot or space at the end): %s",
			countOf(n, "file", "files"), strings.Join(stage.odd[:min(n, 3)], ", "))
	}
	return save.Summary, skippedError(save.Summary.Skipped)
}

// restoreCloudWorkspaceStep puts files saved from the thread's last sandbox back (StepRestoreFiles).
func (c *Coordinator) restoreCloudWorkspaceStep(ctx context.Context, in *cloudInjector) error {
	if in.filesReady {
		return nil // this sandbox has them already
	}
	ss, blobs, _, ok := c.cloudSyncReady()
	if !ok {
		return nil
	}
	owner := in.ownerThread()
	row, err := ss.GetCloudThreadSync(ctx, owner.ID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && row.WorkspaceAt == nil) {
		return nil
	}
	fail := func(op string, err error) error {
		line := safeSyncStepError(op, err)
		in.cl.rep.cloudStep(protocol.CheckoutStepRestoreFiles, "Restore files", protocol.CheckoutStepError, line, "", "")
		return errors.New(line)
	}
	if err != nil {
		return fail("Couldn't look up saved files", err)
	}
	if row.WorkspaceBlobKey == "" {
		if row.WorkspaceSummary.Files > 0 {
			in.missing = append(in.missing, "files saved from the last sandbox are no longer kept (7 days)")
		}
		return nil
	}
	count := countOf(row.WorkspaceSummary.Files, "file", "files")
	in.cl.rep.cloudStep(protocol.CheckoutStepRestoreFiles, "Restore files", protocol.CheckoutStepRunning, count, "", "Restoring files")
	exists, err := blobs.Exists(ctx, row.WorkspaceBlobKey)
	if err != nil {
		return fail("Couldn't read saved files", err)
	}
	if !exists {
		in.missing = append(in.missing, "files saved from the last sandbox are no longer kept")
		in.cl.rep.cloudStep(protocol.CheckoutStepRestoreFiles, "Restore files", protocol.CheckoutStepSkipped, "skipped: the saved files are no longer kept", "", "")
		return nil
	}
	sbSync, err := c.resolveSandboxSyncNode(ctx, *in.thread, in.cl.started.NodeID)
	if err != nil {
		return fail("Couldn't reach sandbox to restore files", err)
	}
	root := firstNonEmptyStr(sandboxWorkspaceRoot(ctx, in.cl.exec), protocol.MachineWorkspaceRoot)
	from := path.Join(root, ".ton618", "restore-"+uuid.NewString())
	if _, err := cloudsync.PushWorkspaceToNode(ctx, sbSync.CloudSync, blobs, row.WorkspaceBlobKey, cloudsync.Request{Dir: from, Limits: cloudsync.Policy()}); err != nil {
		return fail("Couldn't restore files", err)
	}
	res, err := cloudBash(ctx, in.cl.exec, target.ExecRequest{Timeout: 2 * time.Minute}, placeWorkspaceScript, root, from, firstNonEmptyStr(in.worktree, in.repoPath))
	if err == nil && res.ExitCode != 0 {
		err = errors.New(execFailure(res))
	}
	if err != nil {
		return fail("Couldn't restore files", err)
	}
	_ = ss.TouchCloudThreadSync(ctx, owner.ID, db.DefaultCloudSyncRetention)
	in.cl.rep.cloudStep(protocol.CheckoutStepRestoreFiles, "Restore files", protocol.CheckoutStepCompleted, count, "", "")
	if in.codeNote != "" {
		in.codeNote += " " + count + " from this thread's last sandbox were put back there."
	}
	return nil
}

// --- saving (sandbox.WorkSaver) ---

// cloudWorkSaver saves everything a thread's sandbox holds that is nowhere else.
type cloudWorkSaver struct{ c *Coordinator }

func (w cloudWorkSaver) SaveWork(ctx context.Context, st *sandbox.Started, threadID string) (sandbox.SaveResult, error) {
	res, err := w.c.saveCloudWork(ctx, st, threadID)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("saving took too long")
		}
		// The text is shown in the thread.
		return res, errors.New(sanitizeSetupDetail(err.Error()))
	}
	return res, nil
}

func (c *Coordinator) saveCloudWork(ctx context.Context, st *sandbox.Started, threadID string) (sandbox.SaveResult, error) {
	nothing := sandbox.SaveResult{State: protocol.CloudSaveNothing}
	thread, err := c.store.GetThread(ctx, threadID)
	if errors.Is(err, db.ErrNotFound) {
		return nothing, nil // deleted: nowhere to keep them
	}
	if err != nil {
		return nothing, err
	}
	if strings.TrimSpace(thread.ParentThreadID) != "" {
		return nothing, nil // side threads are read-only
	}
	if st.Row.FilesState == protocol.CloudFilesRestoring || st.Row.FilesState == protocol.CloudFilesFailed {
		// Its files never arrived, so nobody could work in it. Saving it would replace the good
		// copy with an empty one.
		return nothing, nil
	}
	rt, err := c.resolveThreadNode(ctx, thread, st.NodeID)
	if err != nil {
		return nothing, errors.New("the sandbox's agent is not connected")
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{ID: db.CloudTargetID(thread.WorkspaceID), NodeID: st.NodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		return nothing, err
	}
	root := sandboxWorkspaceRoot(ctx, tgt)
	if root == "" {
		return nothing, errors.New("the sandbox doesn't answer")
	}
	driveSaved := c.saveCloudDriveBeforeKill(ctx, tgt, thread)

	checkout := firstNonEmptyStr(st.Row.CheckoutPath, strings.TrimSpace(thread.WorktreePath), strings.TrimSpace(thread.Cwd))
	if checkout == root || !cloudDirExists(ctx, tgt, checkout) {
		if st.Row.CheckoutPath != "" {
			return nothing, errors.New("the project folder is gone from the sandbox")
		}
		checkout = ""
	}

	out := sandbox.SaveResult{State: protocol.CloudSaveNothing}
	covered := false
	var projectErr error
	if checkout != "" {
		sum, handled, cerr := c.captureCloudChanges(ctx, st.NodeID, thread, checkout)
		switch {
		case handled:
			projectErr = cerr
			out.Files, out.Bytes, out.Secrets = sum.Files, sum.Bytes, sum.Secrets
		case cloudGitCheckoutExists(ctx, tgt, checkout):
			out.Branch, out.Commit, projectErr = c.pushCloudWIP(ctx, tgt, thread, checkout)
		default:
			projectErr = errors.New("the project folder is not a git checkout")
		}
		covered = projectErr == nil
		if !covered && ctx.Err() != nil {
			return nothing, ctx.Err()
		}
	}

	stage, err := stageWorkspace(ctx, tgt, root, checkout, covered, driveSaved)
	defer stage.cleanup()
	if err != nil {
		return nothing, err
	}
	ws, err := c.saveCloudWorkspace(ctx, thread, st.NodeID, stage)
	if err != nil {
		return nothing, err
	}
	if !covered && checkout != "" {
		// Its files were kept with the workspace instead, unless that can't represent the work.
		if stage.left {
			return nothing, errors.New("commits on other branches, or a stash, are only in the sandbox")
		}
		if ws.Files == 0 {
			return nothing, projectErr
		}
		out.Files, out.Bytes, out.Secrets = 0, 0, 0
	}
	out.Files, out.Bytes, out.Secrets = out.Files+ws.Files, out.Bytes+ws.Bytes, out.Secrets+ws.Secrets
	if out.Files > 0 || out.Commit != "" {
		out.State = protocol.CloudSaveSaved
	}
	return out, nil
}

// pushCloudWIP commits uncommitted work as WIP on the thread's own branch and pushes it. It never
// touches the default branch or another branch.
func (c *Coordinator) pushCloudWIP(ctx context.Context, tgt target.ExecutionTarget, thread protocol.Thread, checkout string) (branch, commit string, err error) {
	branch = strings.TrimSpace(thread.Branch)
	def := "main"
	if thread.ProjectID != "" {
		if p, err := c.store.GetProject(ctx, thread.ProjectID); err == nil && strings.TrimSpace(p.DefaultBranch) != "" {
			def = strings.TrimSpace(p.DefaultBranch)
		}
	}
	script := sandbox.WIPScript(branch, def, "saved before the cloud sandbox ended")
	res, err := cloudBash(ctx, tgt, target.ExecRequest{Cwd: checkout, Env: map[string]string{"GIT_TERMINAL_PROMPT": "0", "TON618_THREAD_ID": thread.ID}, Timeout: 80 * time.Second}, script)
	if err != nil {
		return branch, "", err
	}
	if res.ExitCode != 0 {
		return branch, "", errors.New("couldn't push " + firstNonEmptyStr(branch, "the checkout") + ": " + execFailure(res))
	}
	if sha, ok := strings.CutPrefix(strings.TrimSpace(res.Stdout), "pushed "); ok {
		commit = strings.TrimSpace(sha)
	}
	return branch, commit, nil
}

// saveCloudTurn saves a sandbox at the end of a turn when the files are not in a git branch of the
// project: a folder copy, carried local work, or no project code at all.
func (c *Coordinator) saveCloudTurn(ctx context.Context, cl *cloudLaunch, threadID string) error {
	svc, _ := c.cloudService()
	if svc == nil {
		return nil
	}
	started := time.Now()
	st := *cl.started
	if row, err := svc.SandboxRow(ctx, st.Row.ID); err == nil {
		st.Row = row
	}
	res, err := cloudWorkSaver{c: c}.SaveWork(ctx, &st, threadID)
	if err != nil {
		return err
	}
	svc.RecordSave(ctx, st.Row.ID, started, res)
	return nil
}
