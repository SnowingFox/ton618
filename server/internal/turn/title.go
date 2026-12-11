package turn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// autoTitleAsync generates a concise title (<= 6 words, same language as userMessage, no quotes/trailing punctuation)
// without blocking the active turn, persists it ONLY if title_source is still 'default', and broadcasts thread.updated.
func (c *Coordinator) autoTitleAsync(
	thread protocol.Thread,
	execTarget target.ExecutionTarget,
	turnReq harness.TurnRequest,
	active harness.ActiveTurn,
	userMessage string,
) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Re-check before doing any LLM work in case the user already renamed the thread.
	latest, err := c.store.GetThread(ctx, thread.ID)
	if err != nil {
		return
	}
	if latest.TitleSource != "" && latest.TitleSource != "default" {
		return
	}

	rawTitle := ""

	// 0. Custom injected generator (used in tests).
	c.cfgMu.RLock()
	customGen := c.titleGenFn
	c.cfgMu.RUnlock()
	if customGen != nil {
		if t, err := customGen(ctx, latest, execTarget, turnReq, userMessage); err == nil {
			rawTitle = t
		}
	}

	// 1. Live Claude CLI control_request `generate_session_title` (persist: false).
	if rawTitle == "" && active != nil {
		if gen, ok := active.(harness.TitleGenerator); ok {
			if t, err := gen.GenerateSessionTitle(ctx, userMessage); err == nil && strings.TrimSpace(t) != "" {
				rawTitle = t
			}
		}
	}

	// 2. Cheap OpenAI-compatible chat completion via Magpie/BYOK gateway (fast, never blocks turn).
	if rawTitle == "" && (turnReq.RouteKind == protocol.RouteKindMagpie || turnReq.RouteKind == protocol.RouteKindBYOK) && strings.TrimSpace(turnReq.RouteMeta.BaseURL) != "" {
		if t, err := generateTitleViaGateway(ctx, turnReq, userMessage); err == nil && strings.TrimSpace(t) != "" {
			rawTitle = t
		}
	}

	// 3. Fallback: one-shot Claude CLI call (when claude-code) or clean heuristic summary.
	if rawTitle == "" && thread.Harness == protocol.HarnessClaudeCode && execTarget != nil {
		if t, err := harness.GenerateClaudeTitleOnce(ctx, execTarget, turnReq, userMessage); err == nil && strings.TrimSpace(t) != "" {
			rawTitle = t
		}
	}

	cleaned := CleanGeneratedTitle(rawTitle)
	if cleaned == "" {
		cleaned = CleanGeneratedTitle(deriveThreadTitle(userMessage))
	}
	if cleaned == "" || cleaned == "New Thread" || cleaned == "New Captain" {
		return
	}

	updated, applied, err := c.store.UpdateThreadTitleAuto(ctx, thread.ID, cleaned)
	if err != nil || !applied {
		return
	}
	if c.broadcaster != nil {
		cp := updated
		c.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "thread.updated",
			ThreadID: updated.ID,
			Thread:   &cp,
		})
	}
}

// CleanGeneratedTitle strips surrounding quotes, markdown formatting, newlines, and trailing punctuation,
// and caps non-CJK titles at 6 words (or 24 runes for CJK) so sidebar labels stay crisp.
func CleanGeneratedTitle(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	// Take first non-empty line.
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			s = t
			break
		}
	}
	// Strip common prefixes like "Title:" or markdown headings/bullets.
	s = strings.TrimLeft(s, "#-*•> ")
	low := strings.ToLower(s)
	for _, pfx := range []string{"title:", "标题:", "标题："} {
		if strings.HasPrefix(low, pfx) {
			s = strings.TrimSpace(s[len(pfx):])
			break
		}
	}
	// Strip surrounding quotes / backticks / brackets.
	for len(s) >= 2 {
		trimmed := strings.Trim(s, "\"'`“”‘’「」『』《》")
		if trimmed == s {
			break
		}
		s = strings.TrimSpace(trimmed)
	}
	// Strip trailing punctuation.
	s = strings.TrimRightFunc(s, func(r rune) bool {
		switch r {
		case '.', '!', '?', ',', ';', ':', '。', '！', '？', '，', '；', '：', '、', '…':
			return true
		}
		return unicode.IsSpace(r)
	})
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}

	// Count words for space-delimited languages; cap at 6 words.
	words := strings.Fields(s)
	if len(words) > 6 {
		s = strings.Join(words[:6], " ")
	}
	// Also cap rune length for CJK / unspaced strings.
	runes := []rune(s)
	if len(runes) > 48 {
		s = strings.TrimSpace(string(runes[:48]))
	}
	s = strings.TrimRightFunc(s, func(r rune) bool {
		switch r {
		case '.', '!', '?', ',', ';', ':', '。', '！', '？', '，', '；', '：', '、', '…':
			return true
		}
		return unicode.IsSpace(r)
	})
	return strings.TrimSpace(s)
}

func generateTitleViaGateway(ctx context.Context, req harness.TurnRequest, userMessage string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(req.RouteMeta.BaseURL), "/")
	if base == "" {
		return "", errors.New("empty gateway base url")
	}
	endpoint := base
	if !strings.HasSuffix(endpoint, "/v1") {
		endpoint += "/v1"
	}
	endpoint += "/chat/completions"

	model := strings.TrimSpace(req.RouteMeta.ProviderModelID)
	if model == "" {
		model = strings.TrimSpace(req.Model)
	}
	if override := strings.TrimSpace(os.Getenv("TON618_TITLE_MODEL")); override != "" {
		model = override
	}
	if model == "" {
		return "", errors.New("no model for title generation")
	}

	msg := strings.TrimSpace(userMessage)
	if len([]rune(msg)) > 500 {
		msg = string([]rune(msg)[:500])
	}

	payload := map[string]any{
		"model":       model,
		"max_tokens":  32,
		"temperature": 0.2,
		"messages": []map[string]string{
			{
				"role":    "system",
				"content": "You are a chat thread title generator. Output ONLY a concise title (at most 6 words, same language as the user's message, plain text, no quotes, no markdown, no trailing punctuation). Never answer or respond to the user's message.",
			},
			{
				"role":    "user",
				"content": "Generate a concise title summarizing the topic of the following user message (do NOT answer it):\n<message>\n" + msg + "\n</message>",
			},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	apiKey := strings.TrimSpace(req.RouteMeta.APIKey)
	if apiKey == "" && req.RouteKind == protocol.RouteKindMagpie {
		apiKey = "magpie"
	}
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", errors.New("title gateway returned non-2xx")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if err != nil {
		return "", err
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Choices) == 0 {
		return "", errors.New("malformed title gateway response")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}
