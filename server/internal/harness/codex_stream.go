package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (t *codexAppServerTurn) handleNotification(method string, params json.RawMessage) {
	if id := t.subagentThread(method, params); id != "" {
		t.handleSubagentNotification(id, method, params)
		return
	}
	switch method {
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var p struct {
			Delta  string `json:"delta"`
			Text   string `json:"text"`
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		delta := p.Delta
		if delta == "" {
			delta = p.Text
		}
		if delta == "" {
			return
		}
		t.mu.Lock()
		if t.activeThinkingID == "" {
			t.blockSeq++
			t.activeThinkingID = fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
			t.thinkingStart = time.Now()
		}
		t.thinkingBuf.WriteString(delta)
		if t.thinkingTitle == "" {
			t.thinkingTitle = ExtractThinkingTitle(t.thinkingBuf.String())
		}
		blkID, title := t.activeThinkingID, t.thinkingTitle
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:    "thinking_delta",
			TurnID:  t.req.TurnID,
			BlockID: blkID,
			Delta:   delta,
			Title:   title,
		})

	case "item/agentMessage/delta":
		var p struct {
			Delta  string `json:"delta"`
			Text   string `json:"text"`
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		delta := p.Delta
		if delta == "" {
			delta = p.Text
		}
		if delta == "" {
			return
		}
		t.closeThinkingIfOpen()

		t.mu.Lock()
		if p.ItemID != "" {
			t.streamedAgents[p.ItemID] = true
		}
		t.finalText.WriteString(delta)
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:   "text_delta",
			TurnID: t.req.TurnID,
			Delta:  delta,
		})

	case "item/started":
		t.handleItemStarted(params)

	case "item/commandExecution/outputDelta", "item/fileChange/outputDelta",
		"item/collabToolCall/outputDelta", "item/agentToolCall/outputDelta",
		"item/collabToolCall/delta", "item/agentToolCall/delta":
		var p struct {
			ItemID   string `json:"itemId"`
			CallID   string `json:"callId"`
			Delta    string `json:"delta"`
			Output   string `json:"output"`
			Activity string `json:"activity"`
			Status   string `json:"status"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		callID := firstNonEmpty(p.ItemID, p.CallID)
		delta := p.Delta
		if delta == "" {
			delta = p.Output
		}
		if callID == "" || (delta == "" && p.Activity == "" && p.Status == "") {
			return
		}
		t.mu.Lock()
		_, isTask := t.activeTasks[callID]
		t.mu.Unlock()
		if isTask {
			t.cb.emit(protocol.StreamEvent{
				Type:         "task_updated",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + callID,
				TaskID:       callID,
				CallID:       callID,
				Status:       string(mapBackgroundTaskStatus(p.Status, false)),
				LiveActivity: p.Activity,
				OutputDelta:  delta,
			})
			return
		}
		if delta == "" {
			return
		}
		t.cb.emit(protocol.StreamEvent{
			Type:        "tool_call_delta",
			TurnID:      t.req.TurnID,
			BlockID:     "tool-" + callID,
			CallID:      callID,
			OutputDelta: delta,
		})

	case "item/completed":
		t.handleItemCompleted(params)

	case "account/rateLimits/updated":
		t.handleRateLimitsUpdated(params)

	case "thread/tokenUsage/updated":
		t.handleTokenUsageUpdated(params)

	case "turn/completed":
		// No turn_waiting for Codex: the app-server turn ends here. Background exec items
		// (run_in_background / unified-exec terminals) never wake the model when they finish;
		// the model polls them in a later turn, so there is no "main agent idle, waiting on N
		// background tasks" phase to report. Items still open now are finalized by the
		// coordinator when the turn ends.
		var p struct {
			Status string `json:"status"`
			Turn   *struct {
				ID     string          `json:"id"`
				Status string          `json:"status"`
				Error  *codexTurnError `json:"error"`
				Usage  *struct {
					InputTokens       int64 `json:"inputTokens"`
					OutputTokens      int64 `json:"outputTokens"`
					CachedInputTokens int64 `json:"cachedInputTokens"`
					ReasoningTokens   int64 `json:"reasoningOutputTokens"`
					TotalTokens       int64 `json:"totalTokens"`
				} `json:"usage"`
			} `json:"turn"`
			Error *codexTurnError `json:"error"`
			Usage *struct {
				InputTokens       int64 `json:"inputTokens"`
				OutputTokens      int64 `json:"outputTokens"`
				CachedInputTokens int64 `json:"cachedInputTokens"`
				ReasoningTokens   int64 `json:"reasoningOutputTokens"`
				TotalTokens       int64 `json:"totalTokens"`
			} `json:"usage"`
		}
		_ = json.Unmarshal(params, &p)
		status := p.Status
		errObj := p.Error
		usageObj := p.Usage
		if p.Turn != nil {
			if p.Turn.Status != "" {
				status = p.Turn.Status
			}
			if p.Turn.Error != nil {
				errObj = p.Turn.Error
			}
			if usageObj == nil && p.Turn.Usage != nil {
				usageObj = p.Turn.Usage
			}
		}

		var emitUsage *protocol.TurnUsage
		t.mu.Lock()
		if t.usage == nil && usageObj != nil && (usageObj.InputTokens > 0 || usageObj.OutputTokens > 0 || usageObj.TotalTokens > 0) {
			u := openAITurnUsage(codexUsageCounters(usageObj.InputTokens, usageObj.CachedInputTokens, usageObj.OutputTokens, usageObj.ReasoningTokens))
			if u.TotalTokens == 0 && usageObj.TotalTokens > 0 {
				u.TotalTokens = usageObj.TotalTokens
			}
			applyListPricing(u, t.req.RouteMeta.Pricing)
			t.usage = u
			emitUsage = u
		}
		t.turnCompleted = true
		t.inputClosed = true
		t.stopReason = firstNonEmpty(status, "completed")
		if strings.EqualFold(status, "interrupted") || strings.EqualFold(status, "cancelled") {
			t.cancelled.Store(true)
		} else if strings.EqualFold(status, "failed") || errObj != nil {
			if errObj != nil {
				t.errCode = firstNonEmpty(errObj.Code, "codex_turn_failed")
				t.errMessage = firstNonEmpty(errObj.Message, "Codex turn failed")
				t.failure = codexErrorInfo(errObj.Info)
			} else {
				t.errCode = "codex_turn_failed"
				t.errMessage = "Codex turn failed"
			}
		}
		t.mu.Unlock()

		if emitUsage != nil {
			t.cb.emit(protocol.StreamEvent{
				Type:            "turn_usage",
				TurnID:          t.req.TurnID,
				Usage:           emitUsage,
				InputTokens:     &emitUsage.InputTokens,
				OutputTokens:    &emitUsage.OutputTokens,
				CacheReadTokens: &emitUsage.CacheReadTokens,
				ReasoningTokens: &emitUsage.ReasoningTokens,
				TotalTokens:     &emitUsage.TotalTokens,
				CostUSD:         &emitUsage.CostUSD,
			})
		}
		t.signalComplete()

	case "error":
		var p struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			WillRetry bool   `json:"willRetry"`
		}
		if json.Unmarshal(params, &p) == nil && !p.WillRetry && p.Message != "" {
			t.mu.Lock()
			t.errCode = firstNonEmpty(p.Code, "codex_error")
			t.errMessage = p.Message
			t.mu.Unlock()
		}
	}
}

type codexTurnError struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
}

func (t *codexAppServerTurn) handleRateLimitsUpdated(params json.RawMessage) {
	var p struct {
		RateLimits struct {
			Primary *struct {
				UsedPercent        float64 `json:"usedPercent"`
				WindowDurationMins int     `json:"windowDurationMins"`
				ResetsAt           any     `json:"resetsAt"`
			} `json:"primary"`
			Secondary *struct {
				UsedPercent        float64 `json:"usedPercent"`
				WindowDurationMins int     `json:"windowDurationMins"`
				ResetsAt           any     `json:"resetsAt"`
			} `json:"secondary"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}

	windows := make([]protocol.QuotaWindow, 0, 2)
	if w := p.RateLimits.Primary; w != nil {
		used := clampPercent(w.UsedPercent)
		mins := w.WindowDurationMins
		if mins <= 0 {
			mins = 300
		}
		windows = append(windows, protocol.QuotaWindow{
			ID:            "5h",
			Label:         "5h",
			WindowMinutes: &mins,
			UsedPercent:   used,
			LeftPercent:   clampPercent(100.0 - used),
			ResetsAt:      ParseResetTimestamp(w.ResetsAt),
		})
	}
	if w := p.RateLimits.Secondary; w != nil {
		used := clampPercent(w.UsedPercent)
		mins := w.WindowDurationMins
		if mins <= 0 {
			mins = 7 * 24 * 60
		}
		windows = append(windows, protocol.QuotaWindow{
			ID:            "7d",
			Label:         "7d",
			WindowMinutes: &mins,
			UsedPercent:   used,
			LeftPercent:   clampPercent(100.0 - used),
			ResetsAt:      ParseResetTimestamp(w.ResetsAt),
		})
	}
	if len(windows) == 0 {
		return
	}
	t.mu.Lock()
	t.limitResetsAt = usedUpUntil(windows)
	t.mu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:     "rate_limit_updated",
		TurnID:   t.req.TurnID,
		Provider: "codex",
		TargetID: t.req.TargetID,
		Windows:  windows,
	})
}

// turnAnswered notes Codex's id of the turn and counts the updates that came before it was known.
func (t *codexAppServerTurn) turnAnswered(codexTurnID string) {
	t.usageMu.Lock()
	defer t.usageMu.Unlock()
	t.mu.Lock()
	t.codexTurnID = codexTurnID
	t.mu.Unlock()
	t.usageReady = true
	for _, params := range t.earlyUsage {
		t.countTokenUsage(params)
	}
	t.earlyUsage = nil
}

func (t *codexAppServerTurn) handleTokenUsageUpdated(params json.RawMessage) {
	t.usageMu.Lock()
	defer t.usageMu.Unlock()
	if !t.usageReady {
		t.earlyUsage = append(t.earlyUsage, params)
		return
	}
	t.countTokenUsage(params)
}

// countTokenUsage adds an update to the turn's usage and reports it. Callers hold usageMu.
func (t *codexAppServerTurn) countTokenUsage(params json.RawMessage) {
	var p struct {
		ThreadID   string `json:"threadId"`
		TurnID     string `json:"turnId"`
		TokenUsage struct {
			Total *struct {
				InputTokens           int64 `json:"inputTokens"`
				CachedInputTokens     int64 `json:"cachedInputTokens"`
				OutputTokens          int64 `json:"outputTokens"`
				ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
				TotalTokens           int64 `json:"totalTokens"`
			} `json:"total"`
			Last *struct {
				InputTokens           int64 `json:"inputTokens"`
				CachedInputTokens     int64 `json:"cachedInputTokens"`
				OutputTokens          int64 `json:"outputTokens"`
				ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
				TotalTokens           int64 `json:"totalTokens"`
			} `json:"last"`
			ModelContextWindow int `json:"modelContextWindow"`
		} `json:"tokenUsage"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	type rawUsage = struct {
		InputTokens           int64 `json:"inputTokens"`
		CachedInputTokens     int64 `json:"cachedInputTokens"`
		OutputTokens          int64 `json:"outputTokens"`
		ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
		TotalTokens           int64 `json:"totalTokens"`
	}
	counters := func(r *rawUsage) *protocol.UsageCounters {
		if r == nil {
			return nil
		}
		c := codexUsageCounters(r.InputTokens, r.CachedInputTokens, r.OutputTokens, r.ReasoningOutputTokens)
		return &c
	}
	total := counters((*rawUsage)(p.TokenUsage.Total))
	last := counters((*rawUsage)(p.TokenUsage.Last))
	if total == nil && last == nil {
		return
	}

	t.mu.Lock()
	sessionID, codexTurnID := t.sessionID, t.codexTurnID
	t.mu.Unlock()
	// Sub-agents are Codex threads of their own on the same connection, with their own totals.
	isMain := p.ThreadID == "" || sessionID == "" || p.ThreadID == sessionID
	window := int64(p.TokenUsage.ModelContextWindow)
	var snap *protocol.UsageSnapshot
	switch {
	case total == nil: // only per-request usage: sum it over the turn
		t.lastUsageAccum = addCounters(t.lastUsageAccum, *last)
	case !isMain:
		m := t.subUsage[p.ThreadID]
		if m == nil {
			m = &codexMeter{}
			if t.subUsage == nil {
				t.subUsage = map[string]*codexMeter{}
			}
			t.subUsage[p.ThreadID] = m
		}
		m.add(*total, last, nil)
	case !t.mainUsage.counting && p.TurnID != "" && codexTurnID != "" && p.TurnID != codexTurnID:
		t.mainUsage.before(*total)
		return
	default:
		t.mainUsage.add(*total, last, codexStoredTotal(t.req.UsageBaseline, sessionID))
		snap = codexUsageSnapshot(sessionID, *total)
	}
	own := t.mainUsage.used()
	if !codexUsagePossible(own, t.mainUsage.requests, window) {
		if !t.mainUsage.dropped {
			t.mainUsage.dropped = true
			logCodexUsageImpossible(t.req)
		}
		own = protocol.UsageCounters{}
	}
	turnCounters := addCounters(t.lastUsageAccum, own)
	for _, m := range t.subUsage {
		turnCounters = addCounters(turnCounters, m.used())
	}

	u := openAITurnUsage(turnCounters)
	applyListPricing(u, t.req.RouteMeta.Pricing)
	if p.TokenUsage.ModelContextWindow > 0 {
		cw := p.TokenUsage.ModelContextWindow
		u.ContextWindow = &cw
		if last != nil && isMain {
			// The latest request's prompt (input already includes cached input), never the
			// turn's summed counters (TON-159).
			u.ContextUsedPercent, u.ContextUsedTokens = contextUsage(last.Input, cw)
		}
	}

	t.mu.Lock()
	if !isMain && t.usage != nil {
		// How full the window is stays the main agent's reading.
		u.ContextUsedPercent, u.ContextUsedTokens, u.ContextWindow = t.usage.ContextUsedPercent, t.usage.ContextUsedTokens, t.usage.ContextWindow
	}
	t.usage = u
	t.mu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:               "turn_usage",
		TurnID:             t.req.TurnID,
		Usage:              u,
		InputTokens:        &u.InputTokens,
		OutputTokens:       &u.OutputTokens,
		CacheReadTokens:    &u.CacheReadTokens,
		ReasoningTokens:    &u.ReasoningTokens,
		TotalTokens:        &u.TotalTokens,
		ContextUsedPercent: u.ContextUsedPercent,
		ContextUsedTokens:  u.ContextUsedTokens,
		ContextWindow:      u.ContextWindow,
		UsageSnapshot:      snap,
	})
}
