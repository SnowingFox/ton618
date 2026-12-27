package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// CodexRunner executes turns over `codex app-server --listen stdio://` JSON-RPC 2.0
// with automatic fallback to `codex exec --json`.
type CodexRunner struct {
	pool             *WarmSessionPool
	handshakeTimeout time.Duration
	resumeTimeout    time.Duration // a long session is read from disk first
	promptTimeout    time.Duration // see startAppServerTurn
}

// NewCodexRunner constructs a CodexRunner backed by an optional WarmSessionPool.
func NewCodexRunner(pool *WarmSessionPool) *CodexRunner {
	return &CodexRunner{
		pool:             pool,
		handshakeTimeout: 8 * time.Second,
		resumeTimeout:    30 * time.Second,
		promptTimeout:    5 * time.Minute,
	}
}

func (r *CodexRunner) ID() protocol.HarnessID {
	return protocol.HarnessCodex
}

func (r *CodexRunner) StartTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	if err := codexKnowsModel(req); err != nil {
		return nil, err
	}
	if err := req.checkComputer(protocol.HarnessCodex); err != nil {
		return nil, err
	}
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}

	turn, err := r.startAppServerTurn(ctx, execTarget, req, cb)
	if err == nil {
		return turn, nil
	}
	// If the caller's context was already cancelled, don't fall back.
	if ctx.Err() != nil || req.computerProvider() != "" || !mayUseFallback(err) {
		return nil, err
	}

	// Fallback transport: `codex exec --json`
	logFallback(req, "codex exec", err)
	return r.startExecFallbackTurn(ctx, execTarget, req, cb)
}

func codexRouteProviderArgs(req TurnRequest) []string {
	if req.computerProvider() == "chatgpt" {
		return chatGPTArgs()
	}
	if req.RouteKind != protocol.RouteKindMagpie && req.RouteKind != protocol.RouteKindBYOK && req.RouteKind != protocol.RouteKindOfficial {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.RouteMeta.BaseURL), "/")
	if baseURL == "" {
		return nil
	}
	if !strings.HasSuffix(baseURL, "/v1") {
		baseURL += "/v1"
	}
	return []string{
		"-c", `model_provider="ton618_relay"`,
		"-c", `model_providers.ton618_relay.name="ton618_relay"`,
		"-c", fmt.Sprintf(`model_providers.ton618_relay.base_url=%q`, baseURL),
		"-c", `model_providers.ton618_relay.env_key="OPENAI_API_KEY"`,
		"-c", `model_providers.ton618_relay.wire_api="responses"`,
	}
}

// codexKnowsModel refuses a model of another maker on Codex's own sign-in. Codex got no model at all then and used its default.
func codexKnowsModel(req TurnRequest) error {
	if model := EffectiveModelID(req); model != "" && codexEffectiveModelID(req) == "" {
		return &UnknownModelError{Program: "Codex", Model: model}
	}
	return nil
}

func codexEffectiveModelID(req TurnRequest) string {
	model := EffectiveModelID(req)
	if model == "" {
		return ""
	}
	// When using a custom relay / Magpie / BYOK provider, pass the provider model ID directly.
	if len(codexRouteProviderArgs(req)) > 0 {
		return model
	}
	// Native ChatGPT/Codex subscription only accepts OpenAI/Codex model slugs.
	lower := strings.ToLower(model)
	if strings.Contains(lower, "claude") ||
		strings.Contains(lower, "deepseek") ||
		strings.Contains(lower, "gemini") ||
		strings.Contains(lower, "glm") ||
		strings.Contains(lower, "qwen") ||
		strings.Contains(lower, "kimi") ||
		strings.Contains(lower, "grok") ||
		strings.HasPrefix(lower, "cursor/") {
		return ""
	}
	return model
}

func (r *CodexRunner) startAppServerTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	env, err := codexAppEnv(ctx, req)
	if err != nil {
		return nil, err
	}
	// Detached from ctx: finish stops the process, after a cancel has been told to the agent.
	appArgs := append([]string{"app-server", "--listen", "stdio://", "--enable", "default_mode_request_user_input"}, codexConfigArgs(req)...)
	proc, err := req.startDetachedAgent(ctx, execTarget, target.ExecRequest{
		Command: codexCommand(req),
		Args:    appArgs,
		Cwd:     req.Cwd,
		Env:     env,
	})
	if err != nil {
		return nil, fmt.Errorf("start codex app-server: %w", err)
	}
	conn := newJSONRPCConn(proc)

	initCtx, cancelInit := context.WithTimeout(ctx, r.handshakeTimeout+shellFilesLimit(req))
	_, err = conn.Call(initCtx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "ton618",
			"title":   "TON 618",
			"version": "0.2.1",
		},
		"capabilities": map[string]any{
			"experimentalApi": true,
		},
	})
	cancelInit()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("codex app-server initialize: %w", err)
	}
	_ = conn.Notify("initialized", map[string]any{})

	// Resolve Codex approval & sandbox policy from req.Mode + req.PermissionMode.
	normPerm := NormalizePermissionMode(req.PermissionMode)
	approvalPolicy := "on-request"
	sandboxType := "workspaceWrite"
	threadSandbox := ""
	if req.Mode == "plan" || req.ReadOnly {
		approvalPolicy = "on-request"
		sandboxType = "readOnly"
		threadSandbox = "read-only"
	} else {
		switch normPerm {
		case "bypassPermissions":
			approvalPolicy = "never"
			sandboxType = "dangerFullAccess"
			threadSandbox = "danger-full-access"
		default:
			approvalPolicy = "on-request"
			sandboxType = "workspaceWrite"
		}
	}

	// Start or resume thread.
	sessionID := strings.TrimSpace(req.ProviderSessionID)
	sessionFallback, forked := false, false
	var threadRaw json.RawMessage
	var threadErr error
	if sessionID != "" {
		resumeParams := map[string]any{
			"threadId": sessionID,
			"cwd":      req.Cwd,
			// The history would come back as one line, and past MaxScannerBufferBytes nothing can
			// read it: the turn then ran in the fallback, which takes no messages (TON-381).
			"excludeTurns": true,
		}
		if req.computerProvider() == "chatgpt" {
			resumeParams["modelProvider"] = "openai_chatgpt_plan"
			resumeParams["model"] = codexEffectiveModelID(req)
		}
		if req.SystemInstructions != "" {
			resumeParams["developerInstructions"] = req.SystemInstructions
		}
		resumeCtx, cancelResume := context.WithTimeout(ctx, r.resumeTimeout)
		threadRaw, threadErr = conn.Call(resumeCtx, "thread/resume", resumeParams)
		tooSlow := resumeCtx.Err() != nil
		cancelResume()
		// A session that is only slow is still there, and the fallback goes on with it.
		if threadErr != nil && (tooSlow || !conn.Alive()) {
			_ = conn.Close()
			return nil, fmt.Errorf("codex thread/resume: %w", threadErr)
		}
		if threadErr != nil && codexSessionOpenElsewhere(threadErr) {
			// The ChatGPT app on the same computer opens our sessions too. A fork only reads the
			// session and has the whole conversation (TON-435).
			logStepFailed(req, "a fork of the codex thread", threadErr)
			forkCtx, cancelFork := context.WithTimeout(ctx, r.resumeTimeout)
			threadRaw, threadErr = conn.Call(forkCtx, "thread/fork", resumeParams)
			cancelFork()
			forked = threadErr == nil
		}
		if threadErr != nil {
			// Fall back to starting a fresh thread if resume failed; it gets the prior
			// conversation ton618 rendered, so nothing is lost (TON-141).
			sessionID = ""
			sessionFallback = true
			logStepFailed(req, "a new codex thread", threadErr)
		}
	}
	if sessionID == "" {
		startParams := map[string]any{
			"cwd":            req.Cwd,
			"approvalPolicy": approvalPolicy,
		}
		if model := codexEffectiveModelID(req); model != "" {
			startParams["model"] = model
		}
		if req.computerProvider() == "chatgpt" {
			startParams["modelProvider"] = "openai_chatgpt_plan"
		}
		if threadSandbox != "" {
			startParams["sandbox"] = threadSandbox
		}
		if req.SystemInstructions != "" {
			startParams["developerInstructions"] = req.SystemInstructions
		}
		startCtx, cancelStart := context.WithTimeout(ctx, r.handshakeTimeout)
		threadRaw, threadErr = conn.Call(startCtx, "thread/start", startParams)
		cancelStart()
	}
	if threadErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("codex thread setup: %w", threadErr)
	}

	if parsedTID := extractCodexThreadID(threadRaw); parsedTID != "" {
		sessionID = parsedTID
	}
	if sessionID != "" {
		cb.sessionID(sessionID)
	}

	if sessionFallback {
		// The stored thread is gone: the fresh one starts with the prior conversation.
		req.Prompt, sessionFallback = resumeFallbackPrompt(req)
	}
	turnInput, cleanupImgs, err := buildCodexUserInput(ctx, execTarget, req.Prompt, req.Attachments)
	if err != nil {
		conn.SetHandlers(nil, nil)
		_ = conn.Close()
		return nil, fmt.Errorf("build codex input: %w", err)
	}

	turnCtx, cancelTurn := context.WithCancel(ctx)
	active := &codexAppServerTurn{
		runner:          r,
		execTarget:      execTarget,
		req:             req,
		cb:              cb,
		conn:            conn,
		sessionID:       sessionID,
		sessionFallback: sessionFallback,
		turnCtx:         turnCtx,
		cancelTurn:      cancelTurn,
		doneCh:          make(chan struct{}),
		turnCompleteCh:  make(chan struct{}),
		streamedAgents:  make(map[string]bool),
		toolNames:       make(map[string]string),
		toolInputs:      make(map[string]map[string]any),
		activeTasks:     make(map[string]*protocol.BackgroundTask),
		tempCleanups:    []func(){cleanupImgs},
		// A Codex thread that this turn started has used nothing before; a fork keeps the old total.
		mainUsage: codexMeter{known: !forked && sessionID != strings.TrimSpace(req.ProviderSessionID)},
	}

	conn.SetHandlers(active.handleNotification, active.handleServerRequest)

	turnParams := map[string]any{
		"threadId":       sessionID,
		"input":          turnInput,
		"cwd":            req.Cwd,
		"approvalPolicy": approvalPolicy,
		"sandboxPolicy":  codexSandboxPolicy(sandboxType, req.ExtraDirs),
	}
	resolvedModel := codexEffectiveModelID(req)
	if resolvedModel != "" {
		turnParams["model"] = resolvedModel
	} else {
		resolvedModel = extractCodexThreadModel(threadRaw)
	}
	if req.Effort != "" {
		turnParams["effort"] = string(req.Effort)
	}
	if req.FastMode {
		turnParams["serviceTier"] = "priority"
	}
	if resolvedModel != "" {
		collabMode := "default"
		if req.Mode == "plan" && !req.ReadOnly {
			collabMode = "plan"
		}
		var collabEffort any
		if req.Effort != "" {
			collabEffort = string(req.Effort)
		}
		turnParams["collaborationMode"] = map[string]any{
			"mode": collabMode,
			"settings": map[string]any{
				"model":                  resolvedModel,
				"reasoning_effort":       collabEffort,
				"developer_instructions": nil,
			},
		}
	}

	// This is the prompt. Without an answer nobody knows whether Codex works on it, so nothing else may run it. It has
	// more time than the other steps: a computer whose connection was cut answers when it is back.
	startTurnCtx, cancelStart := context.WithTimeout(turnCtx, r.promptTimeout)
	startRaw, err := conn.Call(startTurnCtx, "turn/start", turnParams)
	cancelStart()
	if err != nil && turnParams["collaborationMode"] != nil && isCodexCollabModeError(err) {
		delete(turnParams, "collaborationMode")
		retryCtx, cancelRetry := context.WithTimeout(turnCtx, r.promptTimeout)
		startRaw, err = conn.Call(retryCtx, "turn/start", turnParams)
		cancelRetry()
	}
	if err != nil {
		conn.SetHandlers(nil, nil)
		cancelTurn()
		active.cleanupTemps()
		_ = conn.Close()
		if errors.Is(err, ErrInputUnknown) || errors.Is(err, target.ErrConnectionLost) {
			err = fmt.Errorf("%w: %w", ErrMayHaveBegun, err)
		}
		return nil, fmt.Errorf("codex turn/start: %w", err)
	}

	active.turnAnswered(extractCodexTurnID(startRaw))

	go active.waitLoop()
	return active, nil
}

// codexSessionOpenElsewhere: Codex lets only one program write to a session at a time.
func codexSessionOpenElsewhere(err error) bool {
	var refused *rpcError
	return errors.As(err, &refused) && strings.Contains(refused.Message, "already has an active writer")
}

func buildCodexUserInput(ctx context.Context, execTarget target.ExecutionTarget, text string, attachments []protocol.TurnAttachment) ([]map[string]any, func(), error) {
	promptText := FormatPromptWithFileAttachments(text, attachments)
	imgPaths, cleanup, err := WriteTempImageFilesOnTarget(ctx, execTarget, attachments)
	if err != nil {
		return nil, func() {}, err
	}
	items := make([]map[string]any, 0, len(imgPaths)+len(attachments)+1)
	if strings.TrimSpace(promptText) != "" || len(imgPaths) == 0 {
		items = append(items, map[string]any{"type": "text", "text": promptText})
	}
	for _, att := range attachments {
		if strings.ToLower(strings.TrimSpace(att.Kind)) == "skill" &&
			strings.TrimSpace(att.Name) != "" &&
			strings.TrimSpace(att.Path) != "" {
			items = append(items, map[string]any{
				"type": "skill",
				"name": strings.TrimSpace(att.Name),
				"path": strings.TrimSpace(att.Path),
			})
		}
	}
	for _, fp := range imgPaths {
		items = append(items, map[string]any{"type": "localImage", "path": fp})
	}
	return items, cleanup, nil
}

func extractCodexThreadID(raw json.RawMessage) string {
	var resp struct {
		ThreadID string `json:"threadId"`
		Thread   *struct {
			ID string `json:"id"`
		} `json:"thread"`
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	if resp.Thread != nil && resp.Thread.ID != "" {
		return resp.Thread.ID
	}
	return firstNonEmpty(resp.ThreadID, resp.ID)
}

func extractCodexThreadModel(raw json.RawMessage) string {
	var resp struct {
		Model  string `json:"model"`
		Thread *struct {
			Model string `json:"model"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	if resp.Model != "" {
		return strings.TrimSpace(resp.Model)
	}
	if resp.Thread != nil {
		return strings.TrimSpace(resp.Thread.Model)
	}
	return ""
}

func isCodexCollabModeError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "collaborationmode") ||
		strings.Contains(low, "experimentalapi") ||
		strings.Contains(low, "unknown field")
}

func extractCodexTurnID(raw json.RawMessage) string {
	var resp struct {
		TurnID string `json:"turnId"`
		Turn   *struct {
			ID string `json:"id"`
		} `json:"turn"`
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	if resp.Turn != nil && resp.Turn.ID != "" {
		return resp.Turn.ID
	}
	return firstNonEmpty(resp.TurnID, resp.ID)
}

// codexSandboxPolicy is the turn's sandbox policy; workspace-write also lists the project's other
// folders as writable roots (TON-194). Read-only and full access take no roots.
func codexSandboxPolicy(sandboxType string, extraDirs []string) map[string]any {
	policy := map[string]any{"type": sandboxType}
	if sandboxType != "workspaceWrite" {
		return policy
	}
	roots := make([]string, 0, len(extraDirs))
	for _, dir := range extraDirs {
		if dir = strings.TrimSpace(dir); strings.HasPrefix(dir, "/") {
			roots = append(roots, dir)
		}
	}
	if len(roots) > 0 {
		policy["writableRoots"] = roots
	}
	return policy
}
