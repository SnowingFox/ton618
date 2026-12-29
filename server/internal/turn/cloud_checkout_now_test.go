package turn_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A thread's agent makes branches and detaches HEAD. The next turn finds everything where it left it (TON-614).

func (e *snapEnv) git(dir string, args ...string) string {
	e.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// stays sends the next message, and wants the same folder, with what is checked out there and in it unchanged.
func (e *snapEnv) stays(what string, r ran, dir, on string) ran {
	e.t.Helper()
	state := func() string { return e.git(dir, "rev-parse", "HEAD") + "\n" + e.git(dir, "status", "--porcelain") }
	before := state()
	next := e.send(r.th)
	now, _ := exec.Command("git", "-C", dir, "symbolic-ref", "-q", "--short", "HEAD").Output()
	if e.cwd != dir || strings.TrimSpace(string(now)) != on || state() != before || !strings.Contains(next.seen, "installed=lock one") || strings.HasPrefix(next.setup, "completed") {
		e.t.Errorf("%s: it works in %s on %q, want %s on %q; setup %q, the agent saw %q\n%s\nwas\n%s", what, e.cwd, strings.TrimSpace(string(now)), dir, on, next.setup, next.seen, state(), before)
	}
	if trees := e.git(dir, "worktree", "list"); strings.Count(trees, "\n") != 0 {
		e.t.Errorf("%s: there are more folders:\n%s", what, trees)
	}
	return next
}

// pause saves the work and pauses the sandbox, and returns why it isn't certain that everything is saved.
func (e *snapEnv) pause(r ran) string {
	e.t.Helper()
	ctx := context.Background()
	_, err := e.svc.SaveNow(ctx, r.row.ID, sandbox.Actor{Kind: protocol.CloudActorUser})
	var kept *sandbox.KeptError
	if err != nil && !errors.As(err, &kept) {
		e.t.Fatal(err)
	}
	if row, rerr := e.pg.GetCloudSandbox(ctx, r.row.ID); rerr != nil || row.State != protocol.CloudSandboxPaused {
		e.t.Fatalf("it is %s, %v, %v", row.State, rerr, err)
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestAThreadStaysOnTheBranchThatItsAgentMade(t *testing.T) {
	e := newSnapEnv(t)
	e.agent = `git checkout -q -b own; echo one > one.txt; git add one.txt; git commit -qm one; echo draft > draft.txt`
	r := e.onBranch("feat")
	dir := e.cwd
	if r.th.Branch != "own" || r.th.WorktreePath != "" || !e.onRemote("own") {
		t.Fatalf("after its turn the thread is on %q in %q, pushed %v", r.th.Branch, r.th.WorktreePath, e.onRemote("own"))
	}
	r = e.stays("the next turn", r, dir, "own")
	e.pause(r) // the save commits the draft, on the branch that is checked out
	if got := e.git(e.remote, "show", "own:draft.txt"); got != "draft" {
		t.Errorf("saved: %q", got)
	}
	if e.onRemote("feat") {
		t.Error("the branch it left was pushed")
	}
	r = e.stays("after a pause", r, dir, "own")
	e.agent = `git checkout -q -b "zwei/b" && git branch -D own -q && echo more > more.txt`
	r = e.send(r.th)
	if r = e.stays("another one, with the first deleted", r, dir, "zwei/b"); r.th.Branch != "zwei/b" {
		t.Errorf("the thread is on %q", r.th.Branch)
	}
}

func TestAThreadStaysOnADetachedHead(t *testing.T) {
	e := newSnapEnv(t)
	e.agent = `echo one > one.txt; git add one.txt; git commit -qm one; git checkout -q --detach HEAD~1; echo draft > draft.txt`
	r := e.onBranch("feat")
	dir := e.cwd
	r = e.stays("the next turn", r, dir, "")
	if r.th.Branch != "feat" {
		t.Errorf("the thread is on %q", r.th.Branch)
	}
	if why := e.pause(r); !strings.Contains(why, "Not saved") {
		t.Errorf("a draft on no branch counts as saved: %q", why)
	}
	e.stays("after a pause", r, dir, "")
}

// Somebody else's branch, and the default one: the thread stays there too, and never pushes to them.
func TestAThreadNeverPushesABranchItOnlyLooksAt(t *testing.T) {
	e := newSnapEnv(t)
	e.commit("theirs", "code.txt", "their work")
	theirs, main := e.git(e.remote, "rev-parse", "theirs"), e.git(e.remote, "rev-parse", "main")
	for _, branch := range []string{"theirs", "main"} {
		e.agent = `git fetch -q origin; git checkout -q ` + branch + `; echo mine > mine.txt; git add mine.txt; git commit -qm mine`
		r := e.onBranch("feat-" + branch)
		if r = e.stays("on "+branch, r, e.cwd, branch); r.th.Branch != "feat-"+branch {
			t.Errorf("the thread took over %q", r.th.Branch)
		}
	}
	if e.git(e.remote, "rev-parse", "theirs") != theirs || e.git(e.remote, "rev-parse", "main") != main {
		t.Error("a branch of somebody else was pushed")
	}
}

// The ways in which an agent can get at a colleague's branch before it commits. The server never pushes that commit to them.
func TestWorkOnSomebodyElsesBranchIsNotPushed(t *testing.T) {
	for name, get := range map[string]string{
		"tracked":             `git switch -q -c theirs --track origin/theirs`,
		"from the remote's":   `git checkout -q -b theirs origin/theirs`,
		"from FETCH_HEAD":     `git fetch -q origin theirs; git checkout -q -b theirs FETCH_HEAD`,
		"fetched into it":     `git fetch -q origin theirs:theirs; git checkout -q theirs`,
		"from its commit":     `git checkout -q -b theirs $(git rev-parse origin/theirs)`,
		"from its commit, -B": `git checkout -q -B theirs origin/theirs^0`,
		"after a detach":      `git checkout -q origin/theirs; git checkout -q -b theirs`,
		"made, then reset":    `git checkout -q -b theirs; git reset -q --hard origin/theirs`,
		"renamed, then reset": `git branch -m theirs; git reset -q --hard origin/theirs`,
		"copied, then reset":  `git branch -c theirs; git checkout -q theirs; git reset -q --hard origin/theirs`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSnapEnv(t)
			e.commit("theirs", "code.txt", "their work")
			before := e.git(e.remote, "rev-parse", "theirs")
			e.agent = `set -e; git fetch -q origin; ` + get + `; echo mine > mine.txt; git add mine.txt; git commit -qm mine`
			r := e.onBranch("feat")
			if on := e.git(e.cwd, "symbolic-ref", "--short", "HEAD"); on != "theirs" || e.git(e.cwd, "show", "HEAD:mine.txt") != "mine" {
				t.Fatalf("the agent is on %q", on)
			}
			if r.th.Branch != "feat" || e.git(e.remote, "rev-parse", "theirs") != before {
				t.Errorf("the thread is on %q, their branch is at %s, was %s", r.th.Branch, e.git(e.remote, "rev-parse", "theirs"), before)
			}
		})
	}
}

// What the agent itself pushed to a branch that was there before doesn't make it the thread's. One that it pushed first is.
func TestABranchIsTheThreadsWhenItCameToTheRemoteFromThere(t *testing.T) {
	for name, tc := range map[string]struct{ agent, on string }{
		"theirs, pushed by the agent":  {`git checkout -q origin/theirs; git checkout -q -b theirs; echo a > a.txt; git add a.txt; git commit -qm a; git push -q origin theirs`, "feat"},
		"its own, pushed by the agent": {`git checkout -q -b own; echo a > a.txt; git add a.txt; git commit -qm a; git push -q origin own; git fetch -q origin`, "own"},
		"its own, by another name":     {`git branch -m own; echo a > a.txt; git add a.txt; git commit -qm a`, "own"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSnapEnv(t)
			e.commit("theirs", "code.txt", "their work")
			e.agent = `set -e; git fetch -q origin; ` + tc.agent
			if r := e.onBranch("feat"); r.th.Branch != tc.on {
				t.Errorf("the thread is on %q, want %q", r.th.Branch, tc.on)
			}
		})
	}
}

// A person gave the thread a branch that is on the remote. It is still the thread's when its agent comes back to it.
func TestAThreadComesBackToTheBranchItWasGiven(t *testing.T) {
	e := newSnapEnv(t)
	e.commit("given", "code.txt", "earlier work")
	e.agent = `git checkout -q -b own`
	r := e.onBranch("given")
	if r.th.Branch != "own" {
		t.Fatalf("the thread is on %q", r.th.Branch)
	}
	e.agent = `git checkout -q given; echo more > more.txt; git add more.txt; git commit -qm more`
	if r = e.send(r.th); r.th.Branch != "given" || e.git(e.remote, "show", "given:more.txt") != "more" {
		t.Errorf("the thread is on %q", r.th.Branch)
	}
}

// Two threads in one sandbox: each stays in its folder, on whatever its agent made, and a side chat reads in its parent's.
func TestThreadsOfASharedSandboxStayApart(t *testing.T) {
	e, ctx := newSnapEnv(t), context.Background()
	u, err := e.pg.CreateUser(ctx, protocol.User{WorkspaceID: e.ws, Name: "ada", Email: "ada-" + e.ws + "@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	captain := e.make(func(th *protocol.Thread) { th.CreatedByUserID, th.IsCaptain = u.ID, true })
	crew := func(branch string) protocol.Thread {
		return e.make(func(th *protocol.Thread) { th.CreatedByUserID, th.CaptainID, th.Branch = u.ID, captain.ID, branch })
	}
	e.agent = `git checkout -q -b own-one; echo 1 > draft.txt`
	one := e.send(crew("one"))
	oneDir := e.cwd
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET settings_version = 1 WHERE id = $1`, one.row.ID); err != nil {
		t.Fatal(err)
	}
	two := crew("two")
	if err := e.pg.JoinCloudSandbox(ctx, one.row.ID, two.ID, 3); err != nil {
		t.Fatal(err)
	}
	e.agent = `git checkout -q -b own-two; echo 2 > draft.txt`
	second := e.send(two)
	twoDir := e.cwd
	if twoDir == oneDir || second.row.ID != one.row.ID || !strings.HasPrefix(second.setup, "completed") {
		t.Fatalf("the second works in %s of %s, setup %q", twoDir, second.row.ID, second.setup)
	}
	for _, tc := range []struct {
		th            protocol.Thread
		dir, on, text string
	}{{one.th, oneDir, "own-one", "1"}, {second.th, twoDir, "own-two", "2"}, {one.th, oneDir, "own-one", "1"}} {
		r := e.send(tc.th)
		if e.cwd != tc.dir || e.git(tc.dir, "symbolic-ref", "--short", "HEAD") != tc.on || readFileStr(t, tc.dir, "draft.txt") != tc.text+"\n" || r.th.Branch != tc.on || strings.HasPrefix(r.setup, "completed") {
			t.Errorf("%s: in %s on %q, the thread on %q, setup %q", tc.on, e.cwd, e.git(tc.dir, "symbolic-ref", "--short", "HEAD"), r.th.Branch, r.setup)
		}
	}
	if n := strings.Count(e.git(oneDir, "worktree", "list"), "\n"); n != 1 {
		t.Errorf("%d folders beside the main checkout", n)
	}
	if err := e.coord.WaitThreadIdle(ctx, captain.ID); err != nil { // it was told about its crew
		t.Fatal(err)
	}
	e.git(oneDir, "checkout", "-q", "--detach")
	side := e.make(func(th *protocol.Thread) { th.CreatedByUserID, th.ParentThreadID = u.ID, one.th.ID })
	if e.send(side); e.cwd != oneDir || e.git(oneDir, "rev-parse", "--abbrev-ref", "HEAD") != "HEAD" {
		t.Errorf("the side chat works in %s", e.cwd)
	}
}

// The thread went back to the person's computer, got another branch there, and comes again. The sandbox has its former work, which
// stays where it is.
func TestABranchThatAPersonGaveTheThreadGetsItsPlace(t *testing.T) {
	e := newSnapEnv(t)
	e.agent = `echo draft > draft.txt`
	r := e.onBranch("feat")
	dir := e.cwd
	r.th.Branch = "other"
	th, err := e.pg.UpdateThread(context.Background(), r.th)
	if err != nil {
		t.Fatal(err)
	}
	e.pause(ran{th: th, row: r.row}) // the save doesn't take the thread back to where its checkout is
	if th, err = e.pg.GetThread(context.Background(), th.ID); err != nil || th.Branch != "other" {
		t.Fatalf("after a save the thread is on %q, %v", th.Branch, err)
	}
	next := e.send(th)
	if e.cwd == dir || next.th.Branch != "other" || e.git(e.cwd, "symbolic-ref", "--short", "HEAD") != "other" || !strings.HasPrefix(next.setup, "completed") {
		t.Errorf("it works in %s on %q, setup %q", e.cwd, next.th.Branch, next.setup)
	}
	if e.git(dir, "symbolic-ref", "--short", "HEAD") != "feat" || readFileStr(t, dir, "draft.txt") != "draft\n" {
		t.Error("its former work was changed")
	}
	there := e.cwd
	e.git(there, "checkout", "-q", "--detach")
	if e.send(next.th); e.cwd != there {
		t.Errorf("then it works in %s, not in %s", e.cwd, there)
	}
}

// Without a branch a thread works in the main checkout too, and stays there when its agent makes one.
func TestAThreadWithoutABranchStaysToo(t *testing.T) {
	e := newSnapEnv(t)
	e.agent = `git checkout -q -b own; echo draft > draft.txt`
	r := e.onBranch("")
	dir := e.cwd
	if r.th.Branch != "own" {
		t.Errorf("the thread is on %q", r.th.Branch)
	}
	e.git(dir, "checkout", "-q", "--detach")
	e.stays("detached", r, dir, "")
}

// A sandbox from before the note about whose checkout it is: its thread keeps the worktree that it has.
func TestAnOlderSandboxKeepsItsFolder(t *testing.T) {
	e := newSnapEnv(t)
	r := e.onBranch("feat")
	dir := e.cwd
	wt := filepath.Join(filepath.Dir(dir), "worktrees", "feat")
	if err := exec.Command("rm", "-f", filepath.Join(dir, ".git", "ton618-thread")).Run(); err != nil {
		t.Fatal(err)
	}
	e.git(dir, "checkout", "-q", "main")
	e.git(dir, "worktree", "add", "-q", wt, "feat")
	e.git(wt, "checkout", "-q", "-b", "later")
	r.th.WorktreePath = wt
	th, err := e.pg.UpdateThread(context.Background(), r.th)
	if err != nil {
		t.Fatal(err)
	}
	next := e.send(th)
	if e.cwd != wt || next.th.WorktreePath != wt || next.th.Branch != "later" || e.git(wt, "symbolic-ref", "--short", "HEAD") != "later" || e.git(dir, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Errorf("a thread with a worktree works in %s, noted %q, on %q", e.cwd, next.th.WorktreePath, next.th.Branch)
	}
}
