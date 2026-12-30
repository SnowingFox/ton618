package protocol

// CarryoverToolName is the tool_call a turn shows when ton618 carried the thread's
// conversation into it (TON-141): the thread had no native session the harness could resume
// (another machine, model or agent, or a lost session file), so its earlier turns came along
// as context, or the native session file moved with the thread. It renders as one quiet line
// ("Carried over 42 earlier turns", "Moved session from MacBook"), like "Compacted context".
const CarryoverToolName = "ton618_carryover"

// Carryover modes (tool_call input "mode").
const (
	// CarryoverModeTranscript: every earlier turn fit and came along in full.
	CarryoverModeTranscript = "transcript"
	// CarryoverModeCompacted: older turns came along as a summary, the newest in full.
	CarryoverModeCompacted = "compacted"
	// CarryoverModeTrimmed: the summary could not be made, so the oldest turns were left out.
	CarryoverModeTrimmed = "trimmed"
	// CarryoverModeSessionMoved: the native session file moved to the new machine; the
	// harness resumed it as if nothing happened.
	CarryoverModeSessionMoved = "session_moved"
	// CarryoverModeCaughtUp: the agent goes on in its own session from before, and is told the turns since (TON-635).
	CarryoverModeCaughtUp = "caught_up"
)

// ThreadContextSummary is a stored compaction of a thread's earliest turns, reused by later
// carry-overs until more turns need summarizing (TON-141).
type ThreadContextSummary struct {
	ThreadID string `json:"threadId"`
	// ThroughTurnIndex: the summary covers turns 1..ThroughTurnIndex.
	ThroughTurnIndex int `json:"throughTurnIndex"`
	// ThroughTurnID guards against a rewind: when that turn is gone the summary is stale.
	ThroughTurnID string `json:"throughTurnId"`
	Summary       string `json:"summary"`
	// Model that wrote the summary, and the rough token size of the turns it replaced.
	Model        string `json:"model,omitempty"`
	SourceTokens int    `json:"sourceTokens,omitempty"`
	CreatedAt    string `json:"createdAt,omitempty"`
}

// SessionOrigin records where a thread's native harness session file lives, so a runtime
// switch on the same harness can move that file instead of starting over (TON-141).
type SessionOrigin struct {
	Harness   HarnessID `json:"harness"`
	SessionID string    `json:"sessionId"`
	TargetID  string    `json:"targetId"`
	Cwd       string    `json:"cwd,omitempty"`
	// ConfigDir: the CLAUDE_CONFIG_DIR / CODEX_HOME the session ran with ("" = the default).
	ConfigDir string `json:"configDir,omitempty"`
	// LastTurnID: the newest turn the session holds. A move is only safe while it is still the
	// thread's newest finished turn (no turns ran elsewhere since).
	LastTurnID string `json:"lastTurnId,omitempty"`
}

// RuntimeCLIToolName is the synthetic tool_call that says why the agent's `ton` CLI could not be
// set up on someone's computer (TON-370). Input: {reason, ownCli}; ownCli means it falls back to
// the one installed there. It isn't a step: the turn shows it as one line above its work.
const RuntimeCLIToolName = "ton618_runtime_cli"

// ActionCardToolName is the synthetic tool_call that shows a decision card (outcome or
// automation request) in a captain's transcript. Input: {domain, entityId, requestId, kind}.
const ActionCardToolName = "ton618_action_card"

// CrewReplyToolName is the synthetic tool_call that records what a captain told one of its crew
// threads (TON-349). Input: {threadId, threadCode, title, via, text}. Hidden from steps and
// carry-over; the captain chat's crew update line shows it as the captain's reply.
const CrewReplyToolName = "ton618_crew_reply"

// ForOwnerToolName is the synthetic tool_call that marks a captain's turn as one its owner should read,
// whoever opened it (TON-357). Input: {via}. Hidden from steps and carry-over.
const ForOwnerToolName = "ton618_for_owner"
