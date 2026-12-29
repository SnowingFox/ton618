package turn

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// What is checked out where a cloud thread works (TON-614). Its agent makes branches of its own and detaches HEAD, so the thread
// follows its checkout, as gitwatch does on a computer, and is never moved away from it.

const (
	// checkoutOf is a file in the git folder of a checkout: the id of the thread that works there, and the branch that the thread had
	// when that was noted.
	checkoutOf = "ton618-thread"
	// branchOf is the setting of a branch (branch.<name>.…) with the id of the thread whose branch it is, and the name that the branch
	// had then. Git takes the setting along when a branch is renamed or copied, and the new name can be that of somebody else's.
	branchOf = "ton618thread"
)

// checkoutNow is what a checkout is on.
type checkoutNow struct {
	On  string // "" = no branch: HEAD is detached
	Own bool   // the thread may save its work on it
	Of  string // the thread that works there, as checkoutOf says, and the branch that it had then
	Had string
}

// checkoutNowScript tells a branch that was made here from one that was only checked out: work must never be pushed to somebody
// else's. A branch that the remote has is somebody else's, however the agent got at it, unless a push from here made it there: the
// first line of git's log about it then begins with no commit. For the others git writes down what a branch was made from. When that
// says nothing, the branch isn't the thread's.
const checkoutNowScript = `set -u
{ read -r of; read -r had; } 2> /dev/null < "$(git rev-parse --absolute-git-dir)/` + checkoutOf + `" || :
echo "of=${of:-}"; echo "had=${had:-}"
on=$(git symbolic-ref -q --short HEAD || :)
echo "on=$on"
if [ -z "$on" ] || [ "$on" = "$d" ]; then exit 0; fi
who=$(git config --local --get "branch.$on.` + branchOf + `" || :)
if [ "$who" = "$me $on" ]; then echo own=yes; exit 0; fi
case "$who" in "" | "$me "*) ;; *) exit 0 ;; esac
if git show-ref --verify --quiet "refs/remotes/origin/$on"; then
  log=$(git rev-parse --git-path "logs/refs/remotes/origin/$on")
  case "$(head -n 1 "$log" 2> /dev/null)" in 0000000000000000000000000000000000000000*"	update by push") ;; *) exit 0 ;; esac
fi
case "$(git reflog show --format=%gs "refs/heads/$on" -- 2> /dev/null | tail -n 1)" in
  "branch: Created from "*"/$on" | "branch: Created from FETCH_HEAD") ;;
  "branch: Created from "* | "commit (initial)"*) echo own=yes ;;
esac`

// readCheckout is false when nobody can say what is checked out.
func readCheckout(ctx context.Context, tgt target.ExecutionTarget, dir, threadID, def string) (checkoutNow, bool) {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "me=" + target.ShellQuote(threadID) + "; d=" + target.ShellQuote(def) + "\n" + checkoutNowScript, Shell: true, Cwd: dir, Timeout: 20 * time.Second})
	if err != nil || res.ExitCode != 0 {
		return checkoutNow{}, false
	}
	kv := parseKeyValues(res.Stdout)
	return checkoutNow{On: kv["on"], Own: kv["own"] == "yes", Of: kv["of"], Had: kv["had"]}, true
}

// stillOf: the thread has the branch that it had when it was noted here. A thread without a branch may have no note yet.
func (n checkoutNow) stillOf(threadID, branch, def string) bool {
	if n.Of == "" {
		return branch == ""
	}
	return n.Of == threadID && n.Had == firstNonEmptyStr(branch, def)
}

// followCheckout returns thread with the branch that is checked out in dir, when that is the thread's own. While the thread works in
// this sandbox, it is stored too, with where its work belongs on a shared disk. A thread that a person has given another branch since
// it worked there keeps that one: what is checked out is its former work.
func (c *Coordinator) followCheckout(ctx context.Context, tgt target.ExecutionTarget, thread protocol.Thread, sandboxID, dir, def string) protocol.Thread {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(thread.ParentThreadID) != "" {
		return thread
	}
	from := strings.TrimSpace(thread.Branch)
	now, ok := readCheckout(ctx, tgt, dir, thread.ID, def)
	if !ok || !now.Own || now.On == from || !now.stillOf(thread.ID, from, def) {
		return thread
	}
	thread.Branch = now.On
	latest, err := c.store.GetThread(ctx, thread.ID)
	if err != nil || !db.IsCloudTargetID(latest.TargetID) || strings.TrimSpace(latest.Branch) != from || !c.worksInSandbox(ctx, thread.ID, sandboxID) {
		return thread
	}
	latest.Branch = now.On
	if latest, err = c.store.UpdateThread(ctx, latest); err != nil {
		log.Printf("cloud: thread %s: note the branch it is on: %s", thread.ID, errkind.Of(err))
		return thread
	}
	_, _ = tgt.ExecOnce(ctx, target.ExecRequest{Command: "git", Args: []string{"config", "--local", "branch." + now.On + "." + branchOf, thread.ID + " " + now.On}, Cwd: dir, Timeout: 20 * time.Second})
	_ = noteInGitFolder(ctx, tgt, dir, checkoutOf, thread.ID+"\n"+now.On+"\n") // without it the next turn finds the branch checked out here
	if saves := c.sharedSaver(); saves != nil {
		if err := saves.MoveWork(ctx, sandboxID, latest, from); err != nil {
			log.Printf("cloud: thread %s: note where its work belongs now: %s", thread.ID, errkind.Of(err))
		}
	}
	c.broadcastThreadSnapshot(ctx, thread.ID)
	return latest
}

func (c *Coordinator) worksInSandbox(ctx context.Context, threadID, sandboxID string) bool {
	live, ok := c.store.(liveSandboxStore)
	if !ok {
		return true
	}
	row, err := live.GetLiveThreadSandbox(ctx, threadID)
	return err == nil && row.ID == sandboxID
}

// worksInCheckout reports whether dir is the checkout that the thread works in, whatever is checked out there.
func worksInCheckout(ctx context.Context, tgt target.ExecutionTarget, dir, threadID string) bool {
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: `head -n 1 "$(git rev-parse --absolute-git-dir)/` + checkoutOf + `"`, Shell: true, Cwd: dir, Timeout: 10 * time.Second})
	return err == nil && res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == threadID
}

// packedFrom is the branch that a copy of the thread's work is packed from, and what is noted about it for the way back.
type packedFrom struct{ on, branch, given string }

// packsFrom reads it in the sandbox. A copy only goes to this server, so any branch will do, and none as well.
func (c *Coordinator) packsFrom(ctx context.Context, nodeID, dir string, thread protocol.Thread, given string) packedFrom {
	at := packedFrom{on: strings.TrimSpace(thread.Branch), branch: strings.TrimSpace(thread.Branch), given: given}
	rt, ok := c.resolveNode(nodeID)
	if !ok {
		return at
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{ID: db.CloudTargetID(thread.WorkspaceID), NodeID: nodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		return at
	}
	def := ""
	if proj, err := c.store.GetProject(ctx, thread.ProjectID); err == nil {
		def = strings.TrimSpace(proj.DefaultBranch)
	}
	if now, ok := readCheckout(ctx, tgt, dir, thread.ID, firstNonEmptyStr(def, "main")); ok {
		if at.on = now.On; now.Own {
			at.branch = now.On
		}
	}
	return at
}

// elsewhere: the work isn't on the branch that it got when it came into the cloud, so it doesn't belong into the folder it left.
func (p packedFrom) elsewhere() bool { return p.given != "" && p.on != p.given }
