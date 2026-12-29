package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// handleSetOutcomeTasks replaces the task plan. The plan is a flow of the captain: the first
// call creates it (title = the outcome), later calls reshape it. Once running, a plan change from
// the captain goes through a flow proposal the owner accepts (the old plan keeps running).
// normalizeOutcomeTasks validates every task BEFORE anything is written (a bad cost must not leave
// a half-written plan) and stores keys the way flow steps do (NormalizeFlowStepKey, falling back to
// the title), so a task's effect and cost always find their step. Duplicate keys are refused.
func normalizeOutcomeTasks(tasks []protocol.OutcomeTask) ([]db.FlowStepInput, []protocol.FlowStepSpec, error) {
	steps := make([]db.FlowStepInput, 0, len(tasks))
	specs := make([]protocol.FlowStepSpec, 0, len(tasks))
	seen := map[string]bool{}
	for i := range tasks {
		t := &tasks[i]
		t.Title = strings.TrimSpace(t.Title)
		if t.Title == "" {
			return nil, nil, errors.New("every task needs a title")
		}
		key := db.NormalizeFlowStepKey(t.Key)
		if key == "" {
			key = db.NormalizeFlowStepKey(t.Title)
		}
		if key == "" {
			key = fmt.Sprintf("task-%d", i+1)
		}
		if seen[key] {
			return nil, nil, fmt.Errorf("two tasks share the key %q", key)
		}
		seen[key] = true
		t.Key = key
		if math.IsNaN(t.CostUSD) || math.IsInf(t.CostUSD, 0) || t.CostUSD < 0 || t.CostUSD > protocol.MaxOutcomeBudgetUSD {
			return nil, nil, fmt.Errorf("task %q: cost is between $0 and $1,000,000", t.Title)
		}
		if len(t.Effect) > 200 {
			return nil, nil, fmt.Errorf("task %q: keep the effect short", t.Title)
		}
		steps = append(steps, db.FlowStepInput{Key: key, Title: t.Title})
		specs = append(specs, protocol.FlowStepSpec{Key: key, Title: t.Title})
	}
	// Dependencies (TON-182): `after` names other tasks of this plan by key (or title). Unknown
	// keys and self-references are refused; the flow layer rejects cycles. Every step states its
	// edges (HasAfter), so re-planning can also remove one.
	for i := range tasks {
		var after []string
		for _, raw := range tasks[i].After {
			k := db.NormalizeFlowStepKey(raw)
			if k == "" {
				continue
			}
			if !seen[k] {
				return nil, nil, fmt.Errorf("task %q: --after %q is not a task of this plan", tasks[i].Title, raw)
			}
			if k == tasks[i].Key {
				return nil, nil, fmt.Errorf("task %q can't depend on itself", tasks[i].Title)
			}
			after = append(after, k)
		}
		tasks[i].After = after
		steps[i].After, steps[i].HasAfter = after, true
		specs[i].After = after
	}
	return steps, specs, nil
}

func (s *Server) handleSetOutcomeTasks(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	role, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain)
	if !ok {
		return
	}
	var in protocol.SetOutcomeTasksRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	if protocol.IsClosedOutcome(o.Status) {
		writeError(w, http.StatusConflict, "outcome_closed", o.Code+" is closed")
		return
	}
	if len(in.Tasks) == 0 || len(in.Tasks) > 30 {
		writeError(w, http.StatusBadRequest, "validation_error", "a plan has 1 to 30 tasks")
		return
	}
	ctx := s.issueActorContext(r)
	steps, specs, err := normalizeOutcomeTasks(in.Tasks)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	running := protocol.MayStartCrewWork(o.Status) || protocol.IsPausedOutcome(o.Status)
	proposes := role != outcomeRoleManager || s.planChangeWaits(r)
	switch {
	case st.FlowID == "":
		f, err := s.db.CreateFlow(ctx, db.NewFlow{
			WorkspaceID: o.WorkspaceID, CaptainID: o.CaptainID, Title: o.Title,
			Summary: "Plan for " + o.Code + ": " + o.Metric, RequestText: o.Goal, Steps: steps,
		})
		if err != nil {
			writeOutcomeError(w, err, "create plan failed")
			return
		}
		fid := f.ID
		if err := s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{FlowID: &fid, Events: []db.OutcomeEventInput{{Kind: "tasks_set", Summary: f.Code}}}); err != nil {
			writeOutcomeError(w, err, "outcome not found")
			return
		}
		s.broadcastFlowChanged(r, f.ID)
	case running && proposes:
		summary := firstNonEmpty(in.Summary, "Plan change for "+o.Code)
		spec := protocol.ApplyFlowSpecRequest{Steps: specs, Prune: true}
		if _, err := s.db.CreateFlowProposal(ctx, st.FlowID, protocol.CreateFlowProposalRequest{
			Kind: "other", Summary: summary, Spec: &spec,
		}); err != nil {
			writeOutcomeError(w, err, "plan change failed")
			return
		}
		_ = s.db.AddOutcomeEvent(ctx, o.ID, o.WorkspaceID, db.OutcomeEventInput{Kind: "plan_change", Summary: summary})
		s.broadcastFlowChanged(r, st.FlowID)
	default:
		if err := s.db.ApplyFlowSpec(ctx, st.FlowID, nil, nil, steps, true); err != nil {
			writeOutcomeError(w, err, "update plan failed")
			return
		}
		_ = s.db.AddOutcomeEvent(ctx, o.ID, o.WorkspaceID, db.OutcomeEventInput{Kind: "tasks_set"})
		s.broadcastFlowChanged(r, st.FlowID)
	}
	if err := s.db.SetOutcomeTaskMeta(ctx, o.ID, in.Tasks, !running || !proposes); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	s.respondOutcome(w, r, o.ID, &captain, nil)
}

func (s *Server) handleLinkOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
		return
	}
	var in protocol.LinkOutcomeRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// Unlinking drops a thread's spend from computed budget and can resume paused_budget:
	// restrict unlink:true to human managers so a captain cannot self-resume (TON-288).
	if in.Unlink {
		if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleManager); !ok ||
			!s.requirePerson(w, r, appAction{"unlink work from an outcome", "Unlink it", outcomePage(st.Outcome)}) {
			return
		}
	}
	wsID := s.callerWorkspaceID(r)
	threadID, issueID := "", ""
	summary := ""
	if ref := strings.TrimSpace(in.Thread); ref != "" {
		th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, ref)
		if err != nil || !s.canAccessThread(auth.FromContext(r.Context()), th) {
			writeError(w, http.StatusBadRequest, "validation_error", "thread "+ref+" not found")
			return
		}
		if s.readsOnly(r.Context(), th) { // its cost would count toward the outcome's budget
			writePersonThread(w)
			return
		}
		threadID = th.ID
		summary = firstNonEmpty(th.Code, th.ID)
	}
	if ref := strings.TrimSpace(in.Issue); ref != "" {
		iss, err := s.db.GetIssue(r.Context(), wsID, ref)
		if err != nil || !s.canAccessIssue(r.Context(), auth.FromContext(r.Context()), iss) {
			writeError(w, http.StatusBadRequest, "validation_error", "issue "+ref+" not found")
			return
		}
		issueID = iss.ID
		summary = iss.Code
	}
	if err := s.db.LinkOutcome(r.Context(), st.Outcome.ID, threadID, issueID, "linked", in.Unlink); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	kind := "linked"
	if in.Unlink {
		kind = "unlinked"
	}
	_ = s.db.AddOutcomeEvent(s.issueActorContext(r), st.Outcome.ID, st.Outcome.WorkspaceID, db.OutcomeEventInput{
		Kind: kind, Summary: summary, Data: map[string]any{"threadId": threadID, "issueId": issueID},
	})
	if in.Unlink {
		// Spend may have dropped below the total: withdraw a stale automatic top-up request and
		// resume a budget pause (TON-185).
		if after, err := s.db.GetOutcome(r.Context(), st.Outcome.WorkspaceID, st.Outcome.ID); err == nil {
			s.applyOutcomeBudget(r.Context(), after)
		}
	}
	s.respondOutcome(w, r, st.Outcome.ID, &captain, nil)
}
