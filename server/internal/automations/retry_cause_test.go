package automations_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A run hits a quota twice. Its later tries keep where it came from (TON-499), also when the server stops between
// storing one and sending it: only its schedule confirms the person it runs as.
func TestLaterTriesKeepWhoStartedTheRun(t *testing.T) {
	const agent, person = "by hand, an agent", "by hand, a person"
	for _, origin := range []string{"scheduled", agent, person} {
		for _, restart := range []bool{false, true} {
			name := origin
			if restart {
				name += ", with a restart"
			}
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				f := newFixture(t)
				due := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
				*f.clock = due
				var a db.AutomationRecord
				first, later := db.DefaultUserID, ""
				if origin == "scheduled" {
					later = db.DefaultUserID
					a = f.automation(t, db.AutomationRow{}, db.AutomationTriggerRow{Kind: "schedule", Cron: "0 9 * * *", Timezone: "UTC", NextFireAt: &due})
					f.svc.Tick(ctx)
				} else {
					a = f.automation(t, db.AutomationRow{})
					if origin == agent {
						first = ""
					}
					if _, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "manual", StartedByUserID: a.RunAsUserID, Cause: protocol.Cause{By: first}}); err != nil {
						t.Fatal(err)
					}
				}
				for try, want := range []string{first, later, later} {
					runs, err := f.store.ListAutomationRuns(ctx, a.ID, 10)
					if err != nil || len(runs) != try+1 || f.send.count() != try+1 || f.send.calls[try].CausedBy != want {
						t.Fatalf("try %d: %d sent, runs %+v, %v, want the cause %q", try, f.send.count(), runs, err, want)
					}
					if try == 2 {
						break
					}
					if _, err := f.store.Pool().Exec(ctx, `INSERT INTO turns (id, thread_id, user_message, harness, status, error_code, error_message)
						VALUES ($1, $2, 'check', 'claude-code', 'failed', 'rate_limited', 'API Error: 429 Your quota will reset after 2h15m.')`, runs[0].TurnID, f.captain.ID); err != nil {
						t.Fatal(err)
					}
					*f.clock = f.clock.Add(time.Minute)
					f.svc.Tick(ctx)
					failed, err := f.store.GetAutomationRun(ctx, runs[0].ID)
					if err != nil || failed.RetryAt == nil {
						t.Fatalf("try %d: no later one: %+v, %v", try, failed, err)
					}
					*f.clock = failed.RetryAt.Add(time.Second)
					if restart {
						if res, err := f.store.ClaimAndEnqueueAutomationRetry(ctx, a.ID, failed.ID, *f.clock, f.clock.Truncate(24*time.Hour), "cap"); err != nil || res.Run == nil {
							t.Fatalf("claim: %+v, %v", res, err)
						}
						f.svc = automations.NewService(f.store, automations.Hooks{Send: f.send.send}, automations.Options{Now: func() time.Time { return *f.clock }})
					}
					f.svc.Tick(ctx)
				}
			})
		}
	}
}

// The thread keeps the message for a later turn. The run and the timer are over with that, or they would send it again.
func TestAMessageThatWaitsUnreadIsSentOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	sent := 0
	f.svc = automations.NewService(f.store, automations.Hooks{Send: func(context.Context, string, turn.StartTurnInput) (turn.SendResult, error) {
		sent++
		return turn.SendResult{Queued: &protocol.QueuedMessage{ID: "n", Waits: protocol.QueuedWaitsNextTurn}}, nil
	}}, automations.Options{Now: func() time.Time { return *f.clock }})
	a := f.automation(t, db.AutomationRow{})
	run, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "manual"})
	if err != nil || run.Status != string(protocol.AutomationRunSkipped) || run.Reason != db.ReasonWaitsUnread {
		t.Fatalf("run = %+v, %v", run, err)
	}
	w, err := f.store.CreateWakeup(ctx, db.WakeupRow{WorkspaceID: db.DefaultWorkspaceID,
		ThreadWakeup: protocol.ThreadWakeup{ThreadID: f.captain.ID, Source: protocol.WakeupSourceTimer, Message: "look", CreatedByUserID: db.DefaultUserID}}, f.clock.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f.svc.Tick(ctx)
		*f.clock = f.clock.Add(time.Hour)
		f.svc.RecoverStale(ctx)
	}
	if got, err := f.store.GetWakeup(ctx, w.ID); err != nil || got.Status != "fired" || sent != 2 {
		t.Fatalf("timer = %+v, %v, %d sent", got, err, sent)
	}
}
