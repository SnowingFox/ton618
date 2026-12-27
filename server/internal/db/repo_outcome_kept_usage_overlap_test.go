package db_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// keptPlan is an outcome with a plan: one step with a thread, one with an issue that has a thread, and one linked thread.
type keptPlan struct {
	t                                *testing.T
	store                            *db.DB
	ctx                              context.Context
	since                            time.Time
	captain, linked, onStep, onIssue protocol.Thread
	outcome, flow                    string
	issue                            protocol.Issue
}

func newKeptPlan(t *testing.T) *keptPlan {
	t.Helper()
	return newKeptPlanIn(t, openIssuesTestStore(t))
}

func newKeptPlanIn(t *testing.T, store *db.DB) *keptPlan {
	t.Helper()
	p := &keptPlan{t: t, store: store, since: time.Now().Add(-time.Hour)}
	p.ctx = db.WithIssueActor(context.Background(), db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	p.captain = p.thread(true)
	p.linked, p.onStep, p.onIssue = p.thread(false), p.thread(false), p.thread(false)
	var err error
	p.issue, err = p.store.CreateIssue(p.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "step", CaptainID: p.captain.ID, AssignedThreadID: p.onIssue.ID})
	p.must(err)
	t.Cleanup(func() { _ = p.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, p.issue.ID) })
	f, err := p.store.CreateFlow(p.ctx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: p.captain.ID, Title: "plan",
		Steps: []db.FlowStepInput{{Key: "thread", Title: "thread", ThreadID: p.onStep.ID}, {Key: "issue", Title: "issue", IssueID: p.issue.ID}}})
	p.must(err)
	st, err := p.store.CreateOutcome(p.ctx, db.NewOutcome{WorkspaceID: db.DefaultWorkspaceID, CaptainID: p.captain.ID, Title: "kept", Metric: "p90", Status: protocol.OutcomeScoping})
	p.must(err)
	p.flow, p.outcome = f.ID, st.Outcome.ID
	p.must(p.store.UpdateOutcome(p.ctx, p.outcome, db.OutcomeUpdate{FlowID: &f.ID}))
	p.exec(`UPDATE outcomes SET spend_since = $2 WHERE id = $1`, p.outcome, p.since)
	p.must(p.store.LinkOutcome(p.ctx, p.outcome, p.linked.ID, "", "started", false))
	return p
}

func (p *keptPlan) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *keptPlan) exec(sql string, args ...any) {
	p.t.Helper()
	_, err := p.store.Pool().Exec(p.ctx, sql, args...)
	p.must(err)
}

func (p *keptPlan) thread(captain bool) protocol.Thread {
	p.t.Helper()
	th, err := p.store.CreateThread(p.ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
		Title: "kept " + uuid.NewString()[:6], Harness: protocol.HarnessClaudeCode, IsCaptain: captain, CaptainID: p.captain.ID})
	p.must(err)
	p.t.Cleanup(func() { _ = p.store.DeleteThread(context.Background(), th.ID) })
	return th
}

// turn starts a turn, and price says what it has cost up to now.
func (p *keptPlan) turn(th protocol.Thread) protocol.TurnRecord {
	p.t.Helper()
	tr, err := p.store.CreateTurn(p.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode})
	p.must(err)
	return tr
}

func (p *keptPlan) price(tr protocol.TurnRecord, usd float64) error {
	_, err := p.store.InsertTurnUsage(p.ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: tr.ThreadID, InputTokens: 10, CostUSD: usd})
	return err
}

func (p *keptPlan) spent() (usd float64) {
	p.t.Helper()
	st, err := p.store.GetOutcomeForSpendCheck(p.ctx, p.outcome)
	p.must(err)
	rows, err := p.store.OutcomeUsageSince(p.ctx, p.outcome, p.store.OutcomeSpendThreads(p.ctx, st.Outcome), p.since)
	p.must(err)
	for _, r := range rows {
		usd += r.CostUSD
	}
	return usd
}

// Two writes at the same time have the result of one after the other: no cost is lost, and none comes back.
func TestCostOfAnOutcomeWhenWritesOverlap(t *testing.T) {
	for _, c := range []struct {
		name string
		work func(p *keptPlan) protocol.Thread
		// open is the first write. Its transaction stays open while then runs.
		open func(p *keptPlan, tx pgx.Tx, th protocol.Thread, tr protocol.TurnRecord) error
		then func(p *keptPlan, th protocol.Thread, tr protocol.TurnRecord) error
		want float64
	}{
		{"a step gets another thread, then its turn costs more", func(p *keptPlan) protocol.Thread { return p.onStep }, reassignStep, costsMore, 5},
		{"the issue gets another thread, then its turn costs more", func(p *keptPlan) protocol.Thread { return p.onIssue }, reassignIssue, costsMore, 5},
		{"a turn costs more, then the step gets another thread", func(p *keptPlan) protocol.Thread { return p.onStep }, openPrice, alone(reassignStep), 12},
		{"a turn costs more, then the issue gets another thread", func(p *keptPlan) protocol.Thread { return p.onIssue }, openPrice, alone(reassignIssue), 12},
		{"a turn costs more, then its thread is deleted", func(p *keptPlan) protocol.Thread { return p.linked }, openPrice, func(p *keptPlan, th protocol.Thread, _ protocol.TurnRecord) error {
			return p.store.DeleteThread(p.ctx, th.ID)
		}, 12},
		{"turns are taken back, then the thread is unlinked", func(p *keptPlan) protocol.Thread { return p.linked }, func(p *keptPlan, tx pgx.Tx, th protocol.Thread, _ protocol.TurnRecord) error {
			_, err := tx.Exec(p.ctx, `DELETE FROM turn_usage WHERE thread_id = $1`, th.ID)
			return err
		}, func(p *keptPlan, th protocol.Thread, _ protocol.TurnRecord) error {
			return p.store.LinkOutcome(p.ctx, p.outcome, th.ID, "", "", true)
		}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newKeptPlan(t)
			th := c.work(p)
			tr := p.turn(th)
			p.must(p.price(tr, 5))
			tx, err := p.store.Pool().Begin(p.ctx)
			p.must(err)
			defer func() { _ = tx.Rollback(context.Background()) }()
			p.must(c.open(p, tx, th, tr))
			done := make(chan error, 1)
			go func() { done <- c.then(p, th, tr) }()
			select {
			case err := <-done:
				t.Errorf("it didn't wait: %v", err)
				done <- err
			case <-time.After(300 * time.Millisecond):
			}
			p.must(tx.Commit(p.ctx))
			p.must(<-done)
			if got := p.spent(); got != c.want {
				t.Errorf("spent %v, want %v", got, c.want)
			}
		})
	}
}

func reassignStep(p *keptPlan, tx pgx.Tx, _ protocol.Thread, _ protocol.TurnRecord) error {
	_, err := tx.Exec(p.ctx, `UPDATE flow_steps SET thread_id = $2 WHERE flow_id = $1 AND key = 'thread'`, p.flow, p.captain.ID)
	return err
}

func reassignIssue(p *keptPlan, tx pgx.Tx, _ protocol.Thread, _ protocol.TurnRecord) error {
	_, err := tx.Exec(p.ctx, `UPDATE issues SET assigned_thread_id = $2 WHERE id = $1`, p.issue.ID, p.captain.ID)
	return err
}

func costsMore(p *keptPlan, _ protocol.Thread, tr protocol.TurnRecord) error { return p.price(tr, 12) }

// openPrice is InsertTurnUsage without its commit.
func openPrice(p *keptPlan, tx pgx.Tx, th protocol.Thread, tr protocol.TurnRecord) error {
	if _, err := tx.Exec(p.ctx, `SELECT 1 FROM threads WHERE id = $1 FOR NO KEY UPDATE`, th.ID); err != nil {
		return err
	}
	_, err := tx.Exec(p.ctx, `UPDATE turn_usage SET cost_usd = 12 WHERE turn_id = $1`, tr.ID)
	return err
}

func alone(do func(*keptPlan, pgx.Tx, protocol.Thread, protocol.TurnRecord) error) func(*keptPlan, protocol.Thread, protocol.TurnRecord) error {
	return func(p *keptPlan, th protocol.Thread, tr protocol.TurnRecord) error {
		return pgx.BeginFunc(p.ctx, p.store.Pool(), func(tx pgx.Tx) error { return do(p, tx, th, tr) })
	}
}

// Unlinking a thread that the plan names too changes nothing: it still works for the outcome, also with the turns it took back.
func TestUnlinkingAThreadOfThePlanKeepsItsCost(t *testing.T) {
	p := newKeptPlan(t)
	p.must(p.price(p.turn(p.onStep), 5))
	p.must(p.price(p.turn(p.onStep), 7))
	_, err := p.store.RewindTurnsFrom(p.ctx, p.onStep.ID, 1, nil, nil)
	p.must(err)
	p.must(p.store.LinkOutcome(p.ctx, p.outcome, p.onStep.ID, "", "linked", false))
	p.must(p.store.LinkOutcome(p.ctx, p.outcome, p.onStep.ID, "", "", true))
	if got := p.spent(); got != 12 {
		t.Errorf("spent %v, want 12", got)
	}
}

// Everybody works at once: plans and issues change, turns cost more, threads are deleted. Nobody waits for somebody who waits for
// them (the database would refuse one of the two), and all that was ever spent for the outcome is in its sum.
func TestCostOfAnOutcomeUnderLoad(t *testing.T) {
	p := newKeptPlan(t)
	crew := make([]protocol.Thread, 6)
	for i := range crew {
		crew[i] = p.thread(false)
		p.must(p.store.LinkOutcome(p.ctx, p.outcome, crew[i].ID, "", "started", false))
	}
	var mu sync.Mutex
	total := 0.0
	var wg sync.WaitGroup
	run := func(name string, times int, do func(r *rand.Rand) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(times), uint64(len(name))))
			for range times {
				if err := do(r); err != nil {
					t.Errorf("%s: %v", name, err)
					return
				}
			}
		}()
	}
	pick := func(r *rand.Rand) string { return crew[r.IntN(len(crew))].ID }
	for i := range crew {
		run(fmt.Sprintf("turns of %d", i), 12, func(r *rand.Rand) error {
			tr, err := p.store.CreateTurn(p.ctx, protocol.TurnRecord{ThreadID: crew[i].ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode})
			if err != nil {
				return err
			}
			for _, usd := range []float64{1, 2} {
				if err := p.price(tr, usd); err != nil {
					return err
				}
			}
			mu.Lock()
			defer mu.Unlock()
			total += 2
			return nil
		})
	}
	run("steps", 40, func(r *rand.Rand) error {
		id := pick(r)
		return p.store.UpdateFlowStep(p.ctx, p.flow, "thread", db.StepPatch{ThreadID: &id}, nil, nil)
	})
	run("the issue of a step", 40, func(r *rand.Rand) error {
		id := p.issue.ID
		if r.IntN(2) == 0 {
			id = ""
		}
		return p.store.UpdateFlowStep(p.ctx, p.flow, "issue", db.StepPatch{IssueID: &id}, nil, nil)
	})
	run("the issue's thread", 40, func(r *rand.Rand) error {
		issue := p.issue
		issue.AssignedThreadID = pick(r)
		_, err := p.store.UpdateIssue(p.ctx, issue)
		return err
	})
	run("deletions", 12, func(r *rand.Rand) error {
		th, err := p.store.CreateThread(p.ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
			Title: "short", Harness: protocol.HarnessClaudeCode, CaptainID: p.captain.ID})
		if err != nil {
			return err
		}
		if err := p.store.LinkOutcome(p.ctx, p.outcome, th.ID, "", "started", false); err != nil {
			return err
		}
		tr, err := p.store.CreateTurn(p.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			return err
		}
		if err := p.price(tr, 3); err != nil {
			return err
		}
		if err := p.store.UpdateFlowStep(p.ctx, p.flow, "thread", db.StepPatch{ThreadID: &th.ID}, nil, nil); err != nil {
			return err
		}
		if err := p.store.DeleteThread(p.ctx, th.ID); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		total += 3
		return nil
	})
	wg.Wait()
	for i, th := range crew {
		if i%2 == 0 {
			p.must(p.store.DeleteThread(p.ctx, th.ID))
		} else {
			_, err := p.store.RewindTurnsFrom(p.ctx, th.ID, 3, nil, nil)
			p.must(err)
		}
	}
	if got := p.spent(); got != total {
		t.Errorf("spent %v, want %v", got, total)
	}
}

// The migration comes while an older server still finishes its turns: none of them loses what it writes.
func TestKeptUsageMigrationWhileTurnsRun(t *testing.T) {
	p := newKeptPlan(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 6 {
		tr := p.turn(p.thread(false))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for usd := 1.0; ; usd++ {
				select {
				case <-stop:
					return
				default:
				}
				if err := p.price(tr, usd); err != nil {
					t.Errorf("a turn stores its usage: %v", err)
					return
				}
			}
		}()
	}
	for range 15 {
		if _, err := p.store.Pool().Exec(p.ctx, `DELETE FROM schema_migrations WHERE version IN ('133_outcome_kept_usage.sql', '136_outcome_kept_usage_lock_order.sql')`); err != nil {
			t.Error(err)
			break
		}
		if err := p.store.Migrate(p.ctx); err != nil {
			t.Errorf("migrate: %v", err)
			break
		}
	}
	close(stop)
	wg.Wait()
}
