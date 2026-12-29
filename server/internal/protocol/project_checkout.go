package protocol

import (
	"regexp"
	"strings"
)

// MachineWorkspaceRoot is where cloud machines keep project checkouts.
const MachineWorkspaceRoot = "/workspace"

var checkoutSlugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// checkoutSlug turns raw into a directory name: kept as is when already a valid slug,
// otherwise lowercased with spaces and slashes as dashes ("" when nothing usable is left).
func checkoutSlug(raw string) string {
	s := strings.TrimSpace(raw)
	if checkoutSlugRe.MatchString(s) {
		return s
	}
	var out strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			out.WriteRune(r)
		} else if r == ' ' || r == '/' {
			out.WriteByte('-')
		}
		if out.Len() >= 64 {
			break
		}
	}
	res := strings.Trim(out.String(), "-._")
	if !checkoutSlugRe.MatchString(res) {
		return ""
	}
	return res
}

// repoNameFromURL is the last path segment of a git URL without ".git".
func repoNameFromURL(repoURL string) string {
	s := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(repoURL), "/"), ".git")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// MachineCheckoutName is the directory a project is checked out to on a cloud machine
// (under MachineWorkspaceRoot): the project name, else its repo name, else its id.
func MachineCheckoutName(p Project) string {
	if n := checkoutSlug(p.Name); n != "" {
		return n
	}
	if repo := strings.TrimSpace(p.RepoURL); repo != "" {
		if n := checkoutSlug(repoNameFromURL(repo)); n != "" {
			return n
		}
	}
	if n := checkoutSlug(p.ID); n != "" {
		return n
	}
	return "project"
}

// MachineCheckoutPathFor is the absolute checkout path of p on a cloud machine.
func MachineCheckoutPathFor(p Project) string {
	return MachineWorkspaceRoot + "/" + MachineCheckoutName(p)
}

// WorkbenchRoot is where ton618 clones project repositories on the user's own devices (paired
// desktops, SSH devboxes, the embedded local node). "~" is expanded on the device, never on the
// server. Thread worktrees stay under ~/.ton618/worktrees.
const WorkbenchRoot = "~/.ton618/workbench"

// WorkbenchCheckoutRel is a project's directory under WorkbenchRoot: "<owner>/<repo>" from its
// git remote (github.com/acme/web → acme/web), else the sanitized project name.
func WorkbenchCheckoutRel(p Project) string {
	if owner, repo := RepoOwnerAndName(p.RepoURL); owner != "" && repo != "" {
		o, r := checkoutSlug(owner), checkoutSlug(repo)
		if o != "" && r != "" {
			return o + "/" + r
		}
	}
	return MachineCheckoutName(p)
}

// WorkbenchCheckoutPath is the default device checkout of p ("~/.ton618/workbench/acme/web").
func WorkbenchCheckoutPath(p Project) string {
	return WorkbenchRoot + "/" + WorkbenchCheckoutRel(p)
}

// WorkbenchPathForRepo is WorkbenchCheckoutPath for a repository URL alone (Add project).
func WorkbenchPathForRepo(repoURL, fallbackName string) string {
	return WorkbenchCheckoutPath(Project{Name: fallbackName, RepoURL: repoURL})
}

// RepoFullPath returns the full hosted repository path without leading "/" or ".git",
// preserving nested subgroups (e.g. "group/subgroup/repo" for GitLab). Local paths and file://
// URLs return "".
func RepoFullPath(repoURL string) string {
	s := strings.TrimSpace(repoURL)
	if s == "" {
		return ""
	}
	var p string
	switch {
	case strings.Contains(s, "://"):
		rest := s[strings.Index(s, "://")+3:]
		if strings.HasPrefix(strings.ToLower(s), "file://") {
			return ""
		}
		slash := strings.Index(rest, "/")
		if slash <= 0 {
			return ""
		}
		p = rest[slash+1:]
	default:
		i := strings.Index(s, ":")
		if i <= 0 || strings.Contains(s[:i], "/") {
			return ""
		}
		p = s[i+1:]
	}
	if q := strings.IndexAny(p, "?#"); q >= 0 {
		p = p[:q]
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return ""
		}
	}
	return strings.Join(parts, "/")
}

// RepoOwnerAndName splits a hosted git remote (https, ssh://, scp-like git@host:owner/repo) into
// its last two path segments. Local paths and file:// URLs have no owner ("", "").
func RepoOwnerAndName(repoURL string) (string, string) {
	s := strings.TrimSpace(repoURL)
	if s == "" {
		return "", ""
	}
	var path string
	switch {
	case strings.Contains(s, "://"):
		rest := s[strings.Index(s, "://")+3:]
		if strings.HasPrefix(strings.ToLower(s), "file://") {
			return "", ""
		}
		slash := strings.Index(rest, "/")
		if slash <= 0 {
			return "", ""
		}
		path = rest[slash+1:]
	default:
		// scp-like: [user@]host:path (a local path has no colon before its first slash).
		i := strings.Index(s, ":")
		if i <= 0 || strings.Contains(s[:i], "/") {
			return "", ""
		}
		path = s[i+1:]
	}
	if q := strings.IndexAny(path, "?#"); q >= 0 {
		path = path[:q]
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		return "", ""
	}
	owner, repo := parts[len(parts)-2], parts[len(parts)-1]
	if owner == "" || repo == "" || owner == "." || owner == ".." || repo == "." || repo == ".." {
		return "", ""
	}
	return owner, repo
}

// RepoDisplayName is how a project's repository is named in status copy: "acme/web", else the
// project name.
func RepoDisplayName(p Project) string {
	if owner, repo := RepoOwnerAndName(p.RepoURL); owner != "" && repo != "" {
		return owner + "/" + repo
	}
	if n := strings.TrimSpace(p.Name); n != "" {
		return n
	}
	return repoNameFromURL(p.RepoURL)
}

// Checkout phases a thread shows while its project's repository isn't ready on its target.
const (
	CheckoutPhaseCloning   = "cloning"
	CheckoutPhasePreparing = "preparing"
	CheckoutPhaseReady     = "ready"
	CheckoutPhaseError     = "error"
)

// Fix actions for a failed checkout (one per error; the UI renders one button).
const (
	CheckoutFixRetry         = "retry"
	CheckoutFixConnectGitHub = "connect_github"
	CheckoutFixInstallApp    = "install_github_app"
	CheckoutFixRepoAccess    = "add_repo_access"
	CheckoutFixUseCloud      = "use_cloud"
	// CheckoutFixAddMachine: the project isn't on the thread's device; connect its folder there.
	CheckoutFixAddMachine = "add_machine"
	// CheckoutFixConnectHost: connect the account of another Git host. FixButton says where.
	CheckoutFixConnectHost = "connect_host"
	// CheckoutFixGitAddress: the project has no Git address, so a cloud thread has nothing to clone (TON-372).
	CheckoutFixGitAddress = "set_git_address"
)

// What a person may leave out to start a stopped cloud thread anyway (TON-372).
const (
	CheckoutWithoutCode      = "code"
	CheckoutWithoutLocalWork = "local_work"
)

// FixButton is what the button of a fix shows, and the page of the app that it opens. Empty: what the fix always shows.
type FixButton struct {
	Label string `json:"label,omitempty"`
	Page  string `json:"page,omitempty"`
}

// CheckoutStepStatus is the lifecycle state of one initialization step inside ThreadCheckoutStatus.
const (
	CheckoutStepPending   = "pending"
	CheckoutStepRunning   = "running"
	CheckoutStepCompleted = "completed"
	CheckoutStepError     = "error"
	// CheckoutStepSkipped: the step had nothing to do this time; Detail says why ("skipped: …").
	// Every injection step is listed on every start, never dropped silently (TON-209).
	CheckoutStepSkipped = "skipped"
)

// CheckoutStep is one structured initialization step (e.g. boot sandbox, clone repo, create
// worktree, run setup.json). Future sandbox steps append to ThreadCheckoutStatus.Steps without
// changing the transcript UI.
type CheckoutStep struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
	Percent     *int   `json:"percent,omitempty"`
	Command     string `json:"command,omitempty"`
	Output      string `json:"output,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	CompletedAt string `json:"completedAt,omitempty"`
	DurationMS  int64  `json:"durationMs,omitempty"`
}

// ThreadCheckoutStatus is the last known state of a thread's project checkout on its target
// (cloning → preparing → ready | error). Stored on the thread so a reload shows it, and pushed
// live as "thread.checkout" workspace events.
type ThreadCheckoutStatus struct {
	Phase      string `json:"phase"`
	Repo       string `json:"repo,omitempty"`
	TargetID   string `json:"targetId,omitempty"`
	TargetName string `json:"targetName,omitempty"`
	// Step is the current sub-step ("Receiving objects", "Creating worktree", ...).
	Step string `json:"step,omitempty"`
	// Percent is git's own progress (0-100), when it reports any.
	Percent *int   `json:"percent,omitempty"`
	Path    string `json:"path,omitempty"`
	Error   string `json:"error,omitempty"`
	Fix     string `json:"fix,omitempty"`
	// FixUserID: whose Git account Fix is about (TON-371). Only that person can connect it;
	// everybody else reads who has to, and gets Retry.
	FixUserID string     `json:"fixUserId,omitempty"`
	FixButton *FixButton `json:"fixButton,omitempty"` // nil = what Fix always shows
	// Without: the thread can start anyway when a person leaves this out (CheckoutWithout…). "" = it can't.
	Without string `json:"without,omitempty"`
	// WithoutUserID: the only person who may decide that (TON-545). "" = whoever may write in the thread.
	WithoutUserID string         `json:"withoutUserId,omitempty"`
	StartedAt     string         `json:"startedAt,omitempty"`
	UpdatedAt     string         `json:"updatedAt,omitempty"`
	ElapsedMS     int64          `json:"elapsedMs,omitempty"`
	Steps         []CheckoutStep `json:"steps,omitempty"`
	// Continued: the checkout failed but the turn ran anyway without it (a captain runs in its
	// home; TON-140), so the error is a note on that turn, not a turn that never started.
	Continued bool `json:"continued,omitempty"`
	// Sandbox (cloud threads, TON-203): which sandbox the steps ran in. Steps then start with
	// sandbox_request, sandbox_start | sandbox_resume, optionally agent_restart.
	Sandbox *CheckoutSandboxInfo `json:"sandbox,omitempty"`
	// Place is set while a cloud turn waits because a limit of what runs at once is reached (TON-424).
	Place *CheckoutPlace `json:"place,omitempty"`
}

// CheckoutPlace is what a waiting cloud turn waits for. Of a service, only that it is busy: its numbers are the operator's.
type CheckoutPlace struct {
	Scope string `json:"scope"` // person | workspace (the memory of its plan) | service | credits
	// Ahead is how many came earlier and wait for the same.
	Ahead *int       `json:"ahead,omitempty"`
	Pause *WorkPause `json:"pause,omitempty"` // of credits
	Unit  string     `json:"unit"`            // memory (the MB fields) | count (Used of Limit sandboxes run)
	// UsedMB is what runs now, NeedMB what this thread wants.
	UsedMB  int    `json:"usedMb,omitempty"`
	LimitMB int    `json:"limitMb,omitempty"`
	NeedMB  int    `json:"needMb,omitempty"`
	Used    int    `json:"used,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Until   string `json:"until,omitempty"` // the turn gives up then. "": it waits until there is room or a person stops it
}

// CheckoutSandboxInfo is the persisted sandbox part of a cloud thread's Setup environment
// block, so the settled line reads right after a reload too.
type CheckoutSandboxInfo struct {
	SandboxID   string `json:"sandboxId"`
	RequestID   string `json:"requestId"`
	StartedFrom string `json:"startedFrom,omitempty"` // snapshot | template
	Resumed     bool   `json:"resumed,omitempty"`
	// SnapshotBuilding: no snapshot for this repo yet; one is building in the background.
	SnapshotBuilding bool `json:"snapshotBuilding,omitempty"`
	// SnapshotUnavailable: the snapshot was missing (evicted) or broken; set up from scratch.
	SnapshotUnavailable bool `json:"snapshotUnavailable,omitempty"`
	// SnapshotBranch / SnapshotCommit: the snapshot a sandbox started from ("main @ a1b2c3d").
	SnapshotBranch string `json:"snapshotBranch,omitempty"`
	SnapshotCommit string `json:"snapshotCommit,omitempty"`
	// SnapshotName / SnapshotBytes / SnapshotAt: the restored snapshot ("ton618-acme-web-1a2b3c:main",
	// its size and when it was taken), for "Restored snapshot … · a1b2c3d · 1.2 GB · 2d old".
	SnapshotName  string `json:"snapshotName,omitempty"`
	SnapshotBytes int64  `json:"snapshotBytes,omitempty"`
	SnapshotAt    string `json:"snapshotAt,omitempty"`
	// SnapshotBuildID / SnapshotBuildBranch / ProjectID: the snapshot this start queued in the
	// background, for "Building a snapshot for main in the background · View" (TON-209).
	SnapshotBuildID     string `json:"snapshotBuildId,omitempty"`
	SnapshotBuildBranch string `json:"snapshotBuildBranch,omitempty"`
	ProjectID           string `json:"projectId,omitempty"`
	// NoCode: the sandbox has no project code (no project, no git remote, or an empty project);
	// NoCodeReason is the one-line why the Setup block and the agent brief both say.
	NoCode       bool   `json:"noCode,omitempty"`
	NoCodeReason string `json:"noCodeReason,omitempty"`
	// GetCode (TON-545): a person started it without the code, and it can still be had. CodeWanted: it comes with the next turn.
	// EarlierFiles is the folder with files from before the code came.
	GetCode      bool   `json:"getCode,omitempty"`
	CodeWanted   bool   `json:"codeWanted,omitempty"`
	EarlierFiles string `json:"earlierFiles,omitempty"`
	// SharedWithCode / SharedAttached (TON-217): a side thread shares its parent thread's
	// sandbox. SharedWithCode is the parent's code ("TH-7"); SharedAttached is true when the
	// parent's sandbox was already running and the side turn attached directly without setup.
	SharedWithCode string `json:"sharedWithCode,omitempty"`
	SharedAttached bool   `json:"sharedAttached,omitempty"`
	ProviderLabel  string `json:"providerLabel,omitempty"`
	ServiceName    string `json:"serviceName,omitempty"`
	Size           string `json:"size,omitempty"`
}

// Stable ids of the sandbox steps at the head of ThreadCheckoutStatus.Steps.
const (
	CheckoutStepSandboxRequest = "sandbox_request" // "Request sandbox"
	CheckoutStepSandboxStart   = "sandbox_start"   // "Start sandbox" (detail "E2B · default · Large" or "from snapshot · 6h old")
	CheckoutStepSandboxResume  = "sandbox_resume"  // "Resume sandbox"
	CheckoutStepSandboxReuse   = "sandbox_reuse"   // "Use running sandbox" (a later turn on the same sandbox)
	// CheckoutStepSnapshot is the snapshot line after the start: "Restore snapshot <name>"
	// (completed), "No snapshot yet" / "Snapshot unavailable (404)" (skipped, detail says what
	// happens instead).
	CheckoutStepSnapshot     = "snapshot"
	CheckoutStepAgentRestart = "agent_restart" // "Restart agent" (filesystem-only resume)
	// Injection steps (docs/cloud/CONTRACT.md "Injection"), in this order after every start:
	CheckoutStepAgentBootstrap = "agent_bootstrap"       // "Bootstrap agent" (scoped node token, sandbox-<id>)
	CheckoutStepGitFetch       = "git_fetch"             // "Fetch <repo>"
	CheckoutStepGitCheckout    = "git_checkout"          // "Switch to <branch>" (detail "new from main" when created)
	CheckoutStepFolderSync     = "folder_sync"           // "Upload folder" (non-git folder copy into /workspace/<folder>)
	CheckoutStepLocalChanges   = "local_changes"         // "Apply local changes" (git bundle overlay from device)
	CheckoutStepApplyBack      = "cloud_changes_applied" // "Cloud changes applied" (on Continue on device)
	CheckoutStepEnvInject      = "env_inject"            // "Write project secrets" (values never shown)
	CheckoutStepHarnessConfig  = "harness_config"        // "Configure harness" (detail "MCP · instructions")
	CheckoutStepRefresh        = "refresh"               // "Run refresh" (command, or detail "skipped: inputs unchanged")
	CheckoutStepStartup        = "startup"               // "Start <entry>" (one per entry: id startup:<name>)
	// CheckoutStepTonCLI is the server's `ton` CLI synced into the sandbox (TON-347), listed only
	// when there is news: "Install ton CLI" completed when (re)installed, error when the install
	// failed (the turn still runs), skipped "skipped: this server has no ton CLI bundle".
	CheckoutStepTonCLI = "ton_cli"
)

// Active reports whether the checkout is still in progress.
func (s *ThreadCheckoutStatus) Active() bool {
	return s != nil && (s.Phase == CheckoutPhaseCloning || s.Phase == CheckoutPhasePreparing)
}
