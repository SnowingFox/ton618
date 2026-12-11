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
