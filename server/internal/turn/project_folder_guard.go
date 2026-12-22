package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-367: a thread with a project runs in that project's folder or not at all. Agents run with
// full permissions, so a project without a folder on the device must never fall back to the
// device's default folder or the home folder.

// ProjectFolderError is why a thread's project has no folder to run in on the thread's device:
// one line for the person, and the fix the thread offers.
type ProjectFolderError struct {
	Message string
	Fix     string
}

func (e *ProjectFolderError) Error() string { return e.Message }

// projectPlace is where a thread's project is on the thread's target.
type projectPlace struct {
	// sameTarget: the project's own folder (proj.Cwd) is a path on this target.
	sameTarget bool
	// recorded is the folder recorded for the project on this target when it isn't its own.
	recorded string
	// cwd is where the thread runs, "" until its repository is cloned here.
	cwd string
}

// placeProject resolves where thread's project is on tgtCfg. cwd is the thread's own working
// directory (its worktree or folder). A project that is not on the target and has no repository
// to clone is a *ProjectFolderError.
func (c *Coordinator) placeProject(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget, proj protocol.Project, cwd string) (projectPlace, error) {
	place := projectPlace{sameTarget: projectOnTarget(proj, thread.TargetID), cwd: strings.TrimSpace(cwd)}
	own := strings.TrimSpace(proj.Cwd)
	if !place.sameTarget {
		place.recorded = c.recordedProjectCheckout(ctx, tgtCfg, proj)
	}
	if def := strings.TrimSpace(tgtCfg.DefaultCwd); place.cwd == def && place.cwd != place.recorded && (!place.sameTarget || place.cwd != own) {
		// The device's default folder is never the project's, whoever stored it on the thread.
		place.cwd = ""
	}
	if place.sameTarget {
		if place.cwd == "" {
			place.cwd = own
		}
		if place.cwd == "" {
			return place, c.projectNotHere(ctx, thread, tgtCfg, proj)
		}
		return place, nil
	}
	if own != "" && place.cwd != place.recorded && (place.cwd == own || strings.HasPrefix(place.cwd, strings.TrimRight(own, "/")+"/")) {
		// A project path from another target doesn't exist here.
		place.cwd = ""
	}
	if strings.TrimSpace(proj.RepoURL) != "" {
		return place, nil // cloned here on demand
	}
	if place.recorded == "" {
		// Whatever folder the thread names, it isn't this project's: the path may come from
		// another computer, or be the default folder an older version stored.
		return place, c.projectNotHere(ctx, thread, tgtCfg, proj)
	}
	if place.cwd == "" {
		place.cwd = place.recorded
	}
	return place, nil
}

// runsInOwnFolder reports whether thread works in a folder of its own rather than its project's:
// a captain, an integration thread (it runs in its captain's home), or a side thread of either.
func (c *Coordinator) runsInOwnFolder(ctx context.Context, thread protocol.Thread) bool {
	own := func(t protocol.Thread) bool { return t.IsCaptain || strings.TrimSpace(t.IntegrationBotID) != "" }
	if own(thread) {
		return true
	}
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		if parent, err := c.store.GetThread(ctx, parentID); err == nil {
			return own(parent)
		}
	}
	return false
}

// CheckProjectOnTarget returns a *ProjectFolderError when thread's project is not on the thread's
// device and can't be cloned there. It runs nothing on the device.
func (c *Coordinator) CheckProjectOnTarget(ctx context.Context, thread protocol.Thread) error {
	if strings.TrimSpace(thread.ProjectID) == "" || isCloudThreadTarget(thread) || c.runsInOwnFolder(ctx, thread) {
		return nil
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		return err
	}
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return err
	}
	_, err = c.placeProject(ctx, thread, tgtCfg, proj, firstNonEmptyStr(strings.TrimSpace(thread.WorktreePath), strings.TrimSpace(thread.Cwd)))
	return err
}

// auxProjectFolder is the folder out-of-band work (/btw, titles, rewind, context) runs in for a
// thread with a project: the one its turns use, never cloned from here.
func (c *Coordinator) auxProjectFolder(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, cwd string) (string, error) {
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		return "", projectUnreadable()
	}
	place, err := c.placeProject(ctx, thread, tgtCfg, proj, cwd)
	if err != nil {
		return "", err
	}
	if place.cwd == "" {
		place.cwd = c.cachedProjectCheckout(tgtCfg, proj)
	}
	if place.cwd == "" {
		return "", folderError(protocol.CheckoutFixRetry, "%s isn't cloned on %s yet: send a message first",
			protocol.RepoDisplayName(proj), deviceName(tgtCfg))
	}
	if err := checkProjectFolder(ctx, execTarget, tgtCfg, proj, place.cwd); err != nil {
		return "", err
	}
	return place.cwd, nil
}

// folderError builds the one-line reason. Each name and path is cleaned (and capped) on its own,
// so a long one never cuts off the advice at the end.
func folderError(fix, format string, args ...string) *ProjectFolderError {
	clean := make([]any, len(args))
	for i, a := range args {
		clean[i] = sanitizeSetupDetail(a)
	}
	return &ProjectFolderError{Message: fmt.Sprintf(format, clean...), Fix: fix}
}

func projectUnreadable() *ProjectFolderError {
	return folderError(protocol.CheckoutFixRetry, "Couldn't start: this thread's project couldn't be loaded")
}

func deviceName(tgtCfg protocol.ExecutionTarget) string {
	return firstNonEmptyStr(strings.TrimSpace(tgtCfg.Name), "this device")
}

func projectName(proj protocol.Project) string {
	return firstNonEmptyStr(strings.TrimSpace(proj.Name), protocol.RepoDisplayName(proj), "This project")
}

// projectNotHere says which computer has the project and how to connect it on this one.
func (c *Coordinator) projectNotHere(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget, proj protocol.Project) *ProjectFolderError {
	name, here := projectName(proj), deviceName(tgtCfg)
	if remoteTarget(tgtCfg) {
		return folderError(protocol.CheckoutFixRetry, "%s isn't on %s: it has no Git address to clone from. Run it on a device that has its folder", name, here)
	}
	on := c.projectDeviceNames(ctx, thread, tgtCfg, proj)
	if len(on) == 0 {
		return folderError(protocol.CheckoutFixAddMachine, "%s isn't on %s: connect its folder in Projects → Add a machine", name, here)
	}
	return folderError(protocol.CheckoutFixAddMachine, "%s isn't on %s: it's on %s. Connect its folder in Projects → Add a machine", name, here, strings.Join(on, " and "))
}

// projectCheckoutLister is implemented by *db.DB: every device a project is recorded on.
type projectCheckoutLister interface {
	ListProjectCheckouts(ctx context.Context, projectIDs []string) ([]db.ProjectCheckoutRow, error)
}

// projectDeviceNames are the names of the devices that have the project, its own first. A device
// the acting user can't use (a teammate's own computer, a removed one) is left out.
func (c *Coordinator) projectDeviceNames(ctx context.Context, thread protocol.Thread, here protocol.ExecutionTarget, proj protocol.Project) []string {
	ids := []string{strings.TrimSpace(proj.TargetID)}
	if store, ok := c.store.(projectCheckoutLister); ok {
		if rows, err := store.ListProjectCheckouts(ctx, []string{proj.ID}); err == nil {
			for _, r := range rows {
				ids = append(ids, strings.TrimSpace(r.TargetID))
			}
		}
	}
	actor := TurnActingUser(thread, SenderFrom(ctx))
	usable := c.senderDeviceCheckFn()
	if usable == nil || (actor == "" && c.strictNodeTenancyEnabled()) {
		return nil
	}
	const most = 2
	seen := map[string]bool{"": true, here.ID: true}
	var names []string
	for _, id := range ids {
		if seen[id] || len(names) == most {
			continue
		}
		seen[id] = true
		tgt, err := c.store.GetTarget(ctx, id)
		if err != nil || remoteTarget(tgt) || strings.TrimSpace(tgt.Name) == "" {
			continue
		}
		at := thread
		at.TargetID = id
		if !usable(ctx, at, actor) {
			continue
		}
		name := sanitizeSetupDetail(tgt.Name)
		if name == strings.TrimSpace(here.Name) {
			// The same computer paired again as a new device keeps its name.
			name = "another device named " + name
		}
		names = append(names, name)
	}
	return names
}

// projectFolderProbeTimeout bounds the one shell call that checks the folder before a start.
const projectFolderProbeTimeout = 8 * time.Second

// checkProjectFolder returns a *ProjectFolderError unless cwd is a folder on the device inside a
// Git repository, and not the home folder. A subfolder counts, and so does a checkout git can't read right now (the
// folder or a parent has a .git entry): that is a damaged repository, not a plain folder.
func checkProjectFolder(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, proj protocol.Project, cwd string) error {
	name, here := projectName(proj), deviceName(tgtCfg)
	pctx, cancel := context.WithTimeout(ctx, projectFolderProbeTimeout)
	defer cancel()
	res, err := execTarget.ExecOnce(pctx, target.ExecRequest{
		Command: `p=` + target.ShellPathExpr(cwd) + `
if [ ! -d "$p" ]; then echo missing; exit 0; fi
cd -- "$p" 2>/dev/null || { echo unreadable; exit 0; }
if [ -n "$HOME" ] && [ "$(pwd -P)" = "$(cd -- "$HOME" 2>/dev/null && pwd -P)" ]; then echo home; exit 0; fi
if git rev-parse --git-dir >/dev/null 2>&1; then echo git; exit 0; fi
d=$(pwd -P)
while [ -n "$d" ]; do
  if [ -e "$d/.git" ] || [ -L "$d/.git" ]; then echo git; exit 0; fi
  d=${d%/*}
done
echo plain`,
		Shell:   true,
		Env:     map[string]string{"GIT_TERMINAL_PROMPT": "0"},
		Timeout: projectFolderProbeTimeout,
	})
	state := ""
	if err == nil && res != nil && res.ExitCode == 0 {
		state = strings.TrimSpace(res.Stdout)
	}
	switch state {
	case "git":
		return nil
	case "plain":
		return folderError(protocol.CheckoutFixRetry, "%s can't start on %s: %s isn't in a Git repository. Run git init there, then retry", name, here, cwd)
	case "home":
		return folderError(protocol.CheckoutFixRetry, "%s can't start on %s: its folder there is the home folder. Pick the project's own folder in Projects", name, here)
	case "missing":
		return folderError(protocol.CheckoutFixRetry, "%s can't start on %s: %s doesn't exist there", name, here, cwd)
	case "unreadable":
		return folderError(protocol.CheckoutFixRetry, "%s can't start on %s: %s can't be opened there", name, here, cwd)
	}
	reason := "the check didn't finish"
	if err != nil && (reOffline.MatchString(err.Error()) || errors.Is(err, context.DeadlineExceeded)) {
		reason = "the device didn't answer"
	}
	return folderError(protocol.CheckoutFixRetry, "Couldn't check %s's folder on %s: %s", name, here, reason)
}

// refuseProjectFolder ends the turn before the agent starts, with the reason on the thread and
// on the turn.
func (c *Coordinator) refuseProjectFolder(ctx context.Context, l turnLaunch, rep *checkoutReporter, err error) {
	if ctx.Err() != nil {
		rep.cancelled()
		c.failLaunch(l, "", nil)
		return
	}
	var folder *ProjectFolderError
	if !errors.As(err, &folder) {
		folder = projectUnreadable()
	}
	rep.failStep("project_folder", "Open project folder", "", folder.Message, folder.Fix)
	c.failLaunch(l, ErrorCodeCheckoutFailed, folder)
}
