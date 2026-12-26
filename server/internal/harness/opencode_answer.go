package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	args := append([]string{"run", "--format", "json", "--agent", agent}, runArgs...)
	if model := EffectiveModelID(req); model != "" {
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
	answer, session := readOpenCodeRun(res.Stdout)
	if session != strings.TrimSpace(req.ProviderSessionID) && sessionIDPattern.MatchString(session) {
		deleteOpenCodeSession(ctx, execTarget, req.Cwd, env, session)
	}
	switch {
	case err != nil:
		return "", err
	case answer != "":
		return answer, nil
	case strings.TrimSpace(res.Stderr) != "":
		return "", errors.New(truncateString(strings.TrimSpace(res.Stderr), 400))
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

// readOpenCodeRun reads the text and the session of `opencode run --format json`.
func readOpenCodeRun(stdout string) (text, session string) {
	var out strings.Builder
	for _, line := range strings.Split(stdout, "\n") {
		var ev struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionID"`
			Part      *struct {
				Text string `json:"text"`
			} `json:"part"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &ev) != nil {
			continue
		}
		if ev.SessionID != "" {
			session = ev.SessionID
		}
		if ev.Type == "text" && ev.Part != nil {
			out.WriteString(ev.Part.Text)
		}
	}
	return strings.TrimSpace(out.String()), session
}

// deleteOpenCodeSession takes the session of one answer out of the person's list. When it fails, the session just stays there.
// Without --standalone newer versions leave a background service behind. Older ones don't know the flag: they delete nothing
// and print their options, and only then the command runs without it.
func deleteOpenCodeSession(ctx context.Context, execTarget target.ExecutionTarget, cwd string, env map[string]string, session string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	run := func(args ...string) *target.ExecResult {
		res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: "opencode", Args: append([]string{"session", "delete"}, args...), Cwd: cwd, Env: env, Timeout: 10 * time.Second})
		if err != nil {
			return nil
		}
		return res
	}
	res := run("--standalone", session)
	if res == nil || res.ExitCode == 0 {
		return
	}
	if said := res.Stdout + res.Stderr; strings.Contains(said, "--help") && !strings.Contains(said, "--standalone") {
		run(session)
	}
}
