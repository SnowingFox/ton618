package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// writeAttemptCLI mimics Claude Code trying to change files: it asks permission for Write,
// Edit and a mutating Bash command, then ExitPlanMode, and records the behavior the harness
// answers with for each request.
func writeAttemptCLI(answers map[string]string, mu *sync.Mutex) *mockExecTarget {
	type ask struct {
		id, tool string
		input    map[string]any
	}
	asks := []ask{
		{"req-write", "Write", map[string]any{"file_path": "/repo/main.go", "content": "package main"}},
		{"req-edit", "Edit", map[string]any{"file_path": "/repo/main.go", "old_string": "a", "new_string": "b"}},
		{"req-bash", "Bash", map[string]any{"command": "git commit -am wip && git push"}},
		{"req-exit", "ExitPlanMode", map[string]any{"plan": "# Change main.go"}},
	}
	return &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			if !sc.Scan() || !sc.Scan() {
				return errors.New("expected init + user frames")
			}
			for _, a := range asks {
				writeJSON(stdout, map[string]any{
					"type":       "control_request",
					"request_id": a.id,
					"request": map[string]any{
						"subtype":     "can_use_tool",
						"tool_name":   a.tool,
						"tool_use_id": "call-" + a.id,
						"input":       a.input,
					},
				})
				for sc.Scan() {
					var frame map[string]any
					if json.Unmarshal(sc.Bytes(), &frame) != nil || frame["type"] != "control_response" {
						continue
					}
					resp, _ := frame["response"].(map[string]any)
					if resp["request_id"] != a.id {
						continue
					}
					inner, _ := resp["response"].(map[string]any)
					b, _ := inner["behavior"].(string)
					mu.Lock()
					answers[a.tool] = b
					mu.Unlock()
					break
				}
			}
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}
}

// TON-163: a side thread is read-only. The harness runs Claude Code in plan mode (never with
// --dangerously-skip-permissions) and refuses every write, edit, mutating command and
// ExitPlanMode, without asking anyone, even though the thread's permission mode says bypass.
func TestClaudeReadOnlyTurnRefusesWrites(t *testing.T) {
	var mu sync.Mutex
	answers := map[string]string{}
	exec := writeAttemptCLI(answers, &mu)
	approvals := 0
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), exec,
		harness.TurnRequest{
			TurnID: "turn-side", Prompt: "fix main.go", Mode: "normal", ReadOnly: true,
			PermissionMode: "bypassPermissions",
		},
		harness.Callbacks{
			OnEvent: func(protocol.StreamEvent) {},
			OnApproval: func(context.Context, harness.ApprovalRequest) (string, error) {
				mu.Lock()
				approvals++
				mu.Unlock()
				return string(protocol.ApprovalDecisionApprove), nil
			},
		})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_, _ = active.Wait()

	exec.mu.Lock()
	args := exec.requests[0].Args
	exec.mu.Unlock()
	if i := slices.Index(args, "--permission-mode"); i < 0 || args[i+1] != "plan" {
		t.Fatalf("read-only turn must run in plan mode, args=%v", args)
	}
	if slices.Contains(args, "--dangerously-skip-permissions") {
		t.Fatalf("read-only turn must not skip permissions, args=%v", args)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, tool := range []string{"Write", "Edit", "Bash", "ExitPlanMode"} {
		if answers[tool] != "deny" {
			t.Errorf("%s in a read-only turn: want deny, got %q", tool, answers[tool])
		}
	}
	if approvals != 0 {
		t.Errorf("read-only refusals must not ask for approval (asked %d times)", approvals)
	}
}

// The Codex fallback runs `codex exec` in the read-only sandbox, never bypassing it.
func TestCodexReadOnlyTurnUsesReadOnlySandbox(t *testing.T) {
	// The app-server handshake fails against this mock (it exits at once), so the runner
	// falls back to `codex exec`.
	exec := &mockExecTarget{handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
		if slices.Contains(req.Args, "app-server") {
			return errors.New("no app-server")
		}
		writeJSON(stdout, map[string]any{"type": "turn.completed"})
		return nil
	}}
	r := harness.NewCodexRunner(nil)
	active, err := r.StartTurn(context.Background(), exec, harness.TurnRequest{
		TurnID: "turn-side", Prompt: "look around", ReadOnly: true, PermissionMode: "bypassPermissions",
	}, harness.Callbacks{OnEvent: func(protocol.StreamEvent) {}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_, _ = active.Wait()
	exec.mu.Lock()
	defer exec.mu.Unlock()
	var args []string
	for _, req := range exec.requests {
		if req.Command == "codex" {
			args = req.Args
		}
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--sandbox read-only") || strings.Contains(joined, "dangerously-bypass") {
		t.Fatalf("read-only codex turn must use the read-only sandbox, args=%v", args)
	}
}

// TON-435: `codex exec resume` refuses --sandbox with exit 2, `codex exec --sandbox … resume` takes it.
func TestCodexExecSandboxStandsBeforeResume(t *testing.T) {
	for name, tc := range map[string]struct {
		req  harness.TurnRequest
		want string
	}{
		"read-only": {harness.TurnRequest{ReadOnly: true, PermissionMode: "bypassPermissions"}, "exec --sandbox read-only resume sid --json"},
		"plan":      {harness.TurnRequest{Mode: "plan", PermissionMode: "bypassPermissions"}, "exec --sandbox read-only resume sid --json"},
		"workspace": {harness.TurnRequest{PermissionMode: "plan"}, "exec --sandbox workspace-write resume sid --json"},
		"bypass":    {harness.TurnRequest{PermissionMode: "bypassPermissions"}, "exec resume sid --json --dangerously-bypass-approvals-and-sandbox"},
	} {
		t.Run(name, func(t *testing.T) {
			exec := &mockExecTarget{handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
				if req.Args[0] != "exec" {
					return errors.New("no app-server")
				}
				writeJSON(stdout, map[string]any{"type": "turn.completed"})
				return nil
			}}
			tc.req.TurnID, tc.req.Prompt, tc.req.ProviderSessionID = "turn", "go on", "sid"
			active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), exec, tc.req, harness.Callbacks{})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = active.Wait()
			exec.mu.Lock()
			defer exec.mu.Unlock()
			if got := strings.Join(exec.requests[len(exec.requests)-1].Args, " "); !strings.HasPrefix(got, tc.want) {
				t.Errorf("args %q, want %q first", got, tc.want)
			}
		})
	}
}

// The OpenCode fallback runs the plan agent without --auto approvals.
func TestOpenCodeReadOnlyTurnUsesPlanAgent(t *testing.T) {
	// The ACP handshake fails against this mock, so the runner falls back to `opencode run`.
	exec := &mockExecTarget{handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, _, _ io.Writer) error {
		if slices.Contains(req.Args, "acp") {
			return errors.New("no acp")
		}
		return nil
	}}
	r := harness.NewOpenCodeRunner(nil)
	active, err := r.StartTurn(context.Background(), exec, harness.TurnRequest{
		TurnID: "turn-side", Prompt: "look around", ReadOnly: true, PermissionMode: "bypassPermissions",
	}, harness.Callbacks{OnEvent: func(protocol.StreamEvent) {}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_, _ = active.Wait()
	exec.mu.Lock()
	defer exec.mu.Unlock()
	var args []string
	for _, req := range exec.requests {
		if req.Command == "opencode" {
			args = req.Args
		}
	}
	if i := slices.Index(args, "--agent"); i < 0 || args[i+1] != "plan" {
		t.Fatalf("read-only opencode turn must use the plan agent, args=%v", args)
	}
	if slices.Contains(args, "--auto") {
		t.Fatalf("read-only opencode turn must not auto-approve, args=%v", args)
	}
}
