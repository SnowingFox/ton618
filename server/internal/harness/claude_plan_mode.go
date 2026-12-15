package harness

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Plan mode the agent enters on its own. A turn the user started in plan mode has Mode "plan";
// Claude Code can also switch itself into plan mode mid-turn with its EnterPlanMode tool, which
// it reports as a system status frame with permissionMode "plan". The harness follows that so an
// ExitPlanMode in such a turn is held for review like any other plan (TH-404: it used to be
// allowed at once, the agent carried on building, and the card still offered Build).

func (t *claudeActiveTurn) notePermissionMode(mode string) {
	mode = strings.TrimSpace(mode)
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	switch mode {
	case "plan":
		if t.req.Mode != "plan" {
			t.agentPlanMode = true
		}
	case "":
	default:
		t.agentPlanMode = false
	}
}

func (t *claudeActiveTurn) inAgentPlanMode() bool {
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	return t.agentPlanMode
}

// planStatusFor is the plan_proposed status for a harness that only plans when asked to (Codex,
// OpenCode): empty (held for review) in a plan-mode turn, "proceeding" otherwise, because the
// agent does not stop for a plan it writes in a normal turn.
func planStatusFor(req TurnRequest) string {
	if req.Mode == "plan" {
		return ""
	}
	return string(protocol.PlanProceeding)
}
