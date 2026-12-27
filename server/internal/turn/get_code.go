package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A cloud thread that a person let start without its project's code can still get it (TON-545). They ask for it, and the next
// turn checks the access as for a new thread and clones. Until the clone is there nothing about the thread changes, so when it
// fails they can go on without. What the agent made meanwhile stays where it is.

// ErrNoCodeToGet: the thread wasn't started without its code, or its project has none that can be cloned.
var ErrNoCodeToGet = errors.New("there is no code that this thread could get")

// ErrNotTheirChoice: somebody else decides whether the thread starts without its code.
var ErrNotTheirChoice = errors.New("only the owner can start this without the code")

type threadCodeStore interface {
	WantThreadCode(ctx context.Context, threadID string) (*protocol.ThreadCheckoutStatus, error)
	ThreadCodeArrived(ctx context.Context, threadID string) error
	ThreadCodeTold(ctx context.Context, threadID string) error
}

// codeChoice is what a person chose about the thread's code: Mode and CodeWanted of its sync row. An error is not a no.
func (c *Coordinator) codeChoice(ctx context.Context, threadID string) (db.CloudThreadSyncRow, error) {
	ss, ok := c.store.(CloudSyncStore)
	if !ok {
		return db.CloudThreadSyncRow{}, nil
	}
	return cloudThreadSync(ctx, ss, threadID)
}

// codeCanBeHad: a sandbox can clone the project's repository, for whoever has access.
func codeCanBeHad(proj protocol.Project) bool {
	return strings.TrimSpace(proj.RepoURL) != "" && !proj.LocalFolder
}

// CodeToGet returns the project whose code the thread can get, or ErrNoCodeToGet.
func (c *Coordinator) CodeToGet(ctx context.Context, thread protocol.Thread) (protocol.Project, error) {
	if !isCloudThreadTarget(thread) || strings.TrimSpace(thread.ParentThreadID) != "" || strings.TrimSpace(thread.ProjectID) == "" {
		return protocol.Project{}, ErrNoCodeToGet
	}
	empty, err := c.startsWithoutCode(ctx, thread.ID)
	if err != nil {
		return protocol.Project{}, err
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		return protocol.Project{}, err
	}
	if !empty || !codeCanBeHad(proj) {
		return protocol.Project{}, ErrNoCodeToGet
	}
	return proj, nil
}

// GetCode lets the next turn of the thread get the code, and returns what the thread shows from now on.
func (c *Coordinator) GetCode(ctx context.Context, thread protocol.Thread) (*protocol.ThreadCheckoutStatus, error) {
	store, ok := c.store.(threadCodeStore)
	if !ok {
		return nil, ErrNoCodeToGet
	}
	st, err := store.WantThreadCode(ctx, thread.ID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, ErrNoCodeToGet
	}
	if err == nil && st != nil {
		c.showCheckout(thread, st)
	}
	return st, err
}

// whoLeavesOutCode is the only person who may let the thread start without its code: the owner, where several people work with
// one agent (a captain, a workstream and their crew). There somebody can be refused because of who they are, and the thread
// would lose its code for everybody. "" = whoever may write in it.
func (c *Coordinator) whoLeavesOutCode(ctx context.Context, thread protocol.Thread) (string, error) {
	creator := strings.TrimSpace(thread.CreatedByUserID)
	if thread.IsCaptain {
		return creator, nil
	}
	for _, id := range []string{thread.IntegrationBotID, thread.CaptainID} {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		captain, err := c.store.GetThread(ctx, id)
		switch {
		case errors.Is(err, db.ErrNotFound):
			continue // it was deleted: an ordinary thread now
		case err != nil:
			return "", err
		case !captain.IsCaptain || captain.WorkspaceID != thread.WorkspaceID:
			continue
		case protocol.IsWorkstream(captain):
			return creator, nil // whose account it uses (GitPerson)
		}
		return strings.TrimSpace(captain.CreatedByUserID), nil
	}
	return "", nil
}

// withoutAfter is what a person may leave out after err stopped the clone: the code, unless the Git host wants that nobody does.
// back: the thread runs without it already, so there is always the way back.
func withoutAfter(err error, back bool) string {
	if refused := (*gitAccessError)(nil); !back && errors.As(err, &refused) && refused.needsCode {
		return ""
	}
	return protocol.CheckoutWithoutCode
}

// StartsWithoutNow is what a stopped thread shows after its owner chose that, when only somebody else may send the message again
// (ErrRetryNotYours).
func (c *Coordinator) StartsWithoutNow(ctx context.Context, threadID string) error {
	thread, err := c.store.GetThread(ctx, threadID)
	store, ok := c.store.(CheckoutStore)
	if err != nil || !ok || thread.CheckoutStatus == nil {
		return err
	}
	st := cloneCheckoutStatusSnapshot(*thread.CheckoutStatus)
	st.Error, st.Fix = "This starts without the code now. Whoever wrote the message can send it again", protocol.CheckoutFixRetry
	st.FixUserID, st.FixButton, st.Without, st.WithoutUserID = "", nil, "", ""
	if err := store.SetThreadCheckoutStatus(ctx, threadID, &st); err != nil {
		return err
	}
	c.showCheckout(thread, &st)
	return nil
}

// codeToGet notes that the thread can still get its code.
func (r *checkoutReporter) codeToGet(can bool) {
	if r == nil || !can {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
		if st.Sandbox == nil {
			st.Sandbox = &protocol.CheckoutSandboxInfo{}
		}
		st.Sandbox.GetCode = true
	})
}

// codeArrived ends the start without the code: the clone is at path.
func (c *Coordinator) codeArrived(ctx context.Context, in *cloudInjector, threadID, path string) error {
	store, ok := c.store.(threadCodeStore)
	if !ok {
		return ErrNoCodeToGet
	}
	if err := store.ThreadCodeArrived(ctx, threadID); err != nil {
		return err
	}
	c.tellCodeArrived(ctx, in, path)
	return nil
}

// tellCodeArrived says to the agent that the code is there now, and to both where files from before are. The setup runs as in a
// new sandbox. A turn that doesn't start after it leaves all that to the next one.
func (c *Coordinator) tellCodeArrived(ctx context.Context, in *cloudInjector, path string) {
	in.codeCame, in.freshCheckout = true, true
	root := sandboxWorkspaceRoot(ctx, in.cl.exec)
	names, err := earlierFiles(ctx, in.cl.exec, root, path)
	root = firstNonEmptyStr(root, protocol.MachineWorkspaceRoot)
	what := "This thread started without the code of the project. It is here now, in " + path + "."
	switch {
	case err != nil:
		what += " Files made before may still be in " + root + "."
	case len(names) > 0:
		what += " Files made before are where they were, in " + root + ": " + strings.Join(names, ", ") + "."
	default:
		in.codeNote = what
		return
	}
	in.codeNote = what + " They are not part of the repository and are not pushed. Move what belongs into it, and tell the user what stays outside."
	in.cl.rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
		if st.Sandbox == nil {
			st.Sandbox = &protocol.CheckoutSandboxInfo{}
		}
		st.Sandbox.EarlierFiles = root
	})
}

// codeTold ends that, once the agent has started with it.
func (c *Coordinator) codeTold(ctx context.Context, cl *cloudLaunch, threadID string) {
	if store, ok := c.store.(threadCodeStore); ok && cl != nil && cl.codeCame {
		if err := store.ThreadCodeTold(ctx, threadID); err != nil {
			log.Printf("cloud: thread %s: note that its code came: %s", threadID, errkind.Of(err)) // it is said once more
		}
	}
}

// earlierFiles names what lies in the sandbox's workspace beside the checkout and its worktrees, at most 20 entries. Folders
// without a file in them don't count, and in a home folder neither do hidden ones. Git also lists a worktree that was moved away
// by hand, so a folder is left out only while it is one of this checkout.
func earlierFiles(ctx context.Context, tgt target.ExecutionTarget, root, checkout string) ([]string, error) {
	if root == "" {
		return nil, errors.New("the sandbox's workspace is unknown")
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Shell: true, Timeout: 30 * time.Second, Command: `cd ` + target.ShellQuote(root) + ` || exit 1
here=$(pwd -P); home=$(cd "$HOME" 2>/dev/null && pwd -P); n=0
inside() { git -C "$1" rev-parse --path-format=absolute "$2" 2>/dev/null; }
repo=$(inside ` + target.ShellQuote(checkout) + ` --git-common-dir)
set --
while IFS= read -r tree; do
  if [ -z "$tree" ] || [ "$(inside "$tree" --show-toplevel)" != "$tree" ] || [ "$(inside "$tree" --git-common-dir)" != "$repo" ]; then continue; fi
  set -- "$@" -path "$(printf '%s\n' "$tree" | sed 's/[][*?\\]/\\&/g')" -prune -o # -path reads a pattern
done <<EOF
$(git -C ` + target.ShellQuote(checkout) + ` worktree list --porcelain 2>/dev/null | sed -n 's/^worktree //p')
EOF
for e in * .*; do
  case "$e" in .|..|.drive|.ton618*) continue ;; .*) if [ "$here" = "$home" ]; then continue; fi ;; esac
  if [ "$here/$e" = ` + target.ShellQuote(checkout) + ` ]; then continue; fi
  if [ -z "$(find "$here/$e" "$@" ! -type d -print 2>/dev/null | head -n 1)" ]; then continue; fi
  n=$((n + 1)); if [ "$n" -gt 20 ]; then break; fi
  printf '%s\n' "$e"
done`})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("list the workspace: exit %d", res.ExitCode)
	}
	return nonEmptyLinesOf(res.Stdout), nil
}

func nonEmptyLinesOf(text string) (out []string) {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
