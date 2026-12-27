package protocol

// BotSoul is a bot's SOUL.md: who it is, how it talks and what it must never do.
type BotSoul struct {
	BotID string `json:"botId"`
	// Home is the bot's home folder (absolute path on its execution target).
	Home string `json:"home"`
	Soul string `json:"soul"`
	// Starter is true while SOUL.md still holds only the starter line.
	Starter bool `json:"starter"`
}

// BotMemoryNote is one Markdown note under the bot's memory/ folder.
type BotMemoryNote struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int    `json:"size"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated,omitempty"`
}

// BotMemory is a bot's MEMORY.md plus its memory/*.md notes.
type BotMemory struct {
	BotID  string `json:"botId"`
	Home   string `json:"home"`
	Memory string `json:"memory"`
	// LineCount is how many lines MEMORY.md has; sessions load the first LineCap.
	LineCount int             `json:"lineCount"`
	LineCap   int             `json:"lineCap"`
	Notes     []BotMemoryNote `json:"notes"`
	// Added is set by POST /api/bots/{id}/memory: false when the fact was already there.
	Added *bool `json:"added,omitempty"`
}

// BotConfig stores per-bot defaults for spawning crew threads and PR workflows.
type BotConfig struct {
	CrewTargetID       string      `json:"crewTargetId,omitempty"`
	CrewMachineID      string      `json:"crewMachineId,omitempty"`
	CrewHarness        HarnessID   `json:"crewHarness,omitempty"`
	CrewModelKey       string      `json:"crewModelKey,omitempty"`
	CrewRouteID        string      `json:"crewRouteId,omitempty"`
	CrewEffort         EffortLevel `json:"crewEffort,omitempty"`
	MaxConcurrentCrew  int         `json:"maxConcurrentCrew,omitempty"`
	BranchPrefix       string      `json:"branchPrefix,omitempty"`
	PRDefaultDraft     *bool       `json:"prDefaultDraft,omitempty"`
	AutoWakeOnCrewDone *bool       `json:"autoWakeOnCrewDone,omitempty"`
	// AutoSaveUploadsToDrive mirrors images and files pasted/uploaded in this captain (or
	// workstream) thread into Captain Drive under owner/YYYY-MM-DD/<name>. Unset (nil) defaults
	// to true (TON-239).
	AutoSaveUploadsToDrive *bool             `json:"autoSaveUploadsToDrive,omitempty"`
	EnvVars                map[string]string `json:"envVars,omitempty"`
	// ChatLayout is how the captain's conversation is drawn: "" (transcript) or "chat"
	// (avatars, steps folded after the answer). Workstreams default to chat (TON-228).
	ChatLayout string `json:"chatLayout,omitempty"`
	// Workstream holds a workstream's goal and template (TON-228); nil for personal captains.
	Workstream *WorkstreamConfig `json:"workstream,omitempty"`
}

// AutoSaveUploadsToDrive reports whether images/files pasted into a captain (or workstream) thread
// should be saved automatically to Captain Drive under owner/YYYY-MM-DD/<name>. Defaults to true.
func AutoSaveUploadsToDrive(bot Thread) bool {
	if bot.BotConfig != nil && bot.BotConfig.AutoSaveUploadsToDrive != nil {
		return *bot.BotConfig.AutoSaveUploadsToDrive
	}
	return true
}

// BotFileCategory classifies a workspace file in a bot's home folder.
type BotFileCategory string

const (
	BotFileCategoryRule   BotFileCategory = "rule"
	BotFileCategoryMemory BotFileCategory = "memory"
	BotFileCategoryNote   BotFileCategory = "note"
	BotFileCategoryReport BotFileCategory = "report"
	BotFileCategoryRender BotFileCategory = "render"
	BotFileCategoryOther  BotFileCategory = "other"
)

// BotFileEntry describes one file inside a bot's workspace home folder.
type BotFileEntry struct {
	Path       string          `json:"path"`
	Name       string          `json:"name"`
	Category   BotFileCategory `json:"category"`
	Size       int             `json:"size"`
	ModifiedAt string          `json:"modifiedAt,omitempty"`
	Excerpt    string          `json:"excerpt,omitempty"`
	Editable   bool            `json:"editable"`
}

// BotFilesResponse is returned by GET /api/bots/{id}/files.
type BotFilesResponse struct {
	BotID string         `json:"botId"`
	Home  string         `json:"home"`
	Files []BotFileEntry `json:"files"`
}

// BotFileContent holds the text of a single file in a bot's workspace home folder.
type BotFileContent struct {
	BotID     string `json:"botId"`
	Home      string `json:"home"`
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int    `json:"size"`
	Truncated bool   `json:"truncated,omitempty"`
	Editable  bool   `json:"editable"`
}

// BotPullRequestsResponse lists GitHub Pull Requests associated with a bot's crew threads.
type BotPullRequestsResponse struct {
	BotID        string            `json:"botId"`
	PullRequests []PullRequestInfo `json:"pullRequests"`
	// Missing: repositories whose Git host gave no answer in time. Nobody knows what is there.
	Missing []string `json:"missing,omitempty"`
	// Stale: only what was known already, asked for with known=1. A request without it reads the lists again.
	Stale bool `json:"stale,omitempty"`
}

// BranchLayer is one branch's place in a stacked-diff chain, read from git metadata
// (branch.<name>.ton-parent / ton-landed) on the checkout that holds it.
type BranchLayer struct {
	Branch string `json:"branch"`
	// Parent is the branch this layer is stacked on (another layer, a batch branch or trunk);
	// empty when none is recorded.
	Parent     string `json:"parent,omitempty"`
	Head       string `json:"head,omitempty"`
	ParentHead string `json:"parentHead,omitempty"`
	// Ahead / Behind count commits relative to Parent; Behind > 0 means Parent moved since
	// the layer last rebased, so it needs a restack.
	Ahead  int `json:"ahead"`
	Behind int `json:"behind"`
	// LandedInto is set once `ton prs land` merged the layer into that branch.
	LandedInto string `json:"landedInto,omitempty"`
}

// BotStackLayer is a crew thread's branch as a layer of the bot's stacked diffs.
type BotStackLayer struct {
	BranchLayer
	ThreadID    string `json:"threadId,omitempty"`
	ThreadCode  string `json:"threadCode,omitempty"`
	ThreadTitle string `json:"threadTitle,omitempty"`
	Status      string `json:"status,omitempty"`
	// ParentThreadID is the crew thread working on Parent, when one does.
	ParentThreadID string `json:"parentThreadId,omitempty"`
	// Children are the branches stacked on this one.
	Children []string `json:"children,omitempty"`
	// NeedsRestack: Parent has commits this layer does not (Behind > 0) and it hasn't landed.
	NeedsRestack bool `json:"needsRestack,omitempty"`
}

// BotStackResponse lists the stacked-diff layers of a bot's crew (GET /api/bots/{id}/stack).
type BotStackResponse struct {
	BotID  string          `json:"botId"`
	Layers []BotStackLayer `json:"layers"`
}
