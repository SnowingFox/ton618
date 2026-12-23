package sandbox_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// TON-434, found by TH-2784 in the review of #404.
func TestDeadHolderNeverHidesALivingOne(t *testing.T) {
	ctx := context.Background()
	for _, stale := range []bool{false, true} {
		name := "normal handoff"
		if stale {
			name = "first turn after a server exit"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) {
				c.TurnLeaseTTL = 2 * time.Minute
				c.PausedRetention = time.Hour
				c.IdleAfter = time.Minute
				c.TurnLeaseHeartbeat = 30 * time.Second
			}, "one")
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			id := st.Row.ID
			newTurn := func(thread string) string {
				tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: thread, UserMessage: "work", Status: protocol.TurnStatusRunning})
				if err != nil {
					t.Fatal(err)
				}
				return tr.ID
			}
			first := newTurn(e.thread.ID)
			endFirst := func(ago string) {
				if _, err := e.store.Pool().Exec(ctx, "UPDATE turns SET status='cancelled',completed_at=NOW()-$2::interval WHERE id=$1", first, ago); err != nil {
					t.Fatal(err)
				}
			}
			var release func(context.Context)
			if stale {
				// The old process was lost before releasing the lease. Recovery ended its turn.
				if _, err = e.store.TakeCloudHold(ctx, db.CloudHold{SandboxID: id, Server: "gone", Number: 1, Holder: first}, true); err != nil {
					t.Fatal(err)
				}
				e.sql(`UPDATE cloud_sandbox_holds SET seen_at = NOW() - INTERVAL '31 seconds' WHERE sandbox_id = $1`, id)
				endFirst("1 minute")
			} else {
				release, err = e.svc.HoldChecked(ctx, st, first, first)
				if err != nil {
					t.Fatal(err)
				}
				defer release(ctx)
			}
			sibling, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: "side", Harness: protocol.HarnessClaudeCode, ParentThreadID: e.thread.ID})
			if err != nil {
				t.Fatal(err)
			}
			second := newTurn(sibling.ID)
			st, err = e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: second})
			if err != nil {
				t.Fatal(err)
			}
			done, err := e.svc.HoldSideChecked(ctx, st, second, second)
			if err != nil {
				t.Fatal(err)
			}
			defer done(ctx)
			if !stale {
				endFirst("29 seconds")
				if _, err = e.store.ClaimCloudAgent(ctx, id, time.Minute); !errors.Is(err, db.ErrConflict) {
					t.Fatalf("29s handoff: %v", err)
				}
				release(ctx)
				endFirst("31 seconds")
			}
			r := e.get(id)
			t.Logf("held locally=%t DB points to old turn=%t DB points to live turn=%t", e.svc.Busy(id), r.BusyHolder == first, r.BusyHolder == second)
			// What another generation with its own node hub does if a turn requests the same sandbox.
			otherNodes := &nodes{}
			other := &startCounter{Driver: e.drivers[r.ServiceID], nodes: otherNodes}
			tok := &agentTokens{live: 1}
			next := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: tok, Nodes: otherNodes, ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
					if e.drivers[r.ID] == nil {
						return nil, errors.New("another service")
					}
					return other, nil
				}}})
			if err = next.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			_, err = next.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: "next"})
			t.Logf("other server Ensure=%v new starts=%d", err, other.starts.Load())
			if other.starts.Load() != 0 || err == nil {
				t.Error("a new agent was started while the side turn still held the sandbox")
			}
		})
	}
}
