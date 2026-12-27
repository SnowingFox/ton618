package db_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What was spent for an outcome stays in its sum, whatever happens to the work. Only unlinking a thread takes its cost out.
func TestWhatWasSpentForAnOutcomeStays(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := db.WithIssueActor(context.Background(), db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	thread := func(captainID, model string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
			Title: "kept " + uuid.NewString()[:6], Harness: protocol.HarnessClaudeCode, IsCaptain: captainID == "", CaptainID: captainID, ModelKey: model})
		must(err)
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	spend := func(th protocol.Thread, usd float64) protocol.TurnRecord {
		t.Helper()
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode})
		must(err)
		_, err = store.InsertTurnUsage(ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: th.ID, InputTokens: 10, OutputTokens: 20, CacheReadTokens: 30, CacheWriteTokens: 40, CostUSD: usd})
		must(err)
		return tr
	}

	type work struct {
		captain, linked, onStep, onIssue protocol.Thread
		outcome, flow, project           string
		issue                            protocol.Issue
	}
	since := time.Now().Add(-time.Hour)
	setUp := func() work {
		t.Helper()
		var w work
		w.captain = thread("", "")
		w.linked, w.onStep, w.onIssue = thread(w.captain.ID, "claude-opus-5-5"), thread(w.captain.ID, ""), thread(w.captain.ID, "")
		p, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Name: "kept " + uuid.NewString()[:6], Cwd: "/srv/" + uuid.NewString()[:6]})
		must(err)
		w.project = p.ID
		t.Cleanup(func() { _ = store.DeleteProject(context.Background(), p.ID) })
		w.issue, err = store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: p.ID, Title: "step", CaptainID: w.captain.ID, AssignedThreadID: w.onIssue.ID})
		must(err)
		f, err := store.CreateFlow(ctx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: w.captain.ID, Title: "plan",
			Steps: []db.FlowStepInput{{Key: "thread", Title: "thread", ThreadID: w.onStep.ID}, {Key: "issue", Title: "issue", IssueID: w.issue.ID}}})
		must(err)
		w.flow = f.ID
		st, err := store.CreateOutcome(ctx, db.NewOutcome{WorkspaceID: db.DefaultWorkspaceID, CaptainID: w.captain.ID, Title: "kept", Metric: "p90", Status: protocol.OutcomeScoping})
		must(err)
		w.outcome = st.Outcome.ID
		must(store.UpdateOutcome(ctx, w.outcome, db.OutcomeUpdate{FlowID: &f.ID}))
		_, err = store.Pool().Exec(ctx, `UPDATE outcomes SET spend_since = $2 WHERE id = $1`, w.outcome, since)
		must(err)
		must(store.LinkOutcome(ctx, w.outcome, w.linked.ID, "", "started", false))
		spend(w.captain, 1000) // its own chat never counts
		old := spend(w.linked, 500)
		_, err = store.Pool().Exec(ctx, `UPDATE turn_usage SET created_at = $2 WHERE turn_id = $1`, old.ID, since.Add(-time.Hour)) // before the outcome
		must(err)
		spend(w.linked, 0) // a subscription: its price comes from the model and the tokens
		spend(w.linked, 5)
		spend(w.onStep, 7)
		spend(w.onIssue, 11)
		return w
	}
	usage := func(w work) []db.OutcomeUsageRow {
		t.Helper()
		st, err := store.GetOutcome(ctx, db.DefaultWorkspaceID, w.outcome)
		must(err)
		rows, err := store.OutcomeUsageSince(ctx, w.outcome, store.OutcomeSpendThreads(ctx, st.Outcome), since)
		must(err)
		return rows
	}
	sum := func(rows []db.OutcomeUsageRow) (usd float64) {
		for _, r := range rows {
			usd += r.CostUSD
		}
		return usd
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := store.Pool().Exec(ctx, sql, args...)
		must(err)
	}

	step := func(w work, thread string) error {
		return store.UpdateFlowStep(ctx, w.flow, "thread", db.StepPatch{ThreadID: &thread}, nil, nil)
	}
	for _, c := range []struct {
		name string
		do   func(w work)
	}{
		{"nothing", func(work) {}},
		{"a linked thread is deleted", func(w work) { must(store.DeleteThread(ctx, w.linked.ID)) }},
		{"the thread of a step is deleted", func(w work) { must(store.DeleteThread(ctx, w.onStep.ID)) }},
		{"the thread of a step's issue is deleted", func(w work) { must(store.DeleteThread(ctx, w.onIssue.ID)) }},
		{"all of them are deleted", func(w work) {
			for _, th := range []protocol.Thread{w.linked, w.onStep, w.onIssue} {
				must(store.DeleteThread(ctx, th.ID))
			}
		}},
		{"turns are taken back", func(w work) {
			for _, th := range []protocol.Thread{w.linked, w.onStep, w.onIssue} {
				_, err := store.RewindTurnsFrom(ctx, th.ID, 0, nil, nil)
				must(err)
			}
		}},
		{"turns are taken back, then the thread is deleted", func(w work) {
			_, err := store.RewindTurnsFrom(ctx, w.linked.ID, 2, nil, nil)
			must(err)
			must(store.DeleteThread(ctx, w.linked.ID))
		}},
		{"a turn is deleted", func(w work) { exec(`DELETE FROM turns WHERE thread_id = $1`, w.linked.ID) }},
		{"steps leave the plan", func(w work) {
			must(store.RemoveFlowStep(ctx, w.flow, "thread"))
			must(store.RemoveFlowStep(ctx, w.flow, "issue"))
		}},
		{"a step gets another thread", func(w work) { must(step(w, thread(w.captain.ID, "").ID)) }},
		{"a step gets another thread, and then the first one again", func(w work) {
			must(step(w, thread(w.captain.ID, "").ID))
			must(step(w, w.onStep.ID))
		}},
		{"the issue goes to another thread", func(w work) {
			w.issue.AssignedThreadID = thread(w.captain.ID, "").ID
			_, err := store.UpdateIssue(ctx, w.issue)
			must(err)
		}},
		{"the issue is deleted", func(w work) { must(store.DeleteIssue(ctx, db.DefaultWorkspaceID, w.issue.ID)) }},
		{"the project of the issue is deleted", func(w work) { must(store.DeleteProject(ctx, w.project)) }},
		{"the plan is deleted", func(w work) { must(store.DeleteFlow(ctx, w.flow)) }},
	} {
		w := setUp()
		before := usage(w)
		if len(before) != 4 || sum(before) != 23 || before[0].ModelKey != "claude-opus-5-5" {
			t.Fatalf("before %s: %+v", c.name, before)
		}
		c.do(w)
		if after := usage(w); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: %+v, want %+v", c.name, after, before)
		}
	}

	// A person unlinks a thread: its cost goes, also what was kept of it. That of the others stays.
	w := setUp()
	_, err := store.RewindTurnsFrom(ctx, w.linked.ID, 2, nil, nil)
	must(err)
	must(store.LinkOutcome(ctx, w.outcome, w.linked.ID, "", "", true))
	if got := usage(w); len(got) != 2 || sum(got) != 18 {
		t.Errorf("unlinked: %+v", got)
	}
	// A deleted captain takes its outcomes and what they kept along.
	w = setUp()
	must(store.DeleteThread(ctx, w.linked.ID))
	must(store.DeleteThread(ctx, w.captain.ID))
	var left int
	if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcome_kept_usage WHERE outcome_id = $1`, w.outcome).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows of a deleted outcome, %v", left, err)
	}
}
