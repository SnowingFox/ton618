package protocol

// Project matches @ton618/core/protocol Project.
type Project struct {
	ID string `json:"id"`
	// SortOrder is the user-defined sidebar position (lower first). Projects never reorder
	// on thread activity; 0 means "unsorted" and falls back to creation order.
	SortOrder   int    `json:"sortOrder,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Name        string `json:"name"`
	Slug        string `json:"slug,omitempty"`
	Description string `json:"description,omitempty"`
	TargetID    string `json:"targetId"`
	Cwd         string `json:"cwd"`
	// RepoURL is the project's Git address (projects.repo_url): what a cloud sandbox clones.
	// Targets other than the project's own check it out at ProjectCheckoutPath.
	RepoURL string `json:"repoUrl,omitempty"`
	// GitCheck is set only on the answer to a request that decided RepoURL (create, PATCH).
	GitCheck *ProjectGitCheck `json:"gitCheck,omitempty"`
	// CreatedByUserID records who added the project. It gives nobody Git access.
	CreatedByUserID string `json:"createdByUserId,omitempty"`
	// OnlyUserID is the one person who sees the project (TON-369), "" = everybody in the workspace.
	OnlyUserID string `json:"onlyUserId,omitempty"`
	// Shareable: its person can show a personal project to the workspace now (TON-408). Set for them only.
	Shareable bool `json:"shareable,omitempty"`
	// NeedsComputer: the computer of this folder was removed, and its person can choose another one now (TON-577). Set for them only.
	NeedsComputer bool `json:"needsComputer,omitempty"`
	// LocalFolder: it has no address on the server's code provider (TON-534), so it is a folder on one computer. Set on every
	// read (db.DB.SetOnProvider).
	LocalFolder bool `json:"localFolder,omitempty"`
	// ComputerRemoved: the computer in TargetID was removed from ton618. Pairing it again takes that back. Set on every read.
	ComputerRemoved bool `json:"-"`
	// RunsOn is Places(), set on every read: every place that offers a computer or the cloud goes by it.
	RunsOn *ProjectPlaces `json:"runsOn,omitempty"`
	// ShareCreatorGitToken is not used any more (TON-371): Git access is always the acting
	// person's own. It stays because servers of the previous version still read the column.
	ShareCreatorGitToken bool `json:"shareCreatorGitToken,omitempty"`
	// MachineCheckoutPath is where the project is checked out on a cloud machine
	// (MachineCheckoutPathFor); set on every read so the UI uses the server's path.
	MachineCheckoutPath string    `json:"machineCheckoutPath,omitempty"`
	DefaultBranch       string    `json:"defaultBranch,omitempty"`
	DefaultHarness      HarnessID `json:"defaultHarness,omitempty"`
	DefaultModelKey     string    `json:"defaultModelKey,omitempty"`
	DefaultRouteID      string    `json:"defaultRouteId,omitempty"`
	SetupScript         string    `json:"setupScript,omitempty"`
	Instructions        string    `json:"instructions,omitempty"`
	Color               string    `json:"color,omitempty"`
	IssuePrefix         string    `json:"issuePrefix,omitempty"`
	Archived            bool      `json:"archived,omitempty"`
	CreatedAt           string    `json:"createdAt"`
	UpdatedAt           string    `json:"updatedAt"`
	// Locations are where the project lives on the caller's own machines (TON-161): its home
	// (TargetID + Cwd) first, then every recorded checkout. The server keeps only the paths;
	// the code stays on the machines. Filtered per caller (a teammate's personal device never
	// shows); nil when the response is not caller-specific.
	Locations []ProjectLocation `json:"locations,omitempty"`
	// Folders are the project's local folders in order (TON-194), at most MaxProjectFolders. The
	// first is the primary: the thread's working directory (TargetID + Cwd, Locations), the only
	// one a worktree is made for. The others are extra roots the agent may read and edit in place.
	// Filtered per caller like Locations; nil when the response is not caller-specific.
	Folders []ProjectFolder `json:"folders,omitempty"`
}

// ProjectDeletion is whether the caller may delete a project now, and how much is in it (TON-526).
type ProjectDeletion struct {
	Allowed bool `json:"allowed"`
	// Reason says why not. Then nothing is counted.
	Reason string `json:"reason,omitempty"`
	// Issues and Automations are deleted with it. Threads stay, without a project.
	Issues      int `json:"issues"`
	Automations int `json:"automations"`
}

// MaxProjectFolders is the most folders one project may have (owner 2026-12-18: 最多选10个).
const MaxProjectFolders = 10

// ProjectFolder is one local folder of a project (TON-194).
type ProjectFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Primary is the thread's working directory: its paths are the project's Locations.
	Primary bool `json:"primary"`
	// RepoURL is the repository an extra folder came from ("" for the primary: Project.RepoURL).
	RepoURL string `json:"repoUrl,omitempty"`
	// Paths are where the folder is on each of the caller's machines. A machine of the project
	// that is missing here is "Not on <machine>" for this folder.
	Paths []ProjectFolderPath `json:"paths"`
}

// ProjectFolderPath is where one project folder is on one machine.
type ProjectFolderPath struct {
	TargetID string `json:"targetId"`
	Path     string `json:"path"`
}

// ProjectLocation is one machine a project is checked out on and where (TON-161).
type ProjectLocation struct {
	TargetID string `json:"targetId"`
	Path     string `json:"path"`
	// Primary is the project's own target and path (projects.target_id / cwd).
	Primary bool `json:"primary"`
	// Legacy: a pre-workbench checkout kept in place (TON-77).
	Legacy    bool   `json:"legacy,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// ProjectCommit represents a git commit entry returned by project overview/commits endpoints.
type ProjectCommit struct {
	Hash        string `json:"hash"`
	ShortHash   string `json:"shortHash"`
	Subject     string `json:"subject"`
	AuthorName  string `json:"authorName"`
	AuthorEmail string `json:"authorEmail,omitempty"`
	AuthoredAt  string `json:"authoredAt"`
}

// ProjectOverview summarizes git state, README, recent commits, and file count for a project.
type ProjectOverview struct {
	ProjectID     string          `json:"projectId"`
	IsGitRepo     bool            `json:"isGitRepo"`
	Branch        string          `json:"branch,omitempty"`
	Dirty         bool            `json:"dirty"`
	RemoteURL     string          `json:"remoteUrl,omitempty"`
	ReadmePath    string          `json:"readmePath,omitempty"`
	ReadmeContent string          `json:"readmeContent,omitempty"`
	ReadmeExcerpt string          `json:"readmeExcerpt,omitempty"`
	Commits       []ProjectCommit `json:"commits"`
	TotalCommits  int             `json:"totalCommits,omitempty"`
	FilesCount    int             `json:"filesCount,omitempty"`
	Error         string          `json:"error,omitempty"`
}

// ProjectFileContent holds the content of a file read from a project's execution target.
type ProjectFileContent struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}
