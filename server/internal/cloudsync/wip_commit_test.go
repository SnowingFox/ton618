package cloudsync_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// index is the person's staging area: every entry, conflicts included.
func (r *pushRig) index() string { return r.git(r.work, "ls-files", "--stage") }

// A save cut off after any of its steps leaves the person's index as it was, and never a secret in it.
func TestInterruptedSaveKeepsTheIndex(t *testing.T) {
	t.Parallel()
	// outgoing, stage, stage without .env, commit, outgoing, push
	for steps := 1; steps <= 6; steps++ {
		r := newPushRig(t)
		r.write("staged.txt", "staged\n")
		r.git(r.work, "add", "staged.txt")
		r.write(".env", secretText)
		r.write("app.txt", "v2\n")
		before := r.index()

		ctx, cancel := context.WithCancel(context.Background())
		p := r.push()
		run, done := p.Run, 0
		p.Run = func(_ context.Context, script string, stdin []byte) (cloudsync.ShellOutput, error) {
			out, err := run(context.Background(), script, stdin)
			if done++; done == steps {
				cancel()
				return cloudsync.ShellOutput{}, ctx.Err()
			}
			return out, err
		}
		if res, err := p.SaveAndPush(ctx, "WIP: test"); err == nil {
			t.Fatalf("after step %d of %d: %+v, want an error", steps, done, res)
		}
		if strings.Contains(r.index(), ".env") {
			t.Fatalf("after step %d .env is staged", steps)
		}
		committed := r.git(r.work, "log", "-1", "--format=%s") == "WIP: test"
		if committed != (steps >= 4) {
			t.Fatalf("after step %d: committed = %v", steps, committed)
		}
		if !committed && r.index() != before {
			t.Fatalf("after step %d the index changed:\n%s\nwas:\n%s", steps, r.index(), before)
		}
		if committed && r.git(r.work, "status", "--porcelain") != "?? .env" {
			t.Fatalf("after step %d: status %q", steps, r.git(r.work, "status", "--porcelain"))
		}
		r.noSecretOnRemote()
	}
}

// What the person staged of a left-out file stays staged, and the rest matches the new commit.
func TestSaveKeepsStagedSecretInTheIndex(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.write(".env", secretText)
	r.write("a b.txt", "work\n")
	r.git(r.work, "add", "-A")
	entry := r.git(r.work, "ls-files", "--stage", ".env")
	r.write(".env", secretText+"2")
	res := r.save()
	same(t, "left out", res.LeftOut, []string{".env"})
	if got := r.git(r.work, "ls-files", "--stage", ".env"); got != entry {
		t.Fatalf("index entry of .env = %q, was %q", got, entry)
	}
	if got := r.git(r.work, "status", "--porcelain"); got != "AM .env" {
		t.Fatalf("status = %q", got)
	}
	r.noSecretOnRemote()
}

// A version that is only staged is saved in a commit of its own.
func TestSaveKeepsAVersionThatIsOnlyStaged(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.write("app.txt", "only staged\n")
	r.git(r.work, "add", "app.txt")
	r.write("app.txt", "v3\n")
	if res := r.save(); res.Commit == "" {
		t.Fatalf("save = %+v", res)
	}
	if got := r.git(r.remote, "show", "ton/fix~1:app.txt"); got != "only staged" {
		t.Fatalf("the staged version on the remote = %q", got)
	}
	if got := r.git(r.remote, "show", "ton/fix:app.txt"); got != "v3" {
		t.Fatalf("the file on the remote = %q", got)
	}
}

// Merge conflicts are saved as they are in the files, as before; one in a secret file stops the save.
func TestSaveWithMergeConflicts(t *testing.T) {
	t.Parallel()
	conflict := func(name string) *pushRig {
		r := newPushRig(t)
		r.git(r.work, "checkout", "-q", "main")
		r.write(name, "theirs\n")
		r.commit("theirs")
		r.git(r.work, "push", "-q", "origin", "main")
		r.git(r.work, "checkout", "-q", "ton/fix")
		r.git(r.work, "reset", "-q", "--hard", "main~1")
		r.write(name, "ours\n")
		return r
	}
	r := conflict("app.txt")
	r.commit("ours")
	r.mergeConflict("main")
	if res := r.save(); res.Commit == "" {
		t.Fatalf("save = %+v", res)
	}
	if got := r.git(r.remote, "show", "ton/fix:app.txt"); !strings.Contains(got, "ours") || !strings.Contains(got, "theirs") {
		t.Fatalf("the file on the remote = %q", got)
	}
	if got := r.git(r.work, "status", "--porcelain"); got != "" {
		t.Fatalf("status after the save = %q", got)
	}
	if _, err := os.Stat(filepath.Join(r.work, ".git", "MERGE_HEAD")); err == nil {
		t.Fatal("the merge is still in progress")
	}

	r = conflict(".env")
	r.git(r.work, "add", "-A")
	r.git(r.work, "commit", "-q", "-m", "ours")
	r.git(r.work, "push", "-q", "origin", "HEAD:refs/heads/ton/fix") // the person pushed it
	r.mergeConflict("main")
	before := r.index()
	res := r.save()
	same(t, "refused", res.Refused, []string{".env"})
	if res.Commit != "" || r.index() != before {
		t.Fatalf("save = %+v, index:\n%s", res, r.index())
	}
}

func (r *pushRig) mergeConflict(branch string) {
	r.t.Helper()
	res, err := r.push().Run(context.Background(), "git merge -q --no-edit "+branch, nil)
	if err != nil || res.ExitCode != 1 {
		r.t.Fatalf("want a merge conflict: %+v, %v", res, err)
	}
}
