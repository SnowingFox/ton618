package automations_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A reminder the captain set for itself is routine, and the captain is told so. One that a person or another
// thread set has no mark, and neither has one on a thread that is no captain (TON-357).
func TestOwnReminderIsRoutine(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	crew, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "crew", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.DeleteThread(context.Background(), crew.ID) })
	for _, tc := range []struct {
		on, setBy string
		want      protocol.CrewReport
	}{
		{f.captain.ID, f.captain.ID, protocol.CrewReportRoutine},
		{f.captain.ID, "", ""},
		{f.captain.ID, crew.ID, ""},
		{crew.ID, crew.ID, ""},
	} {
		if _, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{WorkspaceID: db.DefaultWorkspaceID, ThreadID: tc.on, FireAt: f.clock.Add(time.Hour), Message: "check", CreatedBy: db.DefaultUserID, CreatedByThreadID: tc.setBy}); err != nil {
			t.Fatal(err)
		}
		*f.clock = f.clock.Add(2 * time.Hour)
		n := f.send.count()
		f.svc.Tick(ctx)
		if f.send.count() != n+1 {
			t.Fatalf("%+v: not delivered", tc)
		}
		in := f.send.calls[n]
		if in.Source.Report != tc.want || strings.Contains(in.Message, turn.OwnReminderNote) != (tc.want != "") {
			t.Errorf("%+v: report %q, message %q", tc, in.Source.Report, in.Message)
		}
	}
}

// While turns are held (TON-386) a due run and a due timer are stored once, stay open over a restart
// and any number of ticks, and are linked to the turn that finally runs them.
func TestHeldRunsAndTimersFireOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var mu sync.Mutex
	var stored []protocol.QueuedMessage
	hold := automations.Hooks{Send: func(ctx context.Context, threadID string, in turn.StartTurnInput) (turn.SendResult, error) {
		q, err := f.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: threadID, SenderUserID: in.UserID, Message: in.Message, Source: in.Source, Held: true}, db.DefaultWorkspaceID)
		if err != nil {
			return turn.SendResult{}, err
		}
		mu.Lock()
		stored = append(stored, q)
		mu.Unlock()
		return turn.SendResult{Queued: &q}, nil
	}}
	now := *f.clock
	server := func() *automations.Service {
		return automations.NewService(f.store, hold, automations.Options{Now: func() time.Time { return now }, Logf: func(string, ...any) {}})
	}
	first := server()
	w, err := first.ScheduleWakeup(ctx, automations.WakeupInput{WorkspaceID: db.DefaultWorkspaceID, ThreadID: f.captain.ID, FireAt: now.Add(2 * time.Hour), Message: "check", CreatedBy: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	due := now.Add(time.Hour)
	a := f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: string(protocol.AutomationTriggerOnce), RunAt: ptr(due), NextFireAt: ptr(due)})

	now = now.Add(3 * time.Hour)
	first.Tick(ctx)
	first.Tick(ctx)
	now = now.Add(2 * time.Hour)
	second := server()
	second.RecoverStale(ctx)
	second.Tick(ctx)
	if len(stored) != 2 {
		t.Fatalf("%d messages stored, want the run and the timer once each: %+v", len(stored), stored)
	}
	runs, err := f.store.ListAutomationRuns(ctx, a.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].Status != string(protocol.AutomationRunQueued) {
		t.Fatalf("runs while held = %+v, %v", runs, err)
	}

	for _, q := range stored {
		tr, err := f.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: f.captain.ID, UserMessage: q.Message}, []string{q.ID}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.UpdateTurnStatus(ctx, tr.ID, protocol.TurnStatusCompleted, "", "", nil); err != nil {
			t.Fatal(err)
		}
		if q.Source.WakeupID == w.ID {
			if got, _ := f.store.GetWakeup(ctx, w.ID); got.Status != protocol.WakeupFired || got.TurnID != tr.ID {
				t.Fatalf("timer = %+v, want fired by %s", got, tr.ID)
			}
			continue
		}
		if runs, _ := f.store.ListAutomationRuns(ctx, a.ID, 10); runs[0].Status != string(protocol.AutomationRunRunning) || runs[0].TurnID != tr.ID {
			t.Fatalf("run = %+v, want running in %s", runs[0], tr.ID)
		}
	}
}
