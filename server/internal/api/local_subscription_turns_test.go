package api

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type localSubscriptionRunner struct {
	envCaptureRunner
	id protocol.HarnessID
}

func (r *localSubscriptionRunner) ID() protocol.HarnessID { return r.id }

// Exercise local server wiring and persisted ownership. No real agent or plan
// is involved. Wakes without a sender must act as the creator of that thread.
func TestLocalOwnerSubscriptionTurns(t *testing.T) {
	store := openAPITestDB(t)
	n, err := store.GetNode(t.Context(), db.DefaultLocalNodeID)
	if err != nil || !n.Embedded || n.Kind != "embedded" || n.OwnerUserID != db.DefaultUserID {
		t.Fatalf("expected an embedded computer owned by %s: %v", db.DefaultUserID, err)
	}
	for _, tc := range []struct {
		route, model string
		agent        protocol.HarnessID
	}{
		{"subscription:codex", "gpt-6.3-astra", protocol.HarnessCodex},
		{"subscription:claude", "claude-opus-5-5", protocol.HarnessClaudeCode},
	} {
		t.Run(tc.route, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			root := t.TempDir()
			create := func(th protocol.Thread) protocol.Thread {
				t.Helper()
				th.WorkspaceID, th.TargetID, th.CreatedByUserID = db.DefaultWorkspaceID, db.DefaultLocalTargetID, db.DefaultUserID
				th.Cwd, th.TitleSource, th.Harness, th.RouteID, th.ModelKey = root, "user", tc.agent, tc.route, tc.model
				saved, err := store.CreateThread(ctx, th)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = store.DeleteThread(context.Background(), saved.ID) })
				return saved
			}
			thread := create(protocol.Thread{Title: "Work"})
			captain := create(protocol.Thread{Title: "Captain", IsCaptain: true, BotHome: filepath.Join(root, "captain")})
			crew := create(protocol.Thread{Title: "Crew", CaptainID: captain.ID})
			calls := make(chan harness.TurnRequest, 12)
			start := func() *turn.Coordinator {
				hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
				hub.RegisterEmbedded(node.NewEmbeddedLocalNode(n.ID, n.WorkspaceID, "", filepath.Join(root, "wt")))
				reg := harness.NewRegistry(nil)
				reg.Register(&localSubscriptionRunner{envCaptureRunner{calls: calls}, tc.agent})
				c := turn.NewCoordinator(store, hub, reg, nil, nil)
				c.SetCrewWakeDebounce(time.Hour)
				NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: c})
				return c
			}
			c := start()
			defer func() { c.Shutdown(ctx) }()
			expect := func(th protocol.Thread, what string) {
				t.Helper()
				select {
				case req := <-calls:
					if req.ThreadID != th.ID || req.RouteMeta.RouteID != tc.route || req.RouteKind != protocol.RouteKindSubscription {
						t.Fatalf("%s used thread %q and route %q (%s)", what, req.ThreadID, req.RouteMeta.RouteID, req.RouteKind)
					}
				case <-time.After(10 * time.Second):
					rows, _ := store.ListTurns(ctx, th.ID)
					if len(rows) > 0 {
						t.Fatalf("%s did not reach the runner, last turn error %q", what, rows[len(rows)-1].ErrorCode)
					}
					t.Fatalf("%s did not start", what)
				}
				if err := c.WaitAllIdle(ctx); err != nil {
					t.Fatal(err)
				}
			}
			send := func(th protocol.Thread, input turn.StartTurnInput) {
				t.Helper()
				if _, err := c.SendOrSteer(ctx, th.ID, input); err != nil {
					t.Fatal(err)
				}
				expect(th, input.Message)
			}
			send(thread, turn.StartTurnInput{Message: "person", UserID: db.DefaultUserID})
			send(captain, turn.StartTurnInput{Message: "wake", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceTimer}})
			send(crew, turn.StartTurnInput{Message: "work", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: captain.ID}})
			c.FlushPendingCrewWakes()
			expect(captain, "crew update")

			if _, err := c.HoldTurns(ctx, db.DefaultUserID, 1); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = store.EndTurnHold(context.Background(), db.DefaultUserID) })
			res, err := c.SendOrSteer(ctx, thread.ID, turn.StartTurnInput{Message: "queued", UserID: db.DefaultUserID})
			if err != nil || res.Queued == nil || !res.Queued.Held {
				t.Fatalf("expected a queued message: %v", err)
			}
			c.Shutdown(ctx)
			c = start()
			if _, err := c.ResumeTurns(ctx, db.DefaultUserID); err != nil {
				t.Fatal(err)
			}
			c.DrainThreadQueue(ctx, thread.ID)
			expect(thread, "message after restart")
			send(thread, turn.StartTurnInput{Message: "automation", AutoWake: true, UserID: db.DefaultUserID, Source: &protocol.MessageSource{Kind: protocol.MessageSourceAutomation}})
		})
	}
}
