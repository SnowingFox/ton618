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

// OpenCodeRunner executes turns via `opencode acp` JSON-RPC with fallback to `opencode run --format json --thinking`.
type OpenCodeRunner struct {
	pool             *WarmSessionPool
	handshakeTimeout time.Duration
}

// NewOpenCodeRunner constructs an OpenCodeRunner backed by an optional WarmSessionPool.
func NewOpenCodeRunner(pool *WarmSessionPool) *OpenCodeRunner {
	return &OpenCodeRunner{
		pool:             pool,
		handshakeTimeout: 8 * time.Second,
	}
}

func (r *OpenCodeRunner) ID() protocol.HarnessID {
	return protocol.HarnessOpenCode
}

func (r *OpenCodeRunner) StartTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	if err := req.checkComputer(protocol.HarnessOpenCode); err != nil {
		return nil, err
	}
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}

	turn, err := r.startACPTurn(ctx, execTarget, req, cb)
	if err == nil {
		return turn, nil
	}
	var unknown *UnknownModelError
	if ctx.Err() != nil || req.computerProvider() != "" || !mayUseFallback(err) || errors.As(err, &unknown) {
		return nil, err
	}

	logFallback(req, "opencode run", err)
	return r.startRunFallbackTurn(ctx, execTarget, req, cb)
}

func (r *OpenCodeRunner) startACPTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	env := BuildRouteEnv(protocol.HarnessOpenCode, req)
	// Detached from ctx: finish stops the process, after a cancel has been told to the agent.
	proc, err := req.startDetachedAgent(ctx, execTarget, target.ExecRequest{
		Command: "opencode",
		Args:    []string{"acp"},
		Cwd:     req.Cwd,
		Env:     env,
	})
	if err != nil {
		return nil, fmt.Errorf("start opencode acp: %w", err)
	}
	conn := newJSONRPCConn(proc)

	initCtx, cancelInit := context.WithTimeout(ctx, r.handshakeTimeout)
	_, err = conn.Call(initCtx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientInfo": map[string]any{
			"name":    "ton618",
			"version": "0.2.1",
		},
		"clientCapabilities": map[string]any{
			"elicitation": map[string]any{
				"form": map[string]any{},
			},
		},
	})
	cancelInit()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("opencode acp initialize: %w", err)
	}

	sessionID := strings.TrimSpace(req.ProviderSessionID)
	sessionFallback := false
	sessCtx, cancelSess := context.WithTimeout(ctx, r.handshakeTimeout)
	var sessRaw json.RawMessage
	var sessErr error
	if sessionID != "" {
		sessRaw, sessErr = conn.Call(sessCtx, "session/load", map[string]any{
			"sessionId":  sessionID,
			"cwd":        req.Cwd,
			"mcpServers": buildACPMCPServers(req.MCPServers),
		})
		if sessErr != nil {
			sessionID = ""
			sessionFallback = true
		}
	}
	if sessionID == "" {
		sessRaw, sessErr = conn.Call(sessCtx, "session/new", map[string]any{
			"cwd":        req.Cwd,
			"mcpServers": buildACPMCPServers(req.MCPServers),
		})
	}
	cancelSess()
	if sessErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("opencode acp session setup: %w", sessErr)
	}

	if sid := extractACPSessionID(sessRaw); sid != "" {
		sessionID = sid
	}
	if sessionID != "" {
		cb.sessionID(sessionID)
	}

	if model := openCodeModel(req); model != "" {
		modelCtx, cancelModel := context.WithTimeout(ctx, r.handshakeTimeout)
		raw, modelErr := conn.Call(modelCtx, "session/set_config_option", map[string]any{
			"sessionId": sessionID,
			"configId":  "model",
			"value":     model,
		})
		cancelModel()
		if modelErr = openCodeModelSet(req, model, raw, modelErr); modelErr != nil {
			_ = conn.Close()
			if req.computerProvider() == "grok" {
				return nil, errors.New("OpenCode couldn’t select this Grok model. Check Settings > Models.")
			}
			return nil, modelErr
		}
	}
	// The effort and the agent (plan or build) are best effort.
	cfgCtx, cancelCfg := context.WithTimeout(ctx, 4*time.Second)
	if req.Effort != "" {
		_, _ = conn.Call(cfgCtx, "session/set_config_option", map[string]any{
			"sessionId": sessionID,
			"configId":  "effort",
			"value":     string(req.Effort),
		})
	}
	agentMode := "build"
	if req.Mode == "plan" || req.ReadOnly {
		agentMode = "plan"
	}
	_, _ = conn.Call(cfgCtx, "session/set_config_option", map[string]any{
		"sessionId": sessionID,
		"configId":  "agent",
		"value":     agentMode,
	})
	cancelCfg()

	turnCtx, cancelTurn := context.WithCancel(ctx)
	if sessionFallback {
		// The stored session is gone: the fresh one starts with the prior conversation (TON-141).
		req.Prompt, sessionFallback = resumeFallbackPrompt(req)
	}
	active := &openCodeACPTurn{
		runner:      r,
		req:         req,
		cb:          cb,
		conn:        conn,
		sessionID:   sessionID,
		turnCtx:     turnCtx,
		cancelTurn:  cancelTurn,
		doneCh:      make(chan struct{}),
		started:     make(map[string]bool),
		toolNames:   make(map[string]string),
		toolInputs:  make(map[string]map[string]any),
		activeTasks: make(map[string]*protocol.BackgroundTask),
	}
	active.sessionFallback = sessionFallback

	conn.SetHandlers(active.handleNotification, active.handleServerRequest)

	go active.runPrompt()
	return active, nil
}

func buildACPMCPServers(servers []protocol.MCPServer) []map[string]any {
	out := make([]map[string]any, 0, len(servers))
	for _, s := range servers {
		if !s.Enabled || strings.TrimSpace(s.Name) == "" {
			continue
		}
		entry := map[string]any{
			"name": s.Name,
		}
		if s.URL != "" {
			entry["type"] = s.Transport
			entry["url"] = s.URL
		} else {
			entry["command"] = s.Command
			entry["args"] = s.Args
		}
		out = append(out, entry)
	}
	return out
}

func extractACPSessionID(raw json.RawMessage) string {
	var resp struct {
		SessionID string `json:"sessionId"`
		ID        string `json:"id"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return ""
	}
	return firstNonEmpty(resp.SessionID, resp.ID)
}

func buildOpenCodeACPPrompt(text string, attachments []protocol.TurnAttachment) ([]map[string]any, error) {
	promptText := FormatPromptWithFileAttachments(text, attachments)
	images, err := ExtractImageAttachments(attachments)
	if err != nil {
		return nil, err
	}
	blocks := make([]map[string]any, 0, len(images)+1)
	if strings.TrimSpace(promptText) != "" || len(images) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": promptText})
	}
	for _, img := range images {
		blocks = append(blocks, map[string]any{
			"type":     "image",
			"mimeType": img.MimeType,
			"data":     img.Base64,
		})
	}
	return blocks, nil
}
