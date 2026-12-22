package automations_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// restarted is a database after a server restart, with a clock and a stand-in for the runner.
type restarted struct {
	*fixture
	t     *testing.T
	now   time.Time
	ready func(th protocol.Thread) (bool, error)
	sent  []turn.StartTurnInput
	to    []string
	svc   *automations.Service
}

func newRestarted(t *testing.T) *restarted {
	r := &restarted{fixture: newFixture(t), t: t, now: time.Now(), ready: func(protocol.Thread) (bool, error) { return true, nil }}
	r.svc = automations.NewService(r.store, automations.Hooks{
		CheckContinue: func(_ context.Context, th protocol.Thread, _ protocol.TurnRecord) (bool, error) { return r.ready(th) },
		SendContinue: func(ctx context.Context, th protocol.Thread, in turn.StartTurnInput) (turn.SendResult, error) {
			r.sent, r.to = append(r.sent, in), append(r.to, th.Title)
			tr, err := r.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: in.Message, Source: in.Source, UserID: in.UserID, Status: protocol.TurnStatusRunning})
			return turn.SendResult{Turn: &tr}, err
		},
	}, automations.Options{Now: func() time.Time { return r.now }, Logf: func(string, ...any) {}})
	return r
}

func (r *restarted) thread(title string, change ...func(*protocol.Thread)) protocol.Thread {
	r.t.Helper()
	th := protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: title, CreatedByUserID: db.DefaultUserID, Harness: protocol.HarnessClaudeCode}
	for _, c := range change {
		c(&th)
	}
	th, err := r.store.CreateThread(context.Background(), th)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = r.store.DeleteThread(context.Background(), th.ID) })
	return th
}

func crew(captain string) func(*protocol.Thread) {
	return func(th *protocol.Thread) { th.CaptainID = captain }
}

// cut stores a turn that a restart cut. The agent had written something in it, unless silent.
func (r *restarted) cut(th protocol.Thread, message string, silent bool, source *protocol.MessageSource) protocol.TurnRecord {
	r.t.Helper()
	ctx := context.Background()
	tr, err := r.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: message, UserID: db.DefaultUserID, Source: source, Status: protocol.TurnStatusRunning})
	if err != nil {
		r.t.Fatal(err)
	}
	if !silent {
		if _, err := r.store.AppendEvent(ctx, th.ID, tr.ID, "text_delta", protocol.StreamEvent{Type: "text_delta", Text: "on it"}); err != nil {
			r.t.Fatal(err)
		}
	}
	if _, err := r.store.UpdateTurnStatus(ctx, tr.ID, protocol.TurnStatusCancelled, turn.ServerRestartedCode, turn.ServerRestartedMessage, nil); err != nil {
		r.t.Fatal(err)
	}
	return tr
}

func (r *restarted) plan(turns ...protocol.TurnRecord) int64 {
	r.t.Helper()
	var ids []string
	for _, tr := range turns {
		ids = append(ids, tr.ID)
	}
	n, err := r.store.PlanContinues(context.Background(), ids, automations.ContinueMessage, r.now)
	if err != nil {
		r.t.Fatal(err)
	}
	return n
}

// ticks runs the scheduler for a while and returns which threads went on, in order.
func (r *restarted) ticks(d time.Duration) []string {
	r.to = nil
	for end := r.now.Add(d); r.now.Before(end); r.now = r.now.Add(time.Second) {
		r.svc.Tick(context.Background())
	}
	return r.to
}

func (r *restarted) outcome(tr protocol.TurnRecord) (protocol.ThreadWakeupStatus, string) {
	r.t.Helper()
	w, err := r.store.GetWakeup(context.Background(), "restart-"+tr.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return w.Status, w.Error
}

func TestCutThreadGoesOnWithACarefulMessage(t *testing.T) {
	r := newRestarted(t)
	tr := r.cut(r.thread("mine"), "deploy it", false, nil)
	if n := r.plan(tr); n != 1 {
		t.Fatalf("planned %d", n)
	}
	if n := r.plan(tr); n != 0 {
		t.Fatalf("the next start planned the same cut again: %d", n)
	}
	r.ticks(20 * time.Second)
	if len(r.sent) != 1 {
		t.Fatalf("sent %d messages", len(r.sent))
	}
	in := r.sent[0]
	for _, want := range []string{"[server restart]", "cut in the middle", "a deploy, a merge, a push, a message, a migration"} {
		if !strings.Contains(in.Message, want) {
			t.Errorf("the message does not say %q:\n%s", want, in.Message)
		}
	}
	if strings.Contains(in.Message, "deploy it") {
		t.Error("the agent had already seen the message")
	}
	if in.UserID != db.DefaultUserID || !in.AutoWake || in.Source == nil || in.Source.Kind != protocol.MessageSourceRestart {
		t.Errorf("sent as %+v (%+v)", in, in.Source)
	}
	if st, why := r.outcome(tr); st != protocol.WakeupFired {
		t.Errorf("wake-up is %s %q", st, why)
	}
}

func TestMessageTheAgentNeverSawComesAlong(t *testing.T) {
	r := newRestarted(t)
	th := r.thread("unseen")
	first := r.cut(th, "please fix the login", true, nil)
	r.plan(first)
	r.ticks(3 * time.Second)
	if len(r.sent) != 1 || !strings.HasSuffix(r.sent[0].Message, "please fix the login") {
		t.Fatalf("sent %+v", r.sent)
	}
	// Cut again before the agent did anything: the same words, not a message inside a message.
	second := r.cut(th, r.sent[0].Message, true, r.sent[0].Source)
	r.plan(second)
	r.ticks(10 * time.Second)
	if len(r.sent) != 2 || r.sent[1].Message != r.sent[0].Message {
		t.Fatalf("second message:\n%s", r.sent[len(r.sent)-1].Message)
	}
}

func TestCutThreadsGoOnAFewAtATime(t *testing.T) {
	r := newRestarted(t)
	var cuts []protocol.TurnRecord
	cuts = append(cuts, r.cut(r.captain, "crew update", false, nil))
	for i := range 3 {
		cuts = append(cuts, r.cut(r.thread(fmt.Sprintf("crew %d", i), crew(r.captain.ID)), "work", false, nil))
	}
	for i := range 3 {
		cuts = append(cuts, r.cut(r.thread(fmt.Sprintf("person %d", i)), "work", false, nil))
	}
	r.plan(cuts...)
	var at []time.Duration
	begin := r.now
	var order []string
	for range 25 {
		for _, title := range r.ticks(time.Second) {
			order, at = append(order, title), append(at, r.now.Sub(begin))
		}
	}
	if len(order) != 7 {
		t.Fatalf("went on: %v", order)
	}
	for i, title := range order {
		if person := strings.HasPrefix(title, "person"); person != (i < 3) {
			t.Errorf("order: %v", order)
			break
		}
		if i >= 2 && at[i]-at[i-2] < 5*time.Second {
			t.Errorf("three threads started within 5 s: %v at %v", order, at)
		}
	}
}

func TestThreadWaitsForItsDevice(t *testing.T) {
	r := newRestarted(t)
	away, here := r.cut(r.thread("away"), "x", false, nil), r.cut(r.thread("here"), "x", false, nil)
	r.plan(away, here)
	back := false
	r.ready = func(th protocol.Thread) (bool, error) { return th.Title != "away" || back, nil }
	if got := r.ticks(time.Minute); len(got) != 1 || got[0] != "here" {
		t.Fatalf("went on: %v", got)
	}
	back = true
	if got := r.ticks(10 * time.Second); len(got) != 1 {
		t.Fatalf("after the device came back: %v", got)
	}
}

// Each of these stays as it was before: interrupted, until a person does something.
func TestThreadsThatDoNotGoOnByThemselves(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		before  func(r *restarted, th protocol.Thread, tr protocol.TurnRecord) // before the restart is planned
		after   func(r *restarted, th protocol.Thread, tr protocol.TurnRecord)
		planned bool
		says    string
	}{
		{name: "archived", before: func(r *restarted, th protocol.Thread, _ protocol.TurnRecord) {
			th.Archived = true
			if _, err := r.store.UpdateThread(ctx, th); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "archived later", planned: true, says: "archived", after: func(r *restarted, th protocol.Thread, _ protocol.TurnRecord) {
			th.Archived = true
			if _, err := r.store.UpdateThread(ctx, th); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "someone wrote", planned: true, says: "written since", after: func(r *restarted, th protocol.Thread, _ protocol.TurnRecord) {
			if _, err := r.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "hi", Status: protocol.TurnStatusRunning}); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "a message waits", planned: true, says: "wait to be sent", after: func(r *restarted, th protocol.Thread, _ protocol.TurnRecord) {
			if _, err := r.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: db.DefaultUserID, Message: "next"}, th.WorkspaceID); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "it had finished", planned: true, says: "ended by itself", after: func(r *restarted, _ protocol.Thread, tr protocol.TurnRecord) {
			if _, err := r.store.UpdateTurnStatus(ctx, tr.ID, protocol.TurnStatusCompleted, "", "", nil); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "too long ago", planned: true, says: "too long ago", after: func(r *restarted, _ protocol.Thread, _ protocol.TurnRecord) {
			r.now = r.now.Add(db.ContinueWithin + time.Minute)
		}},
		{name: "not allowed", planned: true, says: "no access", after: func(r *restarted, _ protocol.Thread, _ protocol.TurnRecord) {
			r.ready = func(protocol.Thread) (bool, error) { return false, errors.New("no access") }
		}},
		{name: "stopped while it ran", before: func(r *restarted, th protocol.Thread, tr protocol.TurnRecord) {
			if _, err := r.store.StopContinue(ctx, th.ID, tr.ID); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "stopped while it waited", planned: true, says: "", after: func(r *restarted, th protocol.Thread, _ protocol.TurnRecord) {
			if waited, err := r.store.StopContinue(ctx, th.ID, ""); err != nil || !waited {
				r.t.Fatalf("waited = %v, %v", waited, err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRestarted(t)
			th := r.thread(tc.name)
			tr := r.cut(th, "x", false, nil)
			if tc.before != nil {
				tc.before(r, th, tr)
			}
			if n := r.plan(tr); (n == 1) != tc.planned {
				t.Fatalf("planned %d", n)
			}
			if tc.after != nil {
				tc.after(r, th, tr)
			}
			if got := r.ticks(10 * time.Second); len(got) != 0 {
				t.Fatalf("it went on: %v", got)
			}
			if tc.planned && tc.says != "" {
				if st, why := r.outcome(tr); st != protocol.WakeupFailed || !strings.Contains(why, tc.says) {
					t.Errorf("wake-up is %s %q", st, why)
				}
			}
		})
	}
}

func TestThreadThatIsCutAgainAndAgainWaitsForAPerson(t *testing.T) {
	r := newRestarted(t)
	th := r.thread("loop")
	byItself := &protocol.MessageSource{Kind: protocol.MessageSourceRestart}
	for i, want := range []int64{1, 1, 1, 0} {
		source := byItself
		if i == 0 {
			source = nil // a person's turn
		}
		if n := r.plan(r.cut(th, "x", false, source)); n != want {
			t.Fatalf("cut %d: planned %d, want %d", i+1, n, want)
		}
	}
	if n := r.plan(r.cut(th, "a person wrote", false, nil)); n != 1 {
		t.Fatal("a person's message did not start the count again")
	}
}

// An agent the server can't be sure to have stopped may still work in the same folder.
func TestOnlyThreadsOnLocalComputersArePlanned(t *testing.T) {
	r := newRestarted(t)
	ctx := context.Background()
	for _, kind := range []protocol.TargetKind{protocol.TargetKindSSH, protocol.TargetKindDocker} {
		tgt, err := r.store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "t-" + uuid.NewString(), WorkspaceID: db.DefaultWorkspaceID, NodeID: db.DefaultLocalNodeID, Name: string(kind), Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		tr := r.cut(r.thread(string(kind), func(th *protocol.Thread) { th.TargetID = tgt.ID }), "x", false, nil)
		if n := r.plan(tr); n != 0 {
			t.Errorf("a thread on %s was planned", kind)
		}
	}
}
