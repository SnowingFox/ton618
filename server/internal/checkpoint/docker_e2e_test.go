package checkpoint_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/checkpoint"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// The image is already cached locally; the test never pulls.
const e2eImage = "node:22-bookworm"

func requireDocker(t *testing.T) {
	t.Helper()
	if os.Getenv("TON618_DOCKER_TESTS") != "1" {
		t.Skip("set TON618_DOCKER_TESTS=1 to run docker checkpoint tests")
	}
	if out, err := exec.Command("docker", "image", "inspect", "--format", "{{.Id}}", e2eImage).CombinedOutput(); err != nil {
		t.Skipf("image %s is not available locally (not pulling): %v %s", e2eImage, err, out)
	}
}

func randSuffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// startContainer runs a 512 MB test container labelled ton618.test=w3 with the shared
// "remote" volume (a bare git repository standing in for GitHub) at /srv/remote.
func startContainer(t *testing.T, name, remoteVolume string) {
	t.Helper()
	docker(t, "run", "-d", "--name", name, "--label", "ton618.test=w3", "--memory", "512m",
		"-v", remoteVolume+":/srv/remote", "--entrypoint", "sleep", e2eImage, "infinity")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	sh(t, name, `git config --global user.email w3@ton618.test && git config --global user.name "W3 Test" &&
		git config --global init.defaultBranch main && git config --global advice.detachedHead false && mkdir -p /workspace`)
}

func sh(t *testing.T, container, script string) string {
	t.Helper()
	out, err := exec.Command("docker", "exec", "-i", "-w", "/", container, "bash", "-ec", script).CombinedOutput()
	if err != nil {
		t.Fatalf("in %s: %v\n%s\nscript:\n%s", container, err, out, script)
	}
	return string(out)
}

func dockerExec(container string) machineexec.MachineExec {
	return machineexec.Func(func(context.Context, machines.Machine) (target.ExecutionTarget, error) {
		return target.NewDockerTarget(&protocol.DockerTargetConfig{ContainerName: container}, "/workspace", nil, "")
	})
}

// fingerprint is everything a restore must reproduce, for every checkout in the test.
const fingerprint = `
set -e
for p in /workspace/app /workspace/.ton618/worktrees/app/wt; do
	cd "$p"
	echo "== $p"
	echo "-- status"; git status --porcelain=v1 -b --untracked-files=all | grep -v 'big.bin' || true
	echo "-- head"; git rev-parse HEAD; git symbolic-ref -q --short HEAD || echo detached
	echo "-- log"; git log --format='%H %s' -n 10
	echo "-- branches"; git for-each-ref --format='%(refname) %(objectname) %(upstream:short)' refs/heads
	echo "-- index"; git ls-files -s | sha256sum
	echo "-- staged"; git diff --cached --binary | sha256sum
	echo "-- unstaged"; git diff --binary | sha256sum
	echo "-- files"; git ls-files -co --exclude-standard -z | grep -zv 'big.bin' | sort -z | xargs -0 -r sha256sum
	echo "-- modes"; git ls-files -co --exclude-standard -z | grep -zv 'big.bin' | sort -z | xargs -0 -r stat -c '%a %n'
done
echo "== workspace files"
cd /workspace && find .ton618/claude scratch notes.txt -type f -print0 | sort -z | xargs -0 -r sha256sum
`

func TestDockerCheckpointCaptureRestoreRoundTrip(t *testing.T) {
	requireDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	sfx := randSuffix()
	remoteVol := "ton618-w3-remote-" + sfx
	docker(t, "volume", "create", "--label", "ton618.test=w3", remoteVol)
	t.Cleanup(func() { _ = exec.Command("docker", "volume", "rm", "-f", remoteVol).Run() })

	a := "ton618-w3-cp-a-" + sfx
	startContainer(t, a, remoteVol)
	sh(t, a, `
git init -q --bare /srv/remote/app.git
git clone -q /srv/remote/app.git /workspace/app 2>/dev/null
cd /workspace/app
printf 'node_modules/\n.env\n' > .gitignore
printf 'one\ntwo\nthree\n' > a.txt
printf 'alpha\nbeta\n' > b.txt
printf 'gone\n' > old.txt
git add . && git commit -qm "initial" && git push -q origin HEAD:main 2>/dev/null
git branch -q --set-upstream-to=origin/main
# unpushed commit on main
printf 'four\n' >> a.txt && git commit -qam "unpushed on main"
# an unpushed branch that is not checked out
git branch -q feature && git checkout -q feature && printf 'feature\n' > feature.txt && git add feature.txt && git commit -qm "feature work" && git checkout -q main
# a linked worktree (where thread worktrees live) with its own unpushed commit + changes
git worktree add -q -b wt-branch /workspace/.ton618/worktrees/app/wt 2>/dev/null
(cd /workspace/.ton618/worktrees/app/wt && printf 'wt\n' > wt.txt && git add wt.txt && git commit -qm "worktree commit" && printf 'dirty\n' >> b.txt && printf 'wt untracked\n' > wt-new.txt)
# staged: modify, add binary, delete, rename
printf 'one\nTWO\nthree\nfour\n' > a.txt && git add a.txt
head -c 3000 /dev/urandom > blob.bin && git add blob.bin
git rm -q old.txt
# unstaged on top of the staged change, and on another file
printf 'one\nTWO\nthree\nfour\nfive (unstaged)\n' > a.txt
printf 'alpha\nbeta\ngamma\n' > b.txt
# untracked: small, executable, nested, with a space, a symlink
printf 'notes\n' > "my notes.txt"
mkdir -p tools && printf '#!/bin/sh\necho hi\n' > tools/run.sh && chmod 755 tools/run.sh
ln -s a.txt link-to-a
# skipped (> 2 MB) and ignored
head -c 3000000 /dev/urandom > big.bin
printf 'SECRET=1\n' > .env
mkdir -p node_modules/x && printf 'x' > node_modules/x/index.js
# Claude sessions and scratch
mkdir -p /workspace/.ton618/claude/projects/-workspace-app /workspace/scratch/sub
printf '{"type":"user"}\n' > /workspace/.ton618/claude/projects/-workspace-app/s1.jsonl
printf 'scratch\n' > /workspace/scratch/sub/todo.md
# A top-level workspace file outside any checkout, and a dependency dir that must be skipped
printf 'top-level note\n' > /workspace/notes.txt
mkdir -p /workspace/node_modules/dep && printf 'dep' > /workspace/node_modules/dep/index.js
`)
	before := sh(t, a, fingerprint)
	if !strings.Contains(before, "## main...origin/main [ahead 1]") || !strings.Contains(before, "D  old.txt") || !strings.Contains(before, "MM a.txt") || !strings.Contains(before, "?? wt-new.txt") {
		t.Fatalf("fixture not as expected:\n%s", before)
	}

	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := newMemStore()
	machine := machines.Machine{ID: "m-w3-" + sfx, ThreadID: "t-w3-" + sfx, WorkspaceID: "default", Generation: 1}
	pushed := strings.TrimSpace(sh(t, a, `cd /workspace/app && git rev-parse origin/main`))

	svcA := checkpoint.NewService(store, blobs, dockerExec(a), checkpoint.Options{})
	cp, err := svcA.Capture(ctx, machine, "manual")
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if cp.Status != "committed" || cp.Format != 2 || !strings.HasPrefix(cp.ObjectKey, "ckpt/"+machine.ThreadID+"/") || cp.ContentHash == "" || cp.FileCount == 0 {
		t.Fatalf("unexpected checkpoint %+v", cp)
	}
	if cp.BaseCommit != pushed {
		t.Fatalf("base commit = %q, want the pushed origin/main %q", cp.BaseCommit, pushed)
	}
	// The bundle carries "unpushed on main", "feature work" and wt-branch's "worktree commit";
	// changed files: a.txt, blob.bin, old.txt (staged) and b.txt (unstaged). The worktree's HEAD
	// has "unpushed on main" (it branched after it) and its own commit.
	if s := cp.Summary; s == nil || len(s.Repos) != 2 || s.Repos[0].UnpushedCommits != 3 || s.Repos[0].ChangedFiles != 4 ||
		s.Repos[1].UnpushedCommits != 2 || s.Repos[1].ChangedFiles != 1 || s.WorkspaceFiles != 2 || s.SkippedFiles != 1 {
		t.Fatalf("summary = %+v", cp.Summary)
	}
	man, err := svcA.LoadManifest(ctx, cp)
	if err != nil {
		t.Fatal(err)
	}
	if len(man.Repos) != 2 || man.Repos[0].Path != "/workspace/app" || man.Repos[1].Kind != "worktree" {
		t.Fatalf("unexpected repos in manifest: %+v", man.Repos)
	}
	app := man.Repos[0]
	if app.Branch != "main" || app.Upstream != "origin/main" || app.Remote != "/srv/remote/app.git" || app.BundleBlob == "" || app.StagedPatchBlob == "" || app.UnstagedPatchBlob == "" || app.Base != pushed {
		t.Fatalf("unexpected app state: %+v", app)
	}
	if len(app.Skipped) != 1 || app.Skipped[0].Path != "big.bin" || app.Skipped[0].Size != 3000000 {
		t.Fatalf("big.bin should be skipped: %+v", app.Skipped)
	}
	for _, f := range app.Untracked {
		if f.Path == ".env" || strings.HasPrefix(f.Path, "node_modules/") || f.Path == "big.bin" {
			t.Fatalf("ignored/oversized file captured: %+v", f)
		}
	}
	if len(man.Claude.Files) != 1 || len(man.Scratch.Files) != 2 {
		t.Fatalf("claude/scratch files: %+v %+v", man.Claude, man.Scratch)
	}
	for _, f := range man.Scratch.Files {
		if strings.Contains(f.Path, "node_modules") {
			t.Fatalf("dependency dir captured: %+v", f)
		}
	}

	// Unchanged workspace: no new checkpoint.
	again, err := svcA.Capture(ctx, machine, "idle")
	if err != nil {
		t.Fatalf("second capture: %v", err)
	}
	if again.ID != cp.ID {
		t.Fatalf("unchanged workspace produced a new checkpoint %s (want %s)", again.ID, cp.ID)
	}
	if rows, _ := store.ListCheckpoints(ctx, machine.ID, 10); len(rows) != 1 {
		t.Fatalf("want 1 checkpoint row, got %d", len(rows))
	}
	if keys, _ := blobs.List(ctx, ""); len(keys) != 1 {
		t.Fatalf("want one stored object, got %v", keys)
	}

	// Destroy the machine; a new instance with an empty workspace restores everything.
	docker(t, "rm", "-f", a)
	b := "ton618-w3-cp-b-" + sfx
	startContainer(t, b, remoteVol)
	machine.Generation = 2
	svcB := checkpoint.NewService(store, blobs, dockerExec(b), checkpoint.Options{})
	latest, ok := svcB.Latest(ctx, machine.ThreadID)
	if !ok || latest.ID != cp.ID {
		t.Fatalf("Latest = %+v %v", latest, ok)
	}
	if err := svcB.Restore(ctx, machine, latest); err != nil {
		t.Fatalf("restore into empty workspace: %v", err)
	}
	after := sh(t, b, fingerprint)
	if after != before {
		t.Fatalf("restored workspace differs\n--- before\n%s\n--- after\n%s", before, after)
	}
	sh(t, b, `test ! -e /workspace/app/.env && test ! -e /workspace/app/big.bin && test ! -e /workspace/app/node_modules && test -L /workspace/app/link-to-a`)

	// A prebuild-style instance (repo already cloned at the pushed commit, with stray local
	// changes) restores to the same state; the stray changes are stashed, not lost.
	c := "ton618-w3-cp-c-" + sfx
	startContainer(t, c, remoteVol)
	sh(t, c, `git clone -q /srv/remote/app.git /workspace/app && cd /workspace/app && printf 'stray\n' >> b.txt`)
	if err := checkpoint.NewService(store, blobs, dockerExec(c), checkpoint.Options{}).Restore(ctx, machine, latest); err != nil {
		t.Fatalf("restore onto existing clone: %v", err)
	}
	if got := sh(t, c, fingerprint); got != before {
		t.Fatalf("restore onto existing clone differs\n--- before\n%s\n--- after\n%s", before, got)
	}
	if stash := sh(t, c, `cd /workspace/app && git stash list`); !strings.Contains(stash, "before restoring a checkpoint") {
		t.Fatalf("stray changes were not stashed: %q", stash)
	}
}

func TestDockerCheckpointRestoreFailureLeavesWorkspaceUntouched(t *testing.T) {
	requireDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sfx := randSuffix()
	remoteVol := "ton618-w3-remote-" + sfx
	docker(t, "volume", "create", "--label", "ton618.test=w3", remoteVol)
	t.Cleanup(func() { _ = exec.Command("docker", "volume", "rm", "-f", remoteVol).Run() })

	a := "ton618-w3-cpf-a-" + sfx
	startContainer(t, a, remoteVol)
	sh(t, a, `
git init -q --bare /srv/remote/app.git
git clone -q /srv/remote/app.git /workspace/app 2>/dev/null
cd /workspace/app && printf 'base\n' > f.txt && git add . && git commit -qm base && git push -q origin HEAD:main 2>/dev/null
git branch -q --set-upstream-to=origin/main
printf 'staged\n' >> f.txt && git add f.txt`)
	blobs, _ := blobstore.NewLocalFS(t.TempDir())
	store := newMemStore()
	m := machines.Machine{ID: "m-w3f-" + sfx, Generation: 1}
	cp, err := checkpoint.NewService(store, blobs, dockerExec(a), checkpoint.Options{}).Capture(ctx, m, "manual")
	if err != nil {
		t.Fatal(err)
	}

	// Rewrite the remote so the captured base commit no longer exists anywhere.
	b := "ton618-w3-cpf-b-" + sfx
	startContainer(t, b, remoteVol)
	sh(t, b, `rm -rf /srv/remote/app.git && git init -q --bare /srv/remote/app.git &&
		git clone -q /srv/remote/app.git /tmp/other 2>/dev/null && cd /tmp/other && printf 'other\n' > o.txt && git add . && git commit -qm other && git push -q origin HEAD:main 2>/dev/null &&
		git clone -q /srv/remote/app.git /workspace/app && printf 'mine\n' > /workspace/app/local.txt`)
	beforeB := sh(t, b, `cd /workspace/app && git status --porcelain=v1 -b && git rev-parse HEAD && cat local.txt`)

	err = checkpoint.NewService(store, blobs, dockerExec(b), checkpoint.Options{}).Restore(ctx, m, cp)
	if err == nil || !strings.Contains(err.Error(), "neither in the checkpoint nor on its remote") {
		t.Fatalf("restore should fail with a clear message, got %v", err)
	}
	if afterB := sh(t, b, `cd /workspace/app && git status --porcelain=v1 -b && git rev-parse HEAD && cat local.txt`); afterB != beforeB {
		t.Fatalf("failed restore changed the workspace\n--- before\n%s\n--- after\n%s", beforeB, afterB)
	}
}

// The base commit the unpushed work builds on is no longer on any branch of the remote (the
// branch was force-pushed), but the remote still has the object. A fresh clone lacks it, so the
// restore fetches it by id before applying the bundle.
func TestDockerCheckpointRestoreFetchesMissingBase(t *testing.T) {
	requireDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sfx := randSuffix()
	remoteVol := "ton618-w3-remote-" + sfx
	docker(t, "volume", "create", "--label", "ton618.test=w3", remoteVol)
	t.Cleanup(func() { _ = exec.Command("docker", "volume", "rm", "-f", remoteVol).Run() })

	a := "ton618-w3-cpb-a-" + sfx
	startContainer(t, a, remoteVol)
	sh(t, a, `
git init -q --bare /srv/remote/app.git
git -C /srv/remote/app.git config uploadpack.allowAnySHA1InWant true
git clone -q /srv/remote/app.git /workspace/app 2>/dev/null
cd /workspace/app && printf 'one\n' > f.txt && git add . && git commit -qm one && git push -q origin HEAD:main 2>/dev/null
printf 'two\n' >> f.txt && git commit -qam two && git push -q origin HEAD:main 2>/dev/null
git branch -q --set-upstream-to=origin/main
printf 'three\n' >> f.txt && git commit -qam "unpushed three"`)
	base := strings.TrimSpace(sh(t, a, `cd /workspace/app && git rev-parse origin/main`))
	blobs, _ := blobstore.NewLocalFS(t.TempDir())
	store := newMemStore()
	m := machines.Machine{ID: "m-w3b-" + sfx, ThreadID: "t-w3b-" + sfx, Generation: 1}
	cp, err := checkpoint.NewService(store, blobs, dockerExec(a), checkpoint.Options{}).Capture(ctx, m, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if cp.BaseCommit != base || cp.Summary == nil || cp.Summary.Repos[0].UnpushedCommits != 1 {
		t.Fatalf("checkpoint base %q (want %q), summary %+v", cp.BaseCommit, base, cp.Summary)
	}
	// Force-push main back to "one": "two" (the base) is on no branch anymore.
	sh(t, a, `cd /workspace/app && git push -q -f origin HEAD~2:main 2>/dev/null`)

	b := "ton618-w3-cpb-b-" + sfx
	startContainer(t, b, remoteVol)
	if err := checkpoint.NewService(store, blobs, dockerExec(b), checkpoint.Options{}).Restore(ctx, m, cp); err != nil {
		t.Fatalf("restore with a base that is on no branch: %v", err)
	}
	if got := sh(t, b, `cd /workspace/app && git log --format=%s -n 3 && cat f.txt`); got != "unpushed three\ntwo\none\none\ntwo\nthree\n" {
		t.Fatalf("restored state:\n%s", got)
	}
}
