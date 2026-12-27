package db_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Two writes to the same plan, issue or thread at the same moment: everybody locks plans, issues, steps and threads in this order,
// so the database never has to refuse one of them because each waits for the other (TON-564).
func TestWritesToTheSameWorkNeverWaitForEachOther(t *testing.T) {
	store := openIssuesTestStore(t)
	none := ""
	step := func(p *keptPlan, key string, patch db.StepPatch) error {
		return p.store.UpdateFlowStep(p.ctx, p.flow, key, patch, nil, nil)
	}
	assign := func(p *keptPlan, issueID, threadID string) error {
		_, err := p.store.UpdateIssueFields(p.ctx, db.DefaultWorkspaceID, issueID, db.IssuePatch{AssignedThreadID: &threadID})
		return err
	}
	type pair struct{ one, other func() error }
	for _, c := range []struct {
		name string
		make func(p *keptPlan) pair
	}{
		{"an issue is deleted, and taken off its step", func(p *keptPlan) pair {
			return pair{func() error { return p.store.DeleteIssue(p.ctx, db.DefaultWorkspaceID, p.issue.ID) },
				func() error { return step(p, "issue", db.StepPatch{IssueID: &none}) }}
		}},
		{"a step gets an issue, and the issue another thread", func(p *keptPlan) pair {
			p.must(assign(p, p.issue.ID, p.onStep.ID))
			return pair{func() error { return step(p, "thread", db.StepPatch{IssueID: &p.issue.ID, ThreadID: &p.linked.ID}) },
				func() error { return assign(p, p.issue.ID, p.linked.ID) }}
		}},
		{"an issue and its sub-issue get another thread", func(p *keptPlan) pair {
			sub, err := p.store.CreateIssue(p.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "sub", CaptainID: p.captain.ID, AssignedThreadID: p.onIssue.ID, ParentIssueID: p.issue.ID})
			p.must(err)
			return pair{func() error { return assign(p, p.issue.ID, p.linked.ID) }, func() error { return assign(p, sub.ID, p.linked.ID) }}
		}},
		{"a failed thread is taken back, and the project of its issue deleted", func(p *keptPlan) pair {
			project, err := p.store.CreateProject(p.ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Name: uuid.NewString(), Cwd: "/srv/" + uuid.NewString()})
			p.must(err)
			p.exec(`UPDATE issues SET project_id = $2 WHERE id = $1`, p.issue.ID, project.ID)
			fresh := p.thread(false)
			_, undo := p.store.LinkIssueToNewThread(p.ctx, db.DefaultWorkspaceID, p.issue.ID, fresh.ID, p.captain.ID)
			return pair{func() error { _, err := p.store.TakeBackThread(p.ctx, fresh.ID, undo); return err },
				func() error { return p.store.DeleteProject(p.ctx, project.ID) }}
		}},
		{"the thread that asked for the plan is deleted, and put on a step", func(p *keptPlan) pair {
			p.exec(`UPDATE flows SET request_thread_id = $2 WHERE id = $1`, p.flow, p.linked.ID)
			return pair{func() error { return p.store.DeleteThread(p.ctx, p.linked.ID) },
				func() error { return step(p, "thread", db.StepPatch{ThreadID: &p.linked.ID}) }}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for try := range 25 {
				w := c.make(newKeptPlanIn(t, store))
				start := make(chan struct{})
				var both sync.WaitGroup
				for i, write := range []func() error{w.one, w.other} {
					both.Go(func() {
						<-start
						if try%3 == i+1 { // sometimes one of them begins a little later
							time.Sleep(time.Duration(try%7) * 100 * time.Microsecond)
						}
						if err := write(); err != nil && !errors.Is(err, db.ErrNotFound) && pgCode(err) != "23503" { // it is gone already
							t.Errorf("try %d: %v", try, err)
						}
					})
				}
				close(start)
				both.Wait()
			}
		})
	}
}

func pgCode(err error) string {
	var refused *pgconn.PgError
	if errors.As(err, &refused) {
		return refused.Code
	}
	return ""
}
