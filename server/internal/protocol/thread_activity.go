package protocol

// ThreadActivity is a compact, token-cheap summary of what a thread is doing right now
// (GET /api/threads/{id}/activity, `galaxia threads peek`). It is built from the latest turn only.
type ThreadActivity struct {
	ThreadID string       `json:"threadId"`
	Code     string       `json:"code,omitempty"`
	Title    string       `json:"title"`
	Status   ThreadStatus `json:"status"`
	// LiveActive is true while this server runs a turn for the thread.
	LiveActive bool `json:"liveActive"`
	// NeedsYou is true while the thread waits on the owner (approval, question, plan) or errored.
	NeedsYou bool `json:"needsYou,omitempty"`
	// Role is bot, crew or standalone.
	Role        string    `json:"role"`
	CaptainID   string    `json:"captainId,omitempty"`
	CaptainCode string    `json:"captainCode,omitempty"`
	Harness     HarnessID `json:"harness,omitempty"`
	ModelKey    string    `json:"modelKey,omitempty"`
	ProjectID   string    `json:"projectId,omitempty"`
	Branch      string    `json:"branch,omitempty"`
	// WorktreePath is set when the thread works in its own git worktree.
	WorktreePath   string `json:"worktreePath,omitempty"`
	Cwd            string `json:"cwd,omitempty"`
	TurnCount      int    `json:"turnCount"`
	LastActivityAt string `json:"lastActivityAt,omitempty"`

	// Turn is the latest turn (absent before the first message).
	Turn *ThreadActivityTurn `json:"turn,omitempty"`
	// LastText is the latest assistant text of that turn (collapsed, truncated).
	LastText string `json:"lastText,omitempty"`
	// Steps are the last tool calls of that turn, oldest first.
	Steps []ThreadActivityStep `json:"steps,omitempty"`
	// Todos is the latest todo list / plan the agent wrote in that turn (TodoWrite, update_plan).
	Todos []ThreadActivityTodo `json:"todos,omitempty"`
	// Pending lists gates waiting on the owner: approvals, questions, proposed plans.
	Pending []ThreadActivityPending `json:"pending,omitempty"`
	// Tasks are the running background tasks (subagents, shells, monitors) of that turn.
	Tasks []ThreadActivityTask `json:"tasks,omitempty"`
	// Issues assigned to or linked with the thread, assigned first.
	Issues []ThreadActivityIssue `json:"issues,omitempty"`
	// PR is the open (or latest) pull request for the thread's branch, when known without a
	// network call (cached repository PRs or a PR linked to its issue).
	PR *ThreadActivityPR `json:"pr,omitempty"`
}

// ThreadActivityTurn is the latest turn of a thread.
type ThreadActivityTurn struct {
	ID          string     `json:"id"`
	Index       int        `json:"index,omitempty"`
	Status      TurnStatus `json:"status"`
	StartedAt   string     `json:"startedAt,omitempty"`
	CompletedAt string     `json:"completedAt,omitempty"`
	DurationMS  *int64     `json:"durationMs,omitempty"`
	// ElapsedMS is how long the turn has run (server clock), or its duration once finished.
	ElapsedMS int64 `json:"elapsedMs,omitempty"`
	// Prompt is the user message that started the turn (collapsed, truncated).
	Prompt string `json:"prompt,omitempty"`
	// From names the sender when another thread or an integration sent the prompt (e.g. TH-74).
	From  string `json:"from,omitempty"`
	Error string `json:"error,omitempty"`
}

// ThreadActivityStep is one tool call as a one-liner.
type ThreadActivityStep struct {
	Tool string `json:"tool"`
	// Summary is "Tool: target", e.g. "Bash: go test ./..." or "Edit: router.go".
	Summary string `json:"summary"`
	Status  string `json:"status,omitempty"`
}

// ThreadActivityTodo is one item of the agent's todo list.
type ThreadActivityTodo struct {
	Content string `json:"content"`
	// Status is pending, in_progress or completed.
	Status string `json:"status"`
}

// ThreadActivityPending is one gate waiting on the owner.
type ThreadActivityPending struct {
	// Kind is approval, question or plan.
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Summary string `json:"summary"`
}

// ThreadActivityTask is one running background task.
type ThreadActivityTask struct {
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Activity string `json:"activity,omitempty"`
}

// ThreadActivityIssue is an issue bound to the thread.
type ThreadActivityIssue struct {
	Code     string      `json:"code"`
	Title    string      `json:"title"`
	Status   IssueStatus `json:"status"`
	Assigned bool        `json:"assigned"`
}

// ThreadActivityPR is the pull request for a thread's branch.
type ThreadActivityPR struct {
	Number  int    `json:"number,omitempty"`
	URL     string `json:"url"`
	State   string `json:"state,omitempty"`
	Title   string `json:"title,omitempty"`
	IsDraft bool   `json:"isDraft,omitempty"`
}

// RelatedThread is a thread that matters to another one (GET /api/threads/{id}/related,
// `galaxia threads related`): its captain, fellow crew, threads on the same, parent or child issues,
// and threads on the same branch.
type RelatedThread struct {
	ThreadID   string       `json:"threadId"`
	Code       string       `json:"code,omitempty"`
	Title      string       `json:"title"`
	Status     ThreadStatus `json:"status"`
	LiveActive bool         `json:"liveActive"`
	NeedsYou   bool         `json:"needsYou,omitempty"`
	// Role is bot, crew or standalone.
	Role string `json:"role"`
	// Relations say why it is related: captain, crew, fellow crew, same issue TON-7,
	// parent issue TON-6, sub-issue TON-8, same branch.
	Relations []string `json:"relations"`
	Branch    string   `json:"branch,omitempty"`
	// IssueCode is the open issue assigned to the related thread.
	IssueCode string `json:"issueCode,omitempty"`
	// NowDoing is one line: the running tool step, or the latest assistant text.
	NowDoing       string `json:"nowDoing,omitempty"`
	LastActivityAt string `json:"lastActivityAt,omitempty"`
}

// RelatedThreads lists the threads related to ThreadID, running first.
type RelatedThreads struct {
	ThreadID string          `json:"threadId"`
	Code     string          `json:"code,omitempty"`
	Items    []RelatedThread `json:"items"`
	// Truncated is true when more related threads exist than Items holds.
	Truncated bool `json:"truncated,omitempty"`
}
