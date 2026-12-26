package protocol

// BranchList represents git branches discovered on a target repository or GitHub repo.
type BranchList struct {
	Current       string   `json:"current"`
	DefaultBranch string   `json:"defaultBranch,omitempty"`
	Branches      []string `json:"branches"`
	// RemoteBranches lists origin/* branches without a local branch of the same name (short names).
	RemoteBranches []string `json:"remoteBranches,omitempty"`
}

// WorktreeInfo is one entry of `git worktree list --porcelain` on a target.
type WorktreeInfo struct {
	Path         string `json:"path"`
	Head         string `json:"head,omitempty"`
	Branch       string `json:"branch,omitempty"` // short name ("feat/x"); empty when detached or bare
	Detached     bool   `json:"detached,omitempty"`
	Bare         bool   `json:"bare,omitempty"`
	Locked       bool   `json:"locked,omitempty"`
	LockedReason string `json:"lockedReason,omitempty"`
	Prunable     bool   `json:"prunable,omitempty"`
	IsMain       bool   `json:"isMain,omitempty"` // the primary checkout (first porcelain record)
}

// WorktreeList is the worktree set of the repository containing a cwd.
// IsRepo is false for plain folders, which have no branches or worktrees.
type WorktreeList struct {
	IsRepo       bool           `json:"isRepo"`
	MainWorktree string         `json:"mainWorktree,omitempty"`
	Worktrees    []WorktreeInfo `json:"worktrees"`
}

// GitHeadInfo describes where a cwd sits in git: which repository, which checkout, which branch.
type GitHeadInfo struct {
	Cwd          string `json:"cwd"`
	IsRepo       bool   `json:"isRepo"`
	RepoRoot     string `json:"repoRoot,omitempty"`     // primary checkout of the repository
	WorktreeRoot string `json:"worktreeRoot,omitempty"` // top level of the checkout that contains cwd
	CommonDir    string `json:"commonDir,omitempty"`
	GitDir       string `json:"gitDir,omitempty"`
	Prefix       string `json:"prefix,omitempty"` // cwd relative to WorktreeRoot ("" at the top level)
	Branch       string `json:"branch,omitempty"` // empty when detached
	Head         string `json:"head,omitempty"`   // commit sha; empty on an unborn branch
	Detached     bool   `json:"detached,omitempty"`
	IsWorktree   bool   `json:"isWorktree,omitempty"` // cwd is inside a linked worktree, not the primary checkout
}

// GitStatusSummary is a cheap working-tree summary (no diffs).
type GitStatusSummary struct {
	Branch    string `json:"branch,omitempty"`
	Upstream  string `json:"upstream,omitempty"`
	Ahead     int    `json:"ahead,omitempty"`
	Behind    int    `json:"behind,omitempty"`
	Dirty     bool   `json:"dirty"`
	Files     int    `json:"files"`
	Staged    int    `json:"staged"`
	Untracked int    `json:"untracked"`
}

// ThreadGitInfo is a thread's effective working directory plus its live git state.
type ThreadGitInfo struct {
	ThreadID     string            `json:"threadId"`
	TargetID     string            `json:"targetId"`
	ProjectID    string            `json:"projectId,omitempty"`
	Cwd          string            `json:"cwd"`
	WorktreePath string            `json:"worktreePath,omitempty"`
	EffectiveCwd string            `json:"effectiveCwd"`
	Branch       string            `json:"branch,omitempty"` // persisted thread branch
	Head         *GitHeadInfo      `json:"head,omitempty"`
	Status       *GitStatusSummary `json:"status,omitempty"`
}

// ThreadWorktreeResult is returned after re-pointing a thread to a branch or worktree.
type ThreadWorktreeResult struct {
	Thread   Thread        `json:"thread"`
	Mode     string        `json:"mode"` // "worktree" | "checkout"
	Worktree *WorktreeInfo `json:"worktree,omitempty"`
	Head     *GitHeadInfo  `json:"head,omitempty"`
	Created  bool          `json:"created,omitempty"` // a new branch or worktree was created
}

// GitHubRepo represents a GitHub repository discovered via the `gh` CLI.
type GitHubRepo struct {
	NameWithOwner string `json:"nameWithOwner"`
	FullName      string `json:"fullName,omitempty"`
	Name          string `json:"name"`
	Owner         string `json:"owner"`
	Description   string `json:"description,omitempty"`
	DefaultBranch string `json:"defaultBranch"`
	IsPrivate     bool   `json:"isPrivate"`
	Private       bool   `json:"private"`
	URL           string `json:"url"`
	CloneURL      string `json:"cloneUrl,omitempty"`
	HTMLURL       string `json:"htmlUrl,omitempty"`
	SSHURL        string `json:"sshUrl,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
}

// GitHubStatus reports whether `gh` CLI is installed and authenticated.
type GitHubStatus struct {
	Available     bool   `json:"available"`
	Installed     bool   `json:"installed"`
	Authenticated bool   `json:"authenticated"`
	Login         string `json:"login,omitempty"`
	Username      string `json:"username,omitempty"`
	// Source is "app" when repositories come from the workspace's GitHub App installations,
	// empty for the node's gh CLI.
	Source string `json:"source,omitempty"`
	Error  string `json:"error,omitempty"`
}

// PullRequestState is the normalized lifecycle state of a GitHub Pull Request.
type PullRequestState string

const (
	PullRequestOpen   PullRequestState = "open"
	PullRequestDraft  PullRequestState = "draft"
	PullRequestMerged PullRequestState = "merged"
	PullRequestClosed PullRequestState = "closed"
)

// PullRequestInfo describes a GitHub Pull Request or GitLab Merge Request associated with a repo or branch.
type PullRequestInfo struct {
	Number         int              `json:"number"`
	Repo           string           `json:"repo,omitempty"`
	FullRepo       string           `json:"fullRepo,omitempty"`
	HostKind       string           `json:"hostKind,omitempty"` // github | gitlab
	Host           string           `json:"host,omitempty"`     // e.g. github.com, gitlab.com, git.example.com
	Kind           string           `json:"kind,omitempty"`     // pr | mr
	Title          string           `json:"title,omitempty"`
	URL            string           `json:"url"`
	State          PullRequestState `json:"state"`
	IsDraft        bool             `json:"isDraft,omitempty"`
	HeadBranch     string           `json:"headBranch,omitempty"`
	BaseBranch     string           `json:"baseBranch,omitempty"`
	ReviewDecision string           `json:"reviewDecision,omitempty"`
	Additions      int              `json:"additions,omitempty"`
	Deletions      int              `json:"deletions,omitempty"`
	UpdatedAt      string           `json:"updatedAt,omitempty"`
	// MergedAt / ClosedAt (RFC 3339) when the PR was merged or closed; the Overview shows
	// merged and closed PRs only for 24 h.
	MergedAt          string   `json:"mergedAt,omitempty"`
	ClosedAt          string   `json:"closedAt,omitempty"`
	StackID           string   `json:"stackId,omitempty"`
	StackPosition     int      `json:"stackPosition,omitempty"`
	StackSize         int      `json:"stackSize,omitempty"`
	StackParentNumber int      `json:"stackParentNumber,omitempty"`
	ChecksState       string   `json:"checksState,omitempty"`
	MatchedThreadIDs  []string `json:"matchedThreadIds,omitempty"`
	// MatchedIssueCodes lists the bot issues this PR is linked to (bot PR scoping).
	MatchedIssueCodes []string `json:"matchedIssueCodes,omitempty"`
}

// ProjectPullRequestsResponse lists recent GitHub Pull Requests for a project repository.
type ProjectPullRequestsResponse struct {
	ProjectID    string            `json:"projectId"`
	Repo         string            `json:"repo,omitempty"`
	PullRequests []PullRequestInfo `json:"pullRequests"`
	// Missing: repositories whose Git host gave no answer in time. Nobody knows what is there.
	Missing []string `json:"missing,omitempty"`
}

// ThreadPullRequestsResponse returns the PR matching a thread's branch plus recent repo PRs.
type ThreadPullRequestsResponse struct {
	ThreadID     string            `json:"threadId"`
	Branch       string            `json:"branch,omitempty"`
	Repo         string            `json:"repo,omitempty"`
	BranchPR     *PullRequestInfo  `json:"branchPr,omitempty"`
	PullRequests []PullRequestInfo `json:"pullRequests"`
	// Missing: repositories whose Git host gave no answer in time. Nobody knows what is there.
	Missing []string `json:"missing,omitempty"`
}

// GitFileStatus matches @ton618/core/protocol GitFileStatus.
type GitFileStatus string

const (
	GitFileAdded      GitFileStatus = "added"
	GitFileModified   GitFileStatus = "modified"
	GitFileDeleted    GitFileStatus = "deleted"
	GitFileRenamed    GitFileStatus = "renamed"
	GitFileUntracked  GitFileStatus = "untracked"
	GitFileConflicted GitFileStatus = "conflicted"
)

// GitFileChange matches @ton618/core/protocol GitFileChange.
type GitFileChange struct {
	Path      string        `json:"path"`
	OldPath   string        `json:"oldPath,omitempty"`
	Status    GitFileStatus `json:"status"`
	Staged    bool          `json:"staged"`
	Additions *int          `json:"additions,omitempty"`
	Deletions *int          `json:"deletions,omitempty"`
}

// GitStatusAndDiff matches @ton618/core/protocol GitStatusAndDiff.
type GitStatusAndDiff struct {
	IsRepo         bool              `json:"isRepo"`
	Root           string            `json:"root,omitempty"`
	Branch         string            `json:"branch,omitempty"`
	Upstream       string            `json:"upstream,omitempty"`
	Ahead          int               `json:"ahead,omitempty"`
	Behind         int               `json:"behind,omitempty"`
	Dirty          bool              `json:"dirty"`
	Files          []GitFileChange   `json:"files"`
	Diffs          []DiffFileSummary `json:"diffs"`
	TotalAdditions int               `json:"totalAdditions"`
	TotalDeletions int               `json:"totalDeletions"`
}
