package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

const (
	// MaxScannerBufferBytes is the maximum single NDJSON/JSON-RPC line size read from a harness stdout stream (16 MiB).
	MaxScannerBufferBytes = 16 * 1024 * 1024
	// InitialScannerBufferBytes is the initial scanner buffer size.
	InitialScannerBufferBytes = 64 * 1024
	// DefaultStderrCapBytes caps captured stderr output per harness process.
	DefaultStderrCapBytes = 64 * 1024
	// DefaultClaudeAutoCompactWindow is the fallback auto-compact ceiling injected into Claude Code
	// when the catalog has no context window; Claude CLI clamps it down for smaller models while
	// preventing remote experiments (e.g. 400k window caps) from shrinking 1M models.
	DefaultClaudeAutoCompactWindow = 1000000
	// MinClaudeAutoCompactWindow is the minimum CLAUDE_CODE_AUTO_COMPACT_WINDOW accepted by Claude CLI.
	MinClaudeAutoCompactWindow = 100000
	// DefaultClaudeAutoCompactPct triggers autocompact at 95% of the effective window while keeping
	// maxTokens aligned with the model's full context window.
	DefaultClaudeAutoCompactPct = "95"
)

// RouteMeta carries resolved provider routing metadata for a turn (never mutated globally).
type RouteMeta struct {
	Computer        *ComputerPermit   `json:"-"`
	RouteID         string            `json:"routeId,omitempty"`
	RouteLabel      string            `json:"routeLabel,omitempty"`
	BaseURL         string            `json:"baseUrl,omitempty"`
	APIKey          string            `json:"apiKey,omitempty"`
	Provider        string            `json:"provider,omitempty"`
	ProviderModelID string            `json:"providerModelId,omitempty"`
	ContextWindow   int               `json:"contextWindow,omitempty"`
	WireAPI         string            `json:"wireApi,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	// Pricing is the catalog list price of the routed model (USD per 1M tokens), used to
	// price per-turn usage instead of the harness's own estimate. Nil when unknown.
	Pricing *protocol.ModelPricing `json:"pricing,omitempty"`
}

// TurnRequest defines all parameters needed to start a single turn on a coding harness.
type TurnRequest struct {
	ThreadID    string
	TurnID      string
	TargetID    string
	Prompt      string
	Attachments []protocol.TurnAttachment
	Mode        string // "normal" | "plan"
	// ReadOnly: the agent may read, search and answer but never change files (a side thread,
	// TON-163). Each harness runs its read-only mode (Claude Code plan mode, Codex read-only
	// sandbox, OpenCode plan agent) and denies every write or escalation request. Unlike Mode
	// "plan" there is no plan to review and nothing to build afterwards.
	ReadOnly bool
	// AutoProceedPlans: a plan the agent proposes after entering plan mode on its own is not
	// held for review; the agent carries on (crew threads, where no person is watching).
	AutoProceedPlans bool
	Model            string
	RouteKind        protocol.ModelRouteKind
	RouteMeta        RouteMeta
	Effort           protocol.EffortLevel
	FastMode         bool
	Cwd              string
	// ExtraDirs are the project's other folders on this machine (TON-194), absolute paths. The
	// agent may read and edit them in place besides Cwd: Claude Code gets --add-dir for each,
	// Codex its writable roots; every harness also has them listed in SystemInstructions.
	ExtraDirs          []string
	ProviderSessionID  string
	ResumeSessionAt    string
	ForkSession        bool
	// ForkInto is the id of the session that the fork makes ("" = the harness chooses one). Only Claude Code.
	ForkInto           string
	SystemInstructions string
	MCPServers         []protocol.MCPServer
	PermissionMode     string
	ExtraEnv           map[string]string
	// CodexCommand starts Codex on someone's own computer ("" = codex): a script in the folder
	// ton618 keeps there, which also brings what the person's shell files export (TON-370).
	CodexCommand string
	// ShellEnv are the values Codex must set itself in the shells it starts, whatever the
	// person's shell files say. They show in the process list, so none may be a secret.
	ShellEnv map[string]string
	// EnvOffDisk: ExtraEnv holds project variables, which must not be written to disk. Codex does
	// that with its shell snapshot.
	EnvOffDisk bool
	// UsageBaseline is the harness session's cumulative usage after the thread's previous
	// turn (nil when unknown). Harnesses whose usage counters are running session totals
	// subtract it to report this turn's own usage.
	UsageBaseline *protocol.UsageSnapshot
	// ResumeFallback renders the thread's prior conversation (TON-141). A harness that cannot
	// load ProviderSessionID and silently starts a fresh session instead (Codex thread/resume,
	// OpenCode session/load) calls it once and puts the result before the prompt of that fresh
	// session, so the conversation is never lost unnoticed. It may record a status line.
	ResumeFallback func() string
	// Missed is the start of Prompt that tells the agent what happened since its session's last turn. When the session can't be
	// resumed the whole conversation comes instead, and has that too.
	Missed string
	// Agents notes the processes of this turn's agent (nil: nobody asks).
	Agents *AgentProcesses
}

// SteerInput carries a mid-turn steering message with optional attachments and a client-visible steer ID.
type SteerInput struct {
	SteerID     string
	Text        string
	Attachments []protocol.TurnAttachment
	// FromPerson: a person sent it (the owner in the app, or someone on Lark or GitHub), not
	// another agent or the server. Claude Code moves a long foreground command or subagent to
	// the background so a person's steer is not held until it returns.
	FromPerson bool
	// Origin identifies who sent it ("person:<userId>", "thread:<id>", "timer:…"). A harness that
	// folds queued steers into one model input folds only steers with the same Origin (TON-332).
	Origin string
}

// SteerReceipt reports whether a steer was queued for the next boundary or immediately delivered.
type SteerReceipt struct {
	SteerID string
	Status  string // "queued" | "delivered"
}

// ErrSteerAlreadyDelivered is returned when attempting to cancel a steer the harness has already consumed.
var ErrSteerAlreadyDelivered = errors.New("steer already delivered")

// ErrSteerNotFound is returned when attempting to cancel an unknown steer ID.
var ErrSteerNotFound = errors.New("steer not found")

// ErrControlUnsupported is returned when a harness does not support a control operation on an active turn.
var ErrControlUnsupported = errors.New("control operation unsupported")

// ErrTurnClosing is returned when attempting to write to a turn whose input pipe has already closed.
var ErrTurnClosing = errors.New("turn input channel closed")

// ApprovalRequest represents an interactive tool permission prompt from a harness.
type ApprovalRequest struct {
	ApprovalID string
	CallID     string
	ToolName   string
	Reason     string
	Input      map[string]any
}

// QuestionRequest represents an interactive multi-question prompt from a harness.
type QuestionRequest struct {
	QuestionID string
	Questions  []protocol.QuestionItem
}

// Callbacks bridges harness streaming output and interactive prompts back to the turn coordinator.
type Callbacks struct {
	OnEvent     func(protocol.StreamEvent)
	OnApproval  func(ctx context.Context, req ApprovalRequest) (decision string, err error)
	OnQuestion  func(ctx context.Context, req QuestionRequest) (answers map[string][]string, skipped bool, err error)
	OnSessionID func(sessionID string)
	// OnPromptTaken: the agent's session holds the turn's prompt (prompt_taken.go). It can come more than once.
	OnPromptTaken func()
	// LookupTask finds a task recorded earlier in the thread (previous turns) by task id, native
	// agent id or tool call id, falling back to the most recent subagent with exactly that title
	// (older rows never stored the native id). Used when a resumed Claude session replays
	// notifications for tasks the current turn never saw. Returns nil when unknown.
	LookupTask func(id, title string) *protocol.BackgroundTask
	// UpdatePriorTask persists an update to a task block that belongs to an earlier turn
	// (identified by task.ID / task.TurnID) and broadcasts it. ev carries the task_* event.
	UpdatePriorTask func(task protocol.BackgroundTask, ev protocol.StreamEvent)
}

func (c Callbacks) lookupTask(id, title string) *protocol.BackgroundTask {
	id, title = strings.TrimSpace(id), strings.TrimSpace(title)
	if c.LookupTask == nil || (id == "" && title == "") {
		return nil
	}
	return c.LookupTask(id, title)
}

func (c Callbacks) emit(ev protocol.StreamEvent) {
	if c.OnEvent != nil {
		c.OnEvent(ev)
	}
}

func (c Callbacks) sessionID(id string) {
	if c.OnSessionID != nil && strings.TrimSpace(id) != "" {
		c.OnSessionID(strings.TrimSpace(id))
	}
}

// TurnOutcome summarizes the terminal result of an executed harness turn.
type TurnOutcome struct {
	SessionID    string
	StopReason   string
	FinalText    string
	Usage        *protocol.TurnUsage
	ErrorCode    string
	ErrorMessage string
	// Failure is what the provider reported about the error as fields.
	Failure            APIFailure
	Cancelled          bool
	UserMessageID      string
	AssistantMessageID string
	// SessionFallback: ProviderSessionID could not be resumed and the turn ran in a fresh
	// session that got the ResumeFallback conversation instead.
	SessionFallback bool
}

// ActiveTurn controls an in-flight harness turn.
type ActiveTurn interface {
	Steer(ctx context.Context, text string) error
	Cancel(ctx context.Context) error
	Wait() (*TurnOutcome, error)
}

// SteerableTurn is optionally implemented by an ActiveTurn supporting steer IDs, attachments, and cancellation.
type SteerableTurn interface {
	SteerWithOptions(ctx context.Context, input SteerInput) (SteerReceipt, error)
	CancelSteer(ctx context.Context, steerID string) error
}

// InterruptibleTurn is optionally implemented by an ActiveTurn that can interrupt the main
// agent's current generation without killing running background subagents or shells (like
// Claude Code's `interrupt` control_request). Returns keptAlive=true when background work
// continues running in the same process.
type InterruptibleTurn interface {
	InterruptMain(ctx context.Context) (keptAlive bool, err error)
}

// TaskStopper is optionally implemented by an ActiveTurn that supports stopping an individual background task.
type TaskStopper interface {
	StopTask(ctx context.Context, taskID string) error
}

// InputStateReporter is optionally implemented by an ActiveTurn whose input stream can close
// before the turn itself finishes (Claude Code closes stdin after its final `result`).
type InputStateReporter interface {
	AcceptsInput() bool
}

// ContextUsageProvider is optionally implemented by an ActiveTurn that can report live context breakdown via control_request.
type ContextUsageProvider interface {
	GetContextUsage(ctx context.Context) (*protocol.ThreadContextUsage, error)
}

// SideQuestionProvider is optionally implemented by an ActiveTurn that can answer a /btw side question in-band.
type SideQuestionProvider interface {
	AskSideQuestion(ctx context.Context, question string) (string, error)
}

// TitleGenerator is optionally implemented by an ActiveTurn that can generate a session title via control_request.
type TitleGenerator interface {
	GenerateSessionTitle(ctx context.Context, description string) (string, error)
}

// FileRewinder is optionally implemented by an ActiveTurn that can rewind files via control_request.
type FileRewinder interface {
	RewindFiles(ctx context.Context, userMessageID string) (bool, error)
}

// Runner launches and manages turns for a specific coding CLI harness.
type Runner interface {
	ID() protocol.HarnessID
	StartTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error)
}

// Registry maps HarnessIDs to concrete Runner implementations.
type Registry struct {
	mu      sync.RWMutex
	runners map[protocol.HarnessID]Runner
	defID   protocol.HarnessID
	pool    *WarmSessionPool
}

// NewRegistry creates a Registry populated with Claude Code (default), Codex, and OpenCode runners.
func NewRegistry(pool *WarmSessionPool) *Registry {
	if pool == nil {
		pool = NewWarmSessionPool(DefaultWarmIdleTTL)
	}
	r := &Registry{
		runners: make(map[protocol.HarnessID]Runner, 3),
		defID:   protocol.HarnessClaudeCode,
		pool:    pool,
	}
	r.Register(NewClaudeRunner(pool))
	r.Register(NewCodexRunner(pool))
	r.Register(NewOpenCodeRunner(pool))
	return r
}

// Register adds or replaces a Runner by its ID.
func (r *Registry) Register(runner Runner) {
	if runner == nil {
		return
	}
	r.mu.Lock()
	r.runners[runner.ID()] = runner
	r.mu.Unlock()
}

// SetDefault overrides the fallback harness ID.
func (r *Registry) SetDefault(id protocol.HarnessID) {
	r.mu.Lock()
	r.defID = id
	r.mu.Unlock()
}

// Get looks up a Runner by HarnessID.
func (r *Registry) Get(id protocol.HarnessID) (Runner, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	runner, ok := r.runners[id]
	return runner, ok
}

// GetOrDefault returns the Runner for id, falling back to the default harness (claude-code).
func (r *Registry) GetOrDefault(id protocol.HarnessID) Runner {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if runner, ok := r.runners[id]; ok {
		return runner
	}
	if runner, ok := r.runners[r.defID]; ok {
		return runner
	}
	for _, runner := range r.runners {
		return runner
	}
	return nil
}

// Pool exposes the shared WarmSessionPool used by runners.
func (r *Registry) Pool() *WarmSessionPool {
	return r.pool
}

// resumeFallbackPrompt returns req.Prompt prefixed with the prior conversation, for a fresh
// session that replaces one the harness could not resume. ok is false when there is none.
func resumeFallbackPrompt(req TurnRequest) (string, bool) {
	if req.ResumeFallback == nil {
		return req.Prompt, false
	}
	fb := strings.TrimSpace(req.ResumeFallback())
	if fb == "" {
		return req.Prompt, false
	}
	return fb + "\n\n" + strings.TrimPrefix(req.Prompt, req.Missed), true
}

// EffectiveModelID returns the provider-specific model ID when present, falling back to req.Model.
func EffectiveModelID(req TurnRequest) string {
	if m := strings.TrimSpace(req.RouteMeta.ProviderModelID); m != "" {
		return m
	}
	return strings.TrimSpace(req.Model)
}

// BuildRouteEnv constructs a per-process environment map for the given harness and model route
// without mutating global server environment variables.
func BuildRouteEnv(harnessID protocol.HarnessID, req TurnRequest) map[string]string {
	env := make(map[string]string, len(req.ExtraEnv)+8)
	for k, v := range req.ExtraEnv {
		env[k] = v
	}

	if harnessID == protocol.HarnessOpenCode && req.computerProvider() == "grok" {
		model := EffectiveModelID(req)
		cfg, _ := json.Marshal(map[string]any{"enabled_providers": []string{"xai"}, "model": model, "small_model": model, "autoupdate": false})
		env["OPENCODE_CONFIG_CONTENT"] = string(cfg)
		env["XAI_API_KEY"] = ""
	}

	if harnessID == protocol.HarnessClaudeCode {
		if strings.TrimSpace(env["CLAUDE_CODE_AUTO_COMPACT_WINDOW"]) == "" {
			window := req.RouteMeta.ContextWindow
			if window < MinClaudeAutoCompactWindow {
				window = DefaultClaudeAutoCompactWindow
			}
			env["CLAUDE_CODE_AUTO_COMPACT_WINDOW"] = strconv.Itoa(window)
		}
		if strings.TrimSpace(env["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"]) == "" {
			env["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"] = DefaultClaudeAutoCompactPct
		}
	}

	if req.RouteKind != protocol.RouteKindMagpie && req.RouteKind != protocol.RouteKindBYOK && req.RouteKind != protocol.RouteKindOfficial {
		return env
	}
	// The official gateway speaks both Anthropic (/v1/messages) and OpenAI (/v1/chat/completions,
	// /v1/responses) wire formats under one base URL, like Magpie.
	magpieLike := req.RouteKind == protocol.RouteKindMagpie || req.RouteKind == protocol.RouteKindOfficial

	baseURL := strings.TrimRight(strings.TrimSpace(req.RouteMeta.BaseURL), "/")
	apiKey := strings.TrimSpace(req.RouteMeta.APIKey)

	switch harnessID {
	case protocol.HarnessClaudeCode:
		if baseURL != "" {
			env["ANTHROPIC_BASE_URL"] = baseURL
		}
		if apiKey != "" {
			env["ANTHROPIC_AUTH_TOKEN"] = apiKey
			env["ANTHROPIC_API_KEY"] = apiKey
		} else if magpieLike && baseURL != "" {
			// Magpie local gateway accepts a placeholder bearer token so Claude CLI skips OAuth login prompts.
			if _, exists := env["ANTHROPIC_AUTH_TOKEN"]; !exists {
				env["ANTHROPIC_AUTH_TOKEN"] = "magpie"
			}
		}
		if model := EffectiveModelID(req); req.RouteKind == protocol.RouteKindOfficial && model != "" {
			// Official has no Claude models, and Claude Code asks for them by itself (small tasks, subagents).
			for _, name := range []string{"HAIKU", "SONNET", "OPUS", "FABLE"} {
				env["ANTHROPIC_DEFAULT_"+name+"_MODEL"] = model
			}
			env["ANTHROPIC_SMALL_FAST_MODEL"] = model
		}

	case protocol.HarnessCodex:
		if baseURL != "" {
			openaiURL := baseURL
			if magpieLike && !strings.HasSuffix(openaiURL, "/v1") {
				openaiURL += "/v1"
			}
			env["OPENAI_BASE_URL"] = openaiURL
		}
		if apiKey != "" {
			env["OPENAI_API_KEY"] = apiKey
		} else if magpieLike && baseURL != "" {
			if _, exists := env["OPENAI_API_KEY"]; !exists {
				env["OPENAI_API_KEY"] = "magpie"
			}
		}

	case protocol.HarnessOpenCode:
		if baseURL != "" {
			openaiURL := baseURL
			if magpieLike && !strings.HasSuffix(openaiURL, "/v1") {
				openaiURL += "/v1"
			}
			env["OPENAI_BASE_URL"] = openaiURL
			if magpieLike || strings.EqualFold(req.RouteMeta.Provider, "anthropic") {
				env["ANTHROPIC_BASE_URL"] = baseURL
			}
		}
		if apiKey != "" {
			env["OPENAI_API_KEY"] = apiKey
			if strings.EqualFold(req.RouteMeta.Provider, "anthropic") {
				env["ANTHROPIC_API_KEY"] = apiKey
			}
		} else if magpieLike && baseURL != "" {
			if _, exists := env["OPENAI_API_KEY"]; !exists {
				env["OPENAI_API_KEY"] = "magpie"
			}
			if _, exists := env["ANTHROPIC_API_KEY"]; !exists {
				env["ANTHROPIC_API_KEY"] = "magpie"
			}
		}
		if openCodeOwnEntry(req) {
			env["OPENCODE_CONFIG_CONTENT"] = withOpenCodeEntry(env["OPENCODE_CONFIG_CONTENT"], req)
		}
	}

	return env
}

var boldTitleRe = regexp.MustCompile(`\*\*([^*\n]{2,100})\*\*`)

// ExtractThinkingTitle extracts the first markdown **Title** header from reasoning text.
func ExtractThinkingTitle(content string) string {
	m := boldTitleRe.FindStringSubmatch(content)
	if len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// ExtractPlanTitle derives a concise plan title from markdown headings or bold lead lines.
func ExtractPlanTitle(markdown string) string {
	cleaned := stripYAMLFrontmatter(strings.TrimSpace(strings.ReplaceAll(markdown, "\r\n", "\n")))
	for _, line := range strings.Split(cleaned, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			title := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if title != "" {
				return truncateString(title, 100)
			}
		}
		if m := boldTitleRe.FindStringSubmatch(trimmed); len(m) >= 2 {
			return truncateString(strings.TrimSpace(m[1]), 100)
		}
		break
	}
	return "Implementation Plan"
}

// BuildEditToolDiff constructs a JSON-encoded DiffFileSummary when an edit/write tool input contains patchable text.
func BuildEditToolDiff(toolName string, input map[string]any) json.RawMessage {
	if len(input) == 0 {
		return nil
	}
	if NormalizeToolCategory(toolName) != protocol.ToolCategoryEdit {
		return nil
	}

	filePath := firstStringField(input, "file_path", "filePath", "path", "notebook_path")
	if filePath == "" {
		return nil
	}

	var patch strings.Builder
	var status protocol.DiffFileStatus
	var additions, deletions int

	oldStr, hasOld := stringField(input, "old_string", "oldString", "old_str")
	newStr, hasNew := stringField(input, "new_string", "newString", "new_str")

	switch {
	case hasOld || hasNew:
		status = protocol.DiffFileModified
		patch.WriteString(fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ -1 +1 @@\n", filePath, filePath))
		if oldStr != "" {
			for _, line := range strings.Split(strings.ReplaceAll(oldStr, "\r\n", "\n"), "\n") {
				patch.WriteString("-" + line + "\n")
				deletions++
			}
		}
		if newStr != "" {
			for _, line := range strings.Split(strings.ReplaceAll(newStr, "\r\n", "\n"), "\n") {
				patch.WriteString("+" + line + "\n")
				additions++
			}
		}
	case func() bool { _, ok := stringField(input, "content", "new_source"); return ok }():
		content, _ := stringField(input, "content", "new_source")
		status = protocol.DiffFileAdded
		patch.WriteString(fmt.Sprintf("--- /dev/null\n+++ b/%s\n@@ -0,0 +1 @@\n", filePath))
		if content != "" {
			for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
				patch.WriteString("+" + line + "\n")
				additions++
			}
		}
	case func() bool { _, ok := stringField(input, "patch", "diff"); return ok }():
		rawPatch, _ := stringField(input, "patch", "diff")
		status = protocol.DiffFileModified
		patch.WriteString(rawPatch)
		for _, line := range strings.Split(strings.ReplaceAll(rawPatch, "\r\n", "\n"), "\n") {
			if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
				additions++
			} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
				deletions++
			}
		}
	default:
		return nil
	}

	summary := protocol.DiffFileSummary{
		Path:      filePath,
		Status:    status,
		Additions: additions,
		Deletions: deletions,
		Patch:     patch.String(),
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return nil
	}
	return raw
}

func firstStringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func stringField(m map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				return s, true
			}
		}
	}
	return "", false
}

// ParseResetTimestamp converts a Unix timestamp (seconds or milliseconds) or RFC3339 string into RFC3339 UTC.
func ParseResetTimestamp(raw any) string {
	switch v := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return ""
		}
		if t, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
			return t.UTC().Format(time.RFC3339Nano)
		}
		if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return unixToRFC3339(n)
		}
	case float64:
		if v > 0 {
			return unixToRFC3339(int64(v))
		}
	case int64:
		if v > 0 {
			return unixToRFC3339(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n > 0 {
			return unixToRFC3339(n)
		}
	}
	return ""
}

func unixToRFC3339(n int64) string {
	if n > 1_000_000_000_000 {
		// Milliseconds
		return time.UnixMilli(n).UTC().Format(time.RFC3339Nano)
	}
	return time.Unix(n, 0).UTC().Format(time.RFC3339Nano)
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*100) / 100
}

// contextUsage is how full the context window is after one model request whose prompt was
// promptTokens: the percent (0..100) and the token count. Callers pass the latest request's
// prompt, never a turn's summed counters (TON-159). Nil when either side is unknown.
func contextUsage(promptTokens int64, window int) (*float64, *int64) {
	if promptTokens <= 0 || window <= 0 {
		return nil, nil
	}
	pct := clampPercent(float64(promptTokens) / float64(window) * 100.0)
	used := promptTokens
	return &pct, &used
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// cappedBuffer is a thread-safe bounded byte buffer for capturing child process stderr.
type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	cap int
}

func newCappedBuffer(limit int) *cappedBuffer {
	if limit <= 0 {
		limit = DefaultStderrCapBytes
	}
	return &cappedBuffer{cap: limit}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.cap - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(textcut.Whole(b.buf.String()))
}

// ReadOnlyDenyMessage is what a read-only turn's agent is told when it tries to change something.
const ReadOnlyDenyMessage = "This is a read-only side thread: you can read, search and answer, but not edit or write files, commit, push or run commands that change anything. Describe the change instead; the user can continue it in the main thread."

// ReadOnlySideThreadNote is appended to a side thread's system instructions (TON-163).
const ReadOnlySideThreadNote = `## Side thread (read-only)
You are in a side thread opened beside the user's main thread to ask a question or explore without derailing it. It shares the main thread's machine and working directory, and starts with its conversation.
You are read-only here: read files, search, list, look at git status/diff/log, run commands that only read, and answer. Never edit or write files, commit, push, open pull requests, install packages, or run anything that changes the workspace. If a change is needed, describe it precisely so the user can carry it out in the main thread.`
