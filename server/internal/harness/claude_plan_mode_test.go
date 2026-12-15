package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// agentPlanModeCLI mimics Claude Code in a normal turn where the agent calls EnterPlanMode
// itself (status frame permissionMode "plan"), then ExitPlanMode. It records the answer the
// harness gives to the ExitPlanMode permission request.
func agentPlanModeCLI(enterPlan bool, decision *string, mu *sync.Mutex) *mockExecTarget {
	return &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			if !sc.Scan() || !sc.Scan() {
				return errors.New("expected init + user frames")
			}
			if enterPlan {
				writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_use", "id": "call_enter", "name": "EnterPlanMode", "input": map[string]any{}},
				}}})
				writeJSON(stdout, map[string]any{"type": "system", "subtype": "status", "status": nil, "permissionMode": "plan"})
				writeJSON(stdout, map[string]any{"type": "user", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "call_enter", "content": "Entered plan mode."},
				}}})
			}
			writeJSON(stdout, map[string]any{
				"type":       "control_request",
				"request_id": "req-exit",
				"request": map[string]any{
					"subtype":     "can_use_tool",
					"tool_name":   "ExitPlanMode",
					"tool_use_id": "call_exit",
					"input":       map[string]any{"plan": "# Flows v3\n\n- strip\n- canvas"},
				},
			})
			for sc.Scan() {
				var frame map[string]any
				if json.Unmarshal(sc.Bytes(), &frame) != nil || frame["type"] != "control_response" {
					continue
				}
				resp, _ := frame["response"].(map[string]any)
				inner, _ := resp["response"].(map[string]any)
				b, _ := inner["behavior"].(string)
				mu.Lock()
				*decision = b
				mu.Unlock()
				break
			}
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
			return nil
		},
	}
}

func runAgentPlanTurn(t *testing.T, enterPlan, autoProceed bool) (string, *protocol.StreamEvent) {
	t.Helper()
	var mu sync.Mutex
	var decision string
	var proposed *protocol.StreamEvent
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), agentPlanModeCLI(enterPlan, &decision, &mu),
		harness.TurnRequest{TurnID: "turn-agent-plan", Prompt: "plan the flows tab", Mode: "normal", AutoProceedPlans: autoProceed},
		harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "plan_proposed" {
				cp := ev
				mu.Lock()
				proposed = &cp
				mu.Unlock()
			}
		}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_, _ = active.Wait()
	mu.Lock()
	defer mu.Unlock()
	if proposed == nil {
		t.Fatal("expected a plan_proposed event")
	}
	return decision, proposed
}

// TH-404: the agent entered plan mode by itself in a normal turn. Its plan must wait for the
// person (ExitPlanMode denied, card offers Build) instead of the agent building straight away
// while the card still asks for review.
func TestClaudeAgentEnteredPlanModeHoldsPlanForReview(t *testing.T) {
	decision, proposed := runAgentPlanTurn(t, true, false)
	if decision != "deny" {
		t.Fatalf("ExitPlanMode should be held for review (deny), got %q", decision)
	}
	if proposed.Status != "" {
		t.Fatalf("a held plan is a review request (no status), got %q", proposed.Status)
	}
}

// Crew threads under a captain have no person watching each turn: the agent carries on and the
// plan is recorded as proceeding (no Build button that would fight the running turn).
func TestClaudeAgentEnteredPlanModeProceedsForCrew(t *testing.T) {
	decision, proposed := runAgentPlanTurn(t, true, true)
	if decision != "allow" {
		t.Fatalf("crew plan should proceed (allow), got %q", decision)
	}
	if proposed.Status != string(protocol.PlanProceeding) {
		t.Fatalf("crew plan status = %q, want proceeding", proposed.Status)
	}
}

// ExitPlanMode without plan mode (no EnterPlanMode, normal turn) keeps going as before.
func TestClaudeExitPlanModeOutsidePlanModeProceeds(t *testing.T) {
	decision, proposed := runAgentPlanTurn(t, false, false)
	if decision != "allow" {
		t.Fatalf("want allow outside plan mode, got %q", decision)
	}
	if proposed.Status != string(protocol.PlanProceeding) {
		t.Fatalf("status = %q, want proceeding", proposed.Status)
	}
}
