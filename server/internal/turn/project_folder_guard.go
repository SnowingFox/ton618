package turn

import (
	"context"
	"errors"
	"fmt"
	"path"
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
	// NotHere: the project can't run there at all (PlaceProblem), so nothing on the thread fixes it.
	NotHere bool
}

func (e *ProjectFolderError) Error() string { return e.Message }

func isProjectFolderError(err error) bool {
	var folder *ProjectFolderError
	return errors.As(err, &folder)
}

// projectPlace is where a thread's project is on the thread's target.
type projectPlace struct {
	// sameTarget: the project has a folder for the thread on this target, own.
	sameTarget bool
	// recorded is the folder recorded for the project on this target when it isn't its own.
	recorded string
	// cwd is where the thread runs, "" until its repository is cloned here.
	cwd string
	// own is the project's folder for this thread (ProjectFolderFor), "" unless sameTarget.
	own string
	// moved: the thread named the device's default or home folder, so cwd is the project's instead.
	moved bool
}

// placeProject is the one rule for where a thread's project is on tgtCfg. Every way to start work
// in a project goes through it: turns, /btw and other out-of-band work, side threads, worktrees,
// and the folder stored on a thread that is created, moved, or started by an automation. cwd is
// the folder the thread names. The device compares it with its default and home folder
// (execTarget); without a device only the paths are compared, and the turn asks again when it
// starts. A project that is not on the target and has no repository to clone is a
// *ProjectFolderError.
func (c *Coordinator) placeProject(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget, execTarget target.ExecutionTarget, proj protocol.Project, cwd string) (projectPlace, error) {
	own, here, err := c.ProjectFolderFor(ctx, thread, proj)
	place := projectPlace{sameTarget: here, own: own, cwd: strings.TrimSpace(cwd)}
	if err != nil {
		return place, err
	}
	if why := c.PlaceProblem(ctx, thread, proj, tgtCfg); why != "" {
		return place, &ProjectFolderError{Message: why, NotHere: true}
	}
	mapped := own
	if !place.sameTarget {
		place.recorded = c.recordedProjectCheckout(ctx, tgtCfg, proj)
		mapped = place.recorded
	}
	outside, err := c.outsideProject(ctx, tgtCfg, execTarget, proj, place.cwd, mapped)
	if err != nil {
		return place, err
	}
	if outside {
		place.cwd, place.moved = "", true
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
	if !sameCleanPath(place.cwd, place.recorded) && inFolder(place.cwd, proj.Cwd) {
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

// ProjectFolderFor is the project's folder for thread on its computer: proj.Cwd while the project is there. After it moved
// away, a thread that already worked in it goes on where its last session ran, and so do its side threads: the uncommitted
// work is there (TON-509). here is false for every other thread, which gets a clone.
func (c *Coordinator) ProjectFolderFor(ctx context.Context, thread protocol.Thread, proj protocol.Project) (folder string, here bool, err error) {
	own := strings.TrimSpace(proj.Cwd)
	if projectOnTarget(proj, thread.TargetID) {
		return own, true, nil
	}
	store, ok := c.store.(SessionOriginStore)
	if !ok || own == "" || strings.TrimSpace(proj.RepoURL) == "" || isCloudThreadTarget(thread) {
		return "", false, nil
	}
	for _, id := range []string{thread.ID, strings.TrimSpace(thread.ParentThreadID)} {
		if id == "" {
			continue
		}
		last, err := store.GetThreadSessionOrigin(ctx, id)
		if err != nil {
			return "", false, projectUnreadable() // a clone would hide that work
		}
		if last == nil || last.TargetID != thread.TargetID {
			continue
		}
		// proj.Cwd is a path on another computer by now, so it never says where to work here. A folder below it is the
		// thread's only when the thread names it too.
		if sameCleanPath(last.Cwd, own) || inFolder(last.Cwd, own) && sameCleanPath(last.Cwd, namedFolder(thread)) {
			return strings.TrimSpace(last.Cwd), true, nil
		}
	}
	return "", false, nil
}

// inFolder reports whether p is dir or a path in it.
func inFolder(p, dir string) bool {
	p, dir = strings.TrimSpace(p), strings.TrimSpace(dir)
	return sameCleanPath(p, dir) || p != "" && dir != "" && strings.HasPrefix(path.Clean(p), strings.TrimRight(path.Clean(dir), "/")+"/")
}

// ThreadFolder is the folder a thread works in on its device.
type ThreadFolder struct {
	// Cwd is "" while the project's repository still has to be cloned there (CloneFirst).
	Cwd        string
	CloneFirst bool
	// Moved: the thread names the device's default or home folder; Cwd is its project's.
	Moved bool
}

// ThreadFolder resolves where thread works on tgtCfg: its worktree or folder, its project's
// folder, or (only without a project) the device's default folder.
func (c *Coordinator) ThreadFolder(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget, execTarget target.ExecutionTarget) (ThreadFolder, error) {
	folder, _, err := c.threadFolder(ctx, thread, tgtCfg, execTarget)
	return folder, err
}

// CheckedThreadFolder is ThreadFolder for work that starts there now (a side question, a new
// worktree): a project's folder must exist in a Git repository on the device.
func (c *Coordinator) CheckedThreadFolder(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget, execTarget target.ExecutionTarget) (ThreadFolder, error) {
	folder, proj, err := c.threadFolder(ctx, thread, tgtCfg, execTarget)
	if err != nil || proj == nil || folder.CloneFirst {
		return folder, err
	}
	return folder, checkProjectFolder(ctx, execTarget, tgtCfg, *proj, folder.Cwd)
}

// threadFolder also returns the project when the folder is the project's.
func (c *Coordinator) threadFolder(ctx context.Context, thread protocol.Thread, tgtCfg protocol.ExecutionTarget, execTarget target.ExecutionTarget) (ThreadFolder, *protocol.Project, error) {
	if !c.worksInProject(ctx, thread) {
		return ThreadFolder{Cwd: folderWithoutProject(thread, tgtCfg)}, nil, nil
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		return ThreadFolder{}, nil, projectUnreadable()
	}
	place, err := c.placeProject(ctx, thread, tgtCfg, execTarget, proj, namedFolder(thread))
	if err != nil {
		return ThreadFolder{}, nil, err
	}
	if place.cwd == "" {
		place.cwd = c.cachedProjectCheckout(tgtCfg, proj)
	}
	return ThreadFolder{Cwd: place.cwd, CloneFirst: place.cwd == "", Moved: place.moved}, &proj, nil
}

// worksInProject reports whether thread's folder is its project's: it has a project and no
// folder of its own (a captain's home).
func (c *Coordinator) worksInProject(ctx context.Context, thread protocol.Thread) bool {
	if strings.TrimSpace(thread.ProjectID) == "" {
		return false
	}
	return firstNonEmptyStr(namedFolder(thread), strings.TrimSpace(thread.BotHome)) == "" || !c.runsInOwnFolder(ctx, thread)
}

// StoredProjectFolder is the folder to store on a thread that is created in, or moved to, its
// project. It asks nothing of the device. "" leaves it to the turn, which clones the repository
// or says why the project can't start there.
func (c *Coordinator) StoredProjectFolder(ctx context.Context, thread protocol.Thread) string {
	if isCloudThreadTarget(thread) {
		return ""
	}
	if !c.worksInProject(ctx, thread) {
		return namedFolder(thread)
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		return ""
	}
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return ""
	}
	place, err := c.placeProject(ctx, thread, tgtCfg, nil, proj, namedFolder(thread))
	if err != nil || (!place.sameTarget && strings.TrimSpace(proj.RepoURL) != "" && sameCleanPath(place.cwd, place.recorded)) {
		return "" // the turn verifies a recorded clone and makes it again when it went away
	}
	return place.cwd
}

// namedFolder is the folder a thread names itself: its worktree, else its working directory.
func namedFolder(thread protocol.Thread) string {
	return firstNonEmptyStr(strings.TrimSpace(thread.WorktreePath), strings.TrimSpace(thread.Cwd))
}

// ownCheckout is the checkout that a thread has for its branch: its worktree, and in the cloud also the main checkout of its sandbox
// (TON-614). "" = it works in a folder that isn't its alone.
func ownCheckout(thread protocol.Thread) string {
	if wt := strings.TrimSpace(thread.WorktreePath); wt != "" || !db.IsCloudTargetID(thread.TargetID) {
		return wt
	}
	return strings.TrimSpace(thread.Cwd)
}

// folderWithoutProject is where a thread works that has no project, or a folder of its own.
func folderWithoutProject(thread protocol.Thread, tgtCfg protocol.ExecutionTarget) string {
	return firstNonEmptyStr(namedFolder(thread), strings.TrimSpace(thread.BotHome), strings.TrimSpace(tgtCfg.DefaultCwd))
}

func sameCleanPath(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a != "" && b != "" && path.Clean(a) == path.Clean(b)
}

// outsideProject reports whether cwd is the device's default or home folder and none of the
// project's folders there. The same folder can be written in many ways (a trailing slash, "/.",
// "~", a symbolic link, another letter case), so the device compares the folders themselves.
func (c *Coordinator) outsideProject(ctx context.Context, tgtCfg protocol.ExecutionTarget, execTarget target.ExecutionTarget, proj protocol.Project, cwd, mapped string) (bool, error) {
	if cwd == "" || sameCleanPath(cwd, mapped) {
		return false, nil
	}
	folders := []string{}
	if mapped != "" {
		folders = append(folders, mapped)
	}
	if store, ok := c.store.(ProjectFolderStore); ok {
		rows, err := store.ProjectFolders(ctx, proj.ID)
		if err != nil {
			return false, projectUnreadable()
		}
		for _, r := range rows {
			for _, p := range r.Paths {
				if !r.Primary && p.TargetID == tgtCfg.ID && strings.TrimSpace(p.Path) != "" {
					folders = append(folders, strings.TrimSpace(p.Path))
				}
			}
		}
	}
	def := strings.TrimSpace(tgtCfg.DefaultCwd)
	byName := sameCleanPath(cwd, def) || sameCleanPath(cwd, "~") || sameCleanPath(cwd, "$HOME")
	for _, f := range folders {
		byName = byName && !sameCleanPath(cwd, f)
	}
	if execTarget == nil {
		return byName, nil
	}
	var script strings.Builder
	script.WriteString(`t=` + target.ShellPathExpr(cwd) + `
same() {
  [ "$1" -ef "$2" ] 2>/dev/null && return 0
  a=$(cd -- "$1" 2>/dev/null && pwd -P) && b=$(cd -- "$2" 2>/dev/null && pwd -P) && [ "$a" = "$b" ]
}
`)
	for _, f := range folders {
		script.WriteString(`if same "$t" ` + target.ShellPathExpr(f) + `; then echo project; exit 0; fi` + "\n")
	}
	if def != "" {
		script.WriteString(`if same "$t" ` + target.ShellPathExpr(def) + `; then echo outside; exit 0; fi` + "\n")
	}
	script.WriteString(`if [ -n "$HOME" ] && same "$t" "$HOME"; then echo outside; exit 0; fi
echo other`)
	pctx, cancel := context.WithTimeout(ctx, projectFolderProbeTimeout)
	defer cancel()
	res, err := execTarget.ExecOnce(pctx, target.ExecRequest{Command: script.String(), Shell: true, Timeout: projectFolderProbeTimeout})
	if err != nil || (res != nil && res.ExitCode != 0) {
		return false, folderUnchecked(proj, tgtCfg, err)
	}
	answer := ""
	if res != nil {
		answer = strings.TrimSpace(res.Stdout)
	}
	switch answer {
	case "outside":
		return true, nil
	case "project", "other":
		return false, nil
	case "":
		return byName, nil // a target that runs no shell
	}
	return false, folderUnchecked(proj, tgtCfg, nil)
}

// keepProjectFolder stores the project's folder on a thread that named the default or home
// folder, so everything that shows the thread's folder (the Git panel, files) follows.
func (c *Coordinator) keepProjectFolder(ctx context.Context, thread *protocol.Thread, cwd string) {
	named := namedFolder(*thread)
	thread.Cwd, thread.WorktreePath = cwd, ""
	latest, err := c.store.GetThread(ctx, thread.ID)
	if err != nil || namedFolder(latest) != named {
		return
	}
	latest.Cwd, latest.WorktreePath = cwd, ""
	if _, err := c.store.UpdateThread(ctx, latest); err == nil {
		c.broadcastThreadSnapshot(ctx, thread.ID)
	}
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
// Git repository, and not the home folder. A subfolder counts, and so does a checkout git can't
// read right now (the folder or a parent has a .git entry): that is a damaged repository, not a
// plain folder.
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
	return folderUnchecked(proj, tgtCfg, err)
}

// folderUnchecked: the device couldn't say which folder this is, so nothing starts in it.
func folderUnchecked(proj protocol.Project, tgtCfg protocol.ExecutionTarget, err error) *ProjectFolderError {
	reason := "the check didn't finish"
	if err != nil && (reOffline.MatchString(err.Error()) || errors.Is(err, context.DeadlineExceeded)) {
		reason = "the device didn't answer"
	}
	return folderError(protocol.CheckoutFixRetry, "Couldn't check %s's folder on %s: %s", projectName(proj), deviceName(tgtCfg), reason)
}

// refuseProjectFolder ends the turn before the agent starts, with the reason on the thread and
// on the turn.
func (c *Coordinator) refuseProjectFolder(ctx context.Context, l turnLaunch, rep *checkoutReporter, err error) {
	if place := (*ProjectFolderError)(nil); ctx.Err() == nil && errors.As(err, &place) && place.NotHere {
		c.refusePlace(l, place.Message)
		return
	}
	folder := rep.refuseFolder(ctx, err)
	if folder == nil {
		c.failLaunch(l, "", nil)
		return
	}
	c.failLaunch(l, ErrorCodeCheckoutFailed, folder)
}

// refuseFolder shows on the thread why its project's folder can't be used, and returns that
// reason. A cancelled start shows nothing and returns nil.
func (r *checkoutReporter) refuseFolder(ctx context.Context, err error) *ProjectFolderError {
	if ctx.Err() != nil {
		r.cancelled()
		return nil
	}
	var folder *ProjectFolderError
	if !errors.As(err, &folder) {
		folder = projectUnreadable()
	}
	r.failStep("project_folder", "Open project folder", "", folder.Message, folder.Fix)
	return folder
}
