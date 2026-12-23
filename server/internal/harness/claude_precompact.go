package harness

// Pre-turn compaction (TON-329). Claude Code decides auto-compaction from the token usage the
// model route reports. Some routes under-report it (a gateway that answers tool_use responses
// with zero usage, or reports its own upstream session instead of the request it received), so
// Claude Code believes the session is nearly empty while every request carries the whole local
// transcript, past the model's window. Each request then takes minutes, steers wait that long
// in the queue, and the session never shrinks.
//
// Claude Code's own `get_context_usage` counts the local transcript, independent of the route.
// Before a turn resumes a session, the coordinator asks it how full the session is and, when it
// is at or above the threshold, runs `/compact` in a short-lived process on the same session
// first. The turn then resumes the compacted session.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// PreTurnCompactPercent is the session fill (Claude Code's own count, percent of the model's
// window) at which the next turn compacts before it starts. It sits below Claude Code's own
// trigger (CLAUDE_AUTOCOMPACT_PCT_OVERRIDE) so a route that reports usage correctly has already
// compacted by itself and never reaches it.
const PreTurnCompactPercent = 90

// preTurnCompactTimeout bounds a `/compact` run. Summarizing a full 1M-token session through a
// gateway took 8 minutes once (TH-74, 2026-12-21).
const preTurnCompactTimeout = 15 * time.Minute

// ClaudeCompactResult is what a `/compact` run reported.
type ClaudeCompactResult struct {
	PreTokens  int64
	PostTokens int64
}

// ShouldPreTurnCompact reports whether a Claude Code session this full compacts before the next
// turn. A zero window means Claude Code reported no window: never compact on a guess.
func ShouldPreTurnCompact(usedTokens, maxTokens int64, percent float64) bool {
	if maxTokens <= 0 || usedTokens <= 0 {
		return false
	}
	if percent <= 0 {
		percent = float64(usedTokens) / float64(maxTokens) * 100
	}
	return percent >= PreTurnCompactPercent
}

// CompactClaudeSession runs `/compact` on req's session in a short-lived Claude Code process
// with the turn's model and route. The session file is updated in place (the same session ID
// resumes the compacted conversation). It returns once Claude Code finished compacting.
func CompactClaudeSession(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest) (*ClaudeCompactResult, error) {
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}
	sid := strings.TrimSpace(req.ProviderSessionID)
	if sid == "" {
		return nil, errors.New("no session to compact")
	}
	runCtx, cancel := context.WithTimeout(ctx, preTurnCompactTimeout)
	defer cancel()

	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--resume", sid,
	}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	env := BuildRouteEnv(protocol.HarnessClaudeCode, req)
	proc, err := req.startAgent(runCtx, execTarget, target.ExecRequest{
		Command: "claude",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     env,
	})
	if err != nil {
		return nil, fmt.Errorf("spawn claude compaction: %w", err)
	}
	defer func() {
		_ = proc.Cancel()
		_ = proc.Wait()
	}()
	stderrBuf := newCappedBuffer(16 * 1024)
	go func() {
		if proc.Stderr != nil {
			_, _ = io.Copy(stderrBuf, proc.Stderr)
			_ = proc.Stderr.Close()
		}
	}()
	if proc.Stdin == nil {
		return nil, errors.New("claude stdin unavailable")
	}
	initBytes, _ := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": "init-" + uuid.NewString(),
		"request":    map[string]any{"subtype": "initialize"},
	})
	cmdBytes, _ := json.Marshal(map[string]any{
		"type": "user",
		"uuid": uuid.NewString(),
		"message": map[string]any{
			"role":    "user",
			"content": []map[string]any{{"type": "text", "text": "/compact"}},
		},
	})
	wire := append(append(append(initBytes, '\n'), cmdBytes...), '\n')
	if _, err := proc.Stdin.Write(wire); err != nil {
		return nil, fmt.Errorf("write claude compaction request: %w", err)
	}
	// One command only: EOF on stdin lets Claude Code exit after its result.
	_ = proc.Stdin.Close()

	type outcome struct {
		res *ClaudeCompactResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := readClaudeCompaction(proc.Stdout)
		if err == nil && res == nil {
			err = errors.New("claude exited without finishing the compaction")
			if s := strings.TrimSpace(stderrBuf.String()); s != "" {
				err = fmt.Errorf("claude exited without finishing the compaction: %s", s)
			}
		}
		done <- outcome{res, err}
	}()
	select {
	case o := <-done:
		return o.res, o.err
	case <-runCtx.Done():
		return nil, runCtx.Err()
	}
}

// readClaudeCompaction reads a `/compact` run's stream-json output: `status: compacting`, then
// `compact_result` (success or failed with compact_error), a `compact_boundary` with the token
// counts, and a `result`. It returns the counts on success, an error on a failed compaction, and
// nil, nil when the stream ended first.
func readClaudeCompaction(r io.Reader) (*ClaudeCompactResult, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, InitialScannerBufferBytes), MaxScannerBufferBytes)
	var res *ClaudeCompactResult
	succeeded := false
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var f struct {
			Type            string `json:"type"`
			Subtype         string `json:"subtype"`
			CompactResult   string `json:"compact_result"`
			CompactError    string `json:"compact_error"`
			IsError         bool   `json:"is_error"`
			Result          any    `json:"result"`
			CompactMetadata *struct {
				PreTokens  int64 `json:"pre_tokens"`
				PostTokens int64 `json:"post_tokens"`
			} `json:"compact_metadata"`
		}
		if json.Unmarshal(line, &f) != nil {
			continue
		}
		switch {
		case f.Type == "system" && f.CompactResult != "":
			if !strings.EqualFold(f.CompactResult, "success") {
				msg := strings.TrimSpace(f.CompactError)
				if msg == "" {
					msg = "compaction " + f.CompactResult
				}
				return nil, errors.New(msg)
			}
			succeeded = true
			if res == nil {
				res = &ClaudeCompactResult{}
			}
		case f.Type == "system" && f.Subtype == "compact_boundary":
			succeeded = true
			if res == nil {
				res = &ClaudeCompactResult{}
			}
			if f.CompactMetadata != nil {
				res.PreTokens = f.CompactMetadata.PreTokens
				res.PostTokens = f.CompactMetadata.PostTokens
			}
		case f.Type == "result":
			if f.IsError && !succeeded {
				msg := strings.TrimSpace(fmt.Sprint(f.Result))
				if msg == "" || msg == "<nil>" {
					msg = "compaction failed"
				}
				return nil, errors.New(msg)
			}
			if succeeded {
				return res, nil
			}
		}
	}
	if succeeded {
		return res, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}
