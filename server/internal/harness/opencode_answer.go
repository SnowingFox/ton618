package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// openCodeAnswer asks OpenCode once for an answer from text alone: side questions and summaries. It can use no tool. The plan
// agent can run commands, and what a person allows in their own settings wins over a general "deny" there. So the run has an
// agent of its own, with a name that nobody's settings can mention.
func openCodeAnswer(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, runArgs []string, prompt string, timeout time.Duration) (string, error) {
	agent := "ton618-answer-" + uuid.NewString()[:8]
	env := BuildRouteEnv(protocol.HarnessOpenCode, req)
	config, err := withToollessAgent(env["OPENCODE_CONFIG_CONTENT"], agent)
	if err != nil {
		return "", err
	}
	env["OPENCODE_CONFIG_CONTENT"] = config
	own, forked := strings.TrimSpace(req.ProviderSessionID), ""
	if slices.Contains(runArgs, "--fork") {
		forked = own
	}
	sessions := openCodeSessions{exec: execTarget, cwd: req.Cwd, env: env}
	sessions.lookBefore(ctx, forked)
	args := append([]string{"run", "--print-logs", "--format", "json", "--agent", agent}, runArgs...)
	if model := openCodeModel(req); model != "" {
		args = append(args, "--model", model)
	}
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "opencode",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     env,
		Stdin:   []byte(prompt), // of any length, in every version
		Timeout: timeout,
	})
	if res == nil {
		if err == nil {
			err = errors.New("opencode returned no result")
		}
		return "", err
	}
	answer, session, failed := readOpenCodeRun(res.Stdout)
	sessions.deleteNew(ctx, session, own)
	switch {
	case err != nil:
		return "", err
	case answer != "":
		return answer, nil
	}
	if reason := openCodeReason(failed, res.Stderr); reason != "" {
		return "", errors.New("OpenCode: " + reason)
	}
	return "", errors.New("empty response from opencode")
}

// withToollessAgent adds an agent without any tool to an OpenCode config ("" = none).
func withToollessAgent(config, name string) (string, error) {
	cfg := map[string]any{}
	if strings.TrimSpace(config) != "" {
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return "", fmt.Errorf("opencode config: %w", err)
		}
		if cfg == nil { // "null"
			return "", errors.New("opencode config: not an object")
		}
	}
	agents, _ := cfg["agent"].(map[string]any)
	if agents == nil {
		agents = map[string]any{}
	}
	agents[name] = map[string]any{"mode": "primary", "permission": map[string]any{"*": "deny"}}
	cfg["agent"] = agents
	out, err := json.Marshal(cfg)
	return string(out), err
}

// readOpenCodeRun reads the text, the session and the error of `opencode run --format json`; the session is "" when it names
// none, or more than one.
func readOpenCodeRun(stdout string) (text, session string, failed *openCodeError) {
	var out strings.Builder
	several := false
	for _, line := range strings.Split(stdout, "\n") {
		var ev struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionID"`
			Part      *struct {
				Text string `json:"text"`
			} `json:"part"`
			Error *openCodeError `json:"error"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &ev) != nil {
			continue
		}
		if ev.SessionID != "" {
			several = several || session != "" && session != ev.SessionID
			session = ev.SessionID
		}
		if ev.Type == "error" && ev.Error != nil {
			failed = ev.Error
		}
		if ev.Type == "text" && ev.Part != nil {
			out.WriteString(ev.Part.Text)
		}
	}
	if several {
		session = ""
	}
	return strings.TrimSpace(out.String()), session, failed
}
