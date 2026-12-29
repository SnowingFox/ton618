package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// CloudEnvironmentStore is an optional Store extension (implemented by *db.DB): the project's
// environment (setup scripts, startup entries, variables, size).
type CloudEnvironmentStore interface {
	GetEnvironmentByProject(ctx context.Context, projectID string) (machines.Environment, error)
}

// projectCloudSize is the project's cloud size ("" = the deployment default).
func (c *Coordinator) projectCloudSize(ctx context.Context, proj protocol.Project) string {
	if spec := c.projectEnvSpec(ctx, &proj); spec != nil {
		return strings.TrimSpace(spec.Size)
	}
	return ""
}

// projectEnvSpec is the project's environment spec (nil when it has none).
func (c *Coordinator) projectEnvSpec(ctx context.Context, proj *protocol.Project) *machines.EnvironmentSpec {
	if proj == nil {
		return nil
	}
	es, ok := c.store.(CloudEnvironmentStore)
	if !ok {
		return nil
	}
	env, err := es.GetEnvironmentByProject(ctx, proj.ID)
	if err != nil {
		return nil
	}
	spec := env.Spec
	return &spec
}

// projectEnvRepo is the environment's entry for the repository that is checked out (repoURL, "" for a
// folder that isn't a clone). A setup script belongs to the repository of its entry and runs nowhere
// else, so a folder gets only an entry without a repository, never another one's.
func (c *Coordinator) projectEnvRepo(ctx context.Context, proj *protocol.Project, repoURL string) *machines.EnvironmentRepo {
	spec := c.projectEnvSpec(ctx, proj)
	if spec == nil {
		return nil
	}
	repoURL = strings.TrimSpace(repoURL)
	want := protocol.NormalizeRepoRemote(repoURL)
	for _, r := range spec.Repositories {
		if url := strings.TrimSpace(r.URL); url == repoURL || (want != "" && protocol.NormalizeRepoRemote(url) == want) {
			return &r
		}
	}
	return nil
}

// --- injection (docs/cloud/CONTRACT.md "Injection") ---

// cloudInjector runs the injection steps of one turn start on the sandbox's agent.
type cloudInjector struct {
	c             *Coordinator
	cl            *cloudLaunch
	thread        *protocol.Thread // the turn's own thread (main or side)
	owner         *protocol.Thread // sandbox owner (main/root thread; == thread for main turns)
	isSide        bool
	freshCheckout bool // the running sandbox had no checkout yet: a side chat that couldn't attach, or a thread that got its code later
	l             turnLaunch
	res           *turnResources
	repoPath      string // the project checkout (/workspace/<name>)
	worktree      string // the thread's worktree in the sandbox ("" = none)
	// codeNote is why the sandbox has no project code ("" = it has); said once in the Setup
	// block (the skipped Fetch code step) and once in the agent brief.
	codeNote    string
	codeCame    bool // the thread started without its code and has it now (get_code.go)
	folderMode  bool
	gitImported bool
	gitBaseSHA  string
	folderBrief string
	root        string // the sandbox's empty workspace when there is no checkout
}

func (in *cloudInjector) ownerThread() *protocol.Thread {
	if in.owner != nil {
		return in.owner
	}
	return in.thread
}

func (in *cloudInjector) Inject(ctx context.Context, step sandbox.InjectStep, ic *sandbox.InjectContext) error {
	c, cl, rep := in.c, in.cl, in.cl.rep
	proj := cl.project
	owner := in.ownerThread()
	// Every step is listed on every start; one that has nothing to do says why (TON-209).
	skip := func(id, label, reason string) error {
		rep.cloudStep(id, label, protocol.CheckoutStepSkipped, "skipped: "+reason, "", "")
		return nil
	}
	switch step {
	case sandbox.StepGitFetch:
		if handled, err := c.cloudSyncFolderStep(ctx, in); handled {
			return err
		}
		note := c.cloudNoCodeReason(ctx, proj, owner)
		choice, err := c.codeChoice(ctx, owner.ID)
		if err != nil {
			return err
		}
		empty := choice.Mode == cloudModeEmpty && proj != nil
		getCode := empty && choice.CodeWanted && !in.isSide && codeCanBeHad(*proj)
		if empty && !getCode {
			note = withoutCodeByChoice(proj)
			rep.codeToGet(codeCanBeHad(*proj) && !in.isSide)
		}
		if note.skip != "" && folderStaysAway(proj, choice) { // it waits for local work, and a clone from before may be there
			in.stayAsItIs(ctx, sandboxWorkspaceRoot(ctx, cl.exec))
			return nil
		}
		if note.skip != "" {
			in.codeNote = note.brief
			in.root = sandboxWorkspaceRoot(ctx, cl.exec)
			rep.setNoCode(note.skip)
			return skip(protocol.CheckoutStepGitFetch, "Fetch code", note.skip)
		}
		repoName := protocol.RepoDisplayName(*proj)
		rep.cloudStep(protocol.CheckoutStepGitFetch, "Fetch "+repoName, protocol.CheckoutStepRunning, "Checking repository", "", "Fetching "+repoName)
		progress := func(phase, step string, pct *int) {
			line := step
			if line == "" && phase == protocol.CheckoutPhaseCloning {
				line = "Cloning " + repoName
			}
			if line != "" {
				rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
					st.Step = line
					for i := range st.Steps {
						if st.Steps[i].ID == protocol.CheckoutStepGitFetch && st.Steps[i].Status == protocol.CheckoutStepRunning {
							st.Steps[i].Detail = line
							if pct != nil {
								v := *pct
								st.Steps[i].Percent = &v
							} else {
								// Clear stale percentage on clone retry or indeterminate phase transition (L3).
								st.Steps[i].Percent = nil
							}
						}
					}
				})
			}
		}
		t0 := time.Now()
		co, err := c.ensureProjectCheckoutResult(ctx, cl.exec, cl.tgtCfg, *proj, owner.WorkspaceID, progress, false)
		path := co.path
		in.res.addSpan("cloud.git_fetch", t0, err, map[string]any{"projectId": proj.ID, "path": path, "retried": co.retried})
		if err != nil {
			line, fix := c.describeCheckoutError(repoName, proj.RepoURL, err, true)
			rep.buttonOf(err)
			rep.cloudStep(protocol.CheckoutStepGitFetch, "", protocol.CheckoutStepError, withRetryNote(line, co.retried), "", "")
			missing := &codeMissingError{line: line, fix: fix, back: getCode}
			if getCode || !in.isSide && !cl.reused && !cl.started.Resumed { // else there may be work in its checkout
				missing.without = withoutAfter(err, getCode)
			}
			return missing
		}
		if co.cloned {
			in.freshCheckout = true // also in a running sandbox: somebody opened its terminal before the first turn
			if err := noteSetupPending(ctx, cl.exec, path); err != nil {
				return err
			}
		}
		if getCode {
			if err := c.codeArrived(ctx, in, owner.ID, path); err != nil {
				return err
			}
		} else if choice.Mode == "" && choice.CodeWanted && !in.isSide {
			c.tellCodeArrived(ctx, in, path) // the turn that got it didn't start
		}
		in.repoPath = path
		if co.cloned || !cl.reused && !cl.started.Resumed { // else what it knows of the default branch can be days old
			c.planSnapshot(ctx, in)
		}
		detail := ""
		if head, herr := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: "git", Args: []string{"rev-parse", "--short=7", "HEAD"}, Cwd: path, Timeout: 20 * time.Second}); herr == nil && head.ExitCode == 0 {
			detail = "@ " + strings.TrimSpace(head.Stdout)
		}
		rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
			for i := range st.Steps {
				if st.Steps[i].ID == protocol.CheckoutStepGitFetch {
					st.Steps[i].Detail, st.Steps[i].Percent = "", nil
				}
			}
		})
		rep.cloudStep(protocol.CheckoutStepGitFetch, "", protocol.CheckoutStepCompleted, withRetryNote(detail, co.retried), "", "")
		return nil
	case sandbox.StepGitCheckout:
		branch := strings.TrimSpace(owner.Branch)
		switch {
		case in.folderMode:
			return skip(protocol.CheckoutStepGitCheckout, "Checkout branch", "folder copy uses a sandbox-only git baseline")
		case in.repoPath == "":
			return skip(protocol.CheckoutStepGitCheckout, "Checkout branch", "no code to check out")
		case branch == "":
			if cl.started.Snapshot != nil && !cl.reused && !cl.started.Resumed { // it has the commit it was built from
				if _, err := c.placeBranch(ctx, in, firstNonEmptyStr(cl.repo.DefaultBranch, "main")); err != nil {
					return errors.New(sanitizeSetupDetail(err.Error()))
				}
			}
			return skip(protocol.CheckoutStepGitCheckout, "Checkout branch", "the thread has no branch; using the default branch")
		}
		rep.cloudStep(protocol.CheckoutStepGitCheckout, "Switch to "+branch, protocol.CheckoutStepRunning, "Checking branch", "", "Switching to "+branch)
		if saves := c.sharedSaver(); saves != nil && !in.isSide { // before anything is made there
			if err := saves.BindWork(ctx, cl.started.Row.ID, *owner); err != nil {
				return fmt.Errorf("note where the work belongs: %w", err)
			}
		}
		place, err := c.placeBranch(ctx, in, branch)
		if err != nil {
			safeErr := sanitizeSetupDetail(err.Error())
			rep.cloudStep(protocol.CheckoutStepGitCheckout, "", protocol.CheckoutStepError, safeErr, "", "")
			return errors.New(safeErr)
		}
		wt, detail := place.Dir, ""
		switch place.How {
		case "new":
			detail = "new from " + firstNonEmptyStr(cl.repo.DefaultBranch, "main")
		case "stay":
			if place.On != branch {
				rep.cloudStep(protocol.CheckoutStepGitCheckout, "Stay on "+firstNonEmptyStr(place.On, "the checked out commit"), protocol.CheckoutStepRunning, "", "", "Checking branch")
			}
			if !in.isSide {
				*owner = c.followCheckout(ctx, cl.exec, *owner, cl.started.Row.ID, firstNonEmptyStr(wt, in.repoPath), firstNonEmptyStr(cl.repo.DefaultBranch, "main"))
			}
		}
		if wt != "" {
			in.worktree = wt
			if owner.WorktreePath != wt {
				owner.WorktreePath = wt
				if latest, err := c.store.GetThread(ctx, owner.ID); err == nil {
					latest.WorktreePath = wt
					if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
						*owner = updated
					}
				}
			}
		}
		rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
			for i := range st.Steps {
				if st.Steps[i].ID == protocol.CheckoutStepGitCheckout {
					st.Steps[i].Detail = detail
				}
			}
		})
		rep.cloudStep(protocol.CheckoutStepGitCheckout, "", protocol.CheckoutStepCompleted, detail, "", "")
		return nil
	case sandbox.StepLocalChanges:
		return c.cloudApplyLocalChangesStep(ctx, in)
	case sandbox.StepEnvInject:
		vars := cl.vars
		if len(vars) == 0 {
			return skip(protocol.CheckoutStepEnvInject, "Write secrets", "no project variables or secrets")
		}
		rep.cloudStep(protocol.CheckoutStepEnvInject, "Write project secrets", protocol.CheckoutStepRunning, "", "", "Writing project secrets")
		if err := writeCloudEnvFile(ctx, cl.exec, vars); err != nil {
			rep.cloudStep(protocol.CheckoutStepEnvInject, "", protocol.CheckoutStepError, "couldn't write the variables", "", "")
			return err
		}
		rep.cloudStep(protocol.CheckoutStepEnvInject, "", protocol.CheckoutStepCompleted, fmt.Sprintf("%d variables", len(vars)), "", "")
		return nil
	case sandbox.StepHarnessConfig:
		rep.cloudStep(protocol.CheckoutStepHarnessConfig, "Configure harness", protocol.CheckoutStepRunning, "Checking "+harnessLabel(in.thread.Harness), "", "Checking "+harnessLabel(in.thread.Harness))
		t0 := time.Now()
		detail := "skills · instructions"
		if in.isSide {
			detail = "read-only"
		}
		if svc, _ := c.cloudService(); svc != nil {
			res, herr := svc.EnsureHarness(ctx, cl.started, string(in.thread.Harness))
			in.res.addSpan("cloud.harness_install", t0, herr, map[string]any{"harness": string(in.thread.Harness), "installed": res.Installed})
			if herr != nil {
				line := harnessMissingLine(in.thread.Harness)
				rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepError, harnessMissingDetail(herr), "", "")
				return &cloudHarnessError{line: line, err: herr}
			}
			if res.Installed {
				detail = res.Binary + " installed · " + detail
			} else if res.Binary != "" {
				detail = res.Binary + " · " + detail
			}
		}
		if !in.isSide {
			_, idErr := refreshMachineGitIdentity(ctx, cl.exec, *owner)
			in.res.addSpan("cloud.git_identity", t0, idErr, nil)
		}
		actingUser := TurnActingUser(*in.thread, in.l.input.UserID)
		if !in.isSide || !cl.reused || c.personalSkillsUserForThread(ctx, *owner, actingUser) == "" {
			rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepRunning, "Syncing skills", "", "Syncing skills")
			if serr := c.syncSkillsToMachine(ctx, cl.exec, *owner, actingUser); serr != nil {
				rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepError, "couldn't sync skills", "", "")
				return serr
			}
		}
		rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepCompleted, detail, "", "")
		return nil
	case sandbox.StepRefresh:
		// Setup runs once per checkout: on a fresh sandbox (from the template, or a snapshot whose inputs changed), after a
		// clone, and in a new worktree. One that was cut off runs again.
		work := firstNonEmptyStr(in.worktree, in.repoPath)
		pending := in.repoPath != "" && !in.folderMode && isSetupPending(ctx, cl.exec, work)
		switch {
		case in.repoPath == "":
			return skip(protocol.CheckoutStepRefresh, "Refresh", "no code")
		case cl.reused && !in.freshCheckout && !pending:
			return skip(protocol.CheckoutStepRefresh, "Refresh", "the sandbox is already set up")
		case cl.started.Resumed && !in.freshCheckout && !pending:
			return skip(protocol.CheckoutStepRefresh, "Refresh", "resumed sandbox keeps its setup")
		}
		checkout := "" // a copied folder is no repository, whatever address its project has now
		if !in.folderMode {
			checkout = proj.RepoURL
		}
		repoEnv := c.projectEnvRepo(ctx, proj, checkout)
		if repoEnv == nil && in.folderMode {
			return skip(protocol.CheckoutStepRefresh, "Run setup", "setup scripts belong to a repository, and this is a copied folder")
		}
		snap := ic.Snapshot
		if in.worktree != "" { // nothing is installed in a worktree
			snap = nil
		}
		err := c.cloudRefresh(ctx, cl, work, snap, repoEnv, in.gitImported)
		if pending && ctx.Err() == nil {
			setupIsDone(ctx, cl.exec, work)
		}
		return err
	case sandbox.StepStartup:
		// Startup entries run when processes don't exist yet: a fresh sandbox, a resume that
		// lost them with its memory (the agent is gone then too), or a fallback injection that just checked
		// out the repo. An agent that was only slow to come back leaves them running (TON-488).
		programsGone := cl.started.RestartedAgent && cl.started.MemoryLost || cl.started.CommandsStopped
		if (cl.reused && !in.freshCheckout) || (cl.started.Resumed && !programsGone && !in.freshCheckout) {
			return skip(protocol.CheckoutStepStartup, "Startup", "processes are still running")
		}
		return c.cloudStartup(ctx, cl)
	}
	return nil
}

// cloudStepPercentReporter returns an OnProgress callback that updates a running setup step's percentage.
func cloudStepPercentReporter(rep *checkoutReporter, stepID string) func(int) {
	return func(pct int) {
		rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
			for i := range st.Steps {
				if st.Steps[i].ID == stepID && st.Steps[i].Status == protocol.CheckoutStepRunning {
					v := pct
					st.Steps[i].Percent = &v
				}
			}
		})
	}
}

// cleanCloudInjectError strips internal sandbox.InjectStep prefixes ("git_fetch: ", "git_checkout: ",
// etc.) so user-visible setup error headlines show the real message rather than an internal slug.
func cleanCloudInjectError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	for _, step := range sandbox.InjectionOrder {
		prefix := string(step) + ": "
		if strings.HasPrefix(msg, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(msg, prefix))
		}
	}
	return msg
}

// cloudNoCode says why a sandbox gets no project code: skip is the Setup block reason, brief the
// one line the agent is told. Both "" when there is code to fetch.
type cloudNoCode struct{ skip, brief string }

// cloudNoCodeReason explains a sandbox without code (TON-209: a folder project with no git
// remote used to skip the step silently, and the agent guessed): no project, an empty project,
// or a project whose code is only on a device.
func (c *Coordinator) cloudNoCodeReason(ctx context.Context, proj *protocol.Project, thread *protocol.Thread) cloudNoCode {
	if proj == nil {
		return cloudNoCode{skip: "the thread has no project",
			brief: "This thread has no project, so /workspace starts empty. Work there, or ask the user which repository to clone."}
	}
	if strings.TrimSpace(proj.RepoURL) != "" {
		return cloudNoCode{}
	}
	name := strings.TrimSpace(proj.Name)
	if name == "" {
		name = "This project"
	}
	device := c.projectDeviceName(ctx, *proj, thread)
	if device == "" {
		return cloudNoCode{skip: name + " has no git remote and no folder",
			brief: name + " is an empty project (no git remote, no folder), so /workspace starts empty. Create files there; tell the user to add a git remote to keep the work."}
	}
	return cloudNoCode{skip: name + " has no git remote (its folder is on " + device + ")",
		brief: name + " has no git remote; its code is only on " + device + " (" + strings.TrimSpace(proj.Cwd) + "), so /workspace has none of it. Don't guess what the project is: tell the user, and suggest Continue on " + device + " or adding a git remote."}
}

// projectDeviceName is the name of the device a folder project lives on ("" = none known).
func (c *Coordinator) projectDeviceName(ctx context.Context, proj protocol.Project, thread *protocol.Thread) string {
	if strings.TrimSpace(proj.Cwd) == "" && len(proj.Folders) == 0 {
		return ""
	}
	if id := strings.TrimSpace(proj.TargetID); id != "" {
		if t, err := c.store.GetTarget(ctx, id); err == nil && strings.TrimSpace(t.Name) != "" {
			return strings.TrimSpace(t.Name)
		}
	}
	if strings.TrimSpace(proj.Cwd) == "" {
		return ""
	}
	return "your device"
}

// harnessMissingLine is the one muted line a turn shows when its harness CLI can't run in the
// sandbox.
func harnessMissingLine(h protocol.HarnessID) string {
	return harnessLabel(h) + " isn't available in this cloud sandbox"
}

// harnessMissingDetail is the step detail (the install's last line, sanitized & bounded, never a raw secret) (M10).
func harnessMissingDetail(err error) string {
	msg := strings.TrimSpace(err.Error())
	if i := strings.LastIndex(msg, ": "); i >= 0 && i+2 < len(msg) {
		msg = msg[i+2:]
	}
	return "couldn't install: " + sanitizeSetupDetail(msg)
}

// projectVariables is the project's environment variables, from its environment spec. A project
// without one has none; any other error means that they are unknown.
func (c *Coordinator) projectVariables(ctx context.Context, proj *protocol.Project) (map[string]string, error) {
	es, ok := c.store.(CloudEnvironmentStore)
	if proj == nil || !ok {
		return nil, nil
	}
	env, err := es.GetEnvironmentByProject(ctx, proj.ID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(env.Spec.EnvVars))
	for k, v := range env.Spec.EnvVars {
		if validEnvName(k) {
			out[k] = v
		}
	}
	return out, nil
}

func validEnvName(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		if r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// CloudEnvFile is where injected project variables live inside a sandbox (outside every repo,
// 0600, sourced by login and interactive shells). Scrubbed before every snapshot.
const CloudEnvFile = "/home/user/.ton618/env"

// writeCloudEnvFile writes vars to CloudEnvFile; the values travel on stdin, never argv.
func writeCloudEnvFile(ctx context.Context, tgt target.ExecutionTarget, vars map[string]string) error {
	var b strings.Builder
	for k, v := range vars {
		b.WriteString("export " + k + "=" + target.ShellQuote(v) + "\n")
	}
	script := `set -eu
f="$HOME/.ton618/env"
mkdir -p "$HOME/.ton618" && chmod 700 "$HOME/.ton618"
umask 077
cat > "$f.tmp" && mv "$f.tmp" "$f" && chmod 600 "$f"
for rc in "$HOME/.bashrc" "$HOME/.profile"; do
  grep -qs 'ton618/env' "$rc" || printf '\n[ -f "$HOME/.ton618/env" ] && . "$HOME/.ton618/env"\n' >> "$rc"
done`
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Stdin: []byte(b.String()), Timeout: 30 * time.Second})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("exit %d", res.ExitCode)
	}
	return nil
}

// cloudRefresh runs the setup of the checkout's entry (nil = it has none): initialize on a fresh
// clone (from the template), refresh only when the setup inputs differ from the snapshot's. changed: local work was brought along.
func (c *Coordinator) cloudRefresh(ctx context.Context, cl *cloudLaunch, cwd string, snap *db.CloudSnapshotRow, repoEnv *machines.EnvironmentRepo, changed bool) error {
	rep := cl.rep
	skip := func(label, reason string) error {
		rep.cloudStep(protocol.CheckoutStepRefresh, label, protocol.CheckoutStepSkipped, "skipped: "+reason, "", "")
		return nil
	}
	if repoEnv == nil {
		return skip("Run setup", "no setup script")
	}
	script, timeout := setupScript(repoEnv, snap != nil)
	label := "Run setup"
	if snap != nil {
		label = "Run refresh"
		if _, locks, ok := lockfilesAt(ctx, cl.exec, cwd, "HEAD"); ok && !changed && cl.repo.InputsHash != nil {
			if cur := cl.repo.InputsHash(locks); cur != "" && cur == snap.InputsHash {
				return skip("Refresh", "inputs unchanged")
			}
		}
	}
	if script == "" {
		if snap != nil {
			return skip("Refresh", "no refresh script")
		}
		return skip("Run setup", "no setup script")
	}
	// M10: never publish raw setup scripts or raw stdout/stderr into shared live/persisted status
	// events — use fixed step labels and safe failure categories.
	rep.cloudStep(protocol.CheckoutStepRefresh, label, protocol.CheckoutStepRunning, "", "", label)
	res, err := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: `[ -f "$HOME/.ton618/env" ] && . "$HOME/.ton618/env"; ` + script, Shell: true, Cwd: cwd, Timeout: timeout})
	switch {
	case err != nil:
		safe := safeSyncStepError("setup script failed", err)
		rep.cloudStep(protocol.CheckoutStepRefresh, "", protocol.CheckoutStepError, safe, "", "")
		return errors.New(safe)
	case res.ExitCode != 0:
		detail := fmt.Sprintf("setup script failed (exit %d)", res.ExitCode)
		rep.cloudStep(protocol.CheckoutStepRefresh, "", protocol.CheckoutStepError, detail, "", "")
		return errors.New(detail)
	}
	rep.cloudStep(protocol.CheckoutStepRefresh, "", protocol.CheckoutStepCompleted, "", "", "")
	return nil
}

// phaseTimeout is what the environment says in seconds, else def.
// setupScript is what sets a checkout up, and how long it may take. One from a snapshot runs refresh, or initialize when there is
// none, with the time that initialize has.
func setupScript(e *machines.EnvironmentRepo, fromSnapshot bool) (string, time.Duration) {
	const most = 15 * time.Minute
	if refresh := strings.TrimSpace(e.Scripts.Refresh); fromSnapshot && refresh != "" {
		return refresh, phaseTimeout(e.Timeouts.Refresh, most)
	}
	return strings.TrimSpace(e.Scripts.Initialize), phaseTimeout(e.Timeouts.Initialize, most)
}

func phaseTimeout(seconds int, def time.Duration) time.Duration {
	if seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return def
}

// cloudStartup launches the environment's startup entries in the background.
func (c *Coordinator) cloudStartup(ctx context.Context, cl *cloudLaunch) error {
	spec := c.projectEnvSpec(ctx, cl.project)
	started := 0
	if spec != nil {
		for _, t := range spec.Startup {
			if strings.TrimSpace(t.Name) != "" && strings.TrimSpace(t.Command) != "" {
				started++
			}
		}
	}
	if started == 0 {
		cl.rep.cloudStep(protocol.CheckoutStepStartup, "Startup", protocol.CheckoutStepSkipped, "skipped: no startup entries", "", "")
		return nil
	}
	for _, t := range spec.Startup {
		name := strings.TrimSpace(t.Name)
		if name == "" || strings.TrimSpace(t.Command) == "" {
			continue
		}
		id := protocol.CheckoutStepStartup + ":" + name
		// M10: keep raw startup command text out of shared status events and persisted turn steps.
		cl.rep.cloudStep(id, "Start "+name, protocol.CheckoutStepRunning, "", "", "Starting "+name)
		launch := fmt.Sprintf(`mkdir -p /workspace/.ton618/logs; cd %s 2>/dev/null || cd /workspace; [ -f "$HOME/.ton618/env" ] && . "$HOME/.ton618/env"; setsid nohup bash -c %s > /workspace/.ton618/logs/%s.log 2>&1 < /dev/null & echo started`,
			target.ShellQuote(firstNonEmptyStr(strings.TrimSpace(t.Cwd), "/workspace")), target.ShellQuote(t.Command), target.ShellQuote(safePathSegment(name)))
		res, err := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: launch, Shell: true, Timeout: 30 * time.Second})
		if err != nil || res.ExitCode != 0 {
			cl.rep.cloudStep(id, "", protocol.CheckoutStepError, "couldn't start", "", "")
			continue
		}
		cl.rep.cloudStep(id, "", protocol.CheckoutStepCompleted, "", "", "")
	}
	return nil
}

func scriptHead(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i]) + " …"
	}
	return s
}

func lastLines(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
