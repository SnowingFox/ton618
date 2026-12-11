package protocol

import "strings"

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
	CrewTargetID string `json:"crewTargetId,omitempty"`
	// CrewRunOn "cloud": every crew thread runs on its own new cloud sandbox.
	CrewRunOn string `json:"crewRunOn,omitempty"`
	// CrewMachineID is legacy (shared crew machines): any value now means CrewRunOn "cloud".
	CrewMachineID      string            `json:"crewMachineId,omitempty"`
	CrewHarness        HarnessID         `json:"crewHarness,omitempty"`
	CrewModelKey       string            `json:"crewModelKey,omitempty"`
	CrewRouteID        string            `json:"crewRouteId,omitempty"`
	CrewEffort         EffortLevel       `json:"crewEffort,omitempty"`
	MaxConcurrentCrew  int               `json:"maxConcurrentCrew,omitempty"`
	BranchPrefix       string            `json:"branchPrefix,omitempty"`
	PRDefaultDraft     *bool             `json:"prDefaultDraft,omitempty"`
	AutoWakeOnCrewDone *bool             `json:"autoWakeOnCrewDone,omitempty"`
	EnvVars            map[string]string `json:"envVars,omitempty"`
}

// CrewOnCloud reports whether the bot's crew threads run on cloud sandboxes (one each).
func (c *BotConfig) CrewOnCloud() bool {
	if c == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(c.CrewRunOn), "cloud") || strings.TrimSpace(c.CrewMachineID) != ""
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
}
